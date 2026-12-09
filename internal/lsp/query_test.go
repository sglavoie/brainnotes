package lsp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/sglavoie/brainnotes/internal/web"
)

func requestQuery(t *testing.T, c *testClient, params queryParams) queryResult {
	t.Helper()
	var out queryResult
	if err := c.request("bn/query", params, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestQuerySnapshotAndGraph(t *testing.T) {
	c := newTestClient(t, nil)
	c.open("Beta.md", "---\nstatus: draft\ntags: [edited]\n---\n[[Hub]]\n")
	got := requestQuery(t, c, queryParams{Expr: "tag:edited and links-to:[[Hub]]"})
	want := []queryMatch{{URI: c.uri("Beta.md"), Title: "Beta", RelPath: "Beta.md"}}
	if !got.Valid || !slices.Equal(got.Matches, want) {
		t.Fatalf("query = %#v", got)
	}
	counts := facetValues(got)
	for _, field := range []string{"orphan", "dead-end", "broken-links"} {
		if !slices.Equal(counts[field], []query.FacetOption{{Value: "true", Count: 0}}) {
			t.Errorf("%s = %v, want 0 using Alpha → Beta → Hub", field, counts[field])
		}
	}
}

func TestQueryLinksDisambiguateTitles(t *testing.T) {
	c := newTestClientWith(t, clientOptions{files: map[string]string{
		"A/Review.md": "---\ntags: [alpha]\n---\n", "B/Review.md": "# Review\n",
	}})
	got := requestQuery(t, c, queryParams{Expr: "tag:alpha"})
	want := []queryMatch{{URI: c.uri("A/Review.md"), Title: "Review", RelPath: "A/Review.md", LinkTarget: "A/Review"}}
	if !slices.Equal(got.Matches, want) {
		t.Fatalf("copy link for one of two reviews: got %#v, want %#v", got.Matches, want)
	}
}

func TestQueryInvalid(t *testing.T) {
	c := newTestClient(t, nil)
	got := requestQuery(t, c, queryParams{Expr: `tag:"🌱" or unknown:1`})
	want := queryResult{
		Error:   &queryError{Message: `unknown field "unknown"`, Column: 12, Start: 12, End: 19},
		Matches: []queryMatch{}, Facets: []queryFacet{},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("invalid query = %+v, error = %+v, want %+v", got, got.Error, want)
	}
	trailing := requestQuery(t, c, queryParams{Expr: "tag:x or"})
	if trailing.Valid || trailing.Error == nil || trailing.Error.Message == "" {
		t.Fatalf("unfinished query = %+v", trailing)
	}
}

func TestQueryMatchLimit(t *testing.T) {
	files := map[string]string{}
	for i := range 501 {
		files[fmt.Sprintf("%03d.md", i)] = "---\ntags: [same]\n---\n"
	}
	c := newTestClientWith(t, clientOptions{files: files})
	for _, tc := range []struct {
		limit, want int
		all         bool
	}{{1, 1, false}, {0, 500, false}, {800, 500, false}, {0, 501, true}, {2, 2, true}} {
		got := requestQuery(t, c, queryParams{Expr: "tag:same", Limit: tc.limit, All: tc.all})
		tags := facetValues(got)["tag"]
		if !got.Valid || len(got.Matches) != tc.want || !slices.Equal(tags, []query.FacetOption{{Value: "same", Count: tc.want}}) {
			t.Fatalf("limit %d: %d matches, tags %v", tc.limit, len(got.Matches), tags)
		}
		if got.Matches[tc.want-1].Title != fmt.Sprintf("%03d", tc.want-1) {
			t.Fatalf("limit %d: last match %+v", tc.limit, got.Matches[tc.want-1])
		}
	}
}

func facetValues(result queryResult) map[string][]query.FacetOption {
	out := map[string][]query.FacetOption{}
	for _, group := range result.Facets {
		out[group.Field] = group.Values
	}
	return out
}

func TestQueryWebFacetParity(t *testing.T) {
	c := newTestClientWith(t, clientOptions{files: map[string]string{
		"Work/A.md": "---\ntags: [foo, FOO]\ncategories: \"[[Library/Books.md#Now|Alias]]\"\nstatus: draft\nkind: Note\n---\n[[B]] [[Missing]]\n",
		"B.md":      "---\ntags: [Foo]\n---\nBody\n",
	}})
	cfg, err := config.Load(config.LoadOptions{VaultFlag: c.vault.Root})
	if err != nil {
		t.Fatal(err)
	}
	v, err := vault.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := web.NewServer(cfg, v, web.Options{})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/facets", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/facets returned %d: %s", rec.Code, rec.Body)
	}
	var httpCounts query.Facets
	if err := json.Unmarshal(rec.Body.Bytes(), &httpCounts); err != nil {
		t.Fatal(err)
	}
	want := map[string][]query.FacetOption{
		"tag": httpCounts.Tags, "category": httpCounts.Categories, "status": httpCounts.Status,
		"type": httpCounts.Types, "folder": httpCounts.Folders, "has": httpCounts.Properties,
	}
	fields := map[string]string{"broken": "broken-links", "dead_end": "dead-end", "orphan": "orphan"}
	for _, issue := range httpCounts.Issues {
		want[fields[issue.Param]] = []query.FacetOption{{Value: "true", Count: issue.Count}}
	}
	got := requestQuery(t, c, queryParams{})
	if !got.Valid || !reflect.DeepEqual(facetValues(got), want) {
		t.Fatalf("bn/query facets = %+v, HTTP facets = %+v", got.Facets, httpCounts)
	}
}

func TestQueryCompletions(t *testing.T) {
	c := newTestClient(t, nil)
	c.open("Beta.md", "---\ntags: [alpha]\n---\n")
	for _, tc := range []struct {
		expr   string
		offset int
		span   querySpan
		item   queryCompletionItem
	}{
		{`tag:"🌱" or tag:al and status:draft`, 18, querySpan{16, 18}, queryCompletionItem{"alpha", "alpha"}},
		{"sta", 3, querySpan{0, 3}, queryCompletionItem{"status", "status:"}},
		{`tag:"al`, 7, querySpan{4, 7}, queryCompletionItem{"alpha", `"alpha"`}},
		{"near:[[Café", 11, querySpan{5, 11}, queryCompletionItem{"Café ☕", "[[Café ☕]]"}},
	} {
		var got queryCompletionResult
		if err := c.request("bn/queryCompletions", queryCompletionParams{tc.expr, tc.offset}, &got); err != nil {
			t.Fatal(err)
		}
		if got.Replace != tc.span || !slices.Contains(got.Items, tc.item) {
			t.Errorf("complete %q at %d = %+v, want %+v in %+v", tc.expr, tc.offset, got, tc.item, tc.span)
		}
	}
}
