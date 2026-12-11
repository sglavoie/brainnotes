package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/sglavoie/brainnotes/internal/brief"
	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/recall"
)

const (
	commandBriefOpen    = "bn.briefOpen"
	commandBriefAnother = "bn.briefAnother"
)

type briefCard struct {
	ID          string    `json:"id"`
	Slot        string    `json:"slot"`
	Source      viewNote  `json:"source"`
	Candidate   *viewNote `json:"candidate,omitempty"`
	Explanation string    `json:"explanation,omitempty"`
	Excerpt     string    `json:"excerpt,omitempty"`
	// Reasons and Relationship answer "Why this note?" as the browser does.
	Reasons      []string `json:"reasons,omitempty"`
	Relationship string   `json:"relationship,omitempty"`
	Bridge       string   `json:"bridge,omitempty"`
	// Open is the note the card opens, at the excerpt's line when it is found
	// there: Continue resumes at the passage the card quotes.
	Open Location `json:"open"`
	// Pair is a Connect card's source and candidate, each at its passage
	// about the connection, for opening side by side.
	Pair []Location `json:"pair,omitempty"`
}

type briefUnavailable struct {
	Slot    string `json:"slot"`
	Message string `json:"message"`
}

type briefResult struct {
	Date        string             `json:"date"`
	Cards       []briefCard        `json:"cards"`
	Unavailable []briefUnavailable `json:"unavailable"`
	Opens7d     int                `json:"opens7d"`
	Message     string             `json:"message,omitempty"`
}

// briefRuntime is today's Brief over the notes as saved on disk, the corpus
// the browser ranks, with state shared with it in .bnotes/brief.json.
func (s *Server) briefRuntime() (brief.Runtime, error) {
	if _, err := s.ws.snapshot(s.docs); err != nil {
		return brief.Runtime{}, err
	}
	root := s.ws.root()
	store := brief.NewFileStateStore(root, brief.WithClock(s.ws.now))
	return brief.NewRuntime(root, s.ws.cfg, s.ws.disk, query.BuildGraphForRoot(root, s.ws.disk), store, s.ws.now)
}

// handleBrief answers bn/brief with today's Daily Brief, choosing it when
// neither the browser nor an editor has yet, and records the day's visit as
// the browser's Brief page does. Choosing and visits are Brief state, not
// note writes: where the state cannot be saved the cards still show, with the
// reason in Message.
func (s *Server) handleBrief(context.Context, json.RawMessage) (any, error) {
	rt, err := s.briefRuntime()
	if err != nil {
		return nil, err
	}
	daily, err := rt.Service.Daily(rt.Selection.Snapshot)
	if err != nil {
		return nil, err
	}
	out := briefResult{Date: string(daily.Brief.Date), Cards: []briefCard{}, Unavailable: []briefUnavailable{}}
	for _, w := range daily.Warnings {
		out.Message = "Today's Brief could not be saved, so it may change: " + w.Message
	}
	activity := daily.Activity
	if out.Message == "" {
		if a, err := rt.Service.RecordView(); err == nil {
			activity = a
		}
	}
	out.Opens7d = activity.Last7Days.OpenCount
	for _, slot := range daily.Brief.Slots {
		if slot.Card == nil {
			if slot.Unavailable != nil {
				out.Unavailable = append(out.Unavailable, briefUnavailable{Slot: string(slot.Slot), Message: slot.Unavailable.Message})
			}
			continue
		}
		out.Cards = append(out.Cards, s.briefCardView(*slot.Card))
	}
	return out, nil
}

func (s *Server) briefCardView(card brief.Card) briefCard {
	bc := briefCard{
		ID: string(card.ID), Slot: string(card.Slot),
		Source:      s.viewNote(card.Source.RelPath, card.Source.Title, ""),
		Explanation: card.Explanation, Excerpt: card.Excerpt,
		Reasons: card.Metadata.Reasons, Relationship: card.Metadata.Relationship, Bridge: card.Metadata.Bridge,
	}
	if card.Candidate != nil {
		cand := s.viewNote(card.Candidate.RelPath, card.Candidate.Title, "")
		bc.Candidate = &cand
		bc.Pair = s.connectionPair(card)
	}
	target := brief.OpenTarget(card)
	bc.Open = Location{URI: pathToURI(s.ws.abs(target))}
	if target == card.Source.RelPath {
		if line, ok := s.excerptLine(target, card.Excerpt); ok {
			bc.Open.Range = Range{Start: Position{Line: line}, End: Position{Line: line}}
		}
	}
	return bc
}

