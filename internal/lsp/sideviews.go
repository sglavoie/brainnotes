package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/sglavoie/brainnotes/internal/cockpit"
	"github.com/sglavoie/brainnotes/internal/mdsection"
	"github.com/sglavoie/brainnotes/internal/pins"
	"github.com/sglavoie/brainnotes/internal/queryblock"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// More bn/* requests for side views: pinned notes, Home's live sections, the
// cockpit queue and backlinks with their lines. Each reads only, from the
// same snapshot every other request reads.

// handlePinned answers bn/pinned: the pinned notes in the browser's order
// (pins.List: ranked first, then unranked, ties on the path).
func (s *Server) handlePinned(context.Context, json.RawMessage) (any, error) {
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	out := []viewNote{}
	for _, e := range pins.List(snap.root, snap.notes) {
		detail := ""
		if e.Kind == pins.Ranked {
			detail = fmt.Sprintf("#%g", e.Rank)
		}
		out = append(out, s.viewNote(e.RelPath, "", detail))
	}
	return out, nil
}

// homeSection is one bn-query block in the Home note, run as the note page
// runs it.
type homeSection struct {
	Title string     `json:"title"`
	Line  int        `json:"line"`
	Error string     `json:"error,omitempty"`
	Total int        `json:"total"`
	Notes []homeNote `json:"notes"`
}

// homeNote is a listed note; Detail is its next step as the note page shows
// it, and Next the property as written, for editing.
type homeNote struct {
	viewNote
	Next string `json:"next,omitempty"`
}

type homeResult struct {
	Active   bool          `json:"active"`
	Message  string        `json:"message,omitempty"`
	Home     *viewNote     `json:"home,omitempty"`
	Inbox    *viewNote     `json:"inbox,omitempty"`
	Sections []homeSection `json:"sections"`
}

// handleHome answers bn/home: the Home note, the capture inbox, and each
// query block in Home as a section listing its matches, titled by its
// `title:` option or else the heading above it.
func (s *Server) handleHome(ctx context.Context, _ json.RawMessage) (any, error) {
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	out := homeResult{Sections: []homeSection{}}
	inboxRel := snap.cfg.Capture.InboxNote
	if _, err := os.Stat(s.ws.abs(inboxRel)); err == nil {
		inbox := s.viewNote(inboxRel, "", "Inbox")
		out.Inbox = &inbox
	}
	ix := snap.filingIndex()
	home := snap.graph.PathsByTitle[ix.HomeKey()]
	if !ix.Active() || home == "" {
		out.Message = "Set [home] note in brainnotes.toml to see Home here."
		return out, nil
	}
	out.Active = true
	h := s.viewNote(snap.relPath(home), "", "Home")
	out.Home = &h
	text, ok := snap.source(home)
	if !ok {
		return out, nil
	}
	out.Sections = s.homeSections(ctx, snap, text)
	return out, nil
}

// homeSections runs each query block in Home's text.
func (s *Server) homeSections(ctx context.Context, snap *snapshot, text string) []homeSection {
	out := []homeSection{}
	bodyStart := noteLayout(text).bodyStart
	headings := mdsection.Headings(text[bodyStart:])
	bodyLine := strings.Count(text[:bodyStart], "\n")
	for _, f := range queryFences(text, bodyStart) {
		spec := queryblock.Parse(text[f.contentStart:f.contentEnd])
		line := strings.Count(text[:f.start], "\n")
		sec := homeSection{Title: spec.Title, Line: line, Notes: []homeNote{}}
		if sec.Title == "" {
			sec.Title = headingAbove(headings, line-bodyLine)
		}
		matched, limit, msg := snap.runQueryBlock(ctx, spec)
		sec.Error, sec.Total = msg, len(matched)
		for _, n := range limitNotes(matched, limit) {
			row := homeNote{viewNote: s.viewNote(snap.relPath(n.Path), n.Title(), queryblock.NextStep(n))}
			if front, err := n.Front(); err == nil {
				row.Next, _ = front.GetString(queryblock.NextProperty)
			}
			sec.Notes = append(sec.Notes, row)
		}
		out = append(out, sec)
	}
	return out
}

// limitNotes cuts a query block's matches to its listing limit.
func limitNotes(notes []*vault.Note, limit int) []*vault.Note {
	if limit > 0 && len(notes) > limit {
		return notes[:limit]
	}
	return notes
}

// headingAbove is the text of the last heading before body line, or a
// placeholder naming the line.
func headingAbove(headings []mdsection.Heading, line int) string {
	title := ""
	for _, h := range headings {
		if h.Line >= line {
			break
		}
		title = h.Text
	}
	if title == "" {
		return fmt.Sprintf("Query on line %d", line+1)
	}
	return title
}

// fixTask is one cockpit task, with the actions bn.cockpitTask takes for it.
type fixTask struct {
	TaskID  string      `json:"taskId"`
	Kind    string      `json:"kind"`
	Summary string      `json:"summary"`
	Notes   []viewNote  `json:"notes"`
	Actions []fixAction `json:"actions"`
}

type fixAction struct {
	Action string `json:"action"`
	Title  string `json:"title"`
}

// handleFixes answers bn/fixes: the Daily Fixes tasks the server reports as
// diagnostics (the rules it does not word itself), highest priority first,
// minus those marked done or snoozed.
func (s *Server) handleFixes(context.Context, json.RawMessage) (any, error) {
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	out := []fixTask{}
	for _, t := range snap.hygiene.all() {
		ft := fixTask{TaskID: t.ID, Kind: cockpit.KindLabel(t.Kind), Summary: t.Summary, Notes: []viewNote{}, Actions: []fixAction{}}
		for _, a := range t.Affected {
			ft.Notes = append(ft.Notes, s.viewNote(a.RelPath, a.Title, a.Location))
		}
		for _, a := range taskActions(t) {
			ft.Actions = append(ft.Actions, fixAction{Action: a.action, Title: a.title})
		}
		out = append(out, ft)
	}
	return out, nil
}

// backlink is one link to a note, with the line it sits on.
type backlink struct {
	viewNote
	Range Range  `json:"range"`
	Line  string `json:"line"`
}

// handleBacklinks answers bn/backlinks {uri}: every link to the note, as
// find references lists them (unsaved edits count), each with its line.
func (s *Server) handleBacklinks(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[struct {
		URI string `json:"uri"`
	}](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.URI)
	if err != nil || c == nil {
		return []backlink{}, err
	}
	out := []backlink{}
	lines := map[string][]string{}
	for _, loc := range c.snap.linksTo(c.key()) {
		path, _ := uriToPath(loc.URI)
		if _, ok := lines[path]; !ok {
			text, _ := c.snap.source(path)
			lines[path] = strings.Split(text, "\n")
		}
		line := ""
		if l := loc.Range.Start.Line; l < len(lines[path]) {
			line = lines[path][l]
		}
		out = append(out, backlink{viewNote: s.viewNote(c.snap.relPath(path), "", ""), Range: loc.Range, Line: line})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Title < out[j].Title })
	return out, nil
}
