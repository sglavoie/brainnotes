package lsp

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/sglavoie/brainnotes/internal/frontmatter"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/sglavoie/brainnotes/internal/wikilink"
)

// A context is a note that carries a working set: the notes to keep at hand
// for one project or mode, listed as wikilinks in contextNotesKey, and the
// step to resume with in contextNextKey. The steps it went through are in
// contextTrailKey, newest first, as "YYYY-MM-DD: step". All live in the
// note's own frontmatter so they sync with the vault and any tool can read
// them. bn.contextCreate makes one under contextFolder; any note with
// contextNotesKey or contextNextKey counts, and archiving it ends it
// (Archive is ignored).
const (
	contextNotesKey = "context_notes"
	contextNextKey  = "context_next"
	contextTrailKey = "context_trail"

	contextTrailMax = 10

	contextFolder = "Contexts"

	commandContextCreate = "bn.contextCreate"
	commandContextAdd    = "bn.contextAdd"
	commandContextRemove = "bn.contextRemove"
	commandContextNext   = "bn.contextNext"
)

type contextGroup struct {
	Hub   viewNote   `json:"hub"`
	Next  string     `json:"next,omitempty"`
	Notes []viewNote `json:"notes"`
	// Missing lists link targets that name no note.
	Missing []string `json:"missing,omitempty"`
	// Trail is the dated steps, newest first. StepSince is the date of the
	// newest, or of the note's last change when there is none.
	Trail     []string `json:"trail"`
	StepSince string   `json:"stepSince"`
}

type contextsResult struct {
	Contexts []contextGroup `json:"contexts"`
}

// handleContexts answers bn/contexts: every note with a working set, in the
// order sortContexts gives.
func (s *Server) handleContexts(context.Context, json.RawMessage) (any, error) {
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	out := contextsResult{Contexts: []contextGroup{}}
	for _, n := range snap.notes {
		if g, ok := s.contextOf(snap, n); ok {
			out.Contexts = append(out.Contexts, g)
		}
	}
	sortContexts(snap, s.ws.canonical(s.ws.abs(contextOrderRel)), out.Contexts)
	return out, nil
}

// contextOf is the note's working set, if it has one.
func (s *Server) contextOf(snap *snapshot, n *vault.Note) (contextGroup, bool) {
	front, err := n.Front()
	if err != nil || front == nil {
		return contextGroup{}, false
	}
	raw, hasNotes := front.Get(contextNotesKey)
	next, hasNext := front.Get(contextNextKey)
	if !hasNotes && !hasNext {
		return contextGroup{}, false
	}
	g := contextGroup{Hub: s.viewNote(snap.relPath(n.Path), "", ""), Notes: []viewNote{}}
	g.Next, _ = next.(string)
	trail, _ := front.Get(contextTrailKey)
	g.Trail, g.StepSince = readTrail(trail, n.Path)
	for _, item := range listItems(raw) {
		paths := snap.itemPaths(item)
		if len(paths) == 0 {
			g.Missing = append(g.Missing, itemText(item))
		}
		for _, p := range paths {
			g.Notes = append(g.Notes, s.viewNote(snap.relPath(p), "", ""))
		}
	}
	return g, true
}

// readTrail is the entries of a trail property and the date of the newest,
// or the file's modification date when it has none.
func readTrail(raw any, file string) ([]string, string) {
	trail, since := []string{}, ""
	for _, item := range listItems(raw) {
		date, step, ok := trailEntry(item)
		if !ok {
			continue
		}
		if since == "" {
			since = date
		}
		trail = append(trail, date+": "+step)
	}
	if since == "" {
		if info, err := os.Stat(file); err == nil {
			since = info.ModTime().Format(time.DateOnly)
		}
	}
	return trail, since
}

// trailEntry splits a "YYYY-MM-DD: step" item. Anything else, such as a
// hand-written line, is no entry.
func trailEntry(item any) (date, step string, ok bool) {
	text, _ := item.(string)
	date, step, ok = strings.Cut(text, ": ")
	if !ok {
		return "", "", false
	}
	_, err := time.Parse(time.DateOnly, date)
	return date, step, err == nil
}

// recordStep is the trail after the step is set on date: the newest entry
// redated when it is the same step, a new first entry otherwise. Items that
// are no entries stay where they are until the cap drops them.
func recordStep(items []any, date, step string) []any {
	entry := date + ": " + step
	out := slices.Clone(items)
	for i, item := range items {
		_, newest, ok := trailEntry(item)
		if !ok {
			continue
		}
		if newest == step {
			out[i] = entry
			return out[:min(len(out), contextTrailMax)]
		}
		break
	}
	out = slices.Insert(out, 0, any(entry))
	return out[:min(len(out), contextTrailMax)]
}

// listItems is a property value as list items: a scalar is a one-item list.
func listItems(raw any) []any {
	switch v := raw.(type) {
	case nil:
		return nil
	case []any:
		return v
	}
	return []any{raw}
}

