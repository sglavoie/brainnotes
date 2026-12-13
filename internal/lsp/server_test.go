package lsp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefinitionFollowsLinksAndHeadings(t *testing.T) {
	c := newTestClient(t, nil)
	alpha := c.openFromDisk("Alpha.md")

	line, char := positionOf(t, alpha, "[[Beta#Second part]]", 3)
	var locs []Location
	if err := c.request("textDocument/definition", at(c.uri("Alpha.md"), line, char), &locs); err != nil {
		t.Fatalf("definition: %v", err)
	}
	// Beta.md: 4 frontmatter lines, blank, "# Beta", blank, "Intro.", blank, "## Second part".
	if len(locs) != 1 || locs[0].URI != c.uri("Beta.md") || locs[0].Range.Start.Line != 9 {
		t.Fatalf("definition = %+v, want Beta.md line 9", locs)
	}

	line, char = positionOf(t, alpha, `"[[Hub]]"`, 3)
	locs = nil
	c.request("textDocument/definition", at(c.uri("Alpha.md"), line, char), &locs)
	if len(locs) != 1 || locs[0].URI != c.uri("Hub.md") {
		t.Fatalf("a frontmatter link should resolve too, got %+v", locs)
	}
}

func TestReferencesListBacklinksIncludingUnsavedText(t *testing.T) {
	c := newTestClient(t, nil)
	c.openFromDisk("Beta.md")
	// An unsaved edit to Hub adds a link to Beta; the backlinks must see it.
	c.open("Hub.md", "Now linking [[Beta]].\n")

	var locs []Location
	if err := c.request("textDocument/references", at(c.uri("Beta.md"), 6, 0), &locs); err != nil {
		t.Fatalf("references: %v", err)
	}
	got := map[string]int{}
	for _, l := range locs {
		got[l.URI]++
	}
	if got[c.uri("Alpha.md")] != 2 || got[c.uri("Hub.md")] != 1 || len(got) != 2 {
		t.Fatalf("references = %+v, want two links in Alpha and the unsaved one in Hub", locs)
	}
}

func TestDiagnosticsReportLinksSchemaAndQueryBlocks(t *testing.T) {
	c := newTestClient(t, nil)
	alpha := c.openFromDisk("Alpha.md")
	c.openFromDisk("Beta.md")
	c.openFromDisk("Hub.md")

	codes := diagnosticCodes(c.diagnostics("Alpha.md"))
	if codes[codeBrokenLink] != 1 || codes[codeMissingHeading] != 1 || len(codes) != 2 {
		t.Fatalf("Alpha diagnostics = %v, want one broken link and one missing heading", codes)
	}
	broken := findDiagnostic(t, c.diagnostics("Alpha.md"), codeBrokenLink)
	if line, char := positionOf(t, alpha, "[[Missing Note]]", 0); broken.Range.Start != (Position{Line: line, Character: char}) {
		t.Fatalf("broken link reported at %+v", broken.Range)
	}

	checkSchemaDiagnostic(t, c.diagnostics("Beta.md"))
	hub := withoutAdvice(c.diagnostics("Hub.md"))
	if len(hub) != 1 || hub[0].Code != codeQueryBlock || hub[0].Range.Start.Line != 6 {
		t.Fatalf("Hub diagnostics = %+v, want the second query block refused", hub)
	}
}

func checkSchemaDiagnostic(t *testing.T, ds []Diagnostic) {
	t.Helper()
	d := findDiagnostic(t, ds, codeSchemaPrefix+"value")
	var data schemaData
	_ = json.Unmarshal(d.Data, &data)
	if d.Range.Start.Line != 1 || data.Property != "status" || !data.Repairable {
		t.Fatalf("schema diagnostic = %+v (%+v), want status on line 1, repairable", d, data)
	}
}

func TestDiagnosticsFollowEditsAndNewNotes(t *testing.T) {
	c := newTestClient(t, nil)
	c.openFromDisk("Alpha.md")
	c.change("Alpha.md", "Only [[Beta]] now.\n", 2)
	if d := c.diagnostics("Alpha.md"); len(d) != 0 {
		t.Fatalf("after the edit there is nothing to report, got %+v", d)
	}
	c.change("Alpha.md", "Now [[Later]].\n", 3)
	if d := c.diagnostics("Alpha.md"); len(d) != 1 {
		t.Fatalf("want the link to a missing note reported, got %+v", d)
	}
	// Another process creates the note; the editor reports the file event.
	c.vault.Write(t, "Later.md", "hello\n")
	c.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": []map[string]any{{"uri": c.uri("Later.md"), "type": 1}}})
	if d := c.diagnostics("Alpha.md"); len(d) != 0 {
		t.Fatalf("the new note should resolve the link, got %+v", d)
	}
}

