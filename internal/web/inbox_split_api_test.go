package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const inboxSplitConfigTOML = `[capture]
inbox_note = "Inbox.md"
heading = "## Captures"
`

func inboxSplitNotes() map[string]string {
	return map[string]string{
		"Inbox.md":     "---\ntitle: Inbox\n---\n## Captures\n- 2026-12-01 08:00 Call the plumber\n- 2026-12-02 09:15 Idea about spaced repetition\n",
		"Chores.md":    "---\ntitle: Chores\n---\n## Todo\n- laundry\n",
		"Unrelated.md": "untouched\n",
	}
}

func getInboxEntries(t *testing.T, baseURL string) inboxEntriesResponse {
	t.Helper()
	resp, err := http.Get(baseURL + inboxEntriesAPIRoutePath) // #nosec G107 -- test server
	if err != nil {
		t.Fatal(err)
	}
	raw := readResponseBody(t, resp)
	var payload inboxEntriesResponse
	if err := json.Unmarshal([]byte(raw), &payload); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("entries = %d %s", resp.StatusCode, raw)
	}
	return payload
}

func postInbox(t *testing.T, baseURL, route string, body any) (int, inboxSplitResponse, string) {
	t.Helper()
	status, raw := postProperty(t, baseURL, route, propertyTestToken, body)
	var payload inboxSplitResponse
	if status == http.StatusOK {
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
	}
	return status, payload, raw
}

func TestInboxSplit_PromoteThenUndoRestoresBothFiles(t *testing.T) {
	ts, _, root := newPropertyServer(t, inboxSplitConfigTOML, inboxSplitNotes())
	inboxBefore := readVaultFile(t, root, "Inbox.md")

	entries := getInboxEntries(t, ts.URL)
	if !entries.Configured || len(entries.Entries) != 2 || entries.Entries[1].SuggestedTitle != "Idea about spaced repetition" {
		t.Fatalf("entries = %+v", entries)
	}
	entry := entries.Entries[1]

	preview := requireInboxPreview(t, ts.URL, inboxSplitRequest{
		Mode: inboxSplitPromote, Fingerprint: entry.Fingerprint, Title: entry.SuggestedTitle,
	})
	if len(preview.Previews) != 2 || preview.Target != "Idea about spaced repetition.md" {
		t.Fatalf("preview = %+v", preview)
	}
	requireVaultFileAbsent(t, root, preview.Target, "preview created the note")

	applied := requireInboxApply(t, ts.URL, preview.PreviewID)
	requirePromoted(t, root, preview.Target)

	// Replay refused.
	if status, _, _ := postInbox(t, ts.URL, inboxApplyAPIRoutePath, propertyApplyRequest{PreviewID: preview.PreviewID}); status == http.StatusOK {
		t.Fatal("replayed receipt accepted")
	}

	undoStatus, undoRaw := postUndo(t, ts.URL, applied.JournalID)
	if undoStatus != http.StatusOK {
		t.Fatalf("undo = %d %s", undoStatus, undoRaw)
	}
	if readVaultFile(t, root, "Inbox.md") != inboxBefore {
		t.Fatal("undo did not restore the inbox")
	}
	requireVaultFileAbsent(t, root, preview.Target, "undo did not remove the promoted note")
}

func requireInboxPreview(t *testing.T, baseURL string, req inboxSplitRequest) inboxSplitResponse {
	t.Helper()
	status, preview, raw := postInbox(t, baseURL, inboxPreviewAPIRoutePath, req)
	if status != http.StatusOK || preview.PreviewID == "" {
		t.Fatalf("preview = %d %s", status, raw)
	}
	return preview
}

func requireInboxApply(t *testing.T, baseURL, previewID string) inboxSplitResponse {
	t.Helper()
	status, applied, raw := postInbox(t, baseURL, inboxApplyAPIRoutePath, propertyApplyRequest{PreviewID: previewID})
	if status != http.StatusOK || applied.JournalID == "" {
		t.Fatalf("apply = %d %s", status, raw)
	}
	return applied
}

func requireVaultFileAbsent(t *testing.T, root, rel, message string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, rel)); !os.IsNotExist(err) {
		t.Fatal(message)
	}
}

