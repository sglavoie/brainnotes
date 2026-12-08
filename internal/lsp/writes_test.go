package lsp

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func (c *testClient) execute(cmd *command) *rpcError {
	c.t.Helper()
	return c.request("workspace/executeCommand", map[string]any{"command": cmd.Command, "arguments": cmd.Arguments}, nil)
}

func (c *testClient) actions(rel string, r Range, diags []Diagnostic, only ...string) []codeAction {
	c.t.Helper()
	ctx := map[string]any{"diagnostics": diags}
	if len(only) > 0 {
		ctx["only"] = only
	}
	if diags == nil {
		ctx["diagnostics"] = []Diagnostic{}
	}
	var out []codeAction
	c.request("textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": c.uri(rel)}, "range": r, "context": ctx,
	}, &out)
	return out
}

func actionTitled(t *testing.T, actions []codeAction, prefix string) codeAction {
	t.Helper()
	for _, a := range actions {
		if strings.HasPrefix(a.Title, prefix) {
			return a
		}
	}
	t.Fatalf("no action titled %q in %+v", prefix, actions)
	return codeAction{}
}

func TestRetargetFixesABrokenLinkToTheClosestTitle(t *testing.T) {
	files := testFiles()
	files["Note.md"] = "See [[Betta#Second part|the beta]].\n"
	c := newTestClientWith(t, clientOptions{config: testConfig, files: files})
	c.openFromDisk("Note.md")
	d := findDiagnostic(t, c.diagnostics("Note.md"), codeBrokenLink)
	a := actionTitled(t, c.actions("Note.md", d.Range, []Diagnostic{d}, "quickfix"), "Change link to [[Beta#Second part|the beta]]")
	if err := c.execute(a.Command); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got := c.vault.Read(t, "Note.md"); got != "See [[Beta#Second part|the beta]].\n" {
		t.Fatalf("Note.md = %q", got)
	}
}

func TestWritesRefuseAnUnsavedNote(t *testing.T) {
	files := testFiles()
	files["Note.md"] = "See [[hub]].\n"
	c := newTestClientWith(t, clientOptions{config: testConfig, files: files})
	c.open("Note.md", "See [[hub]] and more.\n")
	d := findDiagnostic(t, c.diagnostics("Note.md"), codeLinkSpelling)
	a := actionTitled(t, c.actions("Note.md", d.Range, []Diagnostic{d}, "quickfix"), "Spell the title exactly")
	wantUnsaved(t, c.execute(a.Command), "save Note first", c.uri("Note.md"))
	if got := c.vault.Read(t, "Note.md"); got != "See [[hub]].\n" {
		t.Fatalf("the refused write changed the file: %q", got)
	}
}

func TestExtractSelectionIntoANewNote(t *testing.T) {
	files := testFiles()
	files["Long.md"] = "# Long\n\nKeep this.\n\nMove this paragraph\nand its second line.\n\nKeep that.\n"
	c := newTestClientWith(t, clientOptions{config: testConfig, files: files})
	text := c.openFromDisk("Long.md")
	l1, c1 := positionOf(t, text, "Move this", 0)
	l2, c2 := positionOf(t, text, "second line.", len("second line."))
	r := Range{Start: Position{Line: l1, Character: c1}, End: Position{Line: l2, Character: c2}}
	a := actionTitled(t, c.actions("Long.md", r, nil, "refactor.extract"), "Extract selection into Move this paragraph.md, leaving an embed")
	if err := c.execute(a.Command); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got := c.vault.Read(t, "Long.md"); got != "# Long\n\nKeep this.\n\n![[Move this paragraph]]\n\nKeep that.\n" {
		t.Fatalf("Long.md = %q", got)
	}
	if got := c.vault.Read(t, "Move this paragraph.md"); got != "Move this paragraph\nand its second line.\n" {
		t.Fatalf("new note = %q", got)
	}
	if _, ok := c.notification("bn/noteCreated"); !ok {
		t.Fatal("no bn/noteCreated notification")
	}
}

