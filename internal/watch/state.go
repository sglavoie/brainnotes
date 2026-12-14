// Package watch keeps the personal review state of watched saved views and
// evaluates which notes newly entered each one. The view definitions stay in
// config; this package stores only which views are watched and the
// acknowledged baseline of each, in .bnotes/watches.json. The contract is in
// docs/internals/watched-views.md.
package watch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sglavoie/brainnotes/internal/checkpoint"
	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/sglavoie/brainnotes/internal/vaultstate"
)

const (
	stateVersion = 1
	stateRelPath = ".bnotes/watches.json"
)

// ErrNotWatched reports an operation on a view that has no watch record.
var ErrNotWatched = errors.New("watch: view is not watched")

// ErrRedefined reports a partial acknowledgement of a view whose baseline was
// taken under a different definition: the listed paths came from another
// query, so only a whole-view acknowledgement may adopt the current one.
var ErrRedefined = errors.New("watch: view was redefined since its baseline")

// Record is one watched view's persisted review state.
type Record struct {
	// View is the saved view's name as it was when watched or last acknowledged.
	View string `json:"view"`
	// Fingerprint identifies the membership-defining part of the view
	// definition the baseline was taken against (see Fingerprint).
	Fingerprint    string    `json:"fingerprint"`
	WatchedAt      time.Time `json:"watched_at"`
	AcknowledgedAt time.Time `json:"acknowledged_at"`
	// Baseline is the sorted set of vault-relative note paths already reviewed.
	Baseline []string `json:"baseline"`
}

type stateFile struct {
	Version int               `json:"version"`
	Watches map[string]Record `json:"watches"`
}

// Option configures a Store.
type Option func(*Store)

// WithClock injects the clock used for record timestamps.
func WithClock(now func() time.Time) Option { return func(s *Store) { s.now = now } }

// WithStateRoot keeps the state file under root instead of the vault, the way
// brief.WithStateRoot does for a hosted replica.
func WithStateRoot(root string) Option { return func(s *Store) { s.storageRoot = root } }

// Store persists watch records for one vault. The file is created lazily on
// the first write, so a vault with no watches never gains one.
type Store struct {
	root        string
	storageRoot string
	now         func() time.Time
	mu          sync.Mutex
}

// NewStore returns a store for the vault at root.
func NewStore(root string, options ...Option) *Store {
	store := &Store{root: root, now: time.Now}
	for _, option := range options {
		if option != nil {
			option(store)
		}
	}
	return store
}

func key(view string) string { return strings.ToLower(strings.TrimSpace(view)) }

// find returns the stored key of view's record. Saved views resolve by
// strings.EqualFold, so a record matches by its recorded name under that rule,
// never by its key: ToLower maps names EqualFold keeps apart (I and İ) to one
// key, and folds apart names it equates (final sigma). A record without a
// recorded name falls back to its key. A miss returns a free key for view.
func find(state *stateFile, view string) (string, bool) {
	name := strings.TrimSpace(view)
	for _, stored := range sortedKeys(state.Watches) {
		recorded := strings.TrimSpace(state.Watches[stored].View)
		if recorded == "" {
			recorded = stored
		}
		if strings.EqualFold(recorded, name) {
			return stored, true
		}
	}
	k := key(view)
	for i := 2; ; i++ {
		if _, taken := state.Watches[k]; !taken {
			return k, false
		}
		k = fmt.Sprintf("%s#%d", key(view), i)
	}
}

// List returns every watch record ordered by view name.
func (s *Store) List() ([]Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.load()
	if err != nil {
		return nil, err
	}
	out := make([]Record, 0, len(state.Watches))
	for _, k := range sortedKeys(state.Watches) {
		out = append(out, state.Watches[k])
	}
	return out, nil
}

// Get returns the record for view, matched case-insensitively.
func (s *Store) Get(view string) (Record, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.load()
	if err != nil {
		return Record{}, false, err
	}
	k, ok := find(&state, view)
	return state.Watches[k], ok, nil
}

// Watch records view as watched with matches as its baseline. Watching a view
// already watched under the same fingerprint changes nothing and keeps its
// pending matches; a different fingerprint takes a fresh baseline. changed
// reports whether anything was written.
func (s *Store) Watch(view, fingerprint string, matches []string) (record Record, changed bool, err error) {
	if key(view) == "" {
		return Record{}, false, errors.New("watch: empty view name")
	}
	err = s.mutate(func(state *stateFile, now time.Time) (bool, error) {
		k, ok := find(state, view)
		existing := state.Watches[k]
		if ok && existing.Fingerprint == fingerprint {
			record = existing
			return false, nil
		}
		record = Record{View: view, Fingerprint: fingerprint, WatchedAt: now, AcknowledgedAt: now, Baseline: normalize(matches)}
		state.Watches[k] = record
		changed = true
		return true, nil
	})
	return record, changed, err
}