// itemText is the text of one list item. YAML reads an unquoted [[Note]] as
// a list nested in a list, so that shape is spelled back as the link.
func itemText(item any) string {
	switch v := item.(type) {
	case string:
		return v
	case []any:
		if len(v) == 1 {
			if inner, ok := v[0].([]any); ok && len(inner) == 1 {
				if s, ok := inner[0].(string); ok {
					return "[[" + s + "]]"
				}
			}
		}
	}
	return ""
}

// itemPaths resolves the wikilinks in one list item to note paths.
func (s *snapshot) itemPaths(item any) []string {
	var out []string
	for _, link := range wikilink.Parse(itemText(item)) {
		out = append(out, s.resolve(link)...)
	}
	return out
}

type contextCreateArgs struct {
	Name string `json:"name"`
	Next string `json:"next"`
	// URI and URIs, when set, name the notes the new context starts with;
	// the source, when set, is where they move from.
	URI  string   `json:"uri,omitempty"`
	URIs []string `json:"uris,omitempty"`
	contextSource
}

// runContextCreate creates Contexts/<name>.md holding the first step and a
// working set that is empty or holds the notes it started from, and answers
// its URI. An existing note is refused. Notes that move from a context or
// the pinned list leave it in the same journaled write.
func (s *Server) runContextCreate(ctx context.Context, args []json.RawMessage) (any, error) {
	a, err := objectArg[contextCreateArgs](args)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(a.Name)
	if err := s.checkContextName(name); err != nil {
		return nil, err
	}
	step, err := s.firstStep(strings.TrimSpace(a.Next))
	if err != nil {
		return nil, err
	}
	writes, notes, err := s.startingNotes(a)
	if err != nil {
		return nil, err
	}
	rel := path.Join(contextFolder, name+".md")
	text := "---\n" + contextNotesKey + ": " + notes + "\n" + step + "---\n\n# " + name + "\n"
	writes = append(writes, noteops.TextRewrite{RelPath: rel, Content: []byte(text)})
	if err := s.commitTexts(ctx, "context-create", s.command("create the context %q", name), writes); err != nil {
		return nil, err
	}
	return map[string]string{"uri": pathToURI(s.ws.abs(rel))}, nil
}

// firstStep is the YAML lines of a new context's step and, when it has one,
// its trail. A JSON string is a YAML double-quoted scalar, so any text stays
// a string.
func (s *Server) firstStep(step string) (string, error) {
	next, err := json.Marshal(step)
	if err != nil {
		return "", errorf(codeInvalidParams, "next: %v", err)
	}
	lines := contextNextKey + ": " + string(next) + "\n"
	if step == "" {
		return lines, nil
	}
	trail, err := json.Marshal(recordStep(nil, s.today(), step))
	if err != nil {
		return "", errorf(codeInvalidParams, "next: %v", err)
	}
	return lines + contextTrailKey + ": " + string(trail) + "\n", nil
}

// today is the local date a step is recorded under.
func (s *Server) today() string { return s.ws.now().Format(time.DateOnly) }

// checkContextName refuses a name that is no valid note title, and one an
// existing note already has: a second note with that title would make every
// link to it ambiguous.
func (s *Server) checkContextName(name string) error {
	if err := noteops.ValidateNewTitle(name); err != nil {
		return writeFailure(err)
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return err
	}
	if len(snap.graph.ResolveTarget(name)) > 0 {
		return errorf(codeInvalidParams, "a note titled %q already exists: start the context from it instead", name)
	}
	return nil
}

// startingNotes is the YAML flow list a new context starts with, empty or
// linking the notes a names, and the writes that take those notes out of
// where they came from.
func (s *Server) startingNotes(a contextCreateArgs) ([]noteops.TextRewrite, string, error) {
	uris := a.URIs
	if a.URI != "" {
		uris = append([]string{a.URI}, uris...)
	}
	if len(uris) == 0 {
		return nil, "[]", nil
	}
	p, err := s.newContextPlan()
	if err != nil {
		return nil, "", err
	}
	paths, err := p.paths(uris)
	if err != nil {
		return nil, "", err
	}
	if err := p.leave(a.contextSource, paths); err != nil {
		return nil, "", err
	}
	writes, err := p.writes()
	if err != nil {
		return nil, "", err
	}
	links, err := json.Marshal(p.links(paths))
	return writes, string(links), err
}

type contextNoteArgs struct {
	Hub string `json:"hub"`
	URI string `json:"uri"`
}

type contextNextArgs struct {
	Hub  string `json:"hub"`
	Text string `json:"text"`
}

