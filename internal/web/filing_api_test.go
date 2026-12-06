package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const filingTestConfigTOML = `[home]
note = "Home.md"

[cockpit]
hub_type_values = ["hub"]
`

func filingTestNotes() map[string]string {
	return map[string]string{
		"Home.md":   "# Home\n\n- [[Career]]\n- [[Books]]\n",
		"Career.md": "---\ntype: hub\n---\n# Career\n",
		"Books.md":  "---\ntype: hub\n---\n# Books\n",
		"Go.md":     "---\narea: \"[[Career]]\"\n---\nGo programming at work.\n",
		"Rust.md":   "---\narea:\n  - \"[[Career]]\"\n---\nRust programming at work.\n",
		"Loose.md":  "---\nstatus: draft\n---\nProgramming notes about work.\n\nKeep this body exactly.\n",
		"Single.md": "---\ncategories: \"[[Books]]\"\n---\nA single category.\n",
	}
}

func postFiling(t *testing.T, baseURL, route string, body any) (int, filingMutationResponse, string) {
	t.Helper()
	status, raw := postProperty(t, baseURL, route, propertyTestToken, body)
	var payload filingMutationResponse
	if status == http.StatusOK {
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
	}
	return status, payload, raw
}

func TestFiling_PreviewThenApplyAddsTheHubAndKeepsTheBody(t *testing.T) {
	ts, _, root := newPropertyServer(t, filingTestConfigTOML, filingTestNotes())
	before := readVaultFile(t, root, "Loose.md")

	preview := requireFilingPreview(t, ts.URL, filingRequest{Note: "Loose.md", Hub: "Career.md"})
	// O4: Career is named through area elsewhere in the vault.
	if preview.Property != "area" || preview.Value != "[[Career]]" || preview.Affected != 1 {
		t.Fatalf("preview = %+v", preview)
	}
	if readVaultFile(t, root, "Loose.md") != before {
		t.Fatal("preview wrote the note")
	}

	applied := requireFilingApply(t, ts.URL, preview.PreviewID)
	requireHubAddedBodyKept(t, before, readVaultFile(t, root, "Loose.md"))

	// Replaying the receipt is refused: receipts are one-use.
	status, _, raw := postFiling(t, ts.URL, filingApplyAPIRoutePath, propertyApplyRequest{PreviewID: preview.PreviewID})
	if status == http.StatusOK {
		t.Fatalf("replayed receipt was accepted: %s", raw)
	}
	requireErrorCode(t, raw, "preview_required")

	requireNotUnfiled(t, ts.URL, "Loose")

	// Undo restores the note.
	undoStatus, undoRaw := postUndo(t, ts.URL, applied.JournalID)
	if undoStatus != http.StatusOK || readVaultFile(t, root, "Loose.md") != before {
		t.Fatalf("undo = %d %s", undoStatus, undoRaw)
	}
}

func requireFilingPreview(t *testing.T, baseURL string, req filingRequest) filingMutationResponse {
	t.Helper()
	status, preview, raw := postFiling(t, baseURL, filingPreviewAPIRoutePath, req)
	if status != http.StatusOK || preview.PreviewID == "" {
		t.Fatalf("preview = %d %s", status, raw)
	}
	return preview
}

func requireFilingApply(t *testing.T, baseURL, previewID string) filingMutationResponse {
	t.Helper()
	status, applied, raw := postFiling(t, baseURL, filingApplyAPIRoutePath, propertyApplyRequest{PreviewID: previewID})
	if status != http.StatusOK || applied.JournalID == "" {
		t.Fatalf("apply = %d %s", status, raw)
	}
	return applied
}

// requireHubAddedBodyKept checks the area hub link landed in the frontmatter
// and the body after it is byte-for-byte what it was.
func requireHubAddedBodyKept(t *testing.T, before, after string) {
	t.Helper()
	if !strings.Contains(after, "area:\n") || !strings.Contains(after, "[[Career]]") {
		t.Fatalf("hub not added:\n%s", after)
	}
	_, wantBody, _ := strings.Cut(before, "\n---\n")
	_, gotBody, _ := strings.Cut(after, "\n---\n")
	if gotBody != wantBody {
		t.Fatalf("body changed:\n got %q\nwant %q", gotBody, wantBody)
	}
}

// requireNotUnfiled checks title has left the filed:false queue.
func requireNotUnfiled(t *testing.T, baseURL, title string) {
	t.Helper()
	resp, err := http.Get(baseURL + "/api/search?" + url.Values{"expr": {"filed:false"}}.Encode()) // #nosec G107 -- test server
	if err != nil {
		t.Fatal(err)
	}
	if body := readResponseBody(t, resp); strings.Contains(body, `"`+title+`"`) {
		t.Fatalf("%s is still unfiled: %s", title, body)
	}
}

