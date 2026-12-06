package lsp

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/sglavoie/brainnotes/internal/filing"
)

// Call hierarchy, repurposed as the hub hierarchy: a note's incoming calls
// are the notes linking to it and its outgoing calls the notes it links to.
// Home and hubs sort first and say what they are, so expanding incoming
// links from any note walks up toward Home the way filing does.

func (s *Server) prepareCallHierarchy(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[textDocumentPositionParams](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil || c == nil {
		return nil, err
	}
	path := c.path
	if dl, ok := linkAt(c.links(), c.li.offset(p.Position)); ok {
		paths := c.snap.resolve(dl.link)
		if len(paths) != 1 {
			return nil, nil
		}
		path = paths[0]
	}
	if c.snap.note(path) == nil {
		return nil, nil
	}
	return []callHierarchyItem{c.snap.hierarchyItem(path)}, nil
}

// hierarchyItem describes one note, its role in filing as the detail.
func (s *snapshot) hierarchyItem(path string) callHierarchyItem {
	r := pointRange(0)
	return callHierarchyItem{
		Name: noteTitle(path), Kind: symbolKindFile, Detail: s.filingRole(path),
		URI: pathToURI(path), Range: r, SelectionRange: r, Data: path,
	}
}

// filingRole is "Home", "hub", "filed" or "unfiled" while the vault has a
// Home, and the note's folder otherwise.
func (s *snapshot) filingRole(path string) string {
	n := s.note(path)
	ix := s.filingIndex()
	if n == nil || !ix.Active() {
		return parentDir(s.relPath(path))
	}
	switch {
	case ix.IsHome(n):
		return "Home"
	case ix.IsHub(n):
		return "hub"
	case ix.Filed(n):
		return "filed"
	case ix.Unfiled(n):
		return "unfiled"
	}
	return parentDir(s.relPath(path))
}

// roleOrder sorts Home first, then hubs, then everything else.
func roleOrder(ix *filing.Index, s *snapshot, path string) int {
	n := s.note(path)
	switch {
	case ix.IsHome(n):
		return 0
	case ix.IsHub(n):
		return 1
	}
	return 2
}

func (s *Server) itemPath(params json.RawMessage) (*snapshot, string, error) {
	p, err := decode[callHierarchyParams](params)
	if err != nil {
		return nil, "", err
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, "", err
	}
	path := p.Item.Data
	if path == "" {
		path, _ = uriToPath(p.Item.URI)
		path = s.ws.canonical(path)
	}
	if snap.note(path) == nil {
		return nil, "", nil
	}
	return snap, path, nil
}

func (s *Server) incomingCalls(_ context.Context, params json.RawMessage) (any, error) {
	snap, path, err := s.itemPath(params)
	if err != nil || snap == nil {
		return nil, err
	}
	key := snap.graph.KeyForNote(snap.note(path))
	byFile := map[string][]Range{}
	for _, loc := range snap.linksTo(key) {
		from, _ := uriToPath(loc.URI)
		byFile[from] = append(byFile[from], loc.Range)
	}
	out := []callHierarchyIncomingCall{}
	for _, from := range snap.sortByRole(keysOf(byFile)) {
		out = append(out, callHierarchyIncomingCall{From: snap.hierarchyItem(from), FromRanges: byFile[from]})
	}
	return out, nil
}

func (s *Server) outgoingCalls(_ context.Context, params json.RawMessage) (any, error) {
	snap, path, err := s.itemPath(params)
	if err != nil || snap == nil {
		return nil, err
	}
	text, ok := snap.source(path)
	if !ok {
		return nil, nil
	}
	li := newLineIndex(text)
	byTarget := map[string][]Range{}
	for _, dl := range parseDocLinks(text) {
		if targets := snap.resolve(dl.link); len(targets) == 1 && targets[0] != path {
			byTarget[targets[0]] = append(byTarget[targets[0]], li.rangeOf(dl.start, dl.end))
		}
	}
	out := []callHierarchyOutgoingCall{}
	for _, to := range snap.sortByRole(keysOf(byTarget)) {
		out = append(out, callHierarchyOutgoingCall{To: snap.hierarchyItem(to), FromRanges: byTarget[to]})
	}
	return out, nil
}

func (s *snapshot) sortByRole(paths []string) []string {
	ix := s.filingIndex()
	sort.SliceStable(paths, func(i, j int) bool {
		ri, rj := roleOrder(ix, s, paths[i]), roleOrder(ix, s, paths[j])
		if ri != rj {
			return ri < rj
		}
		return foldTitle(noteTitle(paths[i])) < foldTitle(noteTitle(paths[j]))
	})
	return paths
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
