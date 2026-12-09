package lsp

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/queryexpr"
)

const maxQueryMatches = 500

type queryParams struct {
	Expr  string `json:"expr"`
	Limit int    `json:"limit"`
	// All lifts the match cap for pickers that must offer every note.
	All bool `json:"all"`
}

type queryMatch struct {
	URI        string `json:"uri"`
	Title      string `json:"title"`
	RelPath    string `json:"relPath"`
	LinkTarget string `json:"linkTarget,omitempty"`
}

type queryFacet struct {
	Field  string              `json:"field"`
	Values []query.FacetOption `json:"values"`
}

type queryError struct {
	Message string `json:"message"`
	Column  int    `json:"column"`
	Start   int    `json:"start"`
	End     int    `json:"end"`
}

type queryResult struct {
	Valid   bool         `json:"valid"`
	Error   *queryError  `json:"error,omitempty"`
	Matches []queryMatch `json:"matches"`
	Facets  []queryFacet `json:"facets"`
}

func (s *Server) handleQuery(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[queryParams](params)
	if err != nil {
		return nil, err
	}
	if p.Limit < 0 {
		return nil, errorf(codeInvalidParams, "limit must be non-negative")
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	return snap.runQuery(ctx, p)
}

func (s *snapshot) runQuery(ctx context.Context, p queryParams) (queryResult, error) {
	env := s.queryEnv()
	plan, err := queryexpr.Compile(p.Expr, env)
	if err != nil {
		return invalidQuery(err)
	}
	plan.Limit = p.matchLimit()
	if plan.NeedsFiling() {
		env.Filing = s.filingIndex()
	}
	matches, err := queryexpr.NewMemoryEvaluator(s.root, s.notes, env).Evaluate(ctx, plan)
	if err != nil {
		return invalidQuery(err)
	}
	counts, err := query.CountFacets(s.root, matches, s.graph)
	if err != nil {
		return queryResult{}, err
	}
	out := queryResult{Valid: true, Matches: make([]queryMatch, 0, len(matches)), Facets: queryFacets(counts)}
	for _, n := range matches {
		match := queryMatch{URI: pathToURI(n.Path), Title: n.Title(), RelPath: s.relPath(n.Path)}
		if target := s.linkTarget(n); target != match.Title {
			match.LinkTarget = target
		}
		out.Matches = append(out.Matches, match)
	}
	return out, nil
}

// matchLimit returns the evaluator limit; 0 means unlimited.
func (p queryParams) matchLimit() int {
	if p.Limit > 0 && (p.All || p.Limit < maxQueryMatches) {
		return p.Limit
	}
	if p.All {
		return 0
	}
	return maxQueryMatches
}

func invalidQuery(err error) (queryResult, error) {
	var pe *queryexpr.ParseError
	if !errors.As(err, &pe) {
		return queryResult{}, err
	}
	return queryResult{Matches: []queryMatch{}, Facets: []queryFacet{}, Error: &queryError{
		Message: pe.Msg, Column: pe.Column,
		Start: utf16Len(pe.Source[:pe.Span.Start]), End: utf16Len(pe.Source[:pe.Span.End]),
	}}, nil
}

// Use query field names so every bucket can be applied as field:value.
func queryFacets(counts query.Facets) []queryFacet {
	out := []queryFacet{
		{"tag", counts.Tags}, {"category", counts.Categories}, {"status", counts.Status},
		{"type", counts.Types}, {"folder", counts.Folders}, {"has", counts.Properties},
	}
	for _, issue := range counts.Issues {
		field := issue.Param
		switch field {
		case "broken":
			field = "broken-links"
		case "dead_end":
			field = "dead-end"
		}
		out = append(out, queryFacet{field, []query.FacetOption{{Value: "true", Count: issue.Count}}})
	}
	return out
}
