// Package filing answers "does this note reach Home?" for the Home note and
// triage queue.
//
// A hub is the Home note, a note whose type or kind is one of the configured
// hub type values, or a note named by a wikilink in one of the configured hub
// properties (categories, area, …). The connected hubs are the hubs reachable
// from Home by walking links between two hubs, in either direction. A note is
// filed when it is a connected hub or shares a link, in either direction, with
// one. Two hops through an ordinary note never count: that is what stops a link
// to a person note from filing half the vault.
//
// The package reads notes and a built link graph and never writes. It has no
// web dependency, so the CLI and the server compute the same answer. The full
// contract lives in docs/internals/home-triage.md.
package filing

import (
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/frontmatter"
	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/textnorm"
	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/sglavoie/brainnotes/internal/wikilink"
)

// Options is the configuration an index is built from.
type Options struct {
	// Root is the absolute vault root.
	Root string
	// HomeNote is the vault-relative Home note. Empty disables the feature.
	HomeNote string
	// InboxNote is the vault-relative capture inbox, never listed as unfiled.
	InboxNote string
	// HubTypes are lower-cased type/kind values that mark a hub.
	HubTypes []string
	// HubProperties are frontmatter keys whose wikilink values name hubs.
	HubProperties []string
	// Exclude lists vault-relative folder prefixes triage never lists.
	Exclude []string
}

// OptionsFromConfig derives Options from a loaded configuration.
func OptionsFromConfig(cfg *config.Config) Options {
	if cfg == nil {
		return Options{}
	}
	types := make([]string, 0, len(cfg.Cockpit.HubTypeValues))
	for _, t := range cfg.Cockpit.HubTypeValues {
		if t = normType(t); t != "" {
			types = append(types, t)
		}
	}
	return Options{
		Root:          cfg.Vault,
		HomeNote:      cfg.Home.Note,
		InboxNote:     cfg.Capture.InboxNote,
		HubTypes:      types,
		HubProperties: append([]string(nil), cfg.Home.HubProperties...),
		Exclude:       append([]string(nil), cfg.Home.TriageExclude...),
	}
}

// Diagnostic codes for an index that cannot judge filing.
const (
	DiagnosticDisabled = "home_disabled"
	DiagnosticMissing  = "home_missing"
)

// NoteRef names one note in a report.
type NoteRef struct {
	RelPath string `json:"rel_path"`
	Title   string `json:"title"`
}

// DisconnectedHub is a hub that Home does not reach, with the number of notes
// that linking it from Home would file (itself included).
type DisconnectedHub struct {
	NoteRef
	WouldFile int `json:"would_file"`
}

// Index is the reachability answer for one vault state. It is immutable once
// built and safe for concurrent readers.
type Index struct {
	// Diagnostic is empty when the index is active. Otherwise it is one of the
	// Diagnostic codes and nothing is reported as unfiled.
	Diagnostic string
	// HomeRelPath is the configured Home note, empty when disabled.
	HomeRelPath string

	homeKey      string
	keyByPath    map[string]string
	refByKey     map[string]NoteRef
	hubs         map[string]struct{}
	connected    map[string]struct{}
	filed        map[string]struct{}
	inScope      map[string]struct{}
	unfiled      []NoteRef
	disconnected []DisconnectedHub
	propUsage    map[string]map[string]int
	adj          map[string][]string
	keyByRel     map[string]string
}

// Active reports whether Home resolved, so filing questions have answers.
// HomeKey is the graph key of the Home note, or "" when the index is inactive.
func (ix *Index) HomeKey() string {
	if ix == nil {
		return ""
	}
	return ix.homeKey
}

func (ix *Index) Active() bool { return ix != nil && ix.Diagnostic == "" }

// Build computes the index for notes. g must be the link graph of the same
// notes; Build builds one when g is nil.
func Build(notes []*vault.Note, g *query.Graph, opts Options) *Index {
	ix := &Index{
		HomeRelPath: opts.HomeNote,
		keyByPath:   make(map[string]string, len(notes)),
		refByKey:    make(map[string]NoteRef, len(notes)),
		hubs:        make(map[string]struct{}),
		connected:   make(map[string]struct{}),
		filed:       make(map[string]struct{}),
		inScope:     make(map[string]struct{}),
		propUsage:   make(map[string]map[string]int),
		keyByRel:    make(map[string]string, len(notes)),
	}
	if g == nil {
		g = query.BuildGraphForRoot(opts.Root, notes)
	}
	ix.collectHubs(notes, g, opts)
	if opts.HomeNote == "" {
		ix.Diagnostic = DiagnosticDisabled
		return ix
	}
	if ix.homeKey == "" {
		ix.Diagnostic = DiagnosticMissing
		return ix
	}
	adj := undirected(g)
	ix.adj = adj
	ix.connected = reachHubs(ix.homeKey, ix.hubs, adj, nil)
	ix.filed = fileFrom(ix.connected, adj)
	ix.unfiled = ix.listUnfiled()
	ix.disconnected = ix.listDisconnected(adj)
	return ix
}

