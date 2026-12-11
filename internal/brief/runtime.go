package brief

import (
	"strings"
	"time"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// Runtime is the Daily Brief service over one revision of the saved notes,
// with the selection corpus it ranks. The browser and the language server
// both build it here, so either client shows the cards the other chose.
type Runtime struct {
	Service   *Service
	Selection SelectionCorpus
}

// NewRuntime builds the Brief for the vault at root from its saved notes and
// link graph, applying the [brief] and [related] configuration and leaving
// the capture inbox out of the recommendations.
func NewRuntime(root string, cfg *config.Config, notes []*vault.Note, graph *query.Graph, state StateStore, now func() time.Time) (Runtime, error) {
	selection, err := BuildSelectionCorpus(root, notes, graph, SelectionCorpusOptions{
		MetadataProperties: append([]string(nil), cfg.Related.MetadataProperties...),
		ExcludeFolders:     append([]string(nil), cfg.Brief.ExcludeFolders...),
		ExcludeTypes:       append([]string(nil), cfg.Brief.ExcludeTypes...),
		ExcludePaths:       []string{cfg.Capture.InboxNote},
	})
	if err != nil {
		return Runtime{}, err
	}
	selector, err := NewDeterministicSelector(selection, DeterministicSelectorOptions{State: state, Now: now})
	if err != nil {
		return Runtime{}, err
	}
	service, err := NewService(state, selector, WithServiceClock(now))
	if err != nil {
		return Runtime{}, err
	}
	return Runtime{Service: service, Selection: selection}, nil
}

// CardByID finds the card id names in daily, with its slot.
func CardByID(daily DailyBrief, id CardID) (Card, bool) {
	for _, slot := range daily.Slots {
		if slot.Card != nil && slot.Card.ID == id {
			return *slot.Card, true
		}
	}
	return Card{}, false
}

// OpenTarget is the note a card opens: the candidate of a Connect card,
// otherwise its source.
func OpenTarget(card Card) string {
	if card.Slot == SlotConnect && card.Candidate != nil && strings.TrimSpace(card.Candidate.RelPath) != "" {
		return strings.TrimSpace(card.Candidate.RelPath)
	}
	return card.Source.RelPath
}
