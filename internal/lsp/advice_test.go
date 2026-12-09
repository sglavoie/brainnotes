package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mentionFiles() map[string]string {
	files := testFiles()
	files["Project Plan.md"] = "# Project Plan\n\nSteps.\n"
	files["Note.md"] = "I worked on the project plan today, see [[Beta]].\n`project plan` in code stays.\n"
	return files
}

func TestUnlinkedMentionIsLinkedAndUndone(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: testConfig, files: mentionFiles()})
	text := c.openFromDisk("Note.md")
	checkIncomingMentions(t, c)
	linkTheMention(t, c, text)
	linked := "I worked on the [[Project Plan|project plan]] today, see [[Beta]].\n`project plan` in code stays.\n"
	if got := c.vault.Read(t, "Note.md"); got != linked {
		t.Fatalf("Note.md = %q", got)
	}
	preview := previewUndo(t, c)

	c.change("Note.md", linked+"unsaved\n", 2)
	undo := &command{Command: commandUndo, Arguments: []any{undoArgs{EntryID: preview.EntryID}}}
	if err := c.execute(undo); err == nil || !strings.Contains(err.Message, "save Note.md first") {
		t.Fatalf("undo over an unsaved note = %v, want a refusal", err)
	}
	c.change("Note.md", linked, 3)
	if err := c.execute(undo); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if got := c.vault.Read(t, "Note.md"); got != mentionFiles()["Note.md"] {
		t.Fatalf("after undo Note.md = %q", got)
	}
}

func checkIncomingMentions(t *testing.T, c *testClient) {
	t.Helper()
	var incoming []incomingMention
	if err := c.request("bn/mentions", map[string]any{"uri": c.uri("Project Plan.md")}, &incoming); err != nil {
		t.Fatalf("bn/mentions: %v", err)
	}
	if len(incoming) != 1 || incoming[0].URI != c.uri("Note.md") || incoming[0].Text != "project plan" {
		t.Fatalf("incoming mentions = %+v, want the one prose mention in Note", incoming)
	}
}

// linkTheMention checks Note reports exactly the prose mention (Beta is
// linked, code is not prose) and applies its quick fix.
func linkTheMention(t *testing.T, c *testClient, text string) {
	t.Helper()
	var mentions []Diagnostic
	for _, d := range c.diagnostics("Note.md") {
		if d.Code == codeUnlinkedMention {
			mentions = append(mentions, d)
		}
	}
	line, char := positionOf(t, text, "project plan", 0)
	if len(mentions) != 1 || mentions[0].Range.Start != (Position{Line: line, Character: char}) || mentions[0].Severity != severityHint {
		t.Fatalf("mention diagnostics = %+v, want one hint on the prose mention", mentions)
	}
	a := actionTitled(t, c.actions("Note.md", mentions[0].Range, mentions, "quickfix"),
		"Link mention: project plan -> [[Project Plan|project plan]]")
	if err := c.execute(a.Command); err != nil {
		t.Fatalf("execute: %v", err)
	}
}

func previewUndo(t *testing.T, c *testClient) undoPreview {
	t.Helper()
	var preview undoPreview
	if err := c.request("bn/undoPreview", map[string]any{}, &preview); err != nil {
		t.Fatalf("bn/undoPreview: %v", err)
	}
	if !strings.Contains(preview.Command, "link mention") || len(preview.Changes) != 1 || preview.Changes[0].Path != "Note.md" || preview.Blocked != "" {
		t.Fatalf("undo preview = %+v", preview)
	}
	var history []historyEntry
	if err := c.request("bn/history", nil, &history); err != nil || len(history) == 0 || history[0].ID != preview.EntryID {
		t.Fatalf("bn/history = %+v (%v), want the previewed entry first", history, err)
	}
	return preview
}

func TestLinkMentionRefusesMovedText(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: testConfig, files: mentionFiles()})
	c.openFromDisk("Note.md")
	d := findDiagnostic(t, c.diagnostics("Note.md"), codeUnlinkedMention)
	a := actionTitled(t, c.actions("Note.md", d.Range, []Diagnostic{d}, "quickfix"), "Link mention")
	c.vault.Write(t, "Note.md", "Rewritten elsewhere.\n")
	c.change("Note.md", "Rewritten elsewhere.\n", 2)
	if err := c.execute(a.Command); err == nil || !strings.Contains(err.Message, "no longer holds") {
		t.Fatalf("link over moved text = %v, want a refusal", err)
	}
}