func TestCompletionOffersTitlesHeadingsPropertiesAndQueryTerms(t *testing.T) {
	c := newTestClient(t, nil)
	text := "---\nstatus: \nst\n---\n\nSee [[Be and [[Beta#Se\n\n```bn-query\nstat\n```\n"
	c.open("New.md", text)

	cases := []struct {
		name, needle string
		delta        int
		wantLabel    string
		wantInsert   string
	}{
		{"title", "[[Be ", 4, "Beta", "Beta]]"},
		{"unicode title", "[[Be ", 4, "Café ☕", "Café ☕]]"},
		{"heading", "[[Beta#Se", 9, "Second part", "Second part]]"},
		{"property value", "status: ", 8, "draft", "draft"},
		{"property name", "\nst\n", 3, "tags", "tags: "},
		{"query field", "stat\n```", 4, "status", "status:"},
	}
	for _, tc := range cases {
		line, char := positionOf(t, text, tc.needle, tc.delta)
		var list completionList
		if err := c.request("textDocument/completion", at(c.uri("New.md"), line, char), &list); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		item, ok := findItem(list.Items, tc.wantLabel)
		if !ok || item.TextEdit == nil || item.TextEdit.NewText != tc.wantInsert {
			t.Fatalf("%s: items %v lack %q inserting %q", tc.name, labels(list.Items), tc.wantLabel, tc.wantInsert)
		}
	}
}

func TestHoverPreviewsNotesAndQueryResults(t *testing.T) {
	c := newTestClient(t, nil)
	alpha := c.openFromDisk("Alpha.md")
	hub := c.openFromDisk("Hub.md")

	var h hover
	line, char := positionOf(t, alpha, "[[Beta#Second part]]", 3)
	c.request("textDocument/hover", at(c.uri("Alpha.md"), line, char), &h)
	if !strings.Contains(h.Contents.Value, "### Second part") || !strings.Contains(h.Contents.Value, "More.") ||
		strings.Contains(h.Contents.Value, "Intro.") {
		t.Fatalf("link hover = %q, want only the named section", h.Contents.Value)
	}

	h = hover{}
	line, char = positionOf(t, hub, "status:draft", 0)
	c.request("textDocument/hover", at(c.uri("Hub.md"), line, char), &h)
	if !strings.Contains(h.Contents.Value, "1 note matches") || !strings.Contains(h.Contents.Value, "- [Alpha](file://") {
		t.Fatalf("query hover = %q, want Alpha linked as the one match", h.Contents.Value)
	}
}

func TestRenameMovesTheNoteAndRewritesLinks(t *testing.T) {
	c := newTestClient(t, nil)
	alpha := c.openFromDisk("Alpha.md")
	line, char := positionOf(t, alpha, "[[Beta#Second part]]", 3)

	var prep prepareRenameResult
	if err := c.request("textDocument/prepareRename", at(c.uri("Alpha.md"), line, char), &prep); err != nil {
		t.Fatalf("prepareRename: %v", err)
	}
	if prep.Placeholder != "Beta" {
		t.Fatalf("placeholder = %q", prep.Placeholder)
	}

	params := at(c.uri("Alpha.md"), line, char)
	params["newName"] = "Gamma"
	if err := c.request("textDocument/rename", params, &workspaceEdit{}); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if _, err := os.Stat(filepath.Join(c.vault.Root, "Gamma.md")); err != nil {
		t.Fatalf("Gamma.md should exist: %v", err)
	}
	if got := c.vault.Read(t, "Alpha.md"); !strings.Contains(got, "[[Gamma#Second part]]") {
		t.Fatalf("Alpha.md links were not rewritten:\n%s", got)
	}
	raw, ok := c.notification("bn/noteRenamed")
	var renamed noteRenamedParams
	_ = json.Unmarshal(raw, &renamed)
	if !ok || renamed.NewURI != c.uri("Gamma.md") || renamed.OldURI != c.uri("Beta.md") {
		t.Fatalf("bn/noteRenamed = %s", raw)
	}
}

func TestRenameRefusesWhileALinkingNoteIsUnsaved(t *testing.T) {
	c := newTestClient(t, nil)
	c.openFromDisk("Beta.md")
	c.open("Alpha.md", "An unsaved edit mentioning [[Beta]].\n")

	params := at(c.uri("Beta.md"), 6, 0)
	params["newName"] = "Gamma"
	err := c.request("textDocument/rename", params, nil)
	if err == nil || !strings.Contains(err.Message, "save these notes") {
		t.Fatalf("rename with an unsaved linking note = %v, want a refusal", err)
	}
	if _, statErr := os.Stat(filepath.Join(c.vault.Root, "Beta.md")); statErr != nil {
		t.Fatalf("the refused rename must leave Beta.md in place: %v", statErr)
	}
}

