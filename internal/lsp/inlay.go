package lsp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/sglavoie/brainnotes/internal/queryblock"
)

// maxInlayQueryBlocks bounds the query blocks one inlay request runs, the
// browser's per-page block limit.
const maxInlayQueryBlocks = 16

// inlayHints annotates links whose spelling is not the title they resolve
// to (a different case or Unicode form), links that name several notes, and
// each query block with its match count.
func (s *Server) inlayHints(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[rangeParams](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil || c == nil {
		return nil, err
	}
	from, to := c.li.offset(p.Range.Start), c.li.offset(p.Range.End)
	out := []inlayHint{}
	for _, dl := range c.links() {
		if dl.end < from || dl.start > to {
			continue
		}
		if h, ok := c.linkHint(dl); ok {
			out = append(out, h)
		}
	}
	return append(out, c.queryBlockHints(ctx, from, to)...), nil
}

func (c *docContext) linkHint(dl docLink) (inlayHint, bool) {
	paths := c.snap.resolve(dl.link)
	pos := c.li.position(dl.end)
	switch {
	case len(paths) > 1:
		return inlayHint{Position: pos, Label: fmt.Sprintf("%d notes", len(paths)), PaddingLeft: true,
			Tooltip: "This title names several notes; qualify it with a folder."}, true
	case len(paths) == 1 && noteTitle(paths[0]) != dl.link.Title():
		return inlayHint{Position: pos, Label: "→ " + c.snap.relPath(paths[0]), Kind: inlayHintType, PaddingLeft: true,
			Tooltip: "Resolves to " + c.snap.relPath(paths[0])}, true
	}
	return inlayHint{}, false
}

// queryBlockHints runs each block in range and shows its match count at the
// end of its opening fence line.
func (c *docContext) queryBlockHints(ctx context.Context, from, to int) []inlayHint {
	var out []inlayHint
	for i, f := range queryFences(c.text, c.layout.bodyStart) {
		if i == maxInlayQueryBlocks {
			break
		}
		if f.end < from || f.start > to {
			continue
		}
		spec := queryblock.Parse(c.text[f.contentStart:f.contentEnd])
		matched, _, msg := c.snap.runQueryBlock(ctx, spec)
		label := plural(len(matched), "match", "matches")
		if msg != "" {
			label = "query error"
		}
		line := c.li.position(f.start).Line
		out = append(out, inlayHint{Position: c.li.lineRange(line).End, Label: label, PaddingLeft: true, Tooltip: msg})
	}
	return out
}
