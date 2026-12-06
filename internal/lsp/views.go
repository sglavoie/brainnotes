package lsp

import (
	"context"
	"encoding/json"

	"github.com/sglavoie/brainnotes/internal/brief"
	"github.com/sglavoie/brainnotes/internal/filing"
	"github.com/sglavoie/brainnotes/internal/template"
)

// The bn/* requests below feed an editor's side views. They read only: the
// writes they lead to go through workspace/executeCommand.

// viewNote is one note in a side view.
type viewNote struct {
	URI     string `json:"uri"`
	Title   string `json:"title"`
	RelPath string `json:"relPath"`
	Detail  string `json:"detail,omitempty"`
}

func (s *Server) viewNote(rel, title, detail string) viewNote {
	if title == "" {
		title = noteTitle(rel)
	}
	return viewNote{URI: pathToURI(s.ws.abs(rel)), Title: title, RelPath: rel, Detail: detail}
}

type unfiledResult struct {
	// Active is false while the vault has no Home note; Message says why.
	Active       bool       `json:"active"`
	Message      string     `json:"message,omitempty"`
	Home         *viewNote  `json:"home,omitempty"`
	Unfiled      []viewNote `json:"unfiled"`
	Disconnected []viewNote `json:"disconnectedHubs"`
}

// handleUnfiled answers bn/unfiled: the triage queue the browser's /triage
// lists, and the hubs Home does not reach with what connecting each would
// file.
func (s *Server) handleUnfiled(context.Context, json.RawMessage) (any, error) {
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	ix := snap.filingIndex()
	out := unfiledResult{Active: ix.Active(), Unfiled: []viewNote{}, Disconnected: []viewNote{}}
	if !out.Active {
		out.Message = "Set [home] note in brainnotes.toml to track unfiled notes."
		if ix.Diagnostic == filing.DiagnosticMissing {
			out.Message = "The Home note set in brainnotes.toml does not exist, so nothing counts as filed."
		}
		return out, nil
	}
	if home := snap.graph.PathsByTitle[ix.HomeKey()]; home != "" {
		h := s.viewNote(snap.relPath(home), "", "Home")
		out.Home = &h
	}
	for _, n := range ix.UnfiledNotes() {
		out.Unfiled = append(out.Unfiled, s.viewNote(n.RelPath, n.Title, parentDir(n.RelPath)))
	}
	for _, h := range ix.DisconnectedHubs() {
		out.Disconnected = append(out.Disconnected, s.viewNote(h.RelPath, h.Title, plural(h.WouldFile, "note would be filed", "notes would be filed")))
	}
	return out, nil
}

type briefCard struct {
	Slot        string    `json:"slot"`
	Source      viewNote  `json:"source"`
	Candidate   *viewNote `json:"candidate,omitempty"`
	Explanation string    `json:"explanation,omitempty"`
	Excerpt     string    `json:"excerpt,omitempty"`
}

type briefResult struct {
	Date    string      `json:"date"`
	Cards   []briefCard `json:"cards"`
	Message string      `json:"message,omitempty"`
}

// handleBrief answers bn/brief with today's Daily Brief as the browser chose
// it. It never chooses one: choosing records state, and the editor only
// reads. Before the Brief has been opened today it says so.
func (s *Server) handleBrief(context.Context, json.RawMessage) (any, error) {
	now := s.ws.now()
	date := brief.LocalDate(now.Format("2006-01-02"))
	out := briefResult{Date: string(date), Cards: []briefCard{}}
	store := brief.NewFileStateStore(s.ws.root(), brief.WithClock(s.ws.now))
	selection, ok, err := store.ReadDailySelection(date)
	if err != nil {
		out.Message = "The Daily Brief state could not be read: " + err.Error()
		return out, nil
	}
	if !ok {
		out.Message = "Today's Brief has not been chosen yet; open it in the browser (bn serve) to choose it."
		return out, nil
	}
	for _, card := range selection.Cards {
		bc := briefCard{
			Slot:        string(card.Slot),
			Source:      s.viewNote(card.Source.RelPath, card.Source.Title, ""),
			Explanation: card.Explanation, Excerpt: card.Excerpt,
		}
		if card.Candidate != nil {
			cand := s.viewNote(card.Candidate.RelPath, card.Candidate.Title, "")
			bc.Candidate = &cand
		}
		out.Cards = append(out.Cards, bc)
	}
	return out, nil
}

type filingSuggestionsResult struct {
	Note        string              `json:"note"`
	Suggestions []filing.Suggestion `json:"suggestions"`
	Hubs        []filing.HubRef     `json:"hubs"`
	Properties  []string            `json:"properties"`
}

// handleFilingSuggestions answers bn/filingSuggestions {uri} with the hubs
// the browser's triage page would suggest for the note, every hub, and the
// hub properties a filing write may use.
func (s *Server) handleFilingSuggestions(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[textDocumentParams](params)
	if err != nil {
		return nil, err
	}
	path, ok := uriToPath(p.TextDocument.URI)
	if !ok {
		return nil, errorf(codeInvalidParams, "not a file URI: %s", p.TextDocument.URI)
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	rel := snap.relPath(s.ws.canonical(path))
	suggestions, err := s.filingSuggestions(snap, rel)
	if err != nil {
		return nil, err
	}
	ix := snap.filingIndex()
	return filingSuggestionsResult{Note: rel, Suggestions: suggestions, Hubs: ix.Hubs(), Properties: filing.Properties(snap.cfg)}, nil
}

func (s *Server) filingSuggestions(snap *snapshot, rel string) ([]filing.Suggestion, error) {
	ix := snap.filingIndex()
	if !ix.Active() {
		return []filing.Suggestion{}, nil
	}
	corpus := s.ws.relatedCorpus()
	if corpus.err != nil {
		return nil, corpus.err
	}
	return filing.Suggest(corpus.ranker, corpus.documents, ix, snap.cfg, rel)
}

// handleTemplates answers bn/templates with the names `bn new` accepts.
func (s *Server) handleTemplates(context.Context, json.RawMessage) (any, error) {
	names, err := template.List(s.ws.cfg)
	if err != nil {
		return nil, err
	}
	if names == nil {
		names = []string{}
	}
	return map[string]any{"templates": names}, nil
}