// collectHubs records every note's key and reference, finds Home, and builds
// the hub set H from types and hub properties.
func (ix *Index) collectHubs(notes []*vault.Note, g *query.Graph, opts Options) {
	for _, n := range notes {
		ix.collectNote(n, g, opts)
	}
	ix.pruneScope(opts)
}

// collectNote records one note's key, reference and scope, and the hubs its
// type and hub properties name.
func (ix *Index) collectNote(n *vault.Note, g *query.Graph, opts Options) {
	if n == nil {
		return
	}
	key := g.KeyForNote(n)
	if key == "" {
		return
	}
	rel := relPath(opts.Root, n.Path)
	ix.keyByPath[n.Path] = key
	ix.keyByRel[rel] = key
	ix.refByKey[key] = NoteRef{RelPath: rel, Title: noteTitle(n)}
	if opts.HomeNote != "" && strings.EqualFold(textnorm.NFC(rel), textnorm.NFC(opts.HomeNote)) {
		ix.homeKey = key
		ix.hubs[key] = struct{}{}
	}
	if !excluded(rel, opts) {
		ix.inScope[key] = struct{}{}
	}
	ix.collectFrontmatterHubs(n, key, g, opts)
}

// collectFrontmatterHubs marks n a hub when its type names one, and every note
// its hub properties link to.
func (ix *Index) collectFrontmatterHubs(n *vault.Note, key string, g *query.Graph, opts Options) {
	front, err := n.Front()
	if err != nil || front == nil {
		return
	}
	if hasHubType(front, opts.HubTypes) {
		ix.hubs[key] = struct{}{}
	}
	for _, prop := range opts.HubProperties {
		if raw, ok := front.Get(prop); ok {
			ix.recordHubProperty(g, prop, raw)
		}
	}
}

// recordHubProperty marks every note a hub-property value links to as a hub,
// counting which property named it.
func (ix *Index) recordHubProperty(g *query.Graph, prop string, raw any) {
	for _, target := range linkTargets(raw) {
		for _, hubKey := range g.ResolveTarget(target) {
			if hubKey == "" {
				continue
			}
			ix.hubs[hubKey] = struct{}{}
			usage := ix.propUsage[hubKey]
			if usage == nil {
				usage = make(map[string]int)
				ix.propUsage[hubKey] = usage
			}
			usage[prop]++
		}
	}
}

// pruneScope drops Home and the inbox from triage, and hubs that are not notes.
func (ix *Index) pruneScope(opts Options) {
	// Home and the inbox are never triage candidates.
	delete(ix.inScope, ix.homeKey)
	for key, ref := range ix.refByKey {
		if opts.InboxNote != "" && strings.EqualFold(ref.RelPath, opts.InboxNote) {
			delete(ix.inScope, key)
		}
	}
	// A hub-property target that is not a note (an unresolved link) cannot be
	// a hub: there is nothing to file into.
	for key := range ix.hubs {
		if _, ok := ix.refByKey[key]; !ok {
			delete(ix.hubs, key)
		}
	}
}

// undirected returns the link graph with every edge in both directions,
// restricted to links that resolve to a note.
func undirected(g *query.Graph) map[string][]string {
	adj := make(map[string][]string, len(g.Forward))
	for src, targets := range g.Forward {
		for _, dst := range targets {
			adj[src] = append(adj[src], dst)
			adj[dst] = append(adj[dst], src)
		}
	}
	return adj
}

// reachHubs walks hub-to-hub edges from start. Keys in skip are not entered.
func reachHubs(start string, hubs map[string]struct{}, adj map[string][]string, skip map[string]struct{}) map[string]struct{} {
	seen := map[string]struct{}{start: {}}
	queue := []string{start}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, next := range adj[cur] {
			if _, isHub := hubs[next]; !isHub {
				continue
			}
			if _, done := seen[next]; done {
				continue
			}
			if _, blocked := skip[next]; blocked {
				continue
			}
			seen[next] = struct{}{}
			queue = append(queue, next)
		}
	}
	return seen
}

