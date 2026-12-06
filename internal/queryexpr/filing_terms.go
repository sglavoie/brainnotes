package queryexpr

import (
	"strings"

	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// FilingIndex answers the Home-reachability questions behind the filed and
// hub fields. internal/filing.Index implements it; the interface keeps this
// package free of the filing rules themselves.
type FilingIndex interface {
	Filed(*vault.Note) bool
	Unfiled(*vault.Note) bool
	IsHub(*vault.Note) bool
}

// filingFields are the two Home/triage fields. filed:false is *not* the
// negation of filed:true: it selects triage candidates only, so a note in an
// excluded folder, Home itself and the capture inbox match neither. With Home
// unset or missing both match nothing.
var filingFields = map[string]reservedField{
	"filed": {name: "filed", needsGraph: true, needsFiling: true, lower: filingBoolField("filed",
		func(ix FilingIndex) query.Predicate { return ix.Filed },
		func(ix FilingIndex) query.Predicate { return ix.Unfiled })},
	"hub": {name: "hub", needsGraph: true, needsFiling: true, lower: filingBoolField("hub",
		func(ix FilingIndex) query.Predicate { return ix.IsHub },
		func(ix FilingIndex) query.Predicate { return negate(ix.IsHub) })},
}

// filingBoolField lowers a field spelled name:true or name:false onto one of
// two predicates. `!=` swaps them.
func filingBoolField(name string, whenTrue, whenFalse func(FilingIndex) query.Predicate) func(*Term, string) (predicateBuilder, error) {
	return func(t *Term, src string) (predicateBuilder, error) {
		atoms, negated, err := matchAtoms(t, src, name)
		if err != nil {
			return nil, err
		}
		if len(atoms) != 1 {
			return nil, NewParseError(src, t.Value.Span, "field "+quote(name)+" takes a single true or false, not a list", nil)
		}
		want := false
		switch strings.ToLower(atoms[0].Text) {
		case "true":
			want = true
		case "false":
		default:
			return nil, NewParseError(src, atoms[0].Span, "field "+quote(name)+" expects true or false, got "+quote(atoms[0].Text), nil)
		}
		if negated {
			want = !want
		}
		return func(env Env) (query.Predicate, error) {
			if want {
				return whenTrue(env.Filing), nil
			}
			return whenFalse(env.Filing), nil
		}, nil
	}
}
