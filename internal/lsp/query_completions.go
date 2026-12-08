package lsp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/sglavoie/brainnotes/internal/queryexpr"
)

type queryCompletionParams struct {
	Expr   string `json:"expr"`
	Offset int    `json:"offset"`
}

type querySpan struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

type queryCompletionItem struct {
	Label  string `json:"label"`
	Insert string `json:"insert"`
}

type queryCompletionResult struct {
	Replace querySpan             `json:"replace"`
	Items   []queryCompletionItem `json:"items"`
}

func (s *Server) handleQueryCompletions(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[queryCompletionParams](params)
	if err != nil {
		return nil, err
	}
	if p.Offset < 0 {
		return nil, errorf(codeInvalidParams, "offset must be non-negative")
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	comp := queryexpr.CompletionAt(p.Expr, byteOffsetUTF16(p.Expr, p.Offset))
	prefix := foldTitle(comp.Prefix)
	cands := slices.DeleteFunc(snap.queryCandidates(comp), func(c candidate) bool {
		return !strings.Contains(foldTitle(c.value), prefix)
	})
	out := queryCompletionResult{
		Replace: querySpan{Start: utf16Len(p.Expr[:comp.Span.Start]), End: utf16Len(p.Expr[:comp.Span.End])},
		Items:   []queryCompletionItem{},
	}
	for _, c := range rankedCandidates(cands) {
		out.Items = append(out.Items, queryCompletionItem{Label: c.value, Insert: queryInsert(c, comp)})
	}
	return out, nil
}
