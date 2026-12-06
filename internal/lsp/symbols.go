package lsp

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"unicode"

	"github.com/sglavoie/brainnotes/internal/mdsection"
	"github.com/sglavoie/brainnotes/internal/textnorm"
	"golang.org/x/text/unicode/norm"
)

// maxWorkspaceSymbols bounds one workspace/symbol answer.
const maxWorkspaceSymbols = 200

// foldTitle is the spelling titles are compared in: NFC, then full case
// folding, the comparison the graph's own title resolution makes.
func foldTitle(s string) string { return textnorm.Fold(textnorm.NFC(strings.TrimSpace(s))) }

// searchKey is the spelling workspace symbols search in: folded, and with
// accents removed, so "cafe" finds "Café".
func searchKey(s string) string {
	decomposed := norm.NFD.String(foldTitle(s))
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, decomposed)
}

// matchRank scores how well query matches name, lower being better, and
// reports false for no match: the whole name, a prefix, the start of a word,
// a substring, then the query's letters in order.
func matchRank(query, name string) (int, bool) {
	switch {
	case query == "":
		return 4, true
	case name == query:
		return 0, true
	case strings.HasPrefix(name, query):
		return 1, true
	case wordPrefix(name, query):
		return 2, true
	case strings.Contains(name, query):
		return 3, true
	case subsequence(query, name):
		return 5, true
	}
	return 0, false
}

func wordPrefix(name, query string) bool {
	for i, r := range name {
		if i > 0 && !unicode.IsLetter(r) && !unicode.IsDigit(r) && strings.HasPrefix(name[i+len(string(r)):], query) {
			return true
		}
	}
	return false
}

func subsequence(query, name string) bool {
	rest := []rune(query)
	for _, r := range name {
		if len(rest) == 0 {
			break
		}
		if r == rest[0] {
			rest = rest[1:]
		}
	}
	return len(rest) == 0
}

type rankedSymbol struct {
	rank    int
	heading bool
	sym     symbolInformation
}

// workspaceSymbols searches note titles and headings across the vault. A
// note ranks ahead of a heading that matches as well, so typing a title
// lands on the note.
func (s *Server) workspaceSymbols(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[workspaceSymbolParams](params)
	if err != nil {
		return nil, err
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	query := searchKey(p.Query)
	var ranked []rankedSymbol
	for _, n := range snap.notes {
		title := n.Title()
		if rank, ok := matchRank(query, searchKey(title)); ok {
			ranked = append(ranked, rankedSymbol{rank: rank, sym: symbolInformation{
				Name: title, Kind: symbolKindFile, ContainerName: parentDir(snap.relPath(n.Path)),
				Location: Location{URI: pathToURI(n.Path), Range: pointRange(0)},
			}})
		}
		if query != "" {
			ranked = append(ranked, snap.headingSymbols(n.Path, title, query)...)
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := ranked[i], ranked[j]
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		if a.heading != b.heading {
			return !a.heading
		}
		return foldTitle(a.sym.Name) < foldTitle(b.sym.Name)
	})
	out := make([]symbolInformation, 0, min(len(ranked), maxWorkspaceSymbols))
	for _, r := range ranked[:min(len(ranked), maxWorkspaceSymbols)] {
		out = append(out, r.sym)
	}
	return out, nil
}

func (s *snapshot) headingSymbols(path, title, query string) []rankedSymbol {
	text, ok := s.source(path)
	if !ok {
		return nil
	}
	lay := noteLayout(text)
	base := strings.Count(text[:lay.bodyStart], "\n")
	var out []rankedSymbol
	for _, h := range mdsection.Headings(text[lay.bodyStart:]) {
		if rank, ok := matchRank(query, searchKey(h.Text)); ok {
			out = append(out, rankedSymbol{rank: rank, heading: true, sym: symbolInformation{
				Name: h.Text, Kind: symbolKindString, ContainerName: title,
				Location: Location{URI: pathToURI(path), Range: pointRange(base + h.Line)},
			}})
		}
	}
	return out
}