// fileFrom returns the connected hubs plus every note one link away from one.
func fileFrom(connected map[string]struct{}, adj map[string][]string) map[string]struct{} {
	filed := make(map[string]struct{}, len(connected)*4)
	for hub := range connected {
		filed[hub] = struct{}{}
		for _, next := range adj[hub] {
			filed[next] = struct{}{}
		}
	}
	return filed
}

func (ix *Index) listUnfiled() []NoteRef {
	out := make([]NoteRef, 0)
	for key := range ix.inScope {
		if _, ok := ix.filed[key]; ok {
			continue
		}
		out = append(out, ix.refByKey[key])
	}
	sortRefs(out)
	return out
}

// componentGain counts the in-scope notes connecting component would newly file.
func (ix *Index) componentGain(component map[string]struct{}, adj map[string][]string) int {
	gain := 0
	for k := range fileFrom(component, adj) {
		if _, already := ix.filed[k]; already {
			continue
		}
		if _, ok := ix.inScope[k]; ok {
			gain++
		}
	}
	return gain
}

// listDisconnected reports each in-scope hub Home does not reach. A hub's gain
// is what connecting its whole disconnected hub component would newly file:
// linking any one hub of the component from Home connects all of it.
func (ix *Index) listDisconnected(adj map[string][]string) []DisconnectedHub {
	gainByKey := make(map[string]int)
	for key := range ix.hubs {
		if _, ok := ix.connected[key]; ok {
			continue
		}
		if _, ok := gainByKey[key]; ok {
			continue
		}
		component := reachHubs(key, ix.hubs, adj, ix.connected)
		gain := ix.componentGain(component, adj)
		for k := range component {
			gainByKey[k] = gain
		}
	}
	out := make([]DisconnectedHub, 0, len(gainByKey))
	for key, gain := range gainByKey {
		if _, ok := ix.inScope[key]; !ok {
			continue
		}
		out = append(out, DisconnectedHub{NoteRef: ix.refByKey[key], WouldFile: gain})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].WouldFile != out[j].WouldFile {
			return out[i].WouldFile > out[j].WouldFile
		}
		return out[i].RelPath < out[j].RelPath
	})
	return out
}

// IsHub reports whether n is in the hub set.
func (ix *Index) IsHub(n *vault.Note) bool {
	if ix == nil || n == nil {
		return false
	}
	_, ok := ix.hubs[ix.keyByPath[n.Path]]
	return ok
}

// IsHome reports whether n is the Home note.
func (ix *Index) IsHome(n *vault.Note) bool {
	return ix != nil && n != nil && ix.homeKey != "" && ix.keyByPath[n.Path] == ix.homeKey
}

// IsHomeRel reports whether the vault-relative path is the Home note.
func (ix *Index) IsHomeRel(rel string) bool {
	return ix != nil && ix.homeKey != "" && ix.refByKey[ix.homeKey].RelPath == rel
}

// Filed reports whether n reaches Home. It is false for every note when the
// index is inactive.
func (ix *Index) Filed(n *vault.Note) bool {
	if !ix.Active() || n == nil {
		return false
	}
	_, ok := ix.filed[ix.keyByPath[n.Path]]
	return ok
}

// Unfiled reports whether n is a triage candidate: in scope and not filed. It
// is false for every note when the index is inactive.
func (ix *Index) Unfiled(n *vault.Note) bool {
	if !ix.Active() || n == nil {
		return false
	}
	key := ix.keyByPath[n.Path]
	if _, ok := ix.inScope[key]; !ok {
		return false
	}
	_, filed := ix.filed[key]
	return !filed
}

// UnfiledRel reports Unfiled for a vault-relative path.
func (ix *Index) UnfiledRel(rel string) bool {
	if !ix.Active() {
		return false
	}
	for _, ref := range ix.unfiled {
		if ref.RelPath == rel {
			return true
		}
	}
	return false
}

// UnfiledNotes returns the triage candidates sorted by path.
func (ix *Index) UnfiledNotes() []NoteRef {
	if ix == nil {
		return nil
	}
	return append([]NoteRef(nil), ix.unfiled...)
}

// DisconnectedHubs returns the hubs Home does not reach, largest gain first.
func (ix *Index) DisconnectedHubs() []DisconnectedHub {
	if ix == nil {
		return nil
	}
	return append([]DisconnectedHub(nil), ix.disconnected...)
}

// ConnectedHubs returns the hubs Home reaches, excluding Home, sorted by path.
func (ix *Index) ConnectedHubs() []NoteRef {
	if !ix.Active() {
		return nil
	}
	out := make([]NoteRef, 0, len(ix.connected))
	for key := range ix.connected {
		if key == ix.homeKey {
			continue
		}
		out = append(out, ix.refByKey[key])
	}
	sortRefs(out)
	return out
}

