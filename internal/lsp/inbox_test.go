package lsp

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/journal"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/vaultfixture"
)

const testInbox = "---\ntitle: Inbox\n---\n\n## Captures\n- 2026-12-01 08:00 First idea\n  more detail\n- Second\n"

func newInboxClient(t *testing.T, cfg string, files map[string]string) *testClient {
	t.Helper()
	all := vaultfixture.DefaultFiles()
	all[".bnotes/fixture-state"] = "keep\n"
	maps.Copy(all, files)
	return newTestClientWith(t, clientOptions{config: cfg, files: all})
}

// readOnly runs request and fails if it changed any vault path or byte,
// .bnotes included.
func readOnly(t *testing.T, c *testClient, method string, params, out any) *rpcError {
	t.Helper()
	before := panelTree(t, c.vault.Root)
	err := c.request(method, params, out)
	if !maps.Equal(before, panelTree(t, c.vault.Root)) {
		t.Fatalf("%s changed vault paths or bytes", method)
	}
	return err
}

func listInbox(t *testing.T, c *testClient) inboxListing {
	t.Helper()
	var out inboxListing
	if err := readOnly(t, c, "bn/inbox", nil, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func previewInbox(t *testing.T, c *testClient, req map[string]any) (inboxPreview, *rpcError) {
	t.Helper()
	var out inboxPreview
	err := readOnly(t, c, "bn/inboxPreview", req, &out)
	return out, err
}

func applyInbox(c *testClient, receipt string) (string, *rpcError) {
	var out struct{ URI string }
	err := c.request("workspace/executeCommand", map[string]any{"command": commandInboxApply,
		"arguments": []any{map[string]string{"receipt": receipt}}}, &out)
	return out.URI, err
}

func wantCode(t *testing.T, err *rpcError, code string) {
	t.Helper()
	if err == nil || err.Data == nil || err.Data.Code != code {
		t.Fatalf("error = %+v, want code %s", err, code)
	}
}

func TestInboxListing(t *testing.T) {
	// Loading defaults both keys, so only a hand-built configuration is unconfigured.
	for _, capture := range []config.CaptureConfig{{}, {InboxNote: " ", Heading: "## Captures"}, {InboxNote: "Inbox.md", Heading: "\t"}} {
		if _, _, ok := inboxDestination(&config.Config{Capture: capture}); ok {
			t.Fatalf("%+v counts as configured", capture)
		}
	}
	c := newInboxClient(t, "", nil)
	missing := listInbox(t, c)
	if !missing.Configured || missing.Exists || missing.URI != c.uri("Inbox.md") || missing.Heading != "## Captures" || len(missing.Entries) != 0 {
		t.Fatalf("missing = %+v", missing)
	}
	got := listInbox(t, newInboxClient(t, "", map[string]string{"Inbox.md": testInbox}))
	if !got.Exists || len(got.Entries) != 2 {
		t.Fatalf("listing = %+v", got)
	}
	checkListedEntries(t, got.Entries[0], got.Entries[1])
}

func checkListedEntries(t *testing.T, first, second inboxEntryView) {
	t.Helper()
	lines := strings.Split(testInbox, "\n")
	if first.CapturedAt == nil || first.Fingerprint == "" {
		t.Fatalf("first = %+v", first)
	}
	if first.Line != 5 || !strings.HasPrefix(lines[first.Line], "- 2026-12-01") || first.Text != "First idea\nmore detail" || first.SuggestedTitle != "First idea" {
		t.Fatalf("first = %+v", first)
	}
	checkSecondEntry(t, lines, second)
}

func checkSecondEntry(t *testing.T, lines []string, second inboxEntryView) {
	t.Helper()
	if second.Line != 7 || lines[second.Line] != "- Second" || second.CapturedAt != nil || second.SuggestedTitle != "Second" {
		t.Fatalf("second = %+v", second)
	}
}

func TestInboxPromoteAndUndo(t *testing.T) {
	c := newInboxClient(t, "", map[string]string{"Inbox.md": testInbox})
	entry := listInbox(t, c).Entries[0]
	p, err := previewInbox(t, c, map[string]any{"mode": "promote", "fingerprint": entry.Fingerprint, "title": entry.SuggestedTitle, "folder": "Ideas"})
	if err != nil || p.Receipt == "" || len(p.Notes) != 2 || p.Notes[1].RelPath != "Ideas/First idea.md" {
		t.Fatalf("preview = %+v, %v", p, err)
	}
	uri, err := applyInbox(c, p.Receipt)
	if err != nil || uri != c.uri("Ideas/First idea.md") {
		t.Fatalf("apply = %q, %v", uri, err)
	}
	checkPromoted(t, c)
	undoLatest(t, c, "bn lsp capture-promote")
	if c.vault.Read(t, "Inbox.md") != testInbox {
		t.Fatal("undo did not restore the inbox")
	}
	if _, err := os.Stat(filepath.Join(c.vault.Root, "Ideas", "First idea.md")); !os.IsNotExist(err) {
		t.Fatalf("undo left the new note: %v", err)
	}
}

func checkPromoted(t *testing.T, c *testClient) {
	t.Helper()
	if _, ok := c.notification("bn/noteCreated"); !ok {
		t.Fatal("bn/noteCreated was not sent")
	}
	if note := c.vault.Read(t, "Ideas/First idea.md"); !strings.HasSuffix(note, "\nFirst idea\nmore detail\n") {
		t.Fatalf("new note:\n%s", note)
	}
	if inbox := c.vault.Read(t, "Inbox.md"); inbox != "---\ntitle: Inbox\n---\n\n## Captures\n- Second\n" {
		t.Fatalf("inbox:\n%s", inbox)
	}
}

func undoLatest(t *testing.T, c *testClient, journalCommand string) {
	t.Helper()
	entries, _, err := journal.ListEntries(noteops.JournalRoot(c.vault.Root))
	if err != nil || len(entries) == 0 || !strings.HasPrefix(entries[0].Command, journalCommand) || len(entries[0].Files) != 2 {
		t.Fatalf("journal = %+v, %v", entries, err)
	}
	if err := c.execute(&command{Command: commandUndo, Arguments: []any{undoArgs{EntryID: entries[0].ID}}}); err != nil {
		t.Fatal(err)
	}
}

func TestInboxAppendUnderNewHeading(t *testing.T) {
	c := newInboxClient(t, "", map[string]string{"Inbox.md": testInbox})
	gamma := c.vault.Read(t, "Notes/Gamma.md")
	entry := listInbox(t, c).Entries[0]
	p, err := previewInbox(t, c, map[string]any{"mode": "append", "fingerprint": entry.Fingerprint,
		"target": c.uri("Notes/Gamma.md"), "targetHeading": "## Ideas"})
	if err != nil || p.Receipt == "" || len(p.Notes) != 2 {
		t.Fatalf("preview = %+v, %v", p, err)
	}
	uri, err := applyInbox(c, p.Receipt)
	if err != nil || uri != c.uri("Notes/Gamma.md") {
		t.Fatalf("apply = %q, %v", uri, err)
	}
	if got := c.vault.Read(t, "Notes/Gamma.md"); got != gamma+"\n## Ideas\n- 2026-12-01 08:00 First idea\n  more detail\n" {
		t.Fatalf("target:\n%s", got)
	}
	undoLatest(t, c, "bn lsp capture-append")
	if c.vault.Read(t, "Inbox.md") != testInbox || c.vault.Read(t, "Notes/Gamma.md") != gamma {
		t.Fatal("undo did not restore both files")
	}
}

// TestInboxAppendPreviewShowsNewHeading checks that the append preview lists a
// heading the apply creates, on the lines the apply writes, and does not claim
// one that already exists.
func TestInboxAppendPreviewShowsNewHeading(t *testing.T) {
	const prefix = "---\ntitle: Target\n---\n"
	c := newInboxClient(t, "", map[string]string{"Inbox.md": testInbox, "Target.md": prefix + "intro\n\n## Ideas\n- old\n"})
	bodyLine := func(n int) string {
		return strings.Split(strings.TrimPrefix(c.vault.Read(t, "Target.md"), prefix), "\n")[n-1]
	}
	appendUnder := func(heading string) []noteops.PreviewChange {
		t.Helper()
		entry := listInbox(t, c).Entries[0]
		p, err := previewInbox(t, c, map[string]any{"mode": "append", "fingerprint": entry.Fingerprint,
			"target": c.uri("Target.md"), "targetHeading": heading})
		if err != nil || len(p.Notes) != 2 {
			t.Fatalf("preview = %+v, %v", p, err)
		}
		if _, err := applyInbox(c, p.Receipt); err != nil {
			t.Fatalf("apply: %v", err)
		}
		return p.Notes[1].Changes
	}

	// Target.md body: intro, blank, ## Ideas, - old, blank, then the new heading.
	wantLater := []noteops.PreviewChange{
		{Kind: noteops.PreviewBody, Line: 6, Old: noteops.AbsentText(), New: noteops.PresentText("## Later")},
		{Kind: noteops.PreviewBody, Line: 7, Old: noteops.AbsentText(), New: noteops.PresentText("- 2026-12-01 08:00 First idea\n  more detail")},
	}
	if got := appendUnder("## Later"); !slices.Equal(got, wantLater) {
		t.Fatalf("new heading changes = %+v", got)
	}
	if bodyLine(6) != "## Later" || bodyLine(7) != "- 2026-12-01 08:00 First idea" {
		t.Fatalf("target:\n%s", c.vault.Read(t, "Target.md"))
	}

	wantIdeas := []noteops.PreviewChange{
		{Kind: noteops.PreviewBody, Line: 5, Old: noteops.AbsentText(), New: noteops.PresentText("- Second")},
	}
	if got := appendUnder("## Ideas"); !slices.Equal(got, wantIdeas) || bodyLine(5) != "- Second" {
		t.Fatalf("existing heading changes = %+v in:\n%s", got, c.vault.Read(t, "Target.md"))
	}
}

func TestInboxStaleAndConflicts(t *testing.T) {
	c := newInboxClient(t, "", map[string]string{"Inbox.md": testInbox, "Taken.md": "taken\n"})
	entry := listInbox(t, c).Entries[1]
	promote := func(title string) map[string]any {
		return map[string]any{"mode": "promote", "fingerprint": entry.Fingerprint, "title": title}
	}
	_, err := previewInbox(t, c, promote("Taken"))
	wantCode(t, err, string(noteops.CodeConflict))

	// A destination that appears after the preview is stale, not a conflict.
	p, _ := previewInbox(t, c, promote("Later"))
	c.vault.Write(t, "Later.md", "raced\n")
	_, err = applyInbox(c, p.Receipt)
	wantCode(t, err, string(noteops.CodePreviewStale))

	// So is an append target that vanished.
	p, _ = previewInbox(t, c, map[string]any{"mode": "append", "fingerprint": entry.Fingerprint, "target": c.uri("Beta.md")})
	if err := os.Remove(filepath.Join(c.vault.Root, "Beta.md")); err != nil {
		t.Fatal(err)
	}
	_, err = applyInbox(c, p.Receipt)
	wantCode(t, err, string(noteops.CodePreviewStale))

	// A configuration change between preview and apply is stale.
	p, _ = previewInbox(t, c, promote("Fresh"))
	c.vault.Write(t, config.FileName, c.vault.Read(t, config.FileName)+"# edited\n")
	_, err = applyInbox(c, p.Receipt)
	wantCode(t, err, string(noteops.CodePreviewStale))

	// An edited inbox makes both the receipt and the old fingerprint stale.
	p, _ = previewInbox(t, c, promote("Fresh"))
	c.vault.Write(t, "Inbox.md", testInbox+"- Third\n")
	_, err = applyInbox(c, p.Receipt)
	wantCode(t, err, string(noteops.CodePreviewStale))
	_, err = previewInbox(t, c, promote("Fresh"))
	wantCode(t, err, string(noteops.CodePreviewStale))
	if c.vault.Read(t, "Inbox.md") != testInbox+"- Third\n" {
		t.Fatal("a refused apply wrote the inbox")
	}
}

// A configuration broken after the preview is stale too, not a config error,
// and leaves both files and the journal as they were.
func TestInboxApplyStaleConfigBeforeReplan(t *testing.T) {
	c := newInboxClient(t, "", map[string]string{"Inbox.md": testInbox})
	entry := listInbox(t, c).Entries[1]
	p, _ := previewInbox(t, c, map[string]any{"mode": "promote", "fingerprint": entry.Fingerprint, "title": "Fresh"})
	c.vault.Write(t, config.FileName, c.vault.Read(t, config.FileName)+"[broken\n")
	_, err := applyInbox(c, p.Receipt)
	wantCode(t, err, string(noteops.CodePreviewStale))
	if c.vault.Read(t, "Inbox.md") != testInbox {
		t.Fatal("a refused apply wrote the inbox")
	}
	if _, err := os.Stat(filepath.Join(c.vault.Root, "Fresh.md")); !os.IsNotExist(err) {
		t.Fatalf("a refused apply created the note: %v", err)
	}
	entries, _, jerr := journal.ListEntries(noteops.JournalRoot(c.vault.Root))
	if jerr != nil || len(entries) != 0 {
		t.Fatalf("journal = %+v, %v", entries, jerr)
	}
}

func TestInboxApplyStaleAtCommit(t *testing.T) {
	for _, changed := range []string{"Inbox.md", config.FileName} {
		t.Run(changed, func(t *testing.T) {
			c := newInboxClient(t, "", map[string]string{"Inbox.md": testInbox})
			entry := listInbox(t, c).Entries[1]
			p, _ := previewInbox(t, c, map[string]any{"mode": "promote", "fingerprint": entry.Fingerprint, "title": "Fresh"})
			want := c.vault.Read(t, changed) + "\n# late edit\n"
			inboxCommitHook = func() { c.vault.Write(t, changed, want) }
			t.Cleanup(func() { inboxCommitHook = nil })
			_, err := applyInbox(c, p.Receipt)
			wantCode(t, err, string(noteops.CodePreviewStale))
			if c.vault.Read(t, changed) != want {
				t.Fatal("the late edit was overwritten")
			}
			if changed != "Inbox.md" && c.vault.Read(t, "Inbox.md") != testInbox {
				t.Fatal("a refused apply wrote the inbox")
			}
			if _, err := os.Stat(filepath.Join(c.vault.Root, "Fresh.md")); !os.IsNotExist(err) {
				t.Fatalf("a refused apply created the note: %v", err)
			}
			if entries, _, jerr := journal.ListEntries(noteops.JournalRoot(c.vault.Root)); jerr != nil || len(entries) != 0 {
				t.Fatalf("journal = %+v, %v", entries, jerr)
			}
		})
	}
}

func TestInboxDirtyKeepsReceipt(t *testing.T) {
	for _, saveChange := range []bool{false, true} {
		c := newInboxClient(t, "", map[string]string{"Inbox.md": testInbox})
		entry := listInbox(t, c).Entries[1]
		p, _ := previewInbox(t, c, map[string]any{"mode": "promote", "fingerprint": entry.Fingerprint, "title": "Second"})
		original := c.openFromDisk("Inbox.md")
		c.change("Inbox.md", original+"- typing\n", 2)
		_, err := applyInbox(c, p.Receipt)
		wantCode(t, err, codeUnsaved)
		if len(err.Data.URIs) != 1 || err.Data.URIs[0] != c.uri("Inbox.md") || c.vault.Read(t, "Inbox.md") != original {
			t.Fatalf("dirty refusal: %+v", err)
		}
		if saveChange {
			c.vault.Write(t, "Inbox.md", original+"- typing\n")
			_, err = applyInbox(c, p.Receipt)
			wantCode(t, err, string(noteops.CodePreviewStale))
			continue
		}
		c.change("Inbox.md", original, 3) // the save left the bytes unchanged
		if _, err := applyInbox(c, p.Receipt); err != nil {
			t.Fatalf("retry: %v", err)
		}
		_, err = applyInbox(c, p.Receipt)
		wantCode(t, err, string(noteops.CodePreviewRequired))
	}
}