func TestRenameHeadingRewritesLinksToIt(t *testing.T) {
	files := testFiles()
	files["Self.md"] = "Back to [[Beta#second-part]].\n" // the slug spelling names the heading too
	c := newTestClientWith(t, clientOptions{config: testConfig, files: files})
	beta := c.openFromDisk("Beta.md")
	line, char := positionOf(t, beta, "## Second part", 5)
	var prep prepareRenameResult
	if err := c.request("textDocument/prepareRename", at(c.uri("Beta.md"), line, char), &prep); err != nil {
		t.Fatalf("prepareRename: %v", err)
	}
	if prep.Placeholder != "Second part" {
		t.Fatalf("prepare = %+v", prep)
	}
	params := at(c.uri("Beta.md"), line, char)
	params["newName"] = "Details"
	if err := c.request("textDocument/rename", params, nil); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if got := c.vault.Read(t, "Self.md"); got != "Back to [[Beta#Details]].\n" {
		t.Fatalf("Self.md = %q", got)
	}
	if got := c.vault.Read(t, "Beta.md"); !strings.Contains(got, "## Details\n") {
		t.Fatalf("Beta.md = %q", got)
	}
	alpha := c.vault.Read(t, "Alpha.md")
	if !strings.Contains(alpha, "[[Beta#Details]]") || !strings.Contains(alpha, "[[Beta#Nope]]") {
		t.Fatalf("Alpha.md = %q; want the heading link renamed and the other left", alpha)
	}
}

func TestRenameInExplorerRelinksTheNote(t *testing.T) {
	c := newTestClient(t, nil)
	old := filepath.Join(c.vault.Root, "Beta.md")
	renamed := filepath.Join(c.vault.Root, "Folder", "Gamma.md")
	if err := os.Rename(old, renamed); err != nil {
		t.Fatal(err)
	}
	c.notify("workspace/didRenameFiles", map[string]any{"files": []map[string]any{
		{"oldUri": pathToURI(old), "newUri": pathToURI(renamed)},
	}})
	c.sync()
	alpha := c.vault.Read(t, "Alpha.md")
	if !strings.Contains(alpha, "[[Gamma#Second part]]") || !strings.Contains(alpha, "[[Gamma#Nope]]") {
		t.Fatalf("Alpha.md = %q", alpha)
	}
}

const filingConfig = testConfig + `
[home]
note = "Home.md"
`

func filingFiles() map[string]string {
	return map[string]string{
		"Home.md":     "# Home\n\n[[Projects]]\n",
		"Projects.md": "# Projects\n\nAll projects, roadmap and planning.\n",
		"Filed.md":    "---\ncategories: \"[[Projects]]\"\n---\n\nA project roadmap.\n",
		"Loose.md":    "---\ncategories: misc\n---\n\nAnother project roadmap and planning note.\n",
	}
}

func TestUnfiledNoteIsFiledUnderASuggestedHub(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: filingConfig, files: filingFiles()})
	var unfiled unfiledResult
	c.request("bn/unfiled", nil, &unfiled)
	if !unfiled.Active || len(unfiled.Unfiled) != 1 || unfiled.Unfiled[0].RelPath != "Loose.md" {
		t.Fatalf("unfiled = %+v", unfiled)
	}
	c.openFromDisk("Loose.md")
	var lenses []codeLens
	c.request("textDocument/codeLens", doc(c.uri("Loose.md")), &lenses)
	if lenses[len(lenses)-1].Command.Title != "Unfiled · file under a hub…" {
		t.Fatalf("lenses = %+v", lenses)
	}
	d := findDiagnostic(t, c.diagnostics("Loose.md"), codeUnfiled)
	a := actionTitled(t, c.actions("Loose.md", d.Range, []Diagnostic{d}, "quickfix"), "File under Projects (adds [[Projects]] to categories)")
	if err := c.execute(a.Command); err != nil {
		t.Fatalf("execute: %v", err)
	}
	got := c.vault.Read(t, "Loose.md")
	if !strings.Contains(got, "misc") || !strings.Contains(got, "[[Projects]]") || !strings.HasSuffix(got, "\nAnother project roadmap and planning note.\n") {
		t.Fatalf("Loose.md = %q", got)
	}
	c.change("Loose.md", got, 2) // the editor reloads the file it now differs from
	if codes := diagnosticCodes(c.diagnostics("Loose.md")); codes[codeUnfiled] != 0 {
		t.Fatalf("the note should be filed now, got %v", codes)
	}
}

