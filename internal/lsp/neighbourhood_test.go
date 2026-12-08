package lsp

import (
	"reflect"
	"testing"
)

func TestNeighbourhoodReachesTwoLinksOut(t *testing.T) {
	files := filingFiles()
	files["Far.md"] = "Links to [[Filed]].\n"
	files["Farther.md"] = "Links to [[Far]].\n"
	c := newTestClientWith(t, clientOptions{config: filingConfig, files: files})
	var got neighbourhoodResult
	if err := c.request("bn/neighbourhood", map[string]any{"uri": c.uri("Projects.md")}, &got); err != nil {
		t.Fatalf("bn/neighbourhood: %v", err)
	}
	nodes := map[string]string{}
	id := map[string]string{}
	for _, n := range got.Nodes {
		nodes[n.Title] = n.Role + "@" + string(rune('0'+n.Distance))
		id[n.Title] = n.ID
	}
	// Farther is three links out, so it is not drawn.
	want := map[string]string{"Projects": "hub@0", "Home": "Home@1", "Filed": "filed@1", "Far": "unfiled@2"}
	if !reflect.DeepEqual(nodes, want) {
		t.Fatalf("nodes = %v, want %v", nodes, want)
	}
	edges := map[graphEdge]bool{}
	for _, e := range got.Edges {
		edges[e] = true
	}
	if !edges[graphEdge{From: id["Far"], To: id["Filed"]}] || !edges[graphEdge{From: id["Home"], To: id["Projects"]}] {
		t.Fatalf("edges = %+v, want Far → Filed and Home → Projects", got.Edges)
	}
}
