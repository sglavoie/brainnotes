package lsp

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func contextsOf(t *testing.T, c *testClient) contextsResult {
	t.Helper()
	var out contextsResult
	if err := c.request("bn/contexts", nil, &out); err != nil {
		t.Fatalf("bn/contexts: %v", err)
	}
	return out
}

func TestContextsListWorkingSets(t *testing.T) {
	files := filingFiles()
	// Unquoted and quoted links, and one that names no note.
	files["Projects.md"] = "---\ncontext_notes:\n  - [[Filed]]\n  - \"[[Loose]]\"\n  - \"[[Gone]]\"\ncontext_next: write the outline\n---\n\nAll projects.\n"
	c := newTestClientWith(t, clientOptions{config: filingConfig, files: files})
	got := contextsOf(t, c)
	if len(got.Contexts) != 1 {
		t.Fatalf("contexts = %+v", got.Contexts)
	}
	g := got.Contexts[0]
	notes := []string{}
	for _, n := range g.Notes {
		notes = append(notes, n.RelPath)
	}
	gotView := []any{g.Hub.RelPath, g.Next, notes, g.Missing}
	if want := []any{"Projects.md", "write the outline", []string{"Filed.md", "Loose.md"}, []string{"[[Gone]]"}}; !reflect.DeepEqual(gotView, want) {
		t.Fatalf("context = %v, want %v", gotView, want)
	}
}

func TestContextWritesKeepTheBody(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: filingConfig, files: filingFiles()})
	hub, loose, filed := c.uri("Projects.md"), c.uri("Loose.md"), c.uri("Filed.md")
	run := func(cmd string, arg any) {
		t.Helper()
		if err := c.execute(&command{Command: cmd, Arguments: []any{arg}}); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
	run(commandContextAdd, contextNoteArgs{Hub: hub, URI: loose})
	run(commandContextAdd, contextNoteArgs{Hub: hub, URI: filed})
	run(commandContextAdd, contextNoteArgs{Hub: hub, URI: loose}) // already there: no change
	run(commandContextNext, contextNextArgs{Hub: hub, Text: " draft the plan "})
	g := contextsOf(t, c).Contexts
	if len(g) != 1 || len(g[0].Notes) != 2 || g[0].Next != "draft the plan" {
		t.Fatalf("after adds = %+v", g)
	}
	run(commandContextRemove, contextNoteArgs{Hub: hub, URI: loose})
	run(commandContextNext, contextNextArgs{Hub: hub, Text: ""})
	text := c.vault.Read(t, "Projects.md")
	if strings.Contains(text, "Loose") || !strings.Contains(text, contextNextKey+`: ""`) || !strings.Contains(text, "[[Filed]]") ||
		!strings.HasSuffix(text, "\n# Projects\n\nAll projects, roadmap and planning.\n") {
		t.Fatalf("Projects.md = %q", text)
	}
	if err := c.execute(&command{Command: commandContextAdd, Arguments: []any{contextNoteArgs{Hub: hub, URI: hub}}}); err == nil {
		t.Fatal("adding a hub to its own context should be refused")
	}
}

func TestContextCreateMakesANoteUnderContexts(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: filingConfig, files: filingFiles()})
	var created map[string]string
	arg := contextCreateArgs{Name: "Tax return", Next: "find: the 2026 forms"}
	if err := c.request("workspace/executeCommand", map[string]any{"command": commandContextCreate, "arguments": []any{arg}}, &created); err != nil {
		t.Fatalf("create: %v", err)
	}
	today := time.Now().Format(time.DateOnly)
	want := "---\ncontext_notes: []\ncontext_next: \"find: the 2026 forms\"\ncontext_trail: [\"" + today + ": find: the 2026 forms\"]\n---\n\n# Tax return\n"
	if got := c.vault.Read(t, "Contexts/Tax return.md"); got != want || created["uri"] != c.uri("Contexts/Tax return.md") {
		t.Fatalf("created %v holding %q, want %q", created, got, want)
	}
	if g := contextsOf(t, c).Contexts; len(g) != 1 || g[0].Next != "find: the 2026 forms" {
		t.Fatalf("contexts = %+v", g)
	}
	if err := c.request("workspace/executeCommand", map[string]any{"command": commandContextCreate, "arguments": []any{arg}}, nil); err == nil {
		t.Fatal("creating the same context twice should be refused")
	}
	var unfiled unfiledResult
	c.request("bn/unfiled", nil, &unfiled)
	for _, n := range unfiled.Unfiled {
		if n.RelPath == "Contexts/Tax return.md" {
			t.Fatal("a context note should not be a triage candidate")
		}
	}
}

