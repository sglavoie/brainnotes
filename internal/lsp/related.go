package lsp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/recall"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// relatedLimit bounds the related notes the editor is offered for one note,
// the same order as the browser's related panel.
const relatedLimit = 10

// recallCorpus is the related-notes ranker over the notes as saved on disk.
// Building it reads every note, so the workspace keeps it until a note on
// disk changes rather than rebuilding it with each keystroke's snapshot;
// unsaved text joins the ranking when it is saved.
type recallCorpus struct {
	fingerprint string
	documents   []recall.Document
	ranker      *recall.Ranker
	err         error
}

// diskFingerprint names one revision of the saved vault: every note's path
// and content hash.
func diskFingerprint(notes []*vault.Note) string {
	paths := make([]string, 0, len(notes))
	hashes := make(map[string]string, len(notes))
	for _, n := range notes {
		paths = append(paths, n.Path)
		hashes[n.Path] = n.SourceHash()
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		fmt.Fprintf(h, "%s\x00%s\x00", p, hashes[p])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// relatedCorpus returns the ranker for the current disk revision. Ranking
// reads the recall sidecar for dismissed and snoozed pairs, read-only; a
// sidecar that does not validate ranks without it.
func (w *workspace) relatedCorpus() *recallCorpus {
	fp := diskFingerprint(w.disk)
	if w.recall != nil && w.recall.fingerprint == fp {
		return w.recall
	}
	c := &recallCorpus{fingerprint: fp}
	c.documents, c.err = recall.ExtractCorpus(w.v.Root, w.disk, recall.ExtractOptions{
		MetadataProperties: append([]string(nil), w.cfg.Related.MetadataProperties...),
	})
	if c.err == nil {
		now := w.now()
		opts := recall.RankOptions{Now: func() time.Time { return now }}
		store := recall.NewStateStore(w.v.Root, recall.WithClock(func() time.Time { return now }))
		if store.Validate() == nil {
			opts.Recall = store
		}
		c.ranker, c.err = recall.BuildRanker(c.documents, query.BuildGraphForRoot(w.v.Root, w.disk), opts)
	}
	w.recall = c
	return c
}

// relatedNote is one entry of the bn/related answer.
type relatedNote struct {
	URI          string   `json:"uri"`
	Title        string   `json:"title"`
	RelPath      string   `json:"relPath"`
	Score        float64  `json:"score"`
	Relationship string   `json:"relationship,omitempty"`
	Reasons      []string `json:"reasons"`
}

type relatedResult struct {
	Source string        `json:"source"`
	Notes  []relatedNote `json:"notes"`
}

// related ranks the notes related to path the way `bn related` does.
func (s *Server) relatedTo(path string) ([]relatedNote, error) {
	if _, err := s.ws.snapshot(s.docs); err != nil {
		return nil, err
	}
	corpus := s.ws.relatedCorpus()
	if corpus.err != nil {
		return nil, corpus.err
	}
	rel := relTo(s.ws.root(), path)
	results, err := corpus.ranker.Rank(rel, recall.ModeBalanced)
	if err != nil {
		return nil, nil // a note the corpus does not index has nothing related
	}
	out := []relatedNote{}
	for _, r := range results {
		if r.Score <= 0 || len(out) == relatedLimit {
			break
		}
		out = append(out, relatedNote{
			URI: pathToURI(s.ws.abs(r.Path)), Title: r.Title, RelPath: r.Path, Score: r.Score,
			Relationship: string(r.Relationship), Reasons: reasonTexts(r.Reasons),
		})
	}
	return out, nil
}

func reasonTexts(reasons []recall.Reason) []string {
	out := make([]string, 0, len(reasons))
	for _, r := range reasons {
		if r.Detail != "" {
			out = append(out, r.Detail)
		} else {
			out = append(out, string(r.Kind))
		}
	}
	return out
}

// handleRelated answers bn/related {uri}: the notes related to one note,
// best first, for an editor's related-notes panel.
func (s *Server) handleRelated(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[textDocumentParams](params)
	if err != nil {
		return nil, err
	}
	path, ok := uriToPath(p.TextDocument.URI)
	if !ok {
		return nil, errorf(codeInvalidParams, "not a file URI: %s", p.TextDocument.URI)
	}
	path = s.ws.canonical(path)
	notes, err := s.relatedTo(path)
	if err != nil {
		return nil, err
	}
	return relatedResult{Source: relTo(s.ws.root(), path), Notes: notes}, nil
}