func TestFiling_AlreadyFiledIsANoOp(t *testing.T) {
	ts, _, root := newPropertyServer(t, filingTestConfigTOML, filingTestNotes())
	before := readVaultFile(t, root, "Go.md")
	status, preview, raw := postFiling(t, ts.URL, filingPreviewAPIRoutePath, filingRequest{Note: "Go.md", Hub: "Career.md", Property: "area"})
	if status != http.StatusOK || preview.Affected != 0 {
		t.Fatalf("preview = %d %+v %s", status, preview, raw)
	}
	status, _, raw = postFiling(t, ts.URL, filingApplyAPIRoutePath, propertyApplyRequest{PreviewID: preview.PreviewID})
	if status != http.StatusOK || readVaultFile(t, root, "Go.md") != before {
		t.Fatalf("no-op apply = %d %s", status, raw)
	}
}

func TestFiling_SingleValueBecomesAList(t *testing.T) {
	ts, _, root := newPropertyServer(t, filingTestConfigTOML, filingTestNotes())
	status, preview, raw := postFiling(t, ts.URL, filingPreviewAPIRoutePath, filingRequest{Note: "Single.md", Hub: "Career.md", Property: "categories"})
	if status != http.StatusOK {
		t.Fatalf("preview = %d %s", status, raw)
	}
	if _, _, raw := postFiling(t, ts.URL, filingApplyAPIRoutePath, propertyApplyRequest{PreviewID: preview.PreviewID}); !strings.Contains(raw, `"ok":true`) {
		t.Fatalf("apply: %s", raw)
	}
	got := readVaultFile(t, root, "Single.md")
	if !strings.Contains(got, "[[Books]]") || !strings.Contains(got, "[[Career]]") {
		t.Fatalf("expected both categories:\n%s", got)
	}
}

func TestFiling_StaleNoteRefusesApply(t *testing.T) {
	ts, _, root := newPropertyServer(t, filingTestConfigTOML, filingTestNotes())
	_, preview, _ := postFiling(t, ts.URL, filingPreviewAPIRoutePath, filingRequest{Note: "Loose.md", Hub: "Career.md"})
	if err := os.WriteFile(filepath.Join(root, "Loose.md"), []byte("edited elsewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	status, _, raw := postFiling(t, ts.URL, filingApplyAPIRoutePath, propertyApplyRequest{PreviewID: preview.PreviewID})
	if status == http.StatusOK {
		t.Fatalf("stale apply accepted: %s", raw)
	}
	requireErrorCode(t, raw, "preview_stale")
	if got := readVaultFile(t, root, "Loose.md"); got != "edited elsewhere\n" {
		t.Fatalf("stale apply wrote: %q", got)
	}
}

func TestFiling_RefusesBadRequests(t *testing.T) {
	ts, _, _ := newPropertyServer(t, filingTestConfigTOML, filingTestNotes())
	for name, req := range map[string]filingRequest{
		"unknown note":     {Note: "Nope.md", Hub: "Career.md"},
		"unknown hub":      {Note: "Loose.md", Hub: "Nope.md"},
		"not a hub prop":   {Note: "Loose.md", Hub: "Career.md", Property: "status"},
		"filed under self": {Note: "Career.md", Hub: "Career.md"},
	} {
		if status, _, raw := postFiling(t, ts.URL, filingPreviewAPIRoutePath, req); status == http.StatusOK {
			t.Errorf("%s: accepted: %s", name, raw)
		}
	}
	if status, _ := postProperty(t, ts.URL, filingPreviewAPIRoutePath, "", filingRequest{Note: "Loose.md", Hub: "Career.md"}); status != http.StatusForbidden {
		t.Fatalf("missing CSRF = %d, want 403", status)
	}
}

func TestFiling_SuggestionsRankConnectedHubs(t *testing.T) {
	ts, _, _ := newPropertyServer(t, filingTestConfigTOML, filingTestNotes())
	resp, err := http.Get(ts.URL + filingSuggestAPIRoutePath + "?note=Loose.md") // #nosec G107 -- test server
	if err != nil {
		t.Fatal(err)
	}
	raw := readResponseBody(t, resp)
	var payload filingSuggestResponse
	if err := json.Unmarshal([]byte(raw), &payload); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("suggestions = %d %s", resp.StatusCode, raw)
	}
	if len(payload.Hubs) != 2 || len(payload.Properties) != 2 {
		t.Fatalf("hubs/properties = %+v", payload)
	}
	if len(payload.Suggestions) == 0 || payload.Suggestions[0].RelPath != "Career.md" || payload.Suggestions[0].Property != "area" {
		t.Fatalf("expected Career (area) first: %+v", payload.Suggestions)
	}
}
