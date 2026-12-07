package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/sglavoie/brainnotes/internal/noteops"
)

// renameTarget is the note a rename would act on: the note a link under the
// caret resolves to, or the current note.
type renameTarget struct {
	path  string
	title string
	r     Range
}

func (c *docContext) renameTargetAt(pos Position) (renameTarget, error) {
	if dl, ok := linkAt(c.links(), c.li.offset(pos)); ok {
		paths := c.snap.resolve(dl.link)
		if len(paths) != 1 {
			return renameTarget{}, errorf(codeRequestFailed, "this link does not name exactly one note")
		}
		return renameTarget{path: paths[0], title: noteTitle(paths[0]), r: linkTargetRange(c, dl)}, nil
	}
	if c.snap.note(c.path) == nil {
		return renameTarget{}, errorf(codeRequestFailed, "this file is not a note in the vault")
	}
	return renameTarget{path: c.path, title: noteTitle(c.path), r: Range{Start: pos, End: pos}}, nil
}

func (s *Server) prepareRename(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[textDocumentPositionParams](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil || c == nil {
		return nil, err
	}
	if sec, ok := c.headingAt(p.Position); ok {
		return prepareRenameResult{Range: c.headingTextRange(sec), Placeholder: sec.heading.Text}, nil
	}
	if tok, ok := c.propertyAt(c.li.offset(p.Position)); ok {
		return prepareRenameResult{Range: c.li.rangeOf(tok.start, tok.end), Placeholder: tok.placeholder()}, nil
	}
	t, err := c.renameTargetAt(p.Position)
	if err != nil {
		return nil, err
	}
	return prepareRenameResult{Range: t.r, Placeholder: t.title}, nil
}

// rename renames a note through noteops.RenameNote, which moves the file and
// rewrites every link to it under one journal entry and one Git snapshot, the
// same operation as `bn rename`. The editor gets an empty edit back and a
// bn/noteRenamed notification naming the old and new file.
func (s *Server) rename(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[renameParams](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil || c == nil {
		return nil, err
	}
	if handled, err := s.renameInNote(ctx, c, p.Position, p.NewName); handled || err != nil {
		return workspaceEdit{Changes: map[string][]textEdit{}}, err
	}
	t, err := c.renameTargetAt(p.Position)
	if err != nil {
		return nil, err
	}
	newTitle := strings.TrimSpace(p.NewName)
	if dirty := s.unsavedNotesMentioning(t.path, t.title); len(dirty) > 0 {
		return nil, errorf(codeRequestFailed,
			"save these notes before renaming %s, since the rename rewrites links on disk: %s",
			t.title, strings.Join(dirty, ", "))
	}
	command := fmt.Sprintf("%s rename %q %q", s.opts.Command, c.snap.relPath(t.path), newTitle)
	result, err := noteops.RenameNote(s.ws.v, s.ws.cfg, t.path, newTitle, noteops.WithRenameCommand(command))
	s.afterWrite() // a write that landed but failed its snapshot is on disk too
	if err != nil {
		return nil, writeFailure(err)
	}
	newPath := result.Destination.AbsPath
	if err := s.out.notify("bn/noteRenamed", noteRenamedParams{OldURI: pathToURI(t.path), NewURI: pathToURI(newPath)}); err != nil {
		s.logf("lsp: notify rename: %v", err)
	}
	s.showMessage(messageInfo, fmt.Sprintf("Renamed %s to %s and updated %d link(s) in %d note(s).",
		t.title, newTitle, len(result.Plan.Changes), len(result.Plan.FileOrder)))
	return workspaceEdit{Changes: map[string][]textEdit{}}, nil
}

// renameInNote renames what F2 names inside a note other than the note
// itself: a heading, or a frontmatter key or value. handled is false when
// the caret is on neither.
func (s *Server) renameInNote(ctx context.Context, c *docContext, pos Position, newName string) (bool, error) {
	if sec, ok := c.headingAt(pos); ok {
		return true, s.renameHeading(ctx, c, sec, newName)
	}
	if tok, ok := c.propertyAt(c.li.offset(pos)); ok {
		return true, s.renameProperty(ctx, tok, newName)
	}
	return false, nil
}

// unsavedNotesMentioning lists open notes with unsaved changes that a rename
// of the note at path could touch: the note itself, and any note whose text
// mentions its title. The check is deliberately broader than the rename's own
// plan, which reads the disk and cannot see what the editor has not saved.
func (s *Server) unsavedNotesMentioning(path, title string) []string {
	var out []string
	needle := strings.ToLower(title)
	for _, doc := range s.docs.all() {
		canonical := s.ws.canonical(doc.path)
		if canonical != path && !strings.Contains(strings.ToLower(doc.text), needle) {
			continue
		}
		if onDisk, err := os.ReadFile(doc.path); err != nil || string(onDisk) != doc.text {
			out = append(out, noteTitle(canonical))
		}
	}
	sort.Strings(out)
	return out
}

// afterWrite makes the next request see the write.
func (s *Server) afterWrite() {
	s.ws.invalidate()
	s.publishAll()
}

// linkTargetRange is the target part of a link, between `[[` and its heading
// or alias, which is what the editor highlights while the new title is typed.
func linkTargetRange(c *docContext, dl docLink) Range {
	start := dl.start + 2
	inner := strings.TrimSuffix(strings.TrimPrefix(dl.link.Raw, "[["), "]]")
	if cut := strings.IndexAny(inner, "#|\\"); cut >= 0 {
		inner = inner[:cut]
	}
	return c.li.rangeOf(start, start+len(inner))
}

// writeFailure reports a failed noteops write with its stable code attached.
func writeFailure(err error) *rpcError {
	rerr := errorf(codeRequestFailed, "%v", err)
	rerr.Data = &rpcErrorData{Code: string(noteops.CodeOf(err))}
	return rerr
}
