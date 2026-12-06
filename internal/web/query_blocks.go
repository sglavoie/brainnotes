package web

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/queryexpr"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// queryBlockRunner returns the runner live query blocks on one page use. It
// selects through queryexpr's one execution path (the same Compile and
// Evaluate the Library, the graph and `bn find -q` use) and orders through
// query.OrderNotes, so a block lists what the Library would show.
func (s *Server) queryBlockRunner(snapshot vaultSnapshot) queryBlockRunner {
	return func(ctx context.Context, spec queryBlockSpec) queryBlockResult {
		cfg := s.config()
		env := queryexpr.Env{Root: s.vault.Root, Frontmatter: &cfg.Frontmatter, Graph: snapshot.graph}
		plan, sortSpec, err := queryBlockPlan(spec, cfg, env)
		if err != nil {
			return queryBlockResult{Err: queryBlockErrorText(err)}
		}
		if plan.NeedsFiling() {
			env.Filing = s.filingIndex(snapshot)
		}
		matched, err := s.queryBlockMatches(ctx, snapshot, env, plan, sortSpec)
		if err != nil {
			return queryBlockResult{Err: queryBlockErrorText(err)}
		}
		return queryBlockResultFor(snapshot, spec, plan, sortSpec, matched)
	}
}

// queryBlockMatches evaluates plan without its sort and limit, then orders the
// matches as sortSpec says, the way the Library does.
func (s *Server) queryBlockMatches(ctx context.Context, snapshot vaultSnapshot, env queryexpr.Env, plan *queryexpr.Plan, sortSpec queryexpr.SortSpec) ([]*vault.Note, error) {
	filterPlan := *plan
	filterPlan.Sort, filterPlan.Limit = queryexpr.SortSpec{}, 0
	matched, err := queryexpr.NewMemoryEvaluator(s.vault.Root, snapshot.notes, env).Evaluate(ctx, &filterPlan)
	if err != nil {
		return nil, err
	}
	if sortSpec.Key != "" && sortSpec.Key != queryexpr.SortPath {
		return query.OrderNotes(matched, sortSpec.Key, sortSpec.Descending, query.OrderInput{
			Root: s.vault.Root, Notes: snapshot.notes, Graph: snapshot.graph,
		})
	}
	if sortSpec.Descending {
		slices.Reverse(matched)
	}
	return matched, nil
}

// queryBlockResultFor keeps the first notes up to the block's limit (or its
// view's, when the block set none) and links the whole result in the Library.
func queryBlockResultFor(snapshot vaultSnapshot, spec queryBlockSpec, plan *queryexpr.Plan, sortSpec queryexpr.SortSpec, matched []*vault.Note) queryBlockResult {
	limit := spec.Limit
	if spec.View != "" && plan.Limit > 0 && !queryBlockHasOwnLimit(spec) {
		limit = min(plan.Limit, queryBlockMaxLimit)
	}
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
		result.Items = append(result.Items, queryBlockItem{Title: n.Title(), Href: path})
	}
	return result
}

// queryBlockHasOwnLimit reports whether the block wrote limit: itself. The
// parser fills the default in, so a view's stored limit applies only when the
// block left it at the default.
func queryBlockHasOwnLimit(spec queryBlockSpec) bool {
	return spec.Limit != queryBlockDefaultLimit
}

// queryBlockPlan compiles a block's query, or resolves its saved view, and
// returns the ordering to apply. A block's own sort: overrides a view's.
func queryBlockPlan(spec queryBlockSpec, cfg *config.Config, env queryexpr.Env) (*queryexpr.Plan, queryexpr.SortSpec, error) {
	plan, sortSpec, err := queryBlockSource(spec, cfg, env)
	if err != nil {
		return nil, sortSpec, err
	}
	if spec.Sort != "" {
		parsed, err := queryexpr.ParseSort(spec.Sort)
		if err != nil {
			return nil, sortSpec, err
		}
		sortSpec = parsed
	}
	switch sortSpec.Key {
	case queryexpr.SortRelevance, queryexpr.SortMatch:
		return nil, sortSpec, errors.New("sort " + quoteText(sortSpec.Key) + " needs a search or an anchor, which a query block does not have")
	}
	return plan, sortSpec, nil
}

// queryBlockSource compiles the block's expression, or resolves its saved
// view along with the view's stored sort.
func queryBlockSource(spec queryBlockSpec, cfg *config.Config, env queryexpr.Env) (*queryexpr.Plan, queryexpr.SortSpec, error) {
	if spec.View == "" {
		plan, err := queryexpr.Compile(spec.Expr, env)
		return plan, queryexpr.SortSpec{}, err
	}
	saved, ok := savedViewNamed(cfg.Views, spec.View)
	if !ok {
		return nil, queryexpr.SortSpec{}, errors.New("no saved view is named " + quoteText(spec.View))
	}
	view := queryexpr.ResolveView(saved, env)
	if view.Err != nil {
		return nil, queryexpr.SortSpec{}, view.Err
	}
	return view.Plan, view.Plan.Sort, nil
}

func savedViewNamed(views []config.SavedView, name string) (config.SavedView, bool) {
	for _, v := range views {
		if strings.EqualFold(v.Name, name) {
			return v, true
		}
	}
	return config.SavedView{}, false
}

// queryBlockErrorText is the message a block shows for a failure: a compile
// error's own message, without the caret rendering a terminal would get.
func queryBlockErrorText(err error) string {
	var parseErr *queryexpr.ParseError
	if errors.As(err, &parseErr) {
		msg := parseErr.Msg
		if len(parseErr.Suggest) > 0 {
			msg += " (did you mean " + strings.Join(parseErr.Suggest, ", ") + "?)"
		}
		return msg
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "this query ran out of time"
	}
	return err.Error()
}

func quoteText(s string) string { return "“" + s + "”" }
