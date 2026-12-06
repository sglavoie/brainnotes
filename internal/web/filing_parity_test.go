package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"testing"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/vaultfixture"
)

func filingFixtureServer(t *testing.T) string {
	t.Helper()
	files := map[string][]byte{}
	for rel, body := range vaultfixture.FilingFiles() {
		files[rel] = []byte(body)
	}
	ts, _ := newHTTPServerForFilesWithOptions(t, files, func(cfg *config.Config) {
		cfg.Home.Note = "Home.md"
		cfg.Home.HubProperties = []string{"categories", "area"}
		cfg.Home.TriageExclude = []string{"Archive", "Trash", "Templates", "Threads"}
		cfg.Cockpit.HubTypeValues = []string{"hub"}
	}, Options{})
	return ts.URL
}

// TestFiledFalse_LibraryAndGraphAgree is the web two thirds of the filing
// parity test: /api/search (Library) and /api/graph.json select the same
// triage queue as `bn find -q filed:false`.
func TestFiledFalse_LibraryAndGraphAgree(t *testing.T) {
	base := filingFixtureServer(t)

	resp, err := http.Get(base + "/api/search?" + url.Values{"expr": {"filed:false"}}.Encode()) // #nosec G107 -- test server
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("search status = %d", resp.StatusCode)
	}
	var search []searchResult
	if err := json.NewDecoder(resp.Body).Decode(&search); err != nil {
		t.Fatalf("decode: %v", err)
	}
	library := searchTitles(search)
	sort.Strings(library)
	if !slices.Equal(library, vaultfixture.FilingUnfiled) {
		t.Fatalf("library filed:false = %v, want %v", library, vaultfixture.FilingUnfiled)
	}

	payload, _, _ := fetchGraphJSON(t, base+"/api/graph.json?"+url.Values{"expr": {"filed:false"}}.Encode())
	var graph []string
	for _, node := range payload.Nodes {
		graph = append(graph, node.Data.Title)
	}
	sort.Strings(graph)
	if !slices.Equal(graph, vaultfixture.FilingUnfiled) {
		t.Fatalf("graph filed:false = %v, want %v", graph, vaultfixture.FilingUnfiled)
	}
}

// TestGraphJSON_MarksHome flags exactly the configured Home node.
func TestGraphJSON_MarksHome(t *testing.T) {
	payload, _, _ := fetchGraphJSON(t, filingFixtureServer(t)+"/api/graph.json")
	var homes []string
	for _, node := range payload.Nodes {
		if node.Data.Home {
			homes = append(homes, node.Data.Title)
		}
	}
	if len(homes) != 1 || homes[0] != "Home" {
		t.Fatalf("home nodes = %v, want [Home]", homes)
	}
}