// requirePromoted checks the new note carries the capture time and text, and
// the capture left the inbox while the other one stayed.
func requirePromoted(t *testing.T, root, target string) {
	t.Helper()
	note := readVaultFile(t, root, target)
	if !strings.Contains(note, "created: 2026-12-02 09:15") || !strings.HasSuffix(note, "\nIdea about spaced repetition\n") {
		t.Fatalf("new note:\n%s", note)
	}
	if inbox := readVaultFile(t, root, "Inbox.md"); strings.Contains(inbox, "spaced repetition") || !strings.Contains(inbox, "plumber") {
		t.Fatalf("inbox:\n%s", inbox)
	}
}

func TestInboxSplit_AppendUnderHeading(t *testing.T) {
	ts, _, root := newPropertyServer(t, inboxSplitConfigTOML, inboxSplitNotes())
	entry := getInboxEntries(t, ts.URL).Entries[0]
	status, preview, raw := postInbox(t, ts.URL, inboxPreviewAPIRoutePath, inboxSplitRequest{
		Mode: inboxSplitAppend, Fingerprint: entry.Fingerprint, Target: "Chores.md", TargetHeading: "## Todo",
	})
	if status != http.StatusOK {
		t.Fatalf("preview = %d %s", status, raw)
	}
	if status, _, raw := postInbox(t, ts.URL, inboxApplyAPIRoutePath, propertyApplyRequest{PreviewID: preview.PreviewID}); status != http.StatusOK {
		t.Fatalf("apply = %d %s", status, raw)
	}
	if got := readVaultFile(t, root, "Chores.md"); got != "---\ntitle: Chores\n---\n## Todo\n- laundry\n- 2026-12-01 08:00 Call the plumber\n" {
		t.Fatalf("chores:\n%q", got)
	}
}

func TestInboxSplit_StaleTargetOrInboxRefusesApply(t *testing.T) {
	ts, _, root := newPropertyServer(t, inboxSplitConfigTOML, inboxSplitNotes())
	entry := getInboxEntries(t, ts.URL).Entries[0]
	_, preview, _ := postInbox(t, ts.URL, inboxPreviewAPIRoutePath, inboxSplitRequest{
		Mode: inboxSplitAppend, Fingerprint: entry.Fingerprint, Target: "Chores.md",
	})
	if err := os.WriteFile(filepath.Join(root, "Chores.md"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	status, _, raw := postInbox(t, ts.URL, inboxApplyAPIRoutePath, propertyApplyRequest{PreviewID: preview.PreviewID})
	if status == http.StatusOK {
		t.Fatalf("stale target accepted: %s", raw)
	}
	requireErrorCode(t, raw, "preview_stale")

	entry = getInboxEntries(t, ts.URL).Entries[0]
	_, preview, _ = postInbox(t, ts.URL, inboxPreviewAPIRoutePath, inboxSplitRequest{
		Mode: inboxSplitPromote, Fingerprint: entry.Fingerprint, Title: "Plumber",
	})
	inbox := readVaultFile(t, root, "Inbox.md")
	if err := os.WriteFile(filepath.Join(root, "Inbox.md"), []byte(inbox+"- new capture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	status, _, raw = postInbox(t, ts.URL, inboxApplyAPIRoutePath, propertyApplyRequest{PreviewID: preview.PreviewID})
	if status == http.StatusOK {
		t.Fatalf("stale inbox accepted: %s", raw)
	}
	if _, err := os.Stat(filepath.Join(root, "Plumber.md")); !os.IsNotExist(err) {
		t.Fatal("stale apply created the note")
	}
}

func TestInboxSplit_RefusesBadModeAndCSRF(t *testing.T) {
	ts, _, _ := newPropertyServer(t, inboxSplitConfigTOML, inboxSplitNotes())
	entry := getInboxEntries(t, ts.URL).Entries[0]
	if status, _, _ := postInbox(t, ts.URL, inboxPreviewAPIRoutePath, inboxSplitRequest{Mode: "delete", Fingerprint: entry.Fingerprint}); status == http.StatusOK {
		t.Fatal("unknown mode accepted")
	}
	if status, _ := postProperty(t, ts.URL, inboxPreviewAPIRoutePath, "", inboxSplitRequest{Mode: inboxSplitPromote, Fingerprint: entry.Fingerprint, Title: "x"}); status != http.StatusForbidden {
		t.Fatalf("missing CSRF = %d", status)
	}
}
