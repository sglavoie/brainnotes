package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sglavoie/brainnotes/internal/mdsection"
)

// documentLinks makes every link that names exactly one note clickable, so an
// editor can open it without a definition request. A link to a heading opens
// the note at that heading's line.
func (s *Server) documentLinks(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[textDocumentParams](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil || c == nil {
		return nil, err
	}
	out := []documentLink{}
	for _, dl := range c.links() {
		if abs, rel, ok := c.snap.resolveMedia(dl); ok && isMediaLink(dl) {
			out = append(out, documentLink{Range: c.li.rangeOf(dl.start, dl.end), Target: pathToURI(abs), Tooltip: rel})
			continue
		}
		paths := c.snap.resolve(dl.link)
		if len(paths) != 1 {
			continue
		}
		target := pathToURI(paths[0])
		if dl.link.Heading != "" {
			if line, ok := c.snap.headingLine(paths[0], dl.link.Heading); ok {
				target += fmt.Sprintf("#L%d", line+1)
			}
		}
		out = append(out, documentLink{Range: c.li.rangeOf(dl.start, dl.end), Target: target, Tooltip: c.snap.relPath(paths[0])})
	}
	return out, nil
}

// bodyLine is the file line of the body's first line.
func (c *docContext) bodyLine() int { return strings.Count(c.text[:c.layout.bodyStart], "\n") }

// lastLine is the document's last line.
func (c *docContext) lastLine() int { return len(c.li.starts) - 1 }

// section is one heading with the file lines its section spans.
type section struct {
	heading   mdsection.Heading
	line, end int
}

// sections lists the body's headings, each spanning to the line before the
// next heading of the same or a higher level, trailing blank lines dropped.
func (c *docContext) sections() []section {
	headings := mdsection.Headings(c.text[c.layout.bodyStart:])
	base, last := c.bodyLine(), c.lastLine()
	out := make([]section, len(headings))
	for i, h := range headings {
		end := last
		for _, next := range headings[i+1:] {
			if next.Level <= h.Level {
				end = base + next.Line - 1
				break
			}
		}
		out[i] = section{heading: h, line: base + h.Line, end: c.trimBlankTail(base+h.Line, end)}
	}
	return out
}

// trimBlankTail moves end up past blank lines, never above start.
func (c *docContext) trimBlankTail(start, end int) int {
	for end > start {
		r := c.li.lineRange(end)
		if strings.TrimSpace(c.text[c.li.offset(r.Start):c.li.offset(r.End)]) != "" {
			break
		}
		end--
	}
	return end
}

// documentSymbols is the note's outline: its frontmatter keys, then its
// headings nested by level.
func (s *Server) documentSymbols(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[textDocumentParams](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil || c == nil {
		return nil, err
	}
	out := []documentSymbol{}
	if fm, ok := c.frontmatterSymbol(); ok {
		out = append(out, fm)
	}
	return append(out, nestSections(c, c.sections())...), nil
}

func (c *docContext) frontmatterSymbol() (documentSymbol, bool) {
	if c.layout.frontEnd == 0 {
		return documentSymbol{}, false
	}
	closing := c.li.position(c.layout.frontEnd).Line
	fm := documentSymbol{
		Name: "Frontmatter", Kind: symbolKindNamespace,
		Range:          Range{Start: Position{}, End: c.li.lineRange(closing).End},
		SelectionRange: c.li.lineRange(0),
	}
	keys := frontKeyLines(c.text)
	for _, key := range orderedKeys(keys) {
		r := c.li.lineRange(keys[key])
		fm.Children = append(fm.Children, documentSymbol{Name: key, Kind: symbolKindKey, Range: r, SelectionRange: r})
	}
	return fm, true
}

// orderedKeys lists frontmatter keys in the order they are declared.
func orderedKeys(lines map[string]int) []string {
	out := make([]string, 0, len(lines))
	for key := range lines {
		out = append(out, key)
	}
	sortByLine(out, lines)
	return out
}

func sortByLine(keys []string, lines map[string]int) {
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && lines[keys[j]] < lines[keys[j-1]]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
}

// nestSections turns a flat heading list into a tree: each heading holds the
// deeper headings inside its section.
func nestSections(c *docContext, secs []section) []documentSymbol {
	var out []documentSymbol
	for i := 0; i < len(secs); {
		sec := secs[i]
		j := i + 1
		for j < len(secs) && secs[j].heading.Level > sec.heading.Level {
			j++
		}
		sym := documentSymbol{
			Name:           sec.heading.Text,
			Detail:         strings.Repeat("#", sec.heading.Level),
			Kind:           symbolKindString,
			Range:          Range{Start: Position{Line: sec.line}, End: c.li.lineRange(sec.end).End},
			SelectionRange: c.li.lineRange(sec.line),
			Children:       nestSections(c, secs[i+1:j]),
		}
		out = append(out, sym)
		i = j
	}
	return out
}

// foldingRanges folds the frontmatter, each heading's section and each fenced
// code block, query blocks included.
func (s *Server) foldingRanges(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[textDocumentParams](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil || c == nil {
		return nil, err
	}
	out := []foldingRange{}
	if c.layout.frontEnd > 0 {
		out = append(out, foldingRange{StartLine: 0, EndLine: c.li.position(c.layout.frontEnd).Line, Kind: foldingComment})
	}
	for _, sec := range c.sections() {
		if sec.end > sec.line {
			out = append(out, foldingRange{StartLine: sec.line, EndLine: sec.end, Kind: foldingRegion})
		}
	}
	for _, f := range codeFences(c.text, c.layout.bodyStart) {
		start, end := c.li.position(f.start).Line, c.li.position(f.end).Line
		if end > start {
			out = append(out, foldingRange{StartLine: start, EndLine: end, Kind: foldingRegion})
		}
	}
	return out, nil
}

// documentHighlights marks every link in the note that names the same note
// as the link under the caret; for a broken link, every link spelling the
// same missing title.
func (s *Server) documentHighlights(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[textDocumentPositionParams](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil || c == nil {
		return nil, err
	}
	links := c.links()
	at, ok := linkAt(links, c.li.offset(p.Position))
	if !ok {
		return nil, nil
	}
	same := c.sameTarget(at)
	out := []documentHighlight{}
	for _, dl := range links {
		if same(dl) {
			out = append(out, documentHighlight{Range: c.li.rangeOf(dl.start, dl.end), Kind: highlightRead})
		}
	}
	return out, nil
}

// sameTarget returns a test for links naming the note at names.
func (c *docContext) sameTarget(at docLink) func(docLink) bool {
	keys := c.snap.graph.ResolveLink(at.link)
	if len(keys) == 0 {
		want := foldTitle(at.link.Target)
		return func(dl docLink) bool {
			return len(c.snap.graph.ResolveLink(dl.link)) == 0 && foldTitle(dl.link.Target) == want
		}
	}
	return func(dl docLink) bool {
		for _, key := range c.snap.graph.ResolveLink(dl.link) {
			if containsString(keys, key) {
				return true
			}
		}
		return false
	}
}
