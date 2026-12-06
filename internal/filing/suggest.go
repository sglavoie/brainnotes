package filing

import (
	"sort"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/recall"
)

const (
	// SuggestionLimit is how many hubs a note is offered.
	SuggestionLimit = 5
	// RelatedNeighbours is how many related notes vote for their hubs.
	RelatedNeighbours = 10
	// DefaultProperty is the property a hub goes into when the vault has
	// never named that hub in any hub property.
	DefaultProperty = "categories"
)

// Suggestion is one hub a note could be filed under, with the property the
// link would go into and why the hub was offered.
type Suggestion struct {
	NoteRef
	Property string   `json:"property"`
	Reasons  []string `json:"reasons"`
}

// Properties lists the hub properties a filing write may use, the configured
// ones or DefaultProperty.
func Properties(cfg *config.Config) []string {
	if cfg == nil || len(cfg.Home.HubProperties) == 0 {
		return []string{DefaultProperty}
	}
	return append([]string(nil), cfg.Home.HubProperties...)
}

// PreferredHubProperty is the hub property the vault uses most for hubRel,
// else the first configured one.
func (ix *Index) PreferredHubProperty(cfg *config.Config, hubRel string) string {
	props := Properties(cfg)
	return ix.PreferredProperty(hubRel, props, props[0])
}

// Suggest ranks the connected hubs for the note at rel: recall relatedness
// between the note and each hub, plus a vote, at half weight, from the hubs
// the note's most related notes are already filed under. The browser's
// triage page and the language server's "file under" fix both read it.
func Suggest(ranker *recall.Ranker, documents []recall.Document, ix *Index, cfg *config.Config, rel string) ([]Suggestion, error) {
	hubs := ix.ConnectedHubs()
	if len(hubs) == 0 || ranker == nil {
		return []Suggestion{}, nil
	}
	votes := suggestionVotes{scores: map[string]float64{}, reasons: map[string][]string{}}
	candidates := suggestionCandidates(documents, hubs, rel)
	if indexed(documents, rel) && len(candidates) > 0 {
		if err := votes.addDirect(ranker, rel, candidates); err != nil {
			return nil, err
		}
		if err := votes.addNeighbours(ranker, ix, rel); err != nil {
			return nil, err
		}
	}
	return votes.suggestions(hubs, ix, cfg), nil
}

// suggestionVotes accumulates each hub's score and the reasons behind it.
type suggestionVotes struct {
	scores  map[string]float64
	reasons map[string][]string
}

func indexed(documents []recall.Document, rel string) bool {
	for _, d := range documents {
		if d.Path == rel {
			return true
		}
	}
	return false
}

// suggestionCandidates are the connected hubs other than rel that the related
// corpus indexes, so the ranker can score them.
func suggestionCandidates(documents []recall.Document, hubs []NoteRef, rel string) []string {
	candidates := make([]string, 0, len(hubs))
	for _, hub := range hubs {
		if hub.RelPath != rel && indexed(documents, hub.RelPath) {
			candidates = append(candidates, hub.RelPath)
		}
	}
	return candidates
}

// addDirect scores each candidate hub by its own similarity to rel.
func (v suggestionVotes) addDirect(ranker *recall.Ranker, rel string, candidates []string) error {
	results, err := ranker.RankSelected(rel, candidates)
	if err != nil {
		return err
	}
	for _, result := range results {
		if result.Score > 0 {
			v.scores[result.Path] += result.Score
			v.reasons[result.Path] = append(v.reasons[result.Path], "related to this note")
		}
	}
	return nil
}

// addNeighbours lets the hubs around rel's most related notes vote, at half
// the weight of the related note's score.
func (v suggestionVotes) addNeighbours(ranker *recall.Ranker, ix *Index, rel string) error {
	related, err := ranker.Rank(rel, recall.ModeBalanced)
	if err != nil {
		return err
	}
	if len(related) > RelatedNeighbours {
		related = related[:RelatedNeighbours]
	}
	for _, result := range related {
		for _, hub := range ix.ConnectedHubsAround(result.Path) {
			if hub == rel {
				continue
			}
			v.scores[hub] += 0.5 * result.Score
			v.reasons[hub] = appendUnique(v.reasons[hub], "used by related notes")
		}
	}
	return nil
}

// suggestions orders the positively scored hubs, best first, and keeps the
// top SuggestionLimit.
func (v suggestionVotes) suggestions(hubs []NoteRef, ix *Index, cfg *config.Config) []Suggestion {
	out := make([]Suggestion, 0, len(v.scores))
	for _, hub := range hubs {
		score, ok := v.scores[hub.RelPath]
		if !ok || score <= 0 {
			continue
		}
		out = append(out, Suggestion{
			NoteRef:  hub,
			Property: ix.PreferredHubProperty(cfg, hub.RelPath),
			Reasons:  v.reasons[hub.RelPath],
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return v.scores[out[i].RelPath] > v.scores[out[j].RelPath]
	})
	if len(out) > SuggestionLimit {
		out = out[:SuggestionLimit]
	}
	return out
}

func appendUnique(list []string, value string) []string {
	for _, v := range list {
		if v == value {
			return list
		}
	}
	return append(list, value)
}
