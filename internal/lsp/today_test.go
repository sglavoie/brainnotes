package lsp

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/journal"
	"github.com/sglavoie/brainnotes/internal/vault"
)

var panelDay = time.Date(2026, 5, 18, 12, 0, 0, 0, time.FixedZone("fixture", -6*3600))

// Include directories and every file, including pre-existing journal and index state.
func panelTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			tree[path+"/"] = ""
			return nil
		}
		data, err := os.ReadFile(path)
		tree[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func readPanel(t *testing.T, c *testClient) map[string]json.RawMessage {
	t.Helper()
	var resp map[string]json.RawMessage
	if err := requestPanel(t, c, &resp); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"today", "touched", "openLoops"} {
		if _, ok := resp[key]; !ok {
			t.Fatalf("missing %s in %s", key, resp)
		}
	}
	return resp
}

func requestPanel(t *testing.T, c *testClient, out any) *rpcError {
	t.Helper()
	before := panelTree(t, c.vault.Root)
	err := c.request("bn/todayPanel", nil, out)
	if !maps.Equal(before, panelTree(t, c.vault.Root)) {
		t.Fatal("panel changed vault paths or bytes")
	}
	return err
}

func TestTodayPanelRouteError(t *testing.T) {
	c := newTestClientWith(t, clientOptions{
		config: "[new.routes]\ndaily='First'\n'Daily Template'='Second'\n",
		files:  map[string]string{"Templates/Daily Template.md": "daily", ".bnotes/fixture-state": "keep"},
	})
	if err := requestPanel(t, c, nil); err == nil || !strings.Contains(err.Message, "conflicting routes") {
		t.Fatalf("route error = %v", err)
	}
}

func panelField[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func wantPanelJSON(t *testing.T, raw json.RawMessage, want any) {
	t.Helper()
	if got := panelField[any](t, raw); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %s, want %v", raw, want)
	}
}

func TestTodayPanelWire(t *testing.T) {
	const both = "inbox_note='Inbox.md'\nheading='## Captures'\n"
	for _, tc := range []struct {
		name, capture, bullets string
		count                  int
	}{
		{"entries", both, "- one\n  continuation\n- two\n", 2},
		{"zero", both, "", 0},
		{"no path", "heading='## Captures'\n", "- one\n", -1},
		{"no heading", "inbox_note='Inbox.md'\n", "- one\n", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newPanelClient(t, tc.capture, "[]", map[string]string{
				"Templates/Daily Template.md": "template",
				"Inbox.md":                    "## Captures\n" + tc.bullets + "## Later\n- outside\n",
			})
			raw := readPanel(t, c)
			wantPanelJSON(t, raw["today"], map[string]any{"uri": c.uri("Journal/2026-05-18.md"), "exists": false})
			wantPanelJSON(t, raw["openLoops"], map[string]any{"configured": false, "maxWip": 2.0, "notes": []any{}})
			if tc.count >= 0 {
				wantPanelJSON(t, raw["inbox"], map[string]any{"uri": c.uri("Inbox.md"), "count": float64(tc.count)})
			} else if _, ok := raw["inbox"]; ok {
				t.Fatalf("unexpected inbox: %s", raw["inbox"])
			}
		})
	}
}

func TestTodayPanelMissingTemplate(t *testing.T) {
	c := newPanelClient(t, "inbox_note='Inbox.md'\nheading='## Captures'\n", "['doing']", map[string]string{
		"Templates/Other.md": "other",
		"Inbox.md":           "## Captures\n- captured\n",
		"Loop.md":            "---\nstatus: Doing\n---\n",
	})
	setPanelMtime(t, c, "Loop.md", panelDay)
	raw := readPanel(t, c)
	wantPanelJSON(t, raw["today"], nil)
	wantPanelJSON(t, raw["inbox"], map[string]any{"uri": c.uri("Inbox.md"), "count": 1.0})
	wantPanelJSON(t, raw["openLoops"], map[string]any{"configured": true, "maxWip": 2.0,
		"notes": []any{map[string]any{"uri": c.uri("Loop.md"), "title": "Loop", "relPath": "Loop.md"}}})
	touched := panelField[[]touchedNote](t, raw["touched"])
	if len(touched) != 1 || touched[0].URI != c.uri("Loop.md") {
		t.Fatalf("touched=%v", touched)
	}
}