func TestContextCreateRecordsTheFirstStep(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: filingConfig, files: filingFiles()})
	for _, arg := range []contextCreateArgs{{Name: "A", Next: " find: \"forms\" "}, {Name: "B"}} {
		if err := c.request("workspace/executeCommand", map[string]any{"command": commandContextCreate, "arguments": []any{arg}}, nil); err != nil {
			t.Fatalf("create: %v", err)
		}
	}
	today := time.Now().Format(time.DateOnly)
	g := contextsOf(t, c).Contexts
	if len(g) != 2 || !reflect.DeepEqual(g[0].Trail, []string{today + `: find: "forms"`}) || g[0].StepSince != today {
		t.Fatalf("contexts = %+v", g)
	}
	if text := c.vault.Read(t, "Contexts/B.md"); strings.Contains(text, contextTrailKey) {
		t.Fatalf("a context without a step has a trail: %q", text)
	}
}

func TestContextCreateStartsWithTheNote(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: filingConfig, files: filingFiles()})
	arg := contextCreateArgs{Name: "Loose ends", Next: "sort them", URI: c.uri("Loose.md")}
	if err := c.request("workspace/executeCommand", map[string]any{"command": commandContextCreate, "arguments": []any{arg}}, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	g := contextsOf(t, c).Contexts
	if len(g) != 1 || len(g[0].Notes) != 1 || g[0].Notes[0].RelPath != "Loose.md" {
		t.Fatalf("contexts = %+v", g)
	}
}

func TestContextCreateRefusesAnExistingTitle(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: filingConfig, files: filingFiles()})
	arg := contextCreateArgs{Name: "Loose", Next: "sort it"}
	if err := c.request("workspace/executeCommand", map[string]any{"command": commandContextCreate, "arguments": []any{arg}}, nil); err == nil {
		t.Fatal("a context named after an existing note should be refused")
	}
	if _, err := os.Stat(filepath.Join(c.vault.Root, "Contexts", "Loose.md")); !os.IsNotExist(err) {
		t.Fatalf("Contexts/Loose.md: %v", err)
	}
}

func TestClearingTheStepKeepsAContext(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: filingConfig, files: filingFiles()})
	arg := contextNextArgs{Hub: c.uri("Loose.md"), Text: ""}
	if err := c.execute(&command{Command: commandContextNext, Arguments: []any{arg}}); err != nil {
		t.Fatalf("contextNext: %v", err)
	}
	if g := contextsOf(t, c).Contexts; len(g) != 1 || g[0].Hub.RelPath != "Loose.md" || g[0].Next != "" {
		t.Fatalf("contexts = %+v, want Loose with no step", g)
	}
}

func contextFiles() map[string]string {
	files := filingFiles()
	files["Contexts/Work.md"] = "---\ncontext_notes:\n  - \"[[Filed]]\"\n  - \"[[Loose]]\"\ncontext_next: plan\n---\n\n# Work\n"
	files["Contexts/Home life.md"] = "---\ncontext_notes: []\ncontext_next: rest\n---\n\n# Home life\n"
	files["Pinned.md"] = "---\npinned: 1\n---\n\nAlways at hand.\n"
	return files
}

func contextNotes(t *testing.T, c *testClient) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, g := range contextsOf(t, c).Contexts {
		out[g.Hub.Title] = []string{}
		for _, n := range g.Notes {
			out[g.Hub.Title] = append(out[g.Hub.Title], n.Title)
		}
	}
	return out
}

