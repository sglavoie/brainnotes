package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/sglavoie/brainnotes/internal/frontmatter"
	"github.com/sglavoie/brainnotes/internal/noteops"
)

// The writes below edit spans of a note's text (a link, a heading line, a
// selection) and leave every other byte as it was, then commit whole files
// through noteops.RewriteNoteTexts, pinned to the revision they were planned
// against.

// span is one replacement in a text.
type span struct {
	start, end int
	text       string
}

// applySpans replaces non-overlapping spans, in any order.
func applySpans(text string, spans []span) string {
	sorted := append([]span(nil), spans...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].start > sorted[j].start })
	for _, sp := range sorted {
		text = text[:sp.start] + sp.text + text[sp.end:]
	}
	return text
}

// rewriteFile turns spans over a saved note into a planned write, refusing a
// result whose frontmatter no longer parses (a link inside a YAML value
// whose new text YAML reads differently).
func rewriteFile(note savedNote, spans []span) (noteops.TextRewrite, error) {
	next := applySpans(note.text, spans)
	if _, err := frontmatter.Parse([]byte(next)); err != nil {
		return noteops.TextRewrite{}, errorf(codeRequestFailed, "the change would break the frontmatter of %s: %v", note.rel, err)
	}
	return noteops.TextRewrite{RelPath: note.rel, Content: []byte(next), Revision: note.revision}, nil
}

type retargetLinkArgs struct {
	URI    string `json:"uri"`
	Range  Range  `json:"range"`
	Raw    string `json:"raw"`
	Target string `json:"target"`
}

// runRetargetLink points one link at another target, keeping its heading and
// alias: the fix for a broken link with a close title, and for a link that
// spells its title in another case.
func (s *Server) runRetargetLink(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[retargetLinkArgs](args)
	if err != nil {
		return err
	}
	note, err := s.savedNote(a.URI)
	if err != nil {
		return err
	}
	li := newLineIndex(note.text)
	dl, ok := linkAt(parseDocLinks(note.text), li.offset(a.Range.Start))
	if !ok || dl.link.Raw != a.Raw {
		return errorf(codeRequestFailed, "%s no longer holds %s there; refresh and retry", note.rel, a.Raw)
	}
	w, err := rewriteFile(note, []span{{dl.start, dl.end, dl.link.WithTarget(a.Target)}})
	if err != nil {
		return err
	}
	return s.commitTexts(ctx, "retarget-link", s.command("retarget %q %q -> %q", note.rel, a.Raw, a.Target), []noteops.TextRewrite{w})
}

type extractNoteArgs struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
	Title string `json:"title"`
	// Embed leaves `![[Title]]` in place of the selection rather than a link.
	Embed bool `json:"embed,omitempty"`
}

// runExtractNote moves a selection of a note's body into a new note in the
// same folder and leaves a link or an embed in its place. The new note and
// the edited source land in one transaction, so `bn undo` takes back both.
func (s *Server) runExtractNote(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[extractNoteArgs](args)
	if err != nil {
		return err
	}
	title := strings.TrimSpace(a.Title)
	if err := noteops.ValidateNewTitle(title); err != nil {
		return writeFailure(err)
	}
	note, err := s.savedNote(a.URI)
	if err != nil {
		return err
	}
	writes, newRel, err := planExtract(note, a.Range, title, a.Embed)
	if err != nil {
		return err
	}
	if err := s.commitTexts(ctx, "extract-note", s.command("extract %q from %q", title, note.rel), writes); err != nil {
		return err
	}
	if err := s.out.notify("bn/noteCreated", noteCreatedParams{URI: pathToURI(s.ws.abs(newRel))}); err != nil {
		s.logf("lsp: notify create: %v", err)
	}
	return nil
}

func planExtract(note savedNote, r Range, title string, embed bool) ([]noteops.TextRewrite, string, error) {
	li := newLineIndex(note.text)
	start, end := li.offset(r.Start), li.offset(r.End)
	if start > end {
		start, end = end, start
	}
	if start < noteLayout(note.text).bodyStart {
		return nil, "", errorf(codeRequestFailed, "select text in the body, not the frontmatter")
	}
	selected := strings.Trim(note.text[start:end], "\n")
	if strings.TrimSpace(selected) == "" {
		return nil, "", errorf(codeRequestFailed, "select the text to extract first")
	}
	newRel := path.Join(path.Dir(note.rel), title+".md")
	ref := "[[" + title + "]]"
	if embed {
		ref = "!" + ref
	}
	source, err := rewriteFile(note, []span{{start, end, ref}})
	if err != nil {
		return nil, "", err
	}
	created := noteops.TextRewrite{RelPath: newRel, Content: []byte(selected + "\n")}
	return []noteops.TextRewrite{source, created}, newRel, nil
}

// extractActions offers to extract a body selection into a new note, as a
// link or as an embed, titled from the selection's first line.
func (c *docContext) extractActions(r Range) []codeAction {
	start, end := c.li.offset(r.Start), c.li.offset(r.End)
	if start >= end || start < c.layout.bodyStart {
		return nil
	}
	title := noteops.SuggestCaptureTitle(c.text[start:end])
	if title == "" {
		return nil
	}
	newRel := path.Join(path.Dir(c.snap.relPath(c.path)), title+".md")
	var out []codeAction
	for _, embed := range []bool{false, true} {
		form := "a link"
		if embed {
			form = "an embed"
		}
		out = append(out, codeAction{
			Title: fmt.Sprintf("Extract selection into %s, leaving %s", newRel, form),
			Kind:  "refactor.extract",
			Command: &command{Title: "Extract into new note", Command: commandExtractNote,
				Arguments: []any{extractNoteArgs{URI: c.doc.uri, Range: r, Title: title, Embed: embed}}},
		})
	}
	return out
}
