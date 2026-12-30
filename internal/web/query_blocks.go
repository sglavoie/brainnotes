package web

import (
	"context"

	"github.com/sglavoie/brainnotes/internal/queryblock"
	"github.com/sglavoie/brainnotes/internal/queryexpr"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// queryBlockRunner returns the runner live query blocks on one page use. It
// selects through queryexpr's one execution path (the same Compile and
// Evaluate the Library, the graph and `bn find -q` use) and orders through
// query.OrderNotes, so a block lists what the Library would show.
func (s *Server) queryBlockRunner(snapshot vaultSnapshot) queryBlockRunner {
	return func(ctx context.Context, spec queryblock.Spec) queryBlockResult {
		cfg := s.config()
		env := queryexpr.Env{Root: s.vault.Root, Frontmatter: &cfg.Frontmatter, Graph: snapshot.graph}
		plan, sortSpec, err := queryblock.Plan(spec, cfg, env)
		if err != nil {
			return queryBlockResult{Err: queryblock.ErrorText(err)}
		}
		if plan.NeedsFiling() {
			env.Filing = s.filingIndex(snapshot)
		}
		matched, err := queryblock.Matches(ctx, s.vault.Root, snapshot.notes, env, plan, sortSpec)
		if err != nil {
			return queryBlockResult{Err: queryblock.ErrorText(err)}
		}
		return queryBlockResultFor(snapshot, spec, plan, sortSpec, matched)
	}
}

// queryBlockResultFor keeps the first notes up to the block's limit (or its
// view's, when the block set none) and links the whole result in the Library.
func queryBlockResultFor(snapshot vaultSnapshot, spec queryblock.Spec, plan *queryexpr.Plan, sortSpec queryexpr.SortSpec, matched []*vault.Note) queryBlockResult {
	limit := queryblock.Limit(spec, plan)
	sortParam := ""
	if sortSpec.Key != "" {
		sortParam = sortSpec.String()
	}
	result := queryBlockResult{Total: len(matched), OpenHref: queryBlockLibraryHref(plan.Source, sortParam)}
	for _, n := range matched {
		if len(result.Items) >= limit {
			break
		}
		path, err := notePathForKey(snapshot.graph.KeyForNote(n))
		if err != nil {
			continue
		}
		result.Items = append(result.Items, queryBlockItem{Title: n.Title(), Href: path, Next: queryblock.NextStep(n)})
	}
	return result
}
