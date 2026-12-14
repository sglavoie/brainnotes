package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sglavoie/brainnotes/internal/watch"
)

const watchFixtureConfig = `[frontmatter.properties.status]
type = "string"

[[views]]
name  = "Research"
query = "status:wip"
sort  = "-modified"
limit = 1

[[views]]
name  = "Finished"
query = "status:done"
`

func writeWatchNote(t *testing.T, root, rel, status string) {
	t.Helper()
	body := "---\nstatus: " + status + "\n---\n\n# " + rel + "\n"
	if err := os.WriteFile(filepath.Join(root, rel), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func viewsJSON(t *testing.T, root string, into any, args ...string) {
	t.Helper()
	out := runViews(t, root, false, append(args, "--json")...)
	if err := json.Unmarshal([]byte(out), into); err != nil {
		t.Fatalf("%v: decode %q: %v", args, out, err)
	}
}

func pendingByView(t *testing.T, root string) map[string][]string {
	t.Helper()
	var records []changesJSON
	viewsJSON(t, root, &records, "views", "changes")
	got := map[string][]string{}
	for _, r := range records {
		got[r.View] = r.New
	}
	return got
}

func requireEqual(t *testing.T, label string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s = %#v, want %#v", label, got, want)
	}
}

func requireContains(t *testing.T, label, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Fatalf("%s = %q, want it to contain %q", label, got, want)
	}
}

// TestViewsWatch_Workflow runs watch → change → changes → acknowledge against
// a throwaway fixture vault, through the real command tree.
func TestViewsWatch_Workflow(t *testing.T) {
	root := buildViewsFixtureVault(t, watchFixtureConfig)
	writeWatchNote(t, root, "A.md", "wip")
	writeWatchNote(t, root, "B.md", "done")

	watchStep(t, root)
	changeStep(t, root)
	acknowledgeStep(t, root)
	unwatchStep(t, root)
}

func watchStep(t *testing.T, root string) {
	var watched watchJSON
	viewsJSON(t, root, &watched, "views", "watch", "research")
	requireEqual(t, "watch", watched, watchJSON{View: "Research", Changed: true, Baseline: 1})
	viewsJSON(t, root, &watched, "views", "watch", "Finished")
	requireContains(t, "re-watch", runViews(t, root, false, "views", "watch", "Research"), "Already watching")
	requireEqual(t, "pending after a fresh watch", pendingByView(t, root),
		map[string][]string{"Research": {}, "Finished": {}})
}

// changeStep: two notes enter Research (limit 1 does not cap membership),
// editing A, an existing match, does not make it new, and B leaves Finished.
func changeStep(t *testing.T, root string) {
	writeWatchNote(t, root, "C.md", "wip")
	writeWatchNote(t, root, "B.md", "wip")
	writeWatchNote(t, root, "A.md", "wip")
	requireEqual(t, "Research pending", pendingByView(t, root)["Research"], []string{"B.md", "C.md"})
	// Listing changes acknowledged nothing.
	var list []watchedJSON
	viewsJSON(t, root, &list, "views", "watched")
	requireEqual(t, "watched views", len(list), 2)
	requireEqual(t, "Research row", []any{list[1].View, list[1].Status, list[1].New, list[1].Matches},
		[]any{"Research", "active", 2, 3})
}

func acknowledgeStep(t *testing.T, root string) {
	var ack acknowledgeJSON
	viewsJSON(t, root, &ack, "views", "acknowledge", "Research", "--path", "C.md")
	requireEqual(t, "pending after a partial acknowledge", ack.Pending, []string{"B.md"})
	viewsJSON(t, root, &ack, "views", "acknowledge", "Research")
	requireEqual(t, "acknowledge", ack, acknowledgeJSON{View: "Research", Baseline: 3, Pending: []string{}})

	// Acknowledging Research left Finished alone; a note entering it is new.
	writeWatchNote(t, root, "D.md", "done")
	requireEqual(t, "pending after acknowledging Research", pendingByView(t, root),
		map[string][]string{"Research": {}, "Finished": {"D.md"}})
	requireContains(t, "changes text", runViews(t, root, false, "views", "changes", "finished"),
		"Finished — 1 new match\n  D.md\n")
}

