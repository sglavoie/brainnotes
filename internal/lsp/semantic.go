package lsp

import (
	"context"
	"encoding/json"
	"sort"
)

// Semantic tokens colour each link by what it names, so the state the
// diagnostics describe is visible without them: a note, a hub or Home, a
// media file; struck through (deprecated) when it names nothing, abstract
// when it names several notes. Standard token types are used so every theme
// already colours them.
var (
	semanticTypes     = []string{"class", "namespace", "enumMember"}
	semanticModifiers = []string{"deprecated", "abstract"}
)

const (
	tokenNote = iota
	tokenHub
	tokenMedia
)

const (
	modBroken    = 1 << 0
	modAmbiguous = 1 << 1
)

func semanticLegend() map[string]any {
	return map[string]any{
		"legend": map[string]any{"tokenTypes": semanticTypes, "tokenModifiers": semanticModifiers},
		"full":   true,
	}
}

type semanticToken struct {
	start, end int
	kind, mods int
}

// handleSemanticTokens answers textDocument/semanticTokens/full.
func (s *Server) handleSemanticTokens(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[textDocumentParams](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil || c == nil {
		return map[string]any{"data": []int{}}, err
	}
	return map[string]any{"data": c.encodeTokens(c.semanticTokens())}, nil
}

func (c *docContext) semanticTokens() []semanticToken {
	var out []semanticToken
	for _, dl := range c.links() {
		out = append(out, c.linkToken(dl))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].start < out[j].start })
	return out
}

// linkToken classifies one link.
func (c *docContext) linkToken(dl docLink) semanticToken {
	t := semanticToken{start: dl.start, end: dl.end, kind: tokenNote}
	if isMediaLink(dl) {
		t.kind = tokenMedia
		if _, _, ok := c.snap.resolveMedia(dl); !ok {
			t.mods |= modBroken
		}
		return t
	}
	paths := c.snap.resolve(dl.link)
	switch {
	case len(paths) == 0:
		t.mods |= modBroken
	case len(paths) > 1:
		t.mods |= modAmbiguous
	case c.snap.isHubOrHome(paths[0]):
		t.kind = tokenHub
	}
	return t
}

func (s *snapshot) isHubOrHome(path string) bool {
	ix, n := s.filingIndex(), s.note(path)
	return n != nil && ix.Active() && (ix.IsHub(n) || ix.IsHome(n))
}

// encodeTokens writes tokens in the protocol's relative form: line delta,
// start delta (UTF-16, relative to the previous token on the same line),
// length, type, modifiers. Links never span lines.
func (c *docContext) encodeTokens(tokens []semanticToken) []int {
	data := make([]int, 0, len(tokens)*5)
	prevLine, prevChar := 0, 0
	for _, t := range tokens {
		r := c.li.rangeOf(t.start, t.end)
		if r.End.Line != r.Start.Line {
			continue
		}
		deltaChar := r.Start.Character
		if r.Start.Line == prevLine {
			deltaChar -= prevChar
		}
		data = append(data, r.Start.Line-prevLine, deltaChar, r.End.Character-r.Start.Character, t.kind, t.mods)
		prevLine, prevChar = r.Start.Line, r.Start.Character
	}
	return data
}
