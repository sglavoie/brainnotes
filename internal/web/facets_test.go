package web

import (
	"io"
	"net/http"
	"slices"
	"testing"

	"github.com/sglavoie/brainnotes/internal/query"
)

func TestBuildFacetsResponseFlattensValuesAndDeduplicatesPerNote(t *testing.T) {
	v, snapshot, _ := newFilterTestSnapshot(t, map[string]string{
		"A.md": "---\ntags:\n  - Foo\n  - foo\n  - 2026\n  - true\n  - 3.0\n  - nested: skipped\ncategories:\n  - \"[[Library/Books.md#Now|Alias]]\"\n  - Books\nstatus: Reading\ntype: Note\nkind: Project\n---\nBody\n",
		"B.md": "---\ntags: [foo, bar]\ncategories: \"[[Books]]\"\nstatus: reading\nkind: Project\n---\nBody\n",
	})

	facets, err := query.CountFacets(v.Root, snapshot.notes, snapshot.graph)
	if err != nil {
		t.Fatalf("CountFacets: %v", err)
	}

	tagCounts := optionCounts(facets.Tags)
	for value, want := range map[string]int{
		"Foo":  2,
		"2026": 1,
		"3.0":  1,
		"bar":  1,
		"true": 1,
	} {
		if got := tagCounts[value]; got != want {
			t.Fatalf("tag %q count = %d, want %d; all tags=%#v", value, got, want, facets.Tags)
		}
	}
	if _, ok := tagCounts["map[nested:skipped]"]; ok {
		t.Fatalf("map-typed list item should not be counted as a tag: %#v", facets.Tags)
	}

	if got := optionCounts(facets.Categories)["Books"]; got != 2 {
		t.Fatalf("Books category count = %d, want 2; categories=%#v", got, facets.Categories)
	}
	if got := optionCounts(facets.Status)["Reading"]; got != 2 {
		t.Fatalf("Reading status count = %d, want 2; status=%#v", got, facets.Status)
	}

	typeCounts := optionCounts(facets.Types)
	if got := typeCounts["Project"]; got != 2 {
		t.Fatalf("Project type count = %d, want 2; types=%#v", got, facets.Types)
	}
	if got := typeCounts["Note"]; got != 1 {
		t.Fatalf("Note type count = %d, want 1; types=%#v", got, facets.Types)
	}
}

func TestBuildFacetsResponseNormalizesTagWikilinkTargets(t *testing.T) {
	v, snapshot, _ := newFilterTestSnapshot(t, map[string]string{
		"A.md": "---\ntags: [[Library/Podcasts.md#Current|Shows]]\n---\nBody\n",
		"B.md": "---\ntags:\n  - Podcasts\n---\nBody\n",
	})

	facets, err := query.CountFacets(v.Root, snapshot.notes, snapshot.graph)
	if err != nil {
		t.Fatalf("CountFacets: %v", err)
	}
	if got := optionCounts(facets.Tags)["Podcasts"]; got != 2 {
		t.Fatalf("Podcasts tag count = %d, want 2; tags=%#v", got, facets.Tags)
	}
	for _, unwanted := range []string{"[[Library/Podcasts.md#Current|Shows]]", "Shows", "Current"} {
		if _, ok := optionCounts(facets.Tags)[unwanted]; ok {
			t.Fatalf("tag facets exposed %q instead of target title: %#v", unwanted, facets.Tags)
		}
	}
}

func TestBuildFacetsResponseFoldersAndIssues(t *testing.T) {
	v, snapshot, _ := newFilterTestSnapshot(t, map[string]string{
		"Work/Source.md":     "---\ntitle: Source\n---\n[[Target]] [[Exempt]] [[Missing]]\n",
		"Work/Sub/Target.md": "---\ntitle: Target\n---\nNo links.\n",
		"Isolated.md":        "---\ntitle: Isolated\n---\nNo links.\n",
		"Exempt.md":          "---\ntitle: Exempt\ndead_end: false\n---\nNo links.\n",
	})

	facets, err := query.CountFacets(v.Root, snapshot.notes, snapshot.graph)
	if err != nil {
		t.Fatalf("CountFacets: %v", err)
	}

	folderCounts := optionCounts(facets.Folders)
	if got := folderCounts["Work"]; got != 2 {
		t.Fatalf("Work folder count = %d, want 2; folders=%#v", got, facets.Folders)
	}
	if got := folderCounts["Work/Sub"]; got != 1 {
		t.Fatalf("Work/Sub folder count = %d, want 1; folders=%#v", got, facets.Folders)
	}
	if _, ok := folderCounts[""]; ok {
		t.Fatalf("root folder should not be emitted as a selectable option: %#v", facets.Folders)
	}

	issues := issueCounts(facets.Issues)
	if got := issues["broken"]; got != 1 {
		t.Fatalf("broken issue count = %d, want 1; issues=%#v", got, facets.Issues)
	}
	if got := issues["orphan"]; got != 2 {
		t.Fatalf("orphan issue count = %d, want 2; issues=%#v", got, facets.Issues)
	}
	if got := issues["dead_end"]; got != 2 {
		t.Fatalf("dead_end issue count = %d, want 2 (excluding Exempt); issues=%#v", got, facets.Issues)
	}
}

