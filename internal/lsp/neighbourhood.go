package lsp

import (
	"context"
	"encoding/json"
	"sort"
)

// bn/neighbourhood answers a note's local graph: the notes within depth links
// of it, either direction, and the links among them, each note labelled with
// its filing role as the hub hierarchy labels it. Its data is the graph every
// other request reads, so an editor can draw it any way it likes.

const (
	neighbourhoodDepth = 2
	// neighbourhoodMaxNodes keeps a hub's second ring drawable; the closest
	// notes are kept, so the cut falls on the outer ring.
	neighbourhoodMaxNodes = 150
)

type graphNode struct {
	ID       string `json:"id"`
	URI      string `json:"uri"`
	Title    string `json:"title"`
	RelPath  string `json:"relPath"`
	Role     string `json:"role"`
	Distance int    `json:"distance"`
}

type graphEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type neighbourhoodResult struct {
	Center    string      `json:"center"`
	Nodes     []graphNode `json:"nodes"`
	Edges     []graphEdge `json:"edges"`
	Truncated bool        `json:"truncated"`
}

func (s *Server) handleNeighbourhood(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[struct {
		URI   string `json:"uri"`
		Depth int    `json:"depth"`
	}](params)
	if err != nil {
		return nil, err
	}
	out := neighbourhoodResult{Nodes: []graphNode{}, Edges: []graphEdge{}}
	c, err := s.previewContext(p.URI)
	if err != nil || c == nil {
		return out, err
	}
	center := c.key()
	if center == "" {
		return out, nil
	}
	depth := p.Depth
	if depth <= 0 || depth > neighbourhoodDepth {
		depth = neighbourhoodDepth
	}
	distance, truncated := c.snap.ringsAround(center, depth)
	out = c.snap.graphOf(distance)
	out.Center, out.Truncated = center, truncated
	return out, nil
}

// ringsAround is each note's distance from center, breadth first to depth,
// and whether the node limit cut the outer ring.
func (s *snapshot) ringsAround(center string, depth int) (map[string]int, bool) {
	distance := map[string]int{center: 0}
	ring := []string{center}
	for d := 1; d <= depth && len(ring) > 0; d++ {
		var next []string
		for _, key := range ring {
			for _, n := range s.neighbours(key) {
				if _, seen := distance[n]; seen {
					continue
				}
				if len(distance) >= neighbourhoodMaxNodes {
					return distance, true
				}
				distance[n] = d
				next = append(next, n)
			}
		}
		ring = next
	}
	return distance, false
}

// graphOf lists the notes and the links among them, nearest notes first.
func (s *snapshot) graphOf(distance map[string]int) neighbourhoodResult {
	out := neighbourhoodResult{Nodes: []graphNode{}, Edges: []graphEdge{}}
	for key, d := range distance {
		path := s.graph.PathsByTitle[key]
		out.Nodes = append(out.Nodes, graphNode{
			ID: key, URI: pathToURI(path), Title: s.title(key), RelPath: s.relPath(path),
			Role: s.filingRole(path), Distance: d,
		})
		for _, to := range s.graph.Forward[key] {
			if _, ok := distance[to]; ok && to != key {
				out.Edges = append(out.Edges, graphEdge{From: key, To: to})
			}
		}
	}
	sort.Slice(out.Nodes, func(i, j int) bool {
		a, b := out.Nodes[i], out.Nodes[j]
		return a.Distance < b.Distance || a.Distance == b.Distance && a.ID < b.ID
	})
	sort.Slice(out.Edges, func(i, j int) bool {
		a, b := out.Edges[i], out.Edges[j]
		return a.From < b.From || a.From == b.From && a.To < b.To
	})
	return out
}

// neighbours are the notes key links to and the notes linking to it, sorted
// so a cut at the node limit is the same on every run.
func (s *snapshot) neighbours(key string) []string {
	set := map[string]bool{}
	for _, to := range s.graph.Forward[key] {
		if _, ok := s.graph.PathsByTitle[to]; ok {
			set[to] = true
		}
	}
	for _, from := range s.graph.Backward[key] {
		if n := s.note(from); n != nil {
			set[s.graph.KeyForNote(n)] = true
		}
	}
	delete(set, key)
	delete(set, "")
	return keysOf(set)
}
