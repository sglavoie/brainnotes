package mutationmatrix

import (
	"encoding/json"
	"net/http"
	"testing"
)

const (
	filingPreviewRoute = "/api/filing/preview"
	filingApplyRoute   = "/api/filing/apply"
	inboxEntriesRoute  = "/api/inbox/entries"
	inboxPreviewRoute  = "/api/inbox/preview"
	inboxApplyRoute    = "/api/inbox/apply"
)

// matrixInbox holds one capture for the inbox-split rows to move.
const matrixInbox = "---\ntitle: Inbox\n---\n\n## Captures\n- 2026-12-01 08:00 Matrix capture\n"

// matrixPromoteRel is where the promote row's note lands: the capture's
// suggested title, in the vault root.
const matrixPromoteRel = "Matrix capture.md"

// triageMutations are the triage writers: filing a note under a hub, and
// splitting an inbox capture into a new note or onto an existing one.
func triageMutations() []mutation {
	return []mutation{
		previewedJSONRow("web/filing-apply", filingPreviewRoute, filingApplyRoute, map[string]any{
			"note":     "Alpha.md",
			"hub":      "Notes/Gamma.md",
			"property": "categories",
		}, "Alpha.md"),
		inboxSplitRow("web/inbox-promote", map[string]any{"mode": "promote", "title": "Matrix capture"},
			"Inbox.md", matrixPromoteRel),
		inboxSplitRow("web/inbox-append", map[string]any{"mode": "append", "target": "Notes/Gamma.md"},
			"Inbox.md", "Notes/Gamma.md"),
	}
}

// inboxSplitRow commits an inbox holding one capture, then previews moving it
// as request describes, so the row's apply is the receipt alone.
func inboxSplitRow(name string, request map[string]any, touches ...string) mutation {
	return mutation{
		name: name,
		prepare: func(t *testing.T, h *harness) any {
			t.Helper()
			h.writeFile("Inbox.md", matrixInbox)
			h.rawGit("add", "Inbox.md")
			h.rawGit("commit", "-q", "-m", "inbox capture")
			request["fingerprint"] = firstInboxFingerprint(t, h)
			return previewConfigWrite(t, h, inboxPreviewRoute, request)
		},
		apply: func(t *testing.T, h *harness, state any) error {
			return applyConfigWrite(t, state.(configWritePreview), inboxApplyRoute)
		},
		touches:   touches,
		journaled: true,
		overHTTP:  true,
	}
}

func firstInboxFingerprint(t *testing.T, h *harness) string {
	t.Helper()
	ts := newMatrixServer(t, h)
	resp, err := http.Get(ts.URL + inboxEntriesRoute) // #nosec G107 -- test server
	if err != nil {
		t.Fatalf("GET %s: %v", inboxEntriesRoute, err)
	}
	defer resp.Body.Close()
	var payload struct {
		Entries []struct {
			Fingerprint string `json:"fingerprint"`
		} `json:"entries"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil || len(payload.Entries) != 1 {
		t.Fatalf("GET %s: %d entries, %v", inboxEntriesRoute, len(payload.Entries), err)
	}
	return payload.Entries[0].Fingerprint
}

// lspInboxRow lists the inbox, previews moving its one capture and applies the
// preview, all over one language-server connection.
func lspInboxRow(name string, request func(*harness) map[string]any, touches ...string) mutation {
	m := connectedReceiptMutation(name, "bn/inboxPreview", "bn.inboxApply", func(t *testing.T, h *harness, send lspSend) any {
		var listing struct {
			Entries []struct{ Fingerprint string }
		}
		reply := send("bn/inbox", "10", nil)
		if err := json.Unmarshal(reply.Result, &listing); err != nil || len(listing.Entries) != 1 {
			t.Fatalf("bn/inbox: %s, %v", reply.Result, err)
		}
		params := request(h)
		params["fingerprint"] = listing.Entries[0].Fingerprint
		return params
	}, touches...)
	m.prepare = func(_ *testing.T, h *harness) any {
		commitFiles(h, map[string]string{"Inbox.md": matrixInbox})
		return nil
	}
	return m
}

func lspInboxMutations() []mutation {
	return []mutation{
		lspInboxRow("inbox-promote", func(*harness) map[string]any {
			return map[string]any{"mode": "promote", "title": "Matrix capture"}
		}, "Inbox.md", matrixPromoteRel),
		lspInboxRow("inbox-append", func(h *harness) map[string]any {
			return map[string]any{"mode": "append", "target": lspURI(h, "Notes/Gamma.md")}
		}, "Inbox.md", "Notes/Gamma.md"),
	}
}
