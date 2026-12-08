package lsp

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/sglavoie/brainnotes/internal/mdsection"
	"github.com/sglavoie/brainnotes/internal/noteops"
)

// headingAt returns the section whose heading line holds the caret, when the
// caret is not on a link.
func (c *docContext) headingAt(pos Position) (section, bool) {
	if _, onLink := linkAt(c.links(), c.li.offset(pos)); onLink {
		return section{}, false
	}
	for _, sec := range c.sections() {
		if sec.line == pos.Line {
			return sec, true
		}
	}
	return section{}, false
}

// headingTextRange is the heading's text on its line, without the markers.
func (c *docContext) headingTextRange(sec section) Range {
	r := c.li.lineRange(sec.line)
	lineStart, lineEnd := c.li.offset(r.Start), c.li.offset(r.End)
	line := c.text[lineStart:lineEnd]
	i := strings.Index(line, sec.heading.Text)
	if i < 0 {
		return r
	}
	return c.li.rangeOf(lineStart+i, lineStart+i+len(sec.heading.Text))
}

// renameHeading renames a heading and rewrites every `[[Note#Heading]]` that
// names it, across the vault, in one transaction.
func (s *Server) renameHeading(ctx context.Context, c *docContext, sec section, newName string) error {
	newText := strings.TrimSpace(newName)
	if newText == "" || strings.ContainsAny(newText, "\n\r[]|#") {
		return errorf(codeInvalidParams, "a heading cannot be empty or hold a newline, [, ], | or #")
	}
	if newText == sec.heading.Text {
		return nil
	}
	body := c.text[c.layout.bodyStart:]
	if other, ok := mdsection.Find(body, newText); ok && other.Line != sec.heading.Line {
		return errorf(codeRequestFailed, "%s already has a heading %q; links to it would become ambiguous", noteTitle(c.path), newText)
	}
	plan, err := s.planHeadingRename(c, sec, newText)
	if err != nil {
		return err
	}
	command := s.command("rename heading %q %q -> %q", c.snap.relPath(c.path), sec.heading.Text, newText)
	if err := s.commitTexts(ctx, "rename-heading", command, plan.writes); err != nil {
		return err
	}
	s.showMessage(messageInfo, fmt.Sprintf("Renamed heading %q to %q and updated %s.",
		sec.heading.Text, newText, plural(plan.links, "link", "links")))
	return nil
}

type headingRenamePlan struct {
	writes []noteops.TextRewrite
	links  int
}

// planHeadingRename plans the heading line and each link that names the
// heading: a link resolving to this note whose fragment finds this heading.
// Every note it touches must be saved.
func (s *Server) planHeadingRename(c *docContext, sec section, newText string) (headingRenamePlan, error) {
	key := c.key()
	body := c.text[c.layout.bodyStart:]
	files := append([]string{c.path}, c.snap.graph.Backward[key]...)
	sort.Strings(files)
	var plan headingRenamePlan
	var dirty []*document
	seen := map[string]bool{}
	for _, file := range files {
		if seen[file] {
			continue
		}
		seen[file] = true
		note, err := s.savedNote(pathToURI(file))
		if err != nil {
			if _, ok := unsavedOf(err); !ok {
				return plan, err
			}
			dirty = append(dirty, s.docs.byFilePath(file))
			continue
		}
		spans := c.snap.headingLinkSpans(note, key, body, sec.heading.Line, newText)
		plan.links += len(spans)
		if file == c.path {
			r := c.headingTextRange(sec)
			spans = append(spans, span{c.li.offset(r.Start), c.li.offset(r.End), newText})
		}
		if len(spans) == 0 {
			continue
		}
		w, err := rewriteFile(note, spans)
		if err != nil {
			return plan, err
		}
		plan.writes = append(plan.writes, w)
	}
	if len(dirty) > 0 {
		return plan, unsavedError(dirty, "save these notes before renaming the heading, since links in them change on disk: %s",
			titles(dirty))
	}
	return plan, nil
}

// headingLinkSpans finds the links in note that name the heading at line of
// the target body.
func (s *snapshot) headingLinkSpans(note savedNote, key, targetBody string, line int, newText string) []span {
	var out []span
	for _, dl := range parseDocLinks(note.text) {
		if dl.link.Heading == "" {
			continue
		}
		if !containsString(s.graph.ResolveLink(dl.link), key) {
			continue
		}
		if h, ok := mdsection.Find(targetBody, dl.link.Heading); ok && h.Line == line {
			out = append(out, span{dl.start, dl.end, dl.link.WithHeading(newText)})
		}
	}
	return out
}
