package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sglavoie/brainnotes/internal/filing"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// Client-side commands the code lenses name. They are not in the server's
// executeCommandProvider list: the client implements them (the VS Code
// extension does), because each opens an editor view rather than writing.
const (
	clientShowBacklinks = "brainnotes.showBacklinks"
	clientShowRelated   = "brainnotes.showRelated"
	clientFileNote      = "brainnotes.fileNote"
)

// lensRelatedTitles is how many related titles the related lens names.
const lensRelatedTitles = 3

// codeLenses puts a summary above the note: its backlink count, its closest
// related notes, and where it sits relative to Home.
func (s *Server) codeLenses(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[textDocumentParams](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil || c == nil {
		return nil, err
	}
	n := c.snap.note(c.path)
	if n == nil {
		return []codeLens{}, nil
	}
	out := []codeLens{c.backlinkLens()}
	if lens, ok := s.relatedLens(c); ok {
		out = append(out, lens)
	}
	if lens, ok := c.filingLens(n); ok {
		out = append(out, lens)
	}
	return out, nil
}

func (c *docContext) lensRange() Range { return c.li.lineRange(0) }

func (c *docContext) backlinkLens() codeLens {
	locs := c.snap.linksTo(c.key())
	title := plural(len(locs), "backlink", "backlinks")
	return codeLens{Range: c.lensRange(), Command: &command{
		Title: title, Command: clientShowBacklinks,
		Arguments: []any{c.doc.uri, Position{}, locs},
	}}
}

func (s *Server) relatedLens(c *docContext) (codeLens, bool) {
	related, err := s.relatedTo(c.path)
	if err != nil || len(related) == 0 {
		return codeLens{}, false
	}
	titles := make([]string, 0, lensRelatedTitles)
	for _, r := range related[:min(len(related), lensRelatedTitles)] {
		titles = append(titles, r.Title)
	}
	return codeLens{Range: c.lensRange(), Command: &command{
		Title: "Related: " + strings.Join(titles, " · "), Command: clientShowRelated,
		Arguments: []any{c.doc.uri},
	}}, true
}

// filingLens says whether the note is Home, a hub, filed (and through which
// hubs) or unfiled, offering to file an unfiled note. It is absent while the
// vault has no Home, and for notes triage leaves out.
func (c *docContext) filingLens(n *vault.Note) (codeLens, bool) {
	ix := c.snap.filingIndex()
	if !ix.Active() {
		return codeLens{}, false
	}
	rel := c.snap.relPath(c.path)
	title, cmd := filingStatus(ix, n, rel)
	if title == "" {
		return codeLens{}, false
	}
	lens := codeLens{Range: c.lensRange(), Command: &command{Title: title}}
	if cmd != "" {
		lens.Command.Command, lens.Command.Arguments = cmd, []any{c.doc.uri}
	}
	return lens, true
}

func filingStatus(ix *filing.Index, n *vault.Note, rel string) (string, string) {
	switch {
	case ix.IsHome(n):
		return "Home", ""
	case ix.IsHub(n):
		if hubConnected(ix, rel) {
			return "Hub · reached from Home", ""
		}
		return "Hub · not reached from Home", ""
	case ix.Unfiled(n):
		return "Unfiled · file under a hub…", clientFileNote
	case ix.Filed(n):
		hubs := ix.ConnectedHubsAround(rel)
		if len(hubs) == 0 {
			return "Filed", ""
		}
		names := make([]string, 0, len(hubs))
		for _, h := range hubs {
			names = append(names, noteTitle(h))
		}
		return "Filed via " + strings.Join(names, ", "), ""
	}
	return "", ""
}

func hubConnected(ix *filing.Index, rel string) bool {
	for _, h := range ix.Hubs() {
		if h.RelPath == rel {
			return h.Connected
		}
	}
	return false
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
