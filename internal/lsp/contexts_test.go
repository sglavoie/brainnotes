package lsp

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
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
	want := "---\ncontext_notes: []\ncontext_next: \"find: the 2026 forms\"\n---\n\n# Tax return\n"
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