func TestContextPlaceMovesNotesInOneWrite(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: filingConfig, files: contextFiles()})
	work, home := c.uri("Contexts/Work.md"), c.uri("Contexts/Home life.md")
	place := func(a contextPlaceArgs) {
		t.Helper()
		if err := c.execute(&command{Command: commandContextPlace, Arguments: []any{a}}); err != nil {
			t.Fatalf("place %+v: %v", a, err)
		}
	}
	check := func(step string, want map[string][]string) {
		t.Helper()
		if got := contextNotes(t, c); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: contexts = %v, want %v", step, got, want)
		}
	}
	// Reorder within one context: Loose before Filed.
	place(contextPlaceArgs{URIs: []string{c.uri("Loose.md")}, Hub: work, Before: c.uri("Filed.md"), contextSource: contextSource{From: work}})
	check("reorder", map[string][]string{"Work": {"Loose", "Filed"}, "Home life": {}})
	// Move both to another context.
	place(contextPlaceArgs{URIs: []string{c.uri("Filed.md"), c.uri("Loose.md")}, Hub: home, contextSource: contextSource{From: work}})
	check("move", map[string][]string{"Work": {}, "Home life": {"Filed", "Loose"}})
	// Pin one out of its context.
	place(contextPlaceArgs{URIs: []string{c.uri("Loose.md")}, Pin: true, contextSource: contextSource{From: home}})
	check("pin", map[string][]string{"Work": {}, "Home life": {"Filed"}})
	if text := c.vault.Read(t, "Loose.md"); !strings.Contains(text, "pinned: 2") || !strings.HasSuffix(text, "\nAnother project roadmap and planning note.\n") {
		t.Fatalf("Loose.md = %q", text)
	}
	// Unpin it into a context, first in the list.
	place(contextPlaceArgs{URIs: []string{c.uri("Loose.md")}, Hub: home, Before: c.uri("Filed.md"), contextSource: contextSource{Unpin: true}})
	check("unpin", map[string][]string{"Work": {}, "Home life": {"Loose", "Filed"}})
	if text := c.vault.Read(t, "Loose.md"); strings.Contains(text, "pinned") {
		t.Fatalf("Loose.md still pinned: %q", text)
	}
	// Adding from outside (an editor tab) leaves the source alone.
	place(contextPlaceArgs{URIs: []string{c.uri("Pinned.md")}, Hub: work})
	check("add", map[string][]string{"Work": {"Pinned"}, "Home life": {"Loose", "Filed"}})
	if text := c.vault.Read(t, "Pinned.md"); !strings.Contains(text, "pinned: 1") {
		t.Fatalf("Pinned.md = %q", text)
	}
	if err := c.execute(&command{Command: commandContextPlace, Arguments: []any{contextPlaceArgs{URIs: []string{work}, Hub: work}}}); err == nil {
		t.Fatal("placing a context note in itself should be refused")
	}
}

func TestContextPlaceIsOneUndo(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: filingConfig, files: contextFiles()})
	work, home := c.uri("Contexts/Work.md"), c.uri("Contexts/Home life.md")
	before := []string{c.vault.Read(t, "Contexts/Work.md"), c.vault.Read(t, "Contexts/Home life.md")}
	a := contextPlaceArgs{URIs: []string{c.uri("Loose.md")}, Hub: home, contextSource: contextSource{From: work}}
	if err := c.execute(&command{Command: commandContextPlace, Arguments: []any{a}}); err != nil {
		t.Fatalf("place: %v", err)
	}
	var preview undoPreview
	if err := c.request("bn/undoPreview", map[string]any{}, &preview); err != nil || len(preview.Changes) != 2 {
		t.Fatalf("undo preview = %+v (%v), want both contexts in one entry", preview, err)
	}
	if err := c.execute(&command{Command: commandUndo, Arguments: []any{undoArgs{EntryID: preview.EntryID}}}); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if after := []string{c.vault.Read(t, "Contexts/Work.md"), c.vault.Read(t, "Contexts/Home life.md")}; !reflect.DeepEqual(after, before) {
		t.Fatalf("after one undo = %q, want %q", after, before)
	}
}

