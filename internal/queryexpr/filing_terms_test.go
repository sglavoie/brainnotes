package queryexpr

import (
	"errors"
	"testing"

	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/vault"
)

type stubFiling struct{ filed, unfiled, hub map[string]bool }

func (s stubFiling) Filed(n *vault.Note) bool   { return s.filed[n.Path] }
func (s stubFiling) Unfiled(n *vault.Note) bool { return s.unfiled[n.Path] }
func (s stubFiling) IsHub(n *vault.Note) bool   { return s.hub[n.Path] }

func TestFilingFields_SelectTheIndexSets(t *testing.T) {
	notes := map[string]*vault.Note{
		"a": {Path: "a"}, "b": {Path: "b"}, "excluded": {Path: "excluded"},
	}
	ix := stubFiling{
		filed:   map[string]bool{"a": true},
		unfiled: map[string]bool{"b": true},
		hub:     map[string]bool{"a": true},
	}
	env := Env{Graph: &query.Graph{}, Filing: ix}
	for _, tc := range []struct {
		src  string
		want map[string]bool
	}{
		{"filed:true", map[string]bool{"a": true}},
		{"filed:false", map[string]bool{"b": true}},
		{"filed!=true", map[string]bool{"b": true}},
		{"hub:true", map[string]bool{"a": true}},
		{"hub:false", map[string]bool{"b": true, "excluded": true}},
	} {
		plan, err := Compile(tc.src, env)
		if err != nil {
			t.Fatalf("compile %q: %v", tc.src, err)
		}
		if !plan.NeedsFiling() || !plan.NeedsGraph() {
			t.Fatalf("%q must report NeedsFiling and NeedsGraph", tc.src)
		}
		pred, err := plan.Predicate(env)
		if err != nil {
			t.Fatalf("predicate %q: %v", tc.src, err)
		}
		for name, n := range notes {
			if got := pred(n); got != tc.want[name] {
				t.Errorf("%q on %s = %v, want %v", tc.src, name, got, tc.want[name])
			}
		}
	}
}

func TestFilingFields_RequireAnIndex(t *testing.T) {
	plan, err := Compile("filed:false", Env{})
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	_, err = plan.Predicate(Env{Graph: &query.Graph{}})
	var missing *MissingStateError
	if !errors.As(err, &missing) || missing.Need != "filing index" {
		t.Fatalf("err = %v, want a missing filing index", err)
	}
	if _, err := Compile("filed:maybe", Env{}); err == nil {
		t.Fatal("filed:maybe should not compile")
	}
}
