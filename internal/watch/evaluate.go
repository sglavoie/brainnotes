package watch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/filing"
	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/queryexpr"
	"github.com/sglavoie/brainnotes/internal/textnorm"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// Status is how a watched view evaluated.
type Status string

const (
	// StatusActive: the view runs under the definition its baseline was taken
	// against; New lists the notes that entered since.
	StatusActive Status = "active"
	// StatusRedefined: the view's query or search changed since the baseline,
	// so the baseline says nothing about the new membership. New is empty until
	// the watch is acknowledged (or watched again), which re-baselines it.
	StatusRedefined Status = "redefined"
	// StatusDisabled: the view no longer compiles; Err says why.
	StatusDisabled Status = "disabled"
	// StatusMissing: no saved view has the watched name any more.
	StatusMissing Status = "missing"
)

// Snapshot is one loaded vault that every watch is evaluated against, so N
// watches cost one load. The link graph and filing index are built at most
// once, and only when some watched query needs them.
type Snapshot struct {
	// Root is the resolved vault root the notes' paths are under (vault.Root).
	Root   string
	Notes  []*vault.Note
	Config *config.Config
	// Now is the clock relative date literals resolve against; nil is time.Now.
	Now func() time.Time
	// Graph may be supplied by a caller that already built one.
	Graph  *query.Graph
	filing queryexpr.FilingIndex
}

// Result is one watched view's evaluation.
type Result struct {
	// View is the saved view's current name, or the recorded one when missing.
	View   string
	Status Status
	Err    error
	// Fingerprint is the current definition's, empty when missing or disabled.
	Fingerprint string
	// Matches is the current membership; New is the part of it not in the
	// acknowledged baseline. Both are sorted vault-relative paths.
	Matches []string
	New     []string
	Record  Record
}

// Fingerprint identifies the membership-defining part of a saved view: its
// query and search. Sort and limit are presentation and are deliberately not
// part of it (see docs/internals/watched-views.md).
func Fingerprint(view config.SavedView) string {
	sum := sha256.Sum256([]byte(view.Query + "\x00" + view.Search))
	return hex.EncodeToString(sum[:8])
}

// Evaluate evaluates every record against snap. It never writes: opening the
// brief must not acknowledge anything. With no records it returns nil without
// touching the notes.
func Evaluate(ctx context.Context, snap *Snapshot, records []Record) ([]Result, error) {
	var out []Result
	for _, record := range records {
		result, err := snap.evaluate(ctx, record)
		if err != nil {
			return nil, err
		}
		out = append(out, result)
	}
	return out, nil
}

func (snap *Snapshot) evaluate(ctx context.Context, record Record) (Result, error) {
	result := Result{View: record.View, Record: record}
	saved, ok := snap.Config.View(record.View)
	if !ok {
		result.Status = StatusMissing
		return result, nil
	}
	result.View = saved.Name
	matches, err := snap.Members(ctx, saved)
	if err != nil {
		if ctx.Err() != nil {
			return Result{}, err
		}
		result.Status, result.Err = StatusDisabled, err
		return result, nil
	}
	result.Matches, result.Fingerprint = matches, Fingerprint(saved)
	if result.Fingerprint != record.Fingerprint {
		result.Status, result.New = StatusRedefined, []string{}
		return result, nil
	}
	result.Status = StatusActive
	result.New = difference(matches, record.Baseline)
	return result, nil
}

// Members returns the sorted vault-relative paths of every note the saved view
// selects, ignoring its sort and limit.
func (snap *Snapshot) Members(ctx context.Context, saved config.SavedView) ([]string, error) {
	env := queryexpr.Env{Root: snap.Root, Frontmatter: &snap.Config.Frontmatter, Now: snap.Now, Graph: snap.Graph}
	view := queryexpr.ResolveView(saved, env)
	if view.Err != nil {
		return nil, view.Err
	}
	plan := *view.Plan
	plan.Sort, plan.Limit = queryexpr.SortSpec{}, 0
	if (plan.NeedsGraph() || plan.NeedsFiling()) && snap.Graph == nil {
		snap.Graph = query.BuildGraphForRoot(snap.Root, snap.Notes)
	}
	env.Graph = snap.Graph
	if plan.NeedsFiling() {
		if snap.filing == nil {
			opts := filing.OptionsFromConfig(snap.Config)
			opts.Root = snap.Root
			snap.filing = filing.Build(snap.Notes, snap.Graph, opts)
		}
		env.Filing = snap.filing
	}
	notes, err := queryexpr.NewMemoryEvaluator(snap.Root, snap.Notes, env).Evaluate(ctx, &plan)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(notes))
	for _, n := range notes {
		rel, err := filepath.Rel(snap.Root, n.Path)
		if err != nil {
			return nil, fmt.Errorf("watch: note path %q: %w", n.Path, err)
		}
		paths = append(paths, textnorm.NFC(filepath.ToSlash(rel)))
	}
	return normalize(paths), nil
}

// ErrUnavailable reports a watch or acknowledge on a view that cannot run.
var ErrUnavailable = errors.New("watch: view is unavailable")

// WatchView watches the saved view named name, taking its current matches as
// the baseline.
func WatchView(ctx context.Context, store *Store, snap *Snapshot, name string) (Record, bool, error) {
	saved, ok := snap.Config.View(name)
	if !ok {
		return Record{}, false, fmt.Errorf("%w: no saved view is named %q", ErrUnavailable, name)
	}
	matches, err := snap.Members(ctx, saved)
	if err != nil {
		return Record{}, false, fmt.Errorf("%w: %q: %v", ErrUnavailable, saved.Name, err)
	}
	return store.Watch(saved.Name, Fingerprint(saved), matches)
}

// Pending evaluates every watched view from one snapshot.
func Pending(ctx context.Context, store *Store, snap *Snapshot) ([]Result, error) {
	records, err := store.List()
	if err != nil {
		return nil, err
	}
	return Evaluate(ctx, snap, records)
}

// AcknowledgeView acknowledges the watched view named name: all current
// matches when seen is nil, otherwise only the seen paths.
func AcknowledgeView(ctx context.Context, store *Store, snap *Snapshot, name string, seen []string) (Record, error) {
	saved, ok := snap.Config.View(name)
	if !ok {
		return Record{}, fmt.Errorf("%w: no saved view is named %q", ErrUnavailable, name)
	}
	matches, err := snap.Members(ctx, saved)
	if err != nil {
		return Record{}, fmt.Errorf("%w: %q: %v", ErrUnavailable, saved.Name, err)
	}
	if seen != nil {
		// Members are NFC; a caller may pass a decomposed on-disk filename.
		seen = slices.Clone(seen)
		for i, p := range seen {
			seen[i] = textnorm.NFC(p)
		}
	}
	return store.Acknowledge(saved.Name, Fingerprint(saved), matches, seen)
}

// difference returns the members of current absent from baseline.
func difference(current, baseline []string) []string {
	seen := make(map[string]struct{}, len(baseline))
	for _, p := range baseline {
		seen[p] = struct{}{}
	}
	out := []string{}
	for _, p := range current {
		if _, ok := seen[p]; !ok {
			out = append(out, p)
		}
	}
	return out
}
