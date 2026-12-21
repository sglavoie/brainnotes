package lsp

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/sglavoie/brainnotes/internal/frontmatter"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/pins"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// Drag and drop in the Contexts view. A drop that changes several notes (the
// context a note leaves and the one it joins, a pin and a working set) is one
// noteops.RewriteNoteTexts call, so it lands whole and one `bn undo` takes it
// back. The order of the contexts themselves is the contextsKey list of
// wikilinks in contextOrderRel.
const (
	contextsKey     = "contexts"
	contextOrderRel = contextFolder + "/Contexts.md"

	commandContextPlace = "bn.contextPlace"
	commandContextOrder = "bn.contextOrder"
)

// contextSource says where dropped notes come from, so a drop moves them:
// From is the context they leave, Unpin means they leave the pinned list.
type contextSource struct {
	From  string `json:"from,omitempty"`
	Unpin bool   `json:"unpin,omitempty"`
}

type contextPlaceArgs struct {
	URIs []string `json:"uris"`
	// Hub is the context the notes join, before the note Before names (at
	// the end without it). Pin instead pins them, after the last pin.
	Hub    string `json:"hub,omitempty"`
	Before string `json:"before,omitempty"`
	Pin    bool   `json:"pin,omitempty"`
	contextSource
}

type contextOrderArgs struct {
	Hubs []string `json:"hubs"`
}

// contextPlan gathers frontmatter edits per note and renders them as text
// rewrites, each pinned to the revision it was planned against.
type contextPlan struct {
	s     *Server
	snap  *snapshot
	rels  []string
	notes map[string]savedNote
	edits map[string][]func(*frontmatter.Map) (bool, error)
}

func (s *Server) newContextPlan() (*contextPlan, error) {
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	return &contextPlan{s: s, snap: snap, notes: map[string]savedNote{}, edits: map[string][]func(*frontmatter.Map) (bool, error){}}, nil
}

// edit queues f for the note at uri; f reports whether it changed anything.
func (p *contextPlan) edit(uri string, f func(*frontmatter.Map) (bool, error)) error {
	n, err := p.s.savedNote(uri)
	if err != nil {
		return err
	}
	if _, seen := p.notes[n.rel]; !seen {
		p.rels = append(p.rels, n.rel)
		p.notes[n.rel] = n
	}
	p.edits[n.rel] = append(p.edits[n.rel], f)
	return nil
}

// writes renders every note whose edits changed it; the body is kept verbatim.
func (p *contextPlan) writes() ([]noteops.TextRewrite, error) {
	var out []noteops.TextRewrite
	for _, rel := range p.rels {
		n := p.notes[rel]
		note, err := vault.NewNoteFromSource(p.s.ws.root(), n.path, []byte(n.text))
		if err != nil {
			return nil, writeFailure(err)
		}
		front, err := note.Front()
		if err != nil {
			return nil, writeFailure(err)
		}
		changed := false
		for _, f := range p.edits[rel] {
			c, err := f(front)
			if err != nil {
				return nil, err
			}
			changed = changed || c
		}
		if !changed {
			continue
		}
		data, err := note.Marshal(&p.s.ws.cfg.Frontmatter)
		if err != nil {
			return nil, writeFailure(err)
		}
		if string(data) == n.text {
			continue
		}
		out = append(out, noteops.TextRewrite{RelPath: rel, Content: data, Revision: n.revision})
	}
	return out, nil
}

// paths resolves the dropped notes' URIs, refusing one that is no vault note.
func (p *contextPlan) paths(uris []string) ([]string, error) {
	if len(uris) == 0 {
		return nil, errorf(codeInvalidParams, "no notes to place")
	}
	out := make([]string, 0, len(uris))
	for _, uri := range uris {
		raw, ok := uriToPath(uri)
		if !ok {
			return nil, errorf(codeInvalidParams, "not a file URI: %s", uri)
		}
		path := p.s.ws.canonical(raw)
		if p.snap.note(path) == nil {
			return nil, errorf(codeInvalidParams, "%s is not a note in the vault", relTo(p.s.ws.root(), raw))
		}
		if !containsString(out, path) {
			out = append(out, path)
		}
	}
	return out, nil
}

// setList writes key through the frontmatter mutation path, so a declared
// wikilink property is normalized as every other write does it.
func (p *contextPlan) setList(front *frontmatter.Map, key string, items []any) (bool, error) {
	m := noteops.FrontmatterMutation{Key: key, Op: noteops.FrontmatterSet, Value: items}
	changed, err := noteops.ApplyFrontmatterMutation(front, m, &p.s.ws.cfg.Frontmatter)
	if err != nil {
		return false, writeFailure(err)
	}
	return changed, nil
}