// Unwatch forgets view's record. It reports whether one existed.
func (s *Store) Unwatch(view string) (removed bool, err error) {
	err = s.mutate(func(state *stateFile, _ time.Time) (bool, error) {
		// Every case-equivalent record goes, so none can linger as watched.
		for k, ok := find(state, view); ok; k, ok = find(state, view) {
			delete(state.Watches, k)
			removed = true
		}
		return removed, nil
	})
	return removed, err
}

// Acknowledge moves view's baseline forward against its current matches.
//
// With seen nil every current match is acknowledged. Otherwise only the seen
// paths are added, so a note that entered after the caller rendered its list
// stays pending. Either way the baseline keeps only current matches: a note
// that left and comes back after this acknowledgement is new again. A
// fingerprint different from the record's (a redefined view) replaces the
// baseline with all of current when seen is nil; a seen list is refused with
// ErrRedefined, since it was rendered against another baseline.
func (s *Store) Acknowledge(view, fingerprint string, current, seen []string) (record Record, err error) {
	err = s.mutate(func(state *stateFile, now time.Time) (bool, error) {
		k, ok := find(state, view)
		existing := state.Watches[k]
		if !ok {
			return false, fmt.Errorf("%w: %q", ErrNotWatched, view)
		}
		baseline := current
		if seen != nil {
			if existing.Fingerprint != fingerprint {
				return false, fmt.Errorf("%w: %q; acknowledge the whole view to adopt its current matches", ErrRedefined, view)
			}
			baseline = intersect(current, append(slices.Clone(existing.Baseline), seen...))
		}
		existing.View, existing.Fingerprint, existing.AcknowledgedAt = view, fingerprint, now
		existing.Baseline = normalize(baseline)
		state.Watches[k] = existing
		record = existing
		return true, nil
	})
	return record, err
}

// mutate is the single write boundary, mirroring brief's: a vault path lock
// held through the fresh read, mutation and replacement serializes writers
// across processes (CLI, browser, language server).
//
// shortcut: like brief state, an external state root takes no cross-process
// lock because only the web server writes there; add one if that changes.
func (s *Store) mutate(fn func(*stateFile, time.Time) (bool, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	if s.storageRoot == "" {
		// Join the checkpoint barrier before the path lock, never after.
		joined, barrier, err := checkpoint.JoinContext(ctx, s.root)
		if err != nil {
			return fmt.Errorf("watch: %w", err)
		}
		defer barrier()
		release, err := vault.LockPaths(s.root, stateRelPath)
		if err != nil {
			return fmt.Errorf("watch: lock state: %w", err)
		}
		defer release()
		ctx = joined
	}
	state, err := s.load()
	if err != nil {
		return err
	}
	changed, err := fn(&state, s.now())
	if err != nil || !changed {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("watch: encode state: %w", err)
	}
	return s.write(ctx, append(data, '\n'))
}

func (s *Store) write(ctx context.Context, data []byte) error {
	path := s.path()
	if s.storageRoot == "" {
		return vaultstate.SaveContext(ctx, s.root, "watch-state", path, data, 0o644)
	}
	barrier, err := checkpoint.Join(s.root)
	if err != nil {
		// Same exception as brief: a read-only unmanaged replica has no lock
		// directory, so no checkpoint can be running against it.
		if !errors.Is(err, os.ErrPermission) {
			return fmt.Errorf("watch: %w", err)
		}
		barrier = func() {}
	}
	defer barrier()
	if err := vault.GuardMutation(s.root, path); err != nil {
		return err
	}
	//bn:direct-write external activity directory after location preflight; server validates it is outside the vault.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return vault.WriteStateFile(path, data, 0o600)
}

func (s *Store) load() (stateFile, error) {
	path := s.path()
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return stateFile{}, fmt.Errorf("watch: state path %q must be a regular file", path)
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return stateFile{Version: stateVersion, Watches: map[string]Record{}}, nil
	}
	if err != nil {
		return stateFile{}, fmt.Errorf("watch: read state %q: %w", path, err)
	}
	var state stateFile
	if err := json.Unmarshal(data, &state); err != nil {
		return stateFile{}, fmt.Errorf("watch: parse state %q: %w", path, err)
	}
	if state.Version != stateVersion {
		return stateFile{}, fmt.Errorf("watch: unsupported state version %d", state.Version)
	}
	if state.Watches == nil {
		state.Watches = map[string]Record{}
	}
	return state, nil
}

func (s *Store) path() string {
	root := s.root
	if s.storageRoot != "" {
		root = s.storageRoot
	}
	return filepath.Join(root, filepath.FromSlash(stateRelPath))
}

func sortedKeys(m map[string]Record) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// normalize returns paths sorted and deduplicated, never nil.
func normalize(paths []string) []string {
	out := append([]string{}, paths...)
	slices.Sort(out)
	return slices.Compact(out)
}

// intersect returns the members of current that appear in keep.
func intersect(current, keep []string) []string {
	set := make(map[string]struct{}, len(keep))
	for _, p := range keep {
		set[p] = struct{}{}
	}
	out := []string{}
	for _, p := range current {
		if _, ok := set[p]; ok {
			out = append(out, p)
		}
	}
	return out
}
