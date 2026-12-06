package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTriagePage_ListsUnfiledNotesAndDisconnectedHubs(t *testing.T) {
	files := filingTestNotes()
	files["Health.md"] = "---\ntype: hub\n---\n"
	files["Running.md"] = "---\narea: \"[[Health]]\"\n---\n"
	ts, _, _ := newPropertyServer(t, filingTestConfigTOML, files)
	page := getNotePageBody(t, ts.URL+triageRoutePath)
	for _, want := range []string{
		`data-triage-note="Loose.md"`,
		`Programming notes about work.`,
		`data-triage-note="Running.md"`,
		`Hubs Home does not reach (1)`,
		`would file 2`,
		`href="/static/triage.css"`,
		`src="/static/triage-page.js"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("triage page missing %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, `data-triage-note="Go.md"`) {
		t.Fatal("a filed note is listed")
	}
}

func TestTriagePage_ExplainsAMissingHome(t *testing.T) {
	files := filingTestNotes()
	delete(files, "Home.md")
	ts, _, _ := newPropertyServer(t, filingTestConfigTOML, files)
	page := getNotePageBody(t, ts.URL+triageRoutePath)
	if !strings.Contains(page, "does not exist, so nothing is listed as unfiled") || strings.Contains(page, "data-triage-note=") {
		t.Fatalf("missing-home page wrong:\n%s", page)
	}
}

func TestNotePage_OffersFileOnlyWhenUnfiled(t *testing.T) {
	ts, _, _ := newPropertyServer(t, filingTestConfigTOML, filingTestNotes())
	if page := getNotePageBody(t, ts.URL+"/n/loose"); !strings.Contains(page, `href="/triage?note=Loose.md"`) {
		t.Fatalf("unfiled note page has no File… link:\n%s", page)
	}
	if page := getNotePageBody(t, ts.URL+"/n/go"); strings.Contains(page, "data-note-file") {
		t.Fatal("filed note page offers File…")
	}
}

// A read-only replica renders query blocks (they never write) while every
// triage route stays refused (TestReplicaForbiddenRoutes).
func TestReplicaRendersQueryBlocks(t *testing.T) {
	root, state := t.TempDir(), t.TempDir()
	for name, content := range map[string]string{
		"Home.md":         "```bn-query\nstatus:wip\n```\n",
		"A.md":            "---\nstatus: wip\n---\n",
		"brainnotes.toml": "",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o444); err != nil {
			t.Fatal(err)
		}
	}
	srv := replicaFixture(t, root, state)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/n/home", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `<span class="query-block-count">1 note</span>`) {
		t.Fatalf("replica query block: %d\n%s", rec.Code, rec.Body.String())
	}
}

func noRedirectGet(t *testing.T, url string) *http.Response {
	t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(url) // #nosec G107 -- test server
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp
}

// With home.note set, Home is the landing page and the first link in the
// navigation; Brief keeps its own address and its link moves there.
func TestLanding_HomeWhenConfiguredBriefOtherwise(t *testing.T) {
	ts, _, _ := newPropertyServer(t, filingTestConfigTOML, filingTestNotes())
	resp := noRedirectGet(t, ts.URL+"/")
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/n/home" {
		t.Fatalf("/ = %d %q, want 302 to /n/home", resp.StatusCode, resp.Header.Get("Location"))
	}
	home := getNotePageBody(t, ts.URL+"/n/home")
	if !strings.Contains(home, `<a href="/n/home" data-nav-home aria-keyshortcuts="g h" title="Go to Home (g then h)" aria-current="page">Home</a>`) {
		t.Fatalf("Home page should mark the Home link current:\n%s", home)
	}
	if !strings.Contains(home, `<a href="/brief" aria-keyshortcuts="g b"`) {
		t.Fatal("Brief link should point at /brief once Home is the landing page")
	}
	other := getNotePageBody(t, ts.URL+"/n/loose")
	if !strings.Contains(other, `data-nav-home`) || strings.Contains(other, `title="Go to Home (g then h)" aria-current="page"`) {
		t.Fatal("other notes show the Home link without marking it current")
	}
	if brief := getNotePageBody(t, ts.URL+"/brief"); !strings.Contains(brief, "data-brief-root") {
		t.Fatal("/brief does not serve the Brief")
	}
}

func TestLanding_BriefWhenHomeIsMissing(t *testing.T) {
	files := filingTestNotes()
	delete(files, "Home.md")
	missing, _, _ := newPropertyServer(t, filingTestConfigTOML, files)
	if resp := noRedirectGet(t, missing.URL+"/"); resp.StatusCode != http.StatusOK {
		t.Fatalf("/ with a missing Home = %d, want the Brief", resp.StatusCode)
	}
	if page := getNotePageBody(t, missing.URL+"/"); strings.Contains(page, "data-nav-home") || !strings.Contains(page, `<a href="/" aria-keyshortcuts="g b"`) {
		t.Fatal("without a Home, Brief stays the landing page and there is no Home link")
	}
}