func newPanelClient(t *testing.T, capture, statuses string, files map[string]string) *testClient {
	t.Helper()
	files[".bnotes/fixture-state"] = "keep\n"
	cfg := "[new.routes]\n'Daily Template'='Journal'\n[capture]\n" + capture + "[cockpit]\nmax_wip=2\nwip_statuses=" + statuses + "\n"
	c := newTestClientWith(t, clientOptions{config: cfg, files: files, now: func() time.Time { return panelDay }})
	for rel := range files {
		setPanelMtime(t, c, rel, panelDay.AddDate(0, 0, -1))
	}
	return c
}

func setPanelMtime(t *testing.T, c *testClient, rel string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(filepath.Join(c.vault.Root, rel), at, at); err != nil {
		t.Fatal(err)
	}
}

func recordPanelEntry(t *testing.T, c *testClient, id string, at time.Time, paths ...string) {
	t.Helper()
	entry := journal.Entry{ID: id, Timestamp: at, Command: "bn test"}
	for _, p := range paths {
		entry.Files = append(entry.Files, journal.FileRecord{Path: p,
			Before: journal.FileState{Kind: journal.KindMissing},
			After:  journal.FileState{Kind: journal.KindFile, SHA256: vault.HashBytes([]byte("note"))},
		})
	}
	b, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	c.vault.Write(t, filepath.Join(config.DefaultJournalDir, id, journal.ManifestFileName), string(b))
}

func TestTodayPanelTouched(t *testing.T) {
	files := map[string]string{"Templates/Daily Template.md": "template", "Journal/2026-05-18.md": "existing"}
	for i := 0; i < 33; i++ {
		files[fmt.Sprintf("note-%02d.md", i)] = "note"
	}
	c := newPanelClient(t, "", "[]", files)
	midnight := panelDay.Add(-12 * time.Hour)
	setPanelMtime(t, c, "note-00.md", midnight.Add(-time.Second))
	for i := 1; i < 33; i++ {
		ts := midnight.Add(time.Duration(i) * time.Minute)
		setPanelMtime(t, c, fmt.Sprintf("note-%02d.md", i), ts)
	}
	recordPanelEntry(t, c, "old", midnight.Add(-time.Second), "note-27.md")
	recordPanelEntry(t, c, "boundary", midnight, "note-26.md")
	recordPanelEntry(t, c, "journal", panelDay, "note-00.md", "note-02.md")
	recordPanelEntry(t, c, "repeat", midnight.Add(time.Minute), "note-00.md", "note-32.md")
	raw := readPanel(t, c)
	if d := panelField[dailyNote](t, raw["today"]); !d.Exists || d.URI != c.uri("Journal/2026-05-18.md") {
		t.Fatal(d)
	}
	got := panelField[[]touchedNote](t, raw["touched"])
	if len(got) != 30 {
		t.Fatalf("got %d touched", len(got))
	}
	want := []int{0, 2} // Both have the newest journal time. Paths break the tie.
	for i := 32; i >= 5; i-- {
		want = append(want, i)
	}
	journaled := map[int]bool{0: true, 2: true, 26: true, 32: true}
	for i, num := range want {
		name := fmt.Sprintf("note-%02d.md", num)
		if n := got[i]; n.RelPath != name || n.Journaled != journaled[num] {
			t.Fatalf("touched[%d]=%+v, want %s journaled=%v", i, n, name, journaled[num])
		}
	}
}

func TestTasksListsOpenTasksByNote(t *testing.T) {
	c := newPanelClient(t, "", "[]", map[string]string{
		"Old.md":  "- [ ] old task\n",
		"New.md":  "---\ntags: [x]\n---\n# Plan\n- [ ] dash\n* [ ]   star  \n+ [x] done\n1. [ ] numbered\n```\n- [ ] in code\n```\n- [X] done too\n",
		"None.md": "- [x] all done\n",
	})
	setPanelMtime(t, c, "Old.md", panelDay.Add(-time.Hour))
	setPanelMtime(t, c, "New.md", panelDay)
	var got []taskNote
	if err := c.request("bn/tasks", nil, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].RelPath != "New.md" || got[1].RelPath != "Old.md" {
		t.Fatalf("notes = %+v", got)
	}
	want := []openTask{{4, "dash"}, {5, "star"}, {7, "numbered"}}
	if !reflect.DeepEqual(got[0].Tasks, want) {
		t.Fatalf("tasks = %+v, want %+v", got[0].Tasks, want)
	}
}