// excerptLine is the zero-based file line of the block the card's excerpt
// quotes, found the way the selector chose it: the block whose bounded text
// is the excerpt.
func (s *Server) excerptLine(rel, excerpt string) (int, bool) {
	if excerpt == "" {
		return 0, false
	}
	return s.blockLine(rel, func(b recall.MarkdownBlock) bool { return brief.BoundCardExcerpt(b.Text) == excerpt })
}

// connectionLine is the line of the first passage in rel that mentions
// context, the passage the browser's connection explorer prefers.
// shortcut: the browser also brings nearby prose along with a bare link list;
// the editor opens at the mention and the prose is a scroll away.
func (s *Server) connectionLine(rel, context string) (int, bool) {
	context = strings.ToLower(context)
	return s.blockLine(rel, func(b recall.MarkdownBlock) bool {
		return b.Kind != recall.BlockHeading && strings.Contains(strings.ToLower(b.Text), context)
	})
}

// blockLine is the zero-based file line of the first block of rel's saved
// text that match accepts. Block lines count from the body, after the
// frontmatter.
func (s *Server) blockLine(rel string, match func(recall.MarkdownBlock) bool) (int, bool) {
	for _, doc := range s.ws.relatedCorpus().documents {
		if doc.Path != rel {
			continue
		}
		data, err := os.ReadFile(s.ws.abs(rel))
		text := string(data)
		if err != nil || !strings.HasSuffix(text, doc.Body) {
			return 0, false
		}
		bodyLine := strings.Count(text[:len(text)-len(doc.Body)], "\n")
		for _, block := range doc.Blocks {
			if block.Location.StartLine > 0 && match(block) {
				return bodyLine + block.Location.StartLine - 1, true
			}
		}
	}
	return 0, false
}

// connectionPair is where Explore Connection opens a Connect card's two
// notes: each at its first passage mentioning the note that connects them,
// or the other note when they link directly.
func (s *Server) connectionPair(card brief.Card) []Location {
	pair := make([]Location, 0, 2)
	for _, side := range []struct{ note, other brief.NoteRef }{
		{card.Source, *card.Candidate}, {*card.Candidate, card.Source},
	} {
		context := card.Metadata.Bridge
		if context == "" {
			context = side.other.Title
		}
		loc := Location{URI: pathToURI(s.ws.abs(side.note.RelPath))}
		if line, ok := s.connectionLine(side.note.RelPath, context); ok {
			loc.Range = Range{Start: Position{Line: line}, End: Position{Line: line}}
		}
		pair = append(pair, loc)
	}
	return pair
}

type briefCardArgs struct {
	ID string `json:"id"`
}

// briefCardFor finds the card args names in today's Brief.
func (s *Server) briefCardFor(args []json.RawMessage) (brief.Runtime, brief.Card, error) {
	a, err := objectArg[briefCardArgs](args)
	if err != nil {
		return brief.Runtime{}, brief.Card{}, err
	}
	rt, err := s.briefRuntime()
	if err != nil {
		return brief.Runtime{}, brief.Card{}, err
	}
	daily, err := rt.Service.Daily(rt.Selection.Snapshot)
	if err != nil {
		return brief.Runtime{}, brief.Card{}, err
	}
	card, ok := brief.CardByID(daily.Brief, brief.CardID(a.ID))
	if !ok {
		// Another client replaced it, or the day turned: the view refreshes.
		return brief.Runtime{}, brief.Card{}, errorf(codeRequestFailed, "that Brief card is no longer in today's Brief")
	}
	return rt, card, nil
}

// runBriefOpen records that a card was opened, as the browser does when its
// note is opened from the Brief. The editor opens the note itself.
func (s *Server) runBriefOpen(args []json.RawMessage) error {
	rt, card, err := s.briefCardFor(args)
	if err != nil {
		return err
	}
	if _, err := rt.Service.RecordOpen(card.ID); err != nil {
		return writeFailure(fmt.Errorf("record brief open: %w", err))
	}
	return nil
}

// runBriefAnother replaces a card with another for its slot. Replacing
// Continue chooses a new Connect card too, since Connect starts from it.
func (s *Server) runBriefAnother(args []json.RawMessage) error {
	rt, card, err := s.briefCardFor(args)
	if err != nil {
		return err
	}
	if _, err := rt.Service.Another(rt.Selection.Snapshot, card.Slot); err != nil {
		return writeFailure(fmt.Errorf("another brief card: %w", err))
	}
	return nil
}