// HubRef is a hub with whether Home reaches it.
type HubRef struct {
	NoteRef
	Connected bool `json:"connected"`
}

// Hubs returns every hub except Home, connected hubs first, then by path.
func (ix *Index) Hubs() []HubRef {
	if ix == nil {
		return nil
	}
	out := make([]HubRef, 0, len(ix.hubs))
	for key := range ix.hubs {
		if key == ix.homeKey {
			continue
		}
		_, connected := ix.connected[key]
		out = append(out, HubRef{NoteRef: ix.refByKey[key], Connected: connected})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Connected != out[j].Connected {
			return out[i].Connected
		}
		return out[i].RelPath < out[j].RelPath
	})
	return out
}

// IsHubRel reports whether the vault-relative path is a hub.
func (ix *Index) IsHubRel(rel string) bool {
	if ix == nil {
		return false
	}
	key, ok := ix.keyByRel[rel]
	if !ok {
		return false
	}
	_, hub := ix.hubs[key]
	return hub
}

// ConnectedHubsAround returns the connected hubs (Home excluded) that share a
// link with the note at rel, in either direction, sorted by path.
func (ix *Index) ConnectedHubsAround(rel string) []string {
	if !ix.Active() {
		return nil
	}
	key, ok := ix.keyByRel[rel]
	if !ok {
		return nil
	}
	seen := map[string]struct{}{}
	var out []string
	for _, next := range ix.adj[key] {
		if next == ix.homeKey {
			continue
		}
		if _, ok := ix.connected[next]; !ok {
			continue
		}
		if _, dup := seen[next]; dup {
			continue
		}
		seen[next] = struct{}{}
		out = append(out, ix.refByKey[next].RelPath)
	}
	sort.Strings(out)
	return out
}

// PreferredProperty returns the hub property the vault uses most often to
// name the hub at rel, or fallback when the hub has never been named by one.
// Ties go to the property listed first in order.
func (ix *Index) PreferredProperty(rel string, order []string, fallback string) string {
	if ix == nil {
		return fallback
	}
	var usage map[string]int
	for key, ref := range ix.refByKey {
		if ref.RelPath == rel {
			usage = ix.propUsage[key]
			break
		}
	}
	best, bestCount := fallback, 0
	for _, prop := range order {
		if c := usage[prop]; c > bestCount {
			best, bestCount = prop, c
		}
	}
	return best
}

func excluded(rel string, opts Options) bool {
	for _, folder := range opts.Exclude {
		if withinFold(rel, folder) {
			return true
		}
	}
	return false
}

// withinFold reports whether rel is folder or lives under it, comparing path
// components case-insensitively.
func withinFold(rel, folder string) bool {
	folder = strings.Trim(folder, "/")
	if folder == "" {
		return false
	}
	want := strings.Split(folder, "/")
	got := strings.Split(rel, "/")
	if len(got) < len(want) {
		return false
	}
	for i := range want {
		if !strings.EqualFold(got[i], want[i]) {
			return false
		}
	}
	return true
}

func hasHubType(front *frontmatter.Map, hubTypes []string) bool {
	if len(hubTypes) == 0 {
		return false
	}
	for _, prop := range []string{"type", "kind"} {
		raw, ok := front.Get(prop)
		if !ok {
			continue
		}
		for _, value := range scalarStrings(raw) {
			if slices.Contains(hubTypes, normType(value)) {
				return true
			}
		}
	}
	return false
}

func normType(s string) string {
	return strings.ToLower(strings.TrimSpace(textnorm.NFC(s)))
}

func scalarStrings(raw any) []string {
	switch v := raw.(type) {
	case string:
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// linkTargets returns the raw wikilink targets inside a frontmatter value.
func linkTargets(raw any) []string {
	var out []string
	for _, s := range scalarStrings(raw) {
		for _, link := range wikilink.Parse(s) {
			if link.Target != "" {
				out = append(out, link.Target)
			}
		}
	}
	return out
}

func relPath(root, p string) string {
	if root == "" {
		return filepath.ToSlash(p)
	}
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return filepath.ToSlash(p)
	}
	return filepath.ToSlash(rel)
}

func noteTitle(n *vault.Note) string {
	base := filepath.Base(n.Path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func sortRefs(refs []NoteRef) {
	sort.Slice(refs, func(i, j int) bool { return refs[i].RelPath < refs[j].RelPath })
}