// without is a working set minus every item that links to one of paths.
func (p *contextPlan) without(raw any, paths []string) []any {
	kept := []any{}
	for _, item := range listItems(raw) {
		linked := false
		for _, path := range p.snap.itemPaths(item) {
			linked = linked || containsString(paths, path)
		}
		if !linked {
			kept = append(kept, item)
		}
	}
	return kept
}

// leave queues the edits that take the notes out of where they came from.
func (p *contextPlan) leave(src contextSource, paths []string) error {
	if src.From != "" {
		err := p.edit(src.From, func(front *frontmatter.Map) (bool, error) {
			raw, present := front.Get(contextNotesKey)
			if kept := p.without(raw, paths); present && len(kept) != len(listItems(raw)) {
				return p.setList(front, contextNotesKey, kept)
			}
			return false, nil
		})
		if err != nil {
			return err
		}
	}
	if !src.Unpin {
		return nil
	}
	for _, path := range paths {
		err := p.edit(pathToURI(path), func(front *frontmatter.Map) (bool, error) {
			_, present := front.Get(pins.PropertyName)
			front.Unset(pins.PropertyName)
			return present, nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// links spells the notes as wikilinks, as a working set lists them.
func (p *contextPlan) links(paths []string) []any {
	out := make([]any, len(paths))
	for i, path := range paths {
		out[i] = "[[" + p.snap.linkTarget(p.snap.note(path)) + "]]"
	}
	return out
}

// join queues the edit that puts the notes into hub's working set before the
// note at before (at the end when it is not there), moving any already in it.
func (p *contextPlan) join(hub, before string, paths []string) error {
	h, err := p.s.savedNote(hub)
	if err != nil {
		return err
	}
	if containsString(paths, h.path) {
		return errorf(codeInvalidParams, "a context's own note is always part of it")
	}
	beforePath := ""
	if raw, ok := uriToPath(before); ok && before != "" {
		beforePath = p.s.ws.canonical(raw)
	}
	links := p.links(paths)
	return p.edit(hub, func(front *frontmatter.Map) (bool, error) {
		raw, _ := front.Get(contextNotesKey)
		kept := p.without(raw, paths)
		at := len(kept)
		for i, item := range kept {
			if containsString(p.snap.itemPaths(item), beforePath) {
				at = i
				break
			}
		}
		items := append(append(append([]any{}, kept[:at]...), links...), kept[at:]...)
		if _, isList := raw.([]any); isList && sameItems(raw.([]any), items) {
			return false, nil
		}
		return p.setList(front, contextNotesKey, items)
	})
}

func sameItems(a, b []any) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if itemText(a[i]) != itemText(b[i]) {
			return false
		}
	}
	return true
}

// pin queues the rank writes that append each unpinned note to the pinned
// list in turn, as `bn pin` would one by one; a note already pinned keeps
// its place.
func (p *contextPlan) pin(paths []string) error {
	entries := pins.List(p.snap.root, p.snap.notes)
	for _, path := range paths {
		rel := p.snap.relPath(path)
		if pinnedEntry(entries, rel) >= 0 {
			continue
		}
		plan, err := pins.PlanAppend(entries, rel)
		if err != nil {
			return writeFailure(err)
		}
		for _, a := range plan.Assignments {
			if err := p.rank(a); err != nil {
				return err
			}
			if i := pinnedEntry(entries, a.RelPath); i >= 0 {
				entries[i].Rank, entries[i].Kind = a.Rank, pins.Ranked
			} else {
				entries = append(entries, pins.Entry{RelPath: a.RelPath, Rank: a.Rank, Kind: pins.Ranked})
			}
		}
	}
	return nil
}

func pinnedEntry(entries []pins.Entry, rel string) int {
	for i, e := range entries {
		if e.RelPath == rel {
			return i
		}
	}
	return -1
}

// rank queues one pin rank, typed as a float as `bn pin` writes it.
func (p *contextPlan) rank(a pins.Assignment) error {
	m, err := noteops.NewFrontmatterMutation(pins.PropertyName, "=", strconv.FormatFloat(a.Rank, 'f', -1, 64), "float", &p.s.ws.cfg.Frontmatter)
	if err != nil {
		return writeFailure(err)
	}
	return p.edit(pathToURI(p.s.ws.abs(a.RelPath)), func(front *frontmatter.Map) (bool, error) {
		changed, err := noteops.ApplyFrontmatterMutation(front, m, &p.s.ws.cfg.Frontmatter)
		if err != nil {
			return false, writeFailure(err)
		}
		return changed, nil
	})
}

// commit writes the plan's changes, and extra (a note it creates) alongside,
// as one journaled rewrite. A plan that changes nothing writes nothing.
func (p *contextPlan) commit(ctx context.Context, operation, command string, extra ...noteops.TextRewrite) error {
	writes, err := p.writes()
	if err != nil {
		return err
	}
	writes = append(writes, extra...)
	if len(writes) == 0 {
		return nil
	}
	return p.s.commitTexts(ctx, operation, command, writes)
}

// runContextPlace places dropped notes in a context or the pinned list,
// taking them out of where they came from, in one journaled write.
func (s *Server) runContextPlace(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[contextPlaceArgs](args)
	if err != nil {
		return err
	}
	p, n, err := s.planPlace(a)
	if err != nil {
		return err
	}
	where := "the pinned list"
	if !a.Pin {
		where = "the context " + strconv.Quote(s.relOfURI(a.Hub))
	}
	return p.commit(ctx, "context-place", s.command("place %d note(s) in %s", n, where))
}

// planPlace plans a drop and answers how many notes it places.
func (s *Server) planPlace(a contextPlaceArgs) (*contextPlan, int, error) {
	if (a.Hub == "") == !a.Pin {
		return nil, 0, errorf(codeInvalidParams, "name either a context or the pinned list")
	}
	p, err := s.newContextPlan()
	if err != nil {
		return nil, 0, err
	}
	paths, err := p.paths(a.URIs)
	if err != nil {
		return nil, 0, err
	}
	if a.Pin && a.Unpin {
		return p, len(paths), nil // from the pinned list back onto it: nothing moves
	}
	if err := p.leave(a.contextSource, paths); err != nil {
		return nil, 0, err
	}
	if a.Pin {
		return p, len(paths), p.pin(paths)
	}
	return p, len(paths), p.join(a.Hub, a.Before, paths)
}

func (s *Server) relOfURI(uri string) string {
	raw, _ := uriToPath(uri)
	return relTo(s.ws.root(), s.ws.canonical(raw))
}

// runContextOrder writes the order of the contexts as the contextsKey list of
// contextOrderRel, creating that note the first time.
func (s *Server) runContextOrder(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[contextOrderArgs](args)
	if err != nil {
		return err
	}
	p, err := s.newContextPlan()
	if err != nil {
		return err
	}
	paths, err := p.paths(a.Hubs)
	if err != nil {
		return err
	}
	links := p.links(paths)
	command := s.command("order the contexts")
	abs := s.ws.canonical(s.ws.abs(contextOrderRel))
	if p.snap.note(abs) == nil {
		created, err := p.orderNote(abs, links)
		if err != nil {
			return err
		}
		return p.commit(ctx, "context-order", command, created)
	}
	err = p.edit(pathToURI(abs), func(front *frontmatter.Map) (bool, error) { return p.setList(front, contextsKey, links) })
	if err != nil {
		return err
	}
	return p.commit(ctx, "context-order", command)
}

// orderNote is contextOrderRel, created holding links.
func (p *contextPlan) orderNote(abs string, links []any) (noteops.TextRewrite, error) {
	text := "\n# Contexts\n\nThe order of the Contexts view, which drag and drop changes.\n"
	note, err := vault.NewNoteFromSource(p.s.ws.root(), abs, []byte(text))
	if err != nil {
		return noteops.TextRewrite{}, writeFailure(err)
	}
	front, _ := note.Front()
	if _, err := p.setList(front, contextsKey, links); err != nil {
		return noteops.TextRewrite{}, err
	}
	data, err := note.Marshal(&p.s.ws.cfg.Frontmatter)
	if err != nil {
		return noteops.TextRewrite{}, writeFailure(err)
	}
	return noteops.TextRewrite{RelPath: contextOrderRel, Content: data}, nil
}

// sortContexts puts the contexts in the order contextOrderRel lists, and
// those it does not list after them by title.
func sortContexts(snap *snapshot, orderPath string, groups []contextGroup) {
	rank := map[string]int{}
	if n := snap.note(orderPath); n != nil {
		if front, err := n.Front(); err == nil && front != nil {
			raw, _ := front.Get(contextsKey)
			for _, item := range listItems(raw) {
				for _, p := range snap.itemPaths(item) {
					if _, seen := rank[snap.relPath(p)]; !seen {
						rank[snap.relPath(p)] = len(rank)
					}
				}
			}
		}
	}
	sort.SliceStable(groups, func(i, j int) bool {
		ri, iListed := rank[groups[i].Hub.RelPath]
		rj, jListed := rank[groups[j].Hub.RelPath]
		if iListed != jListed {
			return iListed
		}
		if iListed {
			return ri < rj
		}
		return strings.ToLower(groups[i].Hub.Title) < strings.ToLower(groups[j].Hub.Title)
	})
}