func unwatchStep(t *testing.T, root string) {
	runViews(t, root, false, "views", "unwatch", "Research")
	var list []watchedJSON
	viewsJSON(t, root, &list, "views", "watched")
	requireEqual(t, "watched after unwatch", len(list), 1)
	requireEqual(t, "remaining watch", list[0].View, "Finished")
}

// TestViewsWatch_AcknowledgesDecomposedPath: watch paths are NFC, so --path
// given the decomposed on-disk name (as macOS stores it) must still clear it.
func TestViewsWatch_AcknowledgesDecomposedPath(t *testing.T) {
	root := buildViewsFixtureVault(t, watchFixtureConfig)
	runViews(t, root, false, "views", "watch", "Finished")
	writeWatchNote(t, root, "Cafe\u0301.md", "done")
	writeWatchNote(t, root, "Other.md", "done")

	var ack acknowledgeJSON
	viewsJSON(t, root, &ack, "views", "acknowledge", "Finished", "--path", "Cafe\u0301.md")
	requireEqual(t, "pending after acknowledging the decomposed path", ack.Pending, []string{"Other.md"})
	requireEqual(t, "pending afterwards", pendingByView(t, root)["Finished"], []string{"Other.md"})
}

func TestViewsWatch_Errors(t *testing.T) {
	root := buildViewsFixtureVault(t, watchFixtureConfig)
	writeWatchNote(t, root, "A.md", "wip")

	if out := runViews(t, root, true, "views", "watch", "Nope"); !strings.Contains(out, `unknown view "Nope"`) {
		t.Fatalf("watch unknown = %q", out)
	}
	for _, args := range [][]string{
		{"views", "unwatch", "Research"},
		{"views", "acknowledge", "Research"},
		{"views", "changes", "Research"},
	} {
		cmd := NewRootCmd()
		cmd.SetOut(&strings.Builder{})
		cmd.SetErr(&strings.Builder{})
		cmd.SetArgs(append([]string{"--vault", root}, args...))
		if err := cmd.Execute(); !errors.Is(err, watch.ErrNotWatched) {
			t.Fatalf("%v on an unwatched view = %v, want ErrNotWatched", args, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".bnotes", "watches.json")); !os.IsNotExist(err) {
		t.Fatalf("reads and refusals created the state file: %v", err)
	}
	if out := runViews(t, root, false, "views", "watched", "--json"); strings.TrimSpace(out) != "[]" {
		t.Fatalf("watched --json with no watches = %q", out)
	}
}

// Saved views resolve names by strings.EqualFold, under which "ΟΣ" and "ος"
// are equal though their ToLower forms differ (final sigma). Every watch
// command given either spelling reaches the one existing watch.
func TestViewsWatch_UnicodeCaseEquivalentNames(t *testing.T) {
	root := buildViewsFixtureVault(t, strings.Replace(watchFixtureConfig, `"Finished"`, `"ΟΣ"`, 1))
	var watched watchJSON
	viewsJSON(t, root, &watched, "views", "watch", "ΟΣ")
	writeWatchNote(t, root, "D.md", "done")

	viewsJSON(t, root, &watched, "views", "watch", "ος")
	requireEqual(t, "re-watch", watched.Changed, false)
	requireContains(t, "changes", runViews(t, root, false, "views", "changes", "ος"), "D.md")
	var ack acknowledgeJSON
	viewsJSON(t, root, &ack, "views", "acknowledge", "ος")
	requireEqual(t, "pending after acknowledge", ack.Pending, []string{})
	runViews(t, root, false, "views", "unwatch", "ος")
	var list []watchedJSON
	viewsJSON(t, root, &list, "views", "watched")
	requireEqual(t, "watched after unwatch", len(list), 0)
}