func TestBuildFacetsResponsePropertyOrdering(t *testing.T) {
	v, snapshot, _ := newFilterTestSnapshot(t, map[string]string{
		"A.md": "---\nstatus: active\ntags: [a]\nalpha: 1\n---\nBody\n",
		"B.md": "---\nstatus: done\nbeta: 1\n---\nBody\n",
		"C.md": "---\ngamma: 1\n---\nBody\n",
	})

	facets, err := query.CountFacets(v.Root, snapshot.notes, snapshot.graph)
	if err != nil {
		t.Fatalf("CountFacets: %v", err)
	}

	got := optionValues(facets.Properties)
	want := []string{"status", "alpha", "beta", "gamma", "tags"}
	if !slices.Equal(got, want) {
		t.Fatalf("property ordering = %#v, want %#v; properties=%#v", got, want, facets.Properties)
	}
}

func TestServerFacetsAPI(t *testing.T) {
	ts, _ := newHTTPServerForFiles(t, map[string][]byte{
		"Work/A.md": []byte("---\ntags: [foo, foo]\ncategories: Books\nstatus: draft\nkind: Note\n---\n[[B]] [[Missing]]\n"),
		"B.md":      []byte("---\ntags: [Foo]\n---\nBody\n"),
	})

	resp, err := http.Get(ts.URL + "/api/facets") // #nosec G107 -- test-only local URL
	if err != nil {
		t.Fatalf("GET /api/facets: %v", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%q", resp.StatusCode, http.StatusOK, string(body))
	}
	if got, want := resp.Header.Get("Content-Type"), "application/json; charset=utf-8"; got != want {
		t.Fatalf("content type = %q, want %q", got, want)
	}

	const golden = `{"tags":[{"value":"Foo","count":2}],"categories":[{"value":"Books","count":1}],"status":[{"value":"draft","count":1}],"types":[{"value":"Note","count":1}],"folders":[{"value":"Work","count":1}],"properties":[{"value":"tags","count":2},{"value":"categories","count":1},{"value":"kind","count":1},{"value":"status","count":1}],"issues":[{"param":"broken","value":"1","label":"Broken links","count":1},{"param":"dead_end","value":"1","label":"Dead ends","count":1},{"param":"orphan","value":"1","label":"Orphans","count":1}]}` + "\n"
	if string(body) != golden {
		t.Fatalf("facets body = %q, want %q", body, golden)
	}

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/facets", nil)
	if err != nil {
		t.Fatalf("new POST request: %v", err)
	}
	postResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /api/facets: %v", err)
	}
	defer postResp.Body.Close()
	if postResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want %d", postResp.StatusCode, http.StatusMethodNotAllowed)
	}
	if got := postResp.Header.Get("Allow"); got != http.MethodGet {
		t.Fatalf("POST Allow header = %q, want %q", got, http.MethodGet)
	}
}

func optionCounts(options []query.FacetOption) map[string]int {
	counts := make(map[string]int, len(options))
	for _, option := range options {
		counts[option.Value] = option.Count
	}
	return counts
}

func issueCounts(options []query.FacetIssueOption) map[string]int {
	counts := make(map[string]int, len(options))
	for _, option := range options {
		counts[option.Param] = option.Count
	}
	return counts
}

func optionValues(options []query.FacetOption) []string {
	values := make([]string, 0, len(options))
	for _, option := range options {
		values = append(values, option.Value)
	}
	return values
}
