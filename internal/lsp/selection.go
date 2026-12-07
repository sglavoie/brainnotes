package lsp

import (
	"context"
	"encoding/json"
	"sort"
)

// selectionRange is one step of a smart-select chain, innermost first.
type selectionRange struct {
	Range  Range           `json:"range"`
	Parent *selectionRange `json:"parent,omitempty"`
}

type selectionRangeParams struct {
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
	Positions []Position `json:"positions"`
}

// handleSelectionRange answers textDocument/selectionRange: expanding a
// selection grows it from the link under the caret to its line, then to each
// enclosing heading section, then to the frontmatter or the body, then to the
// whole note.
func (s *Server) handleSelectionRange(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[selectionRangeParams](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil || c == nil {
		return []selectionRange{}, err
	}
	out := make([]selectionRange, 0, len(p.Positions))
	for _, pos := range p.Positions {
		out = append(out, *c.chain(c.selectionSteps(pos)))
	}
	return out, nil
}

// selectionSteps lists the byte spans around pos, innermost first.
func (c *docContext) selectionSteps(pos Position) [][2]int {
	offset := c.li.offset(pos)
	var steps [][2]int
	if dl, ok := linkAt(c.links(), offset); ok {
		steps = append(steps, [2]int{dl.start, dl.end})
	}
	line := c.li.lineRange(pos.Line)
	steps = append(steps, [2]int{c.li.offset(line.Start), c.li.offset(line.End)})
	if c.inFrontmatter(offset) {
		steps = append(steps, [2]int{c.layout.frontStart, c.layout.frontEnd})
	} else {
		steps = append(steps, c.enclosingSections(pos.Line)...)
		steps = append(steps, [2]int{c.layout.bodyStart, len(c.text)})
	}
	steps = append(steps, [2]int{0, len(c.text)})
	return nested(steps)
}

// enclosingSections lists the spans of the heading sections holding line,
// smallest first.
func (c *docContext) enclosingSections(line int) [][2]int {
	var out [][2]int
	for _, sec := range c.sections() {
		if line < sec.line || line > sec.end {
			continue
		}
		end := c.li.lineRange(sec.end).End
		out = append(out, [2]int{c.li.offset(c.li.lineRange(sec.line).Start), c.li.offset(end)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i][1]-out[i][0] < out[j][1]-out[j][0] })
	return out
}

// nested keeps each span that strictly grows the one before and contains it.
func nested(steps [][2]int) [][2]int {
	var out [][2]int
	for _, st := range steps {
		if st[0] > st[1] {
			continue
		}
		if n := len(out); n > 0 {
			prev := out[n-1]
			if st == prev || st[0] > prev[0] || st[1] < prev[1] {
				continue
			}
		}
		out = append(out, st)
	}
	return out
}

// chain links the spans outward: each range's parent is the next span.
func (c *docContext) chain(steps [][2]int) *selectionRange {
	var parent *selectionRange
	for i := len(steps) - 1; i >= 0; i-- {
		parent = &selectionRange{Range: c.li.rangeOf(steps[i][0], steps[i][1]), Parent: parent}
	}
	return parent
}