// contextTarget reads the hub and the note a working-set write names.
func (s *Server) contextTarget(args []json.RawMessage) (savedNote, string, *snapshot, error) {
	a, err := objectArg[contextNoteArgs](args)
	if err != nil {
		return savedNote{}, "", nil, err
	}
	hub, err := s.savedNote(a.Hub)
	if err != nil {
		return savedNote{}, "", nil, err
	}
	path, ok := uriToPath(a.URI)
	if !ok {
		return savedNote{}, "", nil, errorf(codeInvalidParams, "not a file URI: %s", a.URI)
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return savedNote{}, "", nil, err
	}
	if snap.note(hub.path) == nil {
		return savedNote{}, "", nil, errorf(codeInvalidParams, "%s is not a note in the vault", hub.rel)
	}
	return hub, s.ws.canonical(path), snap, nil
}

// runContextAdd adds a note's link to a hub's working set, creating the set
// when the hub has none. A note already in it is left as it is.
func (s *Server) runContextAdd(ctx context.Context, args []json.RawMessage) error {
	hub, path, snap, err := s.contextTarget(args)
	if err != nil {
		return err
	}
	n := snap.note(path)
	switch {
	case n == nil:
		return errorf(codeInvalidParams, "%s is not a note in the vault", relTo(s.ws.root(), path))
	case path == hub.path:
		return errorf(codeInvalidParams, "a context's own note is always part of it")
	}
	front, _ := snap.note(hub.path).Front()
	raw, present := front.Get(contextNotesKey)
	items := listItems(raw)
	for _, item := range items {
		if containsString(snap.itemPaths(item), path) {
			return nil
		}
	}
	link := "[[" + snap.linkTarget(n) + "]]"
	mutation := noteops.FrontmatterMutation{Key: contextNotesKey, Op: noteops.FrontmatterListAdd, Value: []any{link}}
	if _, isList := raw.([]any); present && raw != nil && !isList {
		mutation = noteops.FrontmatterMutation{Key: contextNotesKey, Op: noteops.FrontmatterSet, Value: append(items, link)}
	}
	return s.writeContext(ctx, hub, []noteops.FrontmatterMutation{mutation}, "add %q to the context %q", snap.relPath(path), hub.rel)
}

// runContextRemove drops every item of a hub's working set that links to
// the note, keeping the others as they are written.
func (s *Server) runContextRemove(ctx context.Context, args []json.RawMessage) error {
	hub, path, snap, err := s.contextTarget(args)
	if err != nil {
		return err
	}
	front, _ := snap.note(hub.path).Front()
	raw, _ := front.Get(contextNotesKey)
	kept := []any{}
	for _, item := range listItems(raw) {
		if !containsString(snap.itemPaths(item), path) {
			kept = append(kept, item)
		}
	}
	if len(kept) == len(listItems(raw)) {
		return nil
	}
	mutation := noteops.FrontmatterMutation{Key: contextNotesKey, Op: noteops.FrontmatterSet, Value: kept}
	return s.writeContext(ctx, hub, []noteops.FrontmatterMutation{mutation}, "remove %q from the context %q", relTo(s.ws.root(), path), hub.rel)
}

// runContextNext sets the step to resume a context with. Empty text is
// stored as an empty string rather than removed: a note can be a context
// through this key alone, and clearing its step must not end it. It leaves
// the trail alone; any other step is recorded there in the same write.
func (s *Server) runContextNext(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[contextNextArgs](args)
	if err != nil {
		return err
	}
	hub, err := s.savedNote(a.Hub)
	if err != nil {
		return err
	}
	step := strings.TrimSpace(a.Text)
	mutations := []noteops.FrontmatterMutation{{Key: contextNextKey, Op: noteops.FrontmatterSet, Value: step}}
	if step != "" {
		doc, err := frontmatter.Parse([]byte(hub.text))
		if err != nil {
			return errorf(codeRequestFailed, "read the frontmatter of %s: %v", hub.rel, err)
		}
		raw, _ := doc.Front.Get(contextTrailKey)
		mutations = append(mutations, noteops.FrontmatterMutation{Key: contextTrailKey, Op: noteops.FrontmatterSet, Value: recordStep(listItems(raw), s.today(), step)})
	}
	return s.writeContext(ctx, hub, mutations, "set the next step of %q", hub.rel)
}

// writeContext writes mutations computed from hub, and refuses them when the
// note changed since hub was read: a list planned from older text would drop
// what another window added to it.
func (s *Server) writeContext(ctx context.Context, hub savedNote, mutations []noteops.FrontmatterMutation, format string, args ...any) error {
	_, err := noteops.SetFrontmatter(s.ws.root(), hub.rel, mutations, &s.ws.cfg.Frontmatter,
		noteops.WithFrontmatterRevision(hub.revision),
		noteops.WithFrontmatterCommand(s.command(format, args...)),
		noteops.WithFrontmatterContext(ctx))
	s.afterWrite()
	if noteops.CodeOf(err) == noteops.CodePreviewStale {
		err = noteops.Errorf(noteops.CodeConflict, "%s changed while this was being written: try again", hub.rel)
	}
	if err != nil {
		return writeFailure(err)
	}
	return nil
}
