package watch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/vault"
)

type fixture struct {
	t     *testing.T
	root  string
	cfg   *config.Config
	now   time.Time
	store *Store
}

func newFixture(t *testing.T, files map[string]string, views ...config.SavedView) *fixture {
	t.Helper()
	f := &fixture{t: t, root: t.TempDir(), now: time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)}
	for rel, body := range files {
		f.write(rel, body)
	}
	f.cfg = &config.Config{Vault: f.root, Views: views}
	f.cfg.Frontmatter.Properties = map[string]config.PropertyDefinition{"due": {Type: config.KindDate}}
	f.store = f.newStore()
	return f
}

func (f *fixture) newStore() *Store {
	return NewStore(f.root, WithClock(func() time.Time { return f.now }))
}

func (f *fixture) write(rel, body string) {
	f.t.Helper()
	full := filepath.Join(f.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) remove(rel string) {
	f.t.Helper()
	if err := os.Remove(filepath.Join(f.root, rel)); err != nil {
		f.t.Fatal(err)
	}
}

// snap loads the vault once, as every caller of Pending does.
func (f *fixture) snap() *Snapshot {
	f.t.Helper()
	v, err := vault.Open(f.cfg)
	if err != nil {
		f.t.Fatal(err)
	}
	notes, err := v.Notes()
	if err != nil {
		f.t.Fatal(err)
	}
	return &Snapshot{Root: v.Root, Notes: notes, Config: f.cfg, Now: func() time.Time { return f.now }}
}

func (f *fixture) watch(name string) {
	f.t.Helper()
	if _, _, err := WatchView(context.Background(), f.store, f.snap(), name); err != nil {
		f.t.Fatalf("watch %q: %v", name, err)
	}
}

func (f *fixture) ack(name string, seen []string) {
	f.t.Helper()
	if _, err := AcknowledgeView(context.Background(), f.store, f.snap(), name, seen); err != nil {
		f.t.Fatalf("acknowledge %q: %v", name, err)
	}
}

func (f *fixture) pending() map[string]Result {
	f.t.Helper()
	results, err := Pending(context.Background(), f.store, f.snap())
	if err != nil {
		f.t.Fatalf("pending: %v", err)
	}
	out := map[string]Result{}
	for _, r := range results {
		out[r.View] = r
	}
	return out
}

func (f *fixture) wantNew(name string, want ...string) {
	f.t.Helper()
	got := f.pending()[name]
	if got.Status != StatusActive {
		f.t.Fatalf("%s: status %q (err %v), want active", name, got.Status, got.Err)
	}
	if want == nil {
		want = []string{}
	}
	if !slices.Equal(got.New, want) {
		f.t.Fatalf("%s: new = %q, want %q", name, got.New, want)
	}
}

var wipView = config.SavedView{Name: "WIP", Query: "status:wip"}

func TestBaselineThenNewMatchesWithoutDuplicates(t *testing.T) {
	f := newFixture(t, map[string]string{
		"A.md": "---\nstatus: wip\n---\nA\n",
		"B.md": "---\nstatus: done\n---\nB\n",
	}, wipView)
	f.watch("wip")
	f.wantNew("WIP")

	f.write("C.md", "---\nstatus: wip\n---\nC\n")
	f.write("B.md", "---\nstatus: wip\n---\nB\n")
	f.wantNew("WIP", "B.md", "C.md")
	f.wantNew("WIP", "B.md", "C.md") // evaluating again acknowledges nothing

	// Watching again under the same definition keeps the pending matches.
	if _, changed, err := WatchView(context.Background(), f.store, f.snap(), "WIP"); err != nil || changed {
		t.Fatalf("re-watch: changed=%v err=%v", changed, err)
	}
	f.wantNew("WIP", "B.md", "C.md")

	f.ack("WIP", nil)
	f.wantNew("WIP")
	f.write("A.md", "---\nstatus: wip\n---\nA edited\n")
	f.wantNew("WIP") // editing a match does not make it new
}

func TestPendingSurvivesReload(t *testing.T) {
	f := newFixture(t, map[string]string{"A.md": "---\nstatus: wip\n---\n"}, wipView)
	f.watch("WIP")
	f.write("New.md", "---\nstatus: wip\n---\n")
	f.wantNew("WIP", "New.md")

	f.store = f.newStore()
	f.wantNew("WIP", "New.md")
	if _, err := os.Stat(filepath.Join(f.root, ".bnotes", "watches.json")); err != nil {
		t.Fatalf("state file: %v", err)
	}
}

func TestAcknowledgementIsPerViewAndHonoursSeen(t *testing.T) {
	f := newFixture(t, map[string]string{"A.md": "---\nstatus: wip\ntags: [ml]\n---\n"},
		wipView, config.SavedView{Name: "ML", Query: "tag:ml"})
	f.watch("WIP")
	f.watch("ML")
	f.write("B.md", "---\nstatus: wip\ntags: [ml]\n---\n")
	f.write("C.md", "---\nstatus: wip\n---\n")

	f.ack("ML", nil)
	f.wantNew("ML")
	f.wantNew("WIP", "B.md", "C.md")

	// Only what the caller showed is acknowledged; a later arrival stays new.
	f.ack("WIP", []string{"B.md"})
	f.wantNew("WIP", "C.md")
}

func TestNotesLeavingAndReentering(t *testing.T) {
	f := newFixture(t, map[string]string{
		"A.md": "---\nstatus: wip\n---\n",
		"B.md": "---\nstatus: wip\n---\n",
	}, wipView)
	f.watch("WIP")

	// A pending note that stops matching drops out of the pending list.
	f.write("C.md", "---\nstatus: wip\n---\n")
	f.write("C.md", "---\nstatus: done\n---\n")
	f.wantNew("WIP")

	// A baseline note that leaves and returns before an acknowledgement is not new.
	f.write("A.md", "---\nstatus: done\n---\n")
	f.wantNew("WIP")
	f.write("A.md", "---\nstatus: wip\n---\n")
	f.wantNew("WIP")

	// One that leaves, is acknowledged absent, then returns is new again.
	f.write("A.md", "---\nstatus: done\n---\n")
	f.ack("WIP", nil)
	f.write("A.md", "---\nstatus: wip\n---\n")
	f.wantNew("WIP", "A.md")

	// Deleted and renamed notes: path is the identity.
	f.ack("WIP", nil)
	f.remove("B.md")
	f.wantNew("WIP")
	f.remove("A.md")
	f.write("Renamed.md", "---\nstatus: wip\n---\n")
	f.wantNew("WIP", "Renamed.md")
}

func TestTimeDependentQueryChangesWithoutEdits(t *testing.T) {
	f := newFixture(t, map[string]string{
		"Soon.md":  "---\ndue: 2026-12-20\n---\n",
		"Later.md": "---\ndue: 2027-03-01\n---\n",
	}, config.SavedView{Name: "Due", Query: "due<=today"})
	f.watch("Due")
	f.wantNew("Due")
	f.now = f.now.AddDate(0, 0, 10)
	f.wantNew("Due", "Soon.md")
}

func TestGraphDependentQuery(t *testing.T) {
	f := newFixture(t, map[string]string{
		"Hub.md":  "Links [[Leaf]].\n",
		"Leaf.md": "Leaf links [[Hub]].\n",
	}, config.SavedView{Name: "Orphans", Query: "orphan:true"})
	f.watch("Orphans")
	f.wantNew("Orphans")
	f.write("Hub.md", "No links any more.\n")
	f.write("Leaf.md", "Nor here.\n")
	f.wantNew("Orphans", "Hub.md", "Leaf.md")
}

func TestRedefinedViewPausesUntilAcknowledged(t *testing.T) {
	f := newFixture(t, map[string]string{
		"A.md": "---\nstatus: wip\n---\n",
		"B.md": "---\nstatus: done\n---\n",
	}, config.SavedView{Name: "WIP", Query: "status:wip", Limit: 1})
	f.watch("WIP")

	// Sort and limit are presentation: changing them is not a redefinition.
	f.cfg.Views[0].Sort, f.cfg.Views[0].Limit = "-modified", 0
	f.wantNew("WIP")

	f.cfg.Views[0].Query = "status:wip or status:done"
	got := f.pending()["WIP"]
	if got.Status != StatusRedefined || len(got.New) != 0 || len(got.Matches) != 2 {
		t.Fatalf("redefined: %+v", got)
	}
	// A partial acknowledgement was rendered against the old baseline.
	if _, err := AcknowledgeView(context.Background(), f.store, f.snap(), "WIP", []string{}); !errors.Is(err, ErrRedefined) {
		t.Fatalf("partial acknowledgement of a redefined view: %v", err)
	}
	f.ack("WIP", nil) // a whole-view acknowledgement re-baselines
	f.wantNew("WIP")
	f.write("C.md", "---\nstatus: done\n---\n")
	f.wantNew("WIP", "C.md")
}

func TestRemovedAndDisabledViews(t *testing.T) {
	f := newFixture(t, map[string]string{"A.md": "---\nstatus: wip\n---\n"}, wipView)
	f.watch("WIP")

	saved := f.cfg.Views
	f.cfg.Views = nil
	if got := f.pending()["WIP"]; got.Status != StatusMissing {
		t.Fatalf("removed view: %+v", got)
	}
	if _, err := AcknowledgeView(context.Background(), f.store, f.snap(), "WIP", nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("acknowledge removed view: %v", err)
	}

	f.cfg.Views = []config.SavedView{{Name: "WIP", Query: "status:wip and ("}}
	got := f.pending()["WIP"]
	if got.Status != StatusDisabled || got.Err == nil {
		t.Fatalf("disabled view: %+v", got)
	}

	// Restoring the same definition resumes the watch with its baseline.
	f.cfg.Views = saved
	f.write("B.md", "---\nstatus: wip\n---\n")
	f.wantNew("WIP", "B.md")

	if removed, err := f.store.Unwatch("wip"); err != nil || !removed {
		t.Fatalf("unwatch: removed=%v err=%v", removed, err)
	}
	if got := f.pending(); len(got) != 0 {
		t.Fatalf("after unwatch: %+v", got)
	}
}

func TestNoWatchesIsANoOp(t *testing.T) {
	f := newFixture(t, map[string]string{"A.md": "---\nstatus: wip\n---\n"}, wipView)
	results, err := Pending(context.Background(), f.store, &Snapshot{Root: f.root, Config: f.cfg})
	if err != nil || results != nil {
		t.Fatalf("pending with no watches: %v %v", results, err)
	}
	if removed, err := f.store.Unwatch("WIP"); err != nil || removed {
		t.Fatalf("unwatch unwatched: removed=%v err=%v", removed, err)
	}
	if _, err := f.store.Acknowledge("WIP", "x", nil, nil); !errors.Is(err, ErrNotWatched) {
		t.Fatalf("acknowledge unwatched: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.root, ".bnotes", "watches.json")); !os.IsNotExist(err) {
		t.Fatalf("state file created without a watch: %v", err)
	}
}