func hygieneDiagnostic(t *testing.T, c *testClient, rel, code string) (Diagnostic, bool) {
	t.Helper()
	for _, d := range c.diagnostics(rel) {
		if d.Code == code {
			return d, true
		}
	}
	return Diagnostic{}, false
}

const deadEndCode = codeHygienePrefix + "dead_end_note"

func TestHygieneDeadEndIsExempted(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles()})
	c.openFromDisk("Hub.md")
	d, ok := hygieneDiagnostic(t, c, "Hub.md", deadEndCode)
	if !ok {
		t.Fatalf("Hub links nowhere, so the cockpit's dead-end rule should report it: %+v", c.diagnostics("Hub.md"))
	}
	if _, err := os.Stat(filepath.Join(c.vault.Root, ".bnotes", "cockpit.json")); !os.IsNotExist(err) {
		t.Fatalf("reading the cockpit queue wrote its state file (%v)", err)
	}
	a := actionTitled(t, c.actions("Hub.md", d.Range, []Diagnostic{d}, "quickfix"), "Mark as an intentional dead end (sets dead_end: false)")
	if err := c.execute(a.Command); err != nil {
		t.Fatalf("exempt: %v", err)
	}
	if got := c.vault.Read(t, "Hub.md"); !strings.HasPrefix(got, "---\ndead_end: false\n---\n") || !strings.Contains(got, "# Hub\n") {
		t.Fatalf("Hub.md = %q", got)
	}
	if _, ok := hygieneDiagnostic(t, c, "Hub.md", deadEndCode); ok {
		t.Fatal("an exempted note is still reported as a dead end")
	}
}

func TestHygieneTaskMarkedDoneIsHidden(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles()})
	c.openFromDisk("Beta.md")
	d, ok := hygieneDiagnostic(t, c, "Beta.md", deadEndCode)
	if !ok {
		t.Fatal("Beta links nowhere, so it is a dead end")
	}
	a := actionTitled(t, c.actions("Beta.md", d.Range, []Diagnostic{d}, "quickfix"), "Mark done in the cockpit")
	if err := c.execute(a.Command); err != nil {
		t.Fatalf("mark done: %v", err)
	}
	if _, ok := hygieneDiagnostic(t, c, "Beta.md", deadEndCode); ok {
		t.Fatal("a task marked done is still reported")
	}
	if err := c.execute(a.Command); err == nil || !strings.Contains(err.Message, "resolved or changed") {
		t.Fatalf("acting on a hidden task = %v, want a refusal", err)
	}
}

func TestUndoPreviewOnAnEmptyJournal(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles()})
	if err := c.request("bn/undoPreview", nil, nil); err == nil || !strings.Contains(err.Message, "nothing to undo") {
		t.Fatalf("preview with no journal = %v", err)
	}
	if err := c.execute(&command{Command: commandUndo, Arguments: []any{undoArgs{}}}); err == nil {
		t.Fatal("bn.undo without an entry ID ran")
	}
}

// TestLinkSelectionArgs pins the links the editor's Link Selection to Note
// sends through bn.linkMention: an alias on a title, and a vault path for a
// title two notes share.
func TestLinkSelectionArgs(t *testing.T) {
	text := "Some selected words and dup here.\n"
	c := newTestClientWith(t, clientOptions{config: testConfig, files: map[string]string{
		"Note.md": text, "Target.md": "target\n", "A/Dup.md": "a\n", "B/Dup.md": "b\n",
	}})
	link := func(word, target string) *rpcError {
		line, char := positionOf(t, text, word, 0)
		r := Range{Start: Position{Line: line, Character: char}, End: Position{Line: line, Character: char + len(word)}}
		return c.execute(&command{Command: commandLinkMention, Arguments: []any{linkMentionArgs{URI: c.uri("Note.md"), Range: r, Text: word, Link: target}}})
	}
	if err := link("dup", "[[Dup|dup]]"); err == nil {
		t.Fatal("an ambiguous title was linked")
	}
	if err := link("dup", "[[A/Dup|dup]]"); err != nil {
		t.Fatalf("path link: %v", err)
	}
	text = c.vault.Read(t, "Note.md")
	if err := link("selected words", "[[Target|selected words]]"); err != nil {
		t.Fatalf("alias link: %v", err)
	}
	if got := c.vault.Read(t, "Note.md"); got != "Some [[Target|selected words]] and [[A/Dup|dup]] here.\n" {
		t.Fatalf("note = %q", got)
	}
}
