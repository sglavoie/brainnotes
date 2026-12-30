package queryblock

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/queryexpr"
	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/sglavoie/brainnotes/internal/wikilink"
)

// Plan compiles a block's query, or resolves its saved view, and returns the
// ordering to apply. A block's own sort: overrides a view's.
func Plan(spec Spec, cfg *config.Config, env queryexpr.Env) (*queryexpr.Plan, queryexpr.SortSpec, error) {
	plan, sortSpec, err := source(spec, cfg, env)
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

// source compiles the block's expression, or resolves its saved view along
// with the view's stored sort.
func source(spec Spec, cfg *config.Config, env queryexpr.Env) (*queryexpr.Plan, queryexpr.SortSpec, error) {
	if spec.View == "" {
		plan, err := queryexpr.Compile(spec.Expr, env)
		return plan, queryexpr.SortSpec{}, err
	}
	saved, ok := SavedView(cfg.Views, spec.View)
	if !ok {
		return nil, queryexpr.SortSpec{}, errors.New("no saved view is named " + quoteText(spec.View))
	}
	view := queryexpr.ResolveView(saved, env)
	if view.Err != nil {
		return nil, queryexpr.SortSpec{}, view.Err
	}
	return view.Plan, view.Plan.Sort, nil
}

// SavedView finds a saved view by name, ignoring case.
func SavedView(views []config.SavedView, name string) (config.SavedView, bool) {
	for _, v := range views {
		if strings.EqualFold(v.Name, name) {
			return v, true
		}
	}
	return config.SavedView{}, false
}

// Matches evaluates plan without its sort and limit, then orders the matches
// as sortSpec says, the way the Library does. It selects through queryexpr's
// one execution path (the same Compile and Evaluate the Library, the graph and
// `bn find -q` use) and orders through query.OrderNotes.
func Matches(ctx context.Context, root string, notes []*vault.Note, env queryexpr.Env, plan *queryexpr.Plan, sortSpec queryexpr.SortSpec) ([]*vault.Note, error) {
	filterPlan := *plan
	filterPlan.Sort, filterPlan.Limit = queryexpr.SortSpec{}, 0
	matched, err := queryexpr.NewMemoryEvaluator(root, notes, env).Evaluate(ctx, &filterPlan)
	if err != nil {
		return nil, err
	}
	if sortSpec.Key != "" && sortSpec.Key != queryexpr.SortPath {
		return query.OrderNotes(matched, sortSpec.Key, sortSpec.Descending, query.OrderInput{
			Root: root, Notes: notes, Graph: env.Graph,
		})
	}
	if sortSpec.Descending {
		slices.Reverse(matched)
	}
	return matched, nil
}

// Limit is how many notes a block lists: its own limit, or its view's when the
// block set none.
func Limit(spec Spec, plan *queryexpr.Plan) int {
	if spec.View != "" && plan.Limit > 0 && !spec.HasOwnLimit() {
		return min(plan.Limit, MaxLimit)
	}
	return spec.Limit
}

// NextProperty is the property holding a note's next step.
const NextProperty = "next"

// NextStep is the text a block shows beside a note's title: its `next`
// property, with each wikilink replaced by the words it displays. It is ""
// when the note has no `next` or one that is not text.
func NextStep(n *vault.Note) string {
	front, err := n.Front()
	if err != nil {
		return ""
	}
	next, _ := front.GetString(NextProperty)
	return strings.TrimSpace(wikilink.Rewrite(next, func(l wikilink.Link) (string, bool) {
		if l.Alias != "" {
			return l.Alias, true
		}
		return l.Title(), true
	}))
}

// ErrorText is the message a block shows for a failure: a compile error's own
// message, without the caret rendering a terminal would get.
func ErrorText(err error) string {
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