func TestContextOrderSortsTheView(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: filingConfig, files: contextFiles()})
	titles := func() []string {
		var out []string
		for _, g := range contextsOf(t, c).Contexts {
			out = append(out, g.Hub.Title)
		}
		return out
	}
	if got := titles(); !reflect.DeepEqual(got, []string{"Home life", "Work"}) {
		t.Fatalf("by title = %v", got)
	}
	order := func(hubs ...string) {
		t.Helper()
		if err := c.execute(&command{Command: commandContextOrder, Arguments: []any{contextOrderArgs{Hubs: hubs}}}); err != nil {
			t.Fatalf("order: %v", err)
		}
	}
	order(c.uri("Contexts/Work.md"), c.uri("Contexts/Home life.md"))
	if got := titles(); !reflect.DeepEqual(got, []string{"Work", "Home life"}) {
		t.Fatalf("ordered = %v", got)
	}
	want := "---\ncontexts:\n  - '[[Work]]'\n  - '[[Home life]]'\n---\n\n# Contexts\n\nThe order of the Contexts view, which drag and drop changes.\n"
	if got := c.vault.Read(t, contextOrderRel); got != want {
		t.Fatalf("%s = %q, want %q", contextOrderRel, got, want)
	}
	// An unlisted context follows the listed ones; a second order rewrites the list.
	c.vault.Write(t, "Contexts/Admin.md", "---\ncontext_next: file\n---\n")
	order(c.uri("Contexts/Home life.md"), c.uri("Contexts/Work.md"))
	if got := titles(); !reflect.DeepEqual(got, []string{"Home life", "Work", "Admin"}) {
		t.Fatalf("reordered = %v", got)
	}
}

func TestContextCreateTakesDroppedNotes(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: filingConfig, files: contextFiles()})
	arg := contextCreateArgs{Name: "Errands", URIs: []string{c.uri("Loose.md"), c.uri("Filed.md")}, contextSource: contextSource{From: c.uri("Contexts/Work.md")}}
	if err := c.request("workspace/executeCommand", map[string]any{"command": commandContextCreate, "arguments": []any{arg}}, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	want := map[string][]string{"Errands": {"Loose", "Filed"}, "Work": {}, "Home life": {}}
	if got := contextNotes(t, c); !reflect.DeepEqual(got, want) {
		t.Fatalf("contexts = %v, want %v", got, want)
	}
}

// trailClient serves one context note, Work, with the given frontmatter lines.
func trailClient(t *testing.T, front string) *testClient {
	t.Helper()
	files := filingFiles()
	files["Contexts/Work.md"] = "---\ncontext_next: plan\n" + front + "---\n\n# Work\n\nBody  kept.\n"
	return newTestClientWith(t, clientOptions{config: filingConfig, files: files})
}

func setStep(t *testing.T, c *testClient, text string) contextGroup {
	t.Helper()
	arg := contextNextArgs{Hub: c.uri("Contexts/Work.md"), Text: text}
	if err := c.execute(&command{Command: commandContextNext, Arguments: []any{arg}}); err != nil {
		t.Fatalf("contextNext: %v", err)
	}
	g := contextsOf(t, c).Contexts
	if len(g) != 1 || g[0].Next != text {
		t.Fatalf("contexts = %+v, want Work at %q", g, text)
	}
	if note := c.vault.Read(t, "Contexts/Work.md"); !strings.HasSuffix(note, "---\n\n# Work\n\nBody  kept.\n") {
		t.Fatalf("body changed: %q", note)
	}
	return g[0]
}

func TestContextTrailRecordsSteps(t *testing.T) {
	today := time.Now().Format(time.DateOnly)
	c := trailClient(t, "context_trail:\n  - \"2026-01-02: plan\"\n  - \"2026-01-01: think\"\n")
	check := func(when string, g contextGroup, since string, want ...string) {
		t.Helper()
		if !reflect.DeepEqual(g.Trail, want) || g.StepSince != since {
			t.Fatalf("%s: trail = %q since %s, want %q since %s", when, g.Trail, g.StepSince, want, since)
		}
	}
	check("stored", contextsOf(t, c).Contexts[0], "2026-01-02", "2026-01-02: plan", "2026-01-01: think")
	check("cleared", setStep(t, c, ""), "2026-01-02", "2026-01-02: plan", "2026-01-01: think")
	check("same step", setStep(t, c, "plan"), today, today+": plan", "2026-01-01: think")
	check("new step", setStep(t, c, "call: Ann"), today, today+": call: Ann", today+": plan", "2026-01-01: think")
	check("earlier step", setStep(t, c, "think"), today, today+": think", today+": call: Ann", today+": plan", "2026-01-01: think")
}

func TestContextTrailDropsTheOldest(t *testing.T) {
	var front strings.Builder
	front.WriteString("context_trail:\n")
	for i := contextTrailMax; i > 0; i-- {
		fmt.Fprintf(&front, "  - \"2026-01-%02d: step %d\"\n", i, i)
	}
	g := setStep(t, trailClient(t, front.String()), "write")
	if len(g.Trail) != contextTrailMax || !strings.HasSuffix(g.Trail[0], ": write") || g.Trail[contextTrailMax-1] != "2026-01-02: step 2" {
		t.Fatalf("trail = %q", g.Trail)
	}
}

