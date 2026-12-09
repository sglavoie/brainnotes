package propworkbench

import (
	"testing"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/sglavoie/brainnotes/internal/vaultfixture"
)

// A non-HTTP caller can commit a plan directly. A blocker must still protect
// the writable part of a mixed selection.
func TestBlockedPlanRefusesPartialCommit(t *testing.T) {
	fixture := vaultfixture.New(t, vaultfixture.Options{})
	before := fixture.Read(t, "Alpha.md")
	notes := NoteSet{
		Notes:       map[string]*vault.Note{"Alpha.md": {Path: fixture.Path("Alpha.md")}},
		ParseErrors: map[string]string{"Broken.md": "invalid YAML"},
	}
	plan, err := PlanMutation(fixture.Root, notes, fixture.LoadConfig(t), fixture.Path(config.FileName), Mutation{
		Action: Unset, Property: "status", Notes: []string{"Alpha.md", "Broken.md"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Previews()) != 1 || len(plan.Blockers) != 1 || plan.Blockers[0].Kind != BlockerParseError {
		t.Fatalf("previews = %v, blockers = %v", plan.Previews(), plan.Blockers)
	}
	entry, err := plan.Commit(fixture.Root, "test", "blocked edit", ConfigPin{}, nil)
	if noteops.CodeOf(err) != noteops.CodeConflict || entry != nil {
		t.Fatalf("commit returned %v, %v", entry, err)
	}
	if fixture.Read(t, "Alpha.md") != before {
		t.Fatal("blocked commit changed Alpha.md")
	}
}