func TestMissingRequiredPropertyIsAdded(t *testing.T) {
	cfg := testConfig + "\n[frontmatter.properties.kind]\ntype = \"string\"\nrequired = true\nallowed = [\"idea\", \"log\"]\n"
	c := newTestClientWith(t, clientOptions{config: cfg, files: testFiles()})
	c.openFromDisk("Hub.md")
	d := findDiagnostic(t, c.diagnostics("Hub.md"), codeSchemaPrefix+"missing")
	a := actionTitled(t, c.actions("Hub.md", d.Range, []Diagnostic{d}, "quickfix"), "Add kind: log")
	if err := c.execute(a.Command); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got := c.vault.Read(t, "Hub.md"); !strings.HasPrefix(got, "---\nkind: log\n---\n") || !strings.HasSuffix(got, "nosuchfield:x\n```\n") {
		t.Fatalf("Hub.md = %q; want the property added and the body verbatim", got)
	}
}

func TestPinAndNewNoteRunTheCLI(t *testing.T) {
	var calls []string
	bn := func(_ context.Context, args ...string) (string, error) {
		calls = append(calls, strings.Join(args, " "))
		if args[0] == "new" {
			return "Ideas/Fresh.md\n", nil
		}
		return "pinned: " + args[1], nil
	}
	c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles(), bn: bn})
	c.openFromDisk("Beta.md")
	a := actionTitled(t, c.actions("Beta.md", Range{}, nil, "source"), "Pin this note (adds pinned: 1)")
	if err := c.execute(a.Command); err != nil {
		t.Fatalf("pin: %v", err)
	}
	err := c.execute(&command{Command: commandNewNote, Arguments: []any{newNoteArgs{Template: "idea", Title: "Fresh"}}})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if strings.Join(calls, "|") != "pin Beta.md|new idea Fresh" {
		t.Fatalf("calls = %v", calls)
	}
	if raw, ok := c.notification("bn/noteCreated"); !ok || !strings.Contains(string(raw), "Ideas/Fresh.md") {
		t.Fatalf("noteCreated = %s", raw)
	}
}

func TestRelatedFeedbackIsRecorded(t *testing.T) {
	c := newTestClient(t, nil)
	err := c.execute(&command{Command: commandRelatedFeedback, Arguments: []any{relatedFeedbackArgs{
		Source: c.uri("Alpha.md"), Candidate: c.uri("Beta.md"), State: "dismissed",
	}}})
	if err != nil {
		t.Fatalf("feedback: %v", err)
	}
	if got := c.vault.Read(t, ".bnotes/recall.json"); !strings.Contains(got, "dismissed") {
		t.Fatalf("recall.json = %q", got)
	}
}

// wantUnsaved checks a refusal over unsaved editor text: its message, and the
// data a client reads to save exactly those documents and retry.
func wantUnsaved(t *testing.T, err *rpcError, message string, uris ...string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Message, message) {
		t.Fatalf("refusal = %v, want one saying %q", err, message)
	}
	if err.Data == nil || err.Data.Code != codeUnsaved || !reflect.DeepEqual(err.Data.URIs, uris) {
		t.Fatalf("refusal data = %+v, want code %q naming %v", err.Data, codeUnsaved, uris)
	}
}
