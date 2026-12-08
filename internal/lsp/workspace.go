package lsp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/filing"
	"github.com/sglavoie/brainnotes/internal/index"
	"github.com/sglavoie/brainnotes/internal/mentions"
	"github.com/sglavoie/brainnotes/internal/properties"
	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// snapshotTTL bounds how long a snapshot is trusted without a change report
// from the editor. A write the editor cannot see (the CLI, sync, the browser)
// is picked up within this window even when the client does not watch files.
const snapshotTTL = 2 * time.Second

// workspace owns the vault handle and the current snapshot.
type workspace struct {
	cfg    *config.Config
	v      *vault.Vault
	ix     *index.Index
	reload func() (*config.Config, error)
	now    func() time.Time

	disk     []*vault.Note
	loadedAt time.Time
	stale    bool

	snap       *snapshot
	snapDocGen int

	// hygiene is the cockpit queue over disk, rebuilt with each disk load.
	hygiene *hygiene
	media   *mediaFiles
	logf    func(string, ...any)

	// recall is the related-notes ranker, kept across snapshots until a note
	// on disk changes (see relatedCorpus).
	recall *recallCorpus
}

func newWorkspace(cfg *config.Config, reload func() (*config.Config, error)) (*workspace, error) {
	v, err := vault.Open(cfg)
	if err != nil {
		return nil, err
	}
	// In memory only: the server is long-running, so a warm start buys little,
	// and keeping .bnotes/index untouched means the read path writes nothing.
	ix, err := index.New(v, index.WithMemoryOnly())
	if err != nil {
		return nil, err
	}
	return &workspace{cfg: cfg, v: v, ix: ix, reload: reload, now: time.Now, stale: true}, nil
}

func (w *workspace) root() string { return w.v.Root }

// abs is the absolute path of a vault-relative path.
func (w *workspace) abs(rel string) string { return filepath.Join(w.v.Root, filepath.FromSlash(rel)) }

// invalidate makes the next snapshot reload the vault from disk.
func (w *workspace) invalidate() { w.stale = true }

// reloadConfig re-reads brainnotes.toml after the editor reports it changed.
// A configuration that no longer loads keeps the last good one, so a
// half-typed edit does not take every feature down with it.
func (w *workspace) reloadConfig() error {
	if w.reload == nil {
		return nil
	}
	cfg, err := w.reload()
	if err != nil {
		return err
	}
	w.cfg = cfg
	w.v.SetConfig(cfg)
	w.stale = true
	w.recall = nil
	return nil
}

// snapshot returns a snapshot reflecting the disk (within snapshotTTL) and
// every open document.
func (w *workspace) snapshot(docs *documents) (*snapshot, error) {
	reloaded := false
	if w.stale || w.disk == nil || w.now().Sub(w.loadedAt) > snapshotTTL {
		loaded, err := w.ix.Load()
		if err != nil {
			return nil, fmt.Errorf("lsp: load vault: %w", err)
		}
		w.disk, w.loadedAt, w.stale, reloaded = loaded.Notes, w.now(), false, true
		w.hygiene = newHygiene(w.v.Root, w.cfg, w.disk, w.logf)
		w.media = &mediaFiles{root: w.v.Root}
	}
	if reloaded || w.snap == nil || w.snapDocGen != docs.generation {
		w.snap = w.buildSnapshot(docs)
		w.snapDocGen = docs.generation
	}
	return w.snap, nil
}

// buildSnapshot overlays the open documents on the disk notes. An open
// document whose unsaved text does not parse keeps its disk revision in the
// graph; its own diagnostics still come from the editor's text.
func (w *workspace) buildSnapshot(docs *documents) *snapshot {
	overlays := make(map[string]string)
	for _, doc := range docs.all() {
		overlays[w.canonical(doc.path)] = doc.text
	}
	notes := make([]*vault.Note, 0, len(w.disk))
	byPath := make(map[string]*vault.Note, len(w.disk))
	for _, n := range w.disk {
		if text, open := overlays[n.Path]; open {
			if fresh, err := vault.NewNoteFromSource(w.v.Root, n.Path, []byte(text)); err == nil {
				n = fresh
			}
		}
		notes = append(notes, n)
		byPath[n.Path] = n
	}
	return &snapshot{
		root:     w.v.Root,
		cfg:      w.cfg,
		notes:    notes,
		byPath:   byPath,
		overlays: overlays,
		graph:    query.BuildGraphForRoot(w.v.Root, notes),
		now:      w.now,
		hygiene:  w.hygiene,
		media:    w.media,
	}
}

// canonical maps an editor path onto the spelling the vault walk uses. The
// vault root is resolved through symlinks when it is opened (on macOS /var is
// one), so an editor that opened the folder through the link names its files
// differently from the notes the index returns.
func (w *workspace) canonical(path string) string {
	path = filepath.Clean(path)
	if within(w.v.Root, path) {
		return path
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		if resolved := filepath.Join(dir, filepath.Base(path)); within(w.v.Root, resolved) {
			return resolved
		}
	}
	return path
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != "." && !strings.HasPrefix(rel, "..")
}

// snapshot is one consistent view of the vault. It is never mutated after it
// is built, apart from the lazily computed indexes below.
type snapshot struct {
	root     string
	cfg      *config.Config
	notes    []*vault.Note
	byPath   map[string]*vault.Note
	overlays map[string]string
	graph    *query.Graph
	now      func() time.Time
	hygiene  *hygiene
	media    *mediaFiles

	proseOnce   sync.Once
	proseTitles []proseTitle

	propsOnce  sync.Once
	props      *properties.Index
	filingOnce sync.Once
	filing     *filing.Index
	// pending lists broken link targets (see pendingTitles).
	pendingOnce sync.Once
	pending     []pendingTitle
	// mentions finds unlinked mentions (see mentionMatcher).
	mentionOnce sync.Once
	mentions    *mentions.Matcher
}

// source returns a note's text: the editor's when the note is open, the
// disk's otherwise.
func (s *snapshot) source(path string) (string, bool) {
	if text, ok := s.overlays[path]; ok {
		return text, true
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return string(data), true
}

func (s *snapshot) properties() *properties.Index {
	s.propsOnce.Do(func() {
		s.props = properties.Build(s.root, s.notes, &s.cfg.Frontmatter)
	})
	return s.props
}

func (s *snapshot) filingIndex() *filing.Index {
	s.filingOnce.Do(func() {
		s.filing = filing.Build(s.notes, s.graph, filing.OptionsFromConfig(s.cfg))
	})
	return s.filing
}

func (s *snapshot) relPath(path string) string {
	rel, err := filepath.Rel(s.root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}

// title is the display title for a note key.
func (s *snapshot) title(key string) string {
	if t := s.graph.OriginalTitles[key]; t != "" {
		return t
	}
	return key
}