func TestCreateNoteActionCreatesTheMissingNote(t *testing.T) {
	c := newTestClient(t, nil)
	c.openFromDisk("Alpha.md")
	broken := findDiagnostic(t, c.diagnostics("Alpha.md"), codeBrokenLink)

	var actions []codeAction
	c.request("textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": c.uri("Alpha.md")},
		"range":        broken.Range,
		"context":      map[string]any{"diagnostics": []Diagnostic{broken}, "only": []string{"quickfix"}},
	}, &actions)
	if len(actions) != 1 || actions[0].Title != "Create note Missing Note.md" {
		t.Fatalf("actions = %+v", actions)
	}
	cmd := actions[0].Command
	if err := c.request("workspace/executeCommand", map[string]any{"command": cmd.Command, "arguments": cmd.Arguments}, nil); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if _, err := os.Stat(filepath.Join(c.vault.Root, "Missing Note.md")); err != nil {
		t.Fatalf("the note was not created: %v", err)
	}
	if d := c.diagnostics("Alpha.md"); diagnosticCodes(d)[codeBrokenLink] != 0 {
		t.Fatalf("the link should resolve now, got %+v", d)
	}
}

func TestRepairActionRunsTheRepairCommand(t *testing.T) {
	var repaired []string
	c := newTestClient(t, func(_ context.Context, rel string) (string, error) {
		repaired = append(repaired, rel)
		return "repaired 1 file(s)", nil
	})
	c.openFromDisk("Beta.md")
	diag := findDiagnostic(t, c.diagnostics("Beta.md"), codeSchemaPrefix+"value")

	var actions []codeAction
	c.request("textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": c.uri("Beta.md")},
		"range":        diag.Range,
		"context":      map[string]any{"diagnostics": []Diagnostic{diag}, "only": []string{"quickfix"}},
	}, &actions)
	if len(actions) != 1 || !strings.Contains(actions[0].Title, "status: Done -> done") {
		t.Fatalf("actions = %+v, want the repair titled with its change", actions)
	}
	cmd := actions[0].Command
	if err := c.request("workspace/executeCommand", map[string]any{"command": cmd.Command, "arguments": cmd.Arguments}, nil); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(repaired) != 1 || repaired[0] != "Beta.md" {
		t.Fatalf("repair ran for %v, want Beta.md", repaired)
	}

	c.change("Beta.md", "unsaved\n", 2)
	err := c.request("workspace/executeCommand", map[string]any{"command": cmd.Command, "arguments": cmd.Arguments}, nil)
	if err == nil || !strings.Contains(err.Message, "save Beta") {
		t.Fatalf("repair of an unsaved note = %v, want a refusal", err)
	}
}

func TestConfigReloadPicksUpNewSchema(t *testing.T) {
	c := newTestClient(t, nil)
	c.openFromDisk("Beta.md")
	c.vault.Write(t, "brainnotes.toml", "")
	c.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": []map[string]any{{"uri": c.uri("brainnotes.toml"), "type": 2}}})
	if d := withoutAdvice(c.diagnostics("Beta.md")); len(d) != 0 {
		t.Fatalf("with no schema there is nothing to report, got %+v", d)
	}
}

// withoutAdvice drops cockpit hygiene and unlinked-mention diagnostics, which
// the fixture vault triggers incidentally (a note with no outgoing links is a
// dead end), for tests about other problems.
func withoutAdvice(ds []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range ds {
		if !strings.HasPrefix(d.Code, codeHygienePrefix) && d.Code != codeUnlinkedMention {
			out = append(out, d)
		}
	}
	return out
}

func diagnosticCodes(ds []Diagnostic) map[string]int {
	out := map[string]int{}
	for _, d := range ds {
		out[d.Code]++
	}
	return out
}

func findDiagnostic(t *testing.T, ds []Diagnostic, code string) Diagnostic {
	t.Helper()
	for _, d := range ds {
		if d.Code == code {
			return d
		}
	}
	t.Fatalf("no %s diagnostic in %+v", code, ds)
	return Diagnostic{}
}

func findItem(items []CompletionItem, label string) (CompletionItem, bool) {
	for _, it := range items {
		if it.Label == label {
			return it, true
		}
	}
	return CompletionItem{}, false
}

func labels(items []CompletionItem) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Label)
	}
	return out
}