func TestContextTrailIgnoresHandWrittenItems(t *testing.T) {
	c := trailClient(t, "context_trail:\n  - a remark\n  - 7\n  - \"2026-13-01: no such month\"\n  - \"2026-01-02: plan\"\n")
	if g := contextsOf(t, c).Contexts[0]; !reflect.DeepEqual(g.Trail, []string{"2026-01-02: plan"}) || g.StepSince != "2026-01-02" {
		t.Fatalf("context = %+v", g)
	}
	today := time.Now().Format(time.DateOnly)
	if g := setStep(t, c, "plan"); !reflect.DeepEqual(g.Trail, []string{today + ": plan"}) {
		t.Fatalf("trail = %q", g.Trail)
	}
	note := c.vault.Read(t, "Contexts/Work.md")
	at := -1
	for _, item := range []string{"a remark", "- 7", "2026-13-01: no such month", today + ": plan"} {
		next := strings.Index(note, item)
		if next <= at {
			t.Fatalf("%q is missing or out of place in %q", item, note)
		}
		at = next
	}
}

func TestContextStepSinceFallsBackToTheFile(t *testing.T) {
	c := trailClient(t, "")
	old := time.Date(2026, 3, 4, 12, 0, 0, 0, time.Local)
	if err := os.Chtimes(filepath.Join(c.vault.Root, "Contexts", "Work.md"), old, old); err != nil {
		t.Fatal(err)
	}
	if g := contextsOf(t, c).Contexts[0]; g.StepSince != "2026-03-04" || g.Trail == nil || len(g.Trail) != 0 {
		t.Fatalf("context = %+v, want an empty trail since 2026-03-04", g)
	}
}

func TestContextNextIsOneUndo(t *testing.T) {
	c := trailClient(t, "context_trail:\n  - \"2026-01-02: plan\"\n")
	before := c.vault.Read(t, "Contexts/Work.md")
	setStep(t, c, "write")
	var preview undoPreview
	if err := c.request("bn/undoPreview", map[string]any{}, &preview); err != nil {
		t.Fatalf("undo preview: %v", err)
	}
	if err := c.execute(&command{Command: commandUndo, Arguments: []any{undoArgs{EntryID: preview.EntryID}}}); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if after := c.vault.Read(t, "Contexts/Work.md"); after != before {
		t.Fatalf("after one undo = %q, want %q", after, before)
	}
}

// Another window's step lands after this one read the trail and before the
// writer reloads the note: dating the step is the point between the two.
func TestContextNextConcurrentTrail(t *testing.T) {
	const note = "---\ncontext_next: %s\ncontext_trail:\n%s---\n\n# Work\n"
	files := filingFiles()
	files["Contexts/Work.md"] = fmt.Sprintf(note, "A", "  - \"2026-01-02: A\"\n")
	intervening := fmt.Sprintf(note, "B", "  - \"2026-01-03: B\"\n  - \"2026-01-02: A\"\n")
	between := func() {}
	c := newTestClientWith(t, clientOptions{config: filingConfig, files: files, now: func() time.Time {
		between()
		return time.Now()
	}})
	between = func() {
		between = func() {}
		c.vault.Write(t, "Contexts/Work.md", intervening)
	}
	step := &command{Command: commandContextNext, Arguments: []any{contextNextArgs{Hub: c.uri("Contexts/Work.md"), Text: "C"}}}
	err := c.execute(step)
	if err == nil || err.Data == nil || err.Data.Code != "conflict" {
		t.Fatalf("a step planned from an older trail = %v, want a conflict", err)
	}
	if got := c.vault.Read(t, "Contexts/Work.md"); got != intervening {
		t.Fatalf("after the conflict = %q, want %q", got, intervening)
	}
	if err := c.execute(step); err != nil {
		t.Fatalf("retry: %v", err)
	}
	want := []string{time.Now().Format(time.DateOnly) + ": C", "2026-01-03: B", "2026-01-02: A"}
	if g := contextsOf(t, c).Contexts; len(g) != 1 || !reflect.DeepEqual(g[0].Trail, want) {
		t.Fatalf("after the retry = %+v, want the trail %v", g, want)
	}
}
