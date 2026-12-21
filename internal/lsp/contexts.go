package lsp

import (
	"context"
	"encoding/json"
	"path"
	"sort"
	"strings"

	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/sglavoie/brainnotes/internal/wikilink"
)

// A context is a note that carries a working set: the notes to keep at hand
// for one project or mode, listed as wikilinks in contextNotesKey, and the
// step to resume with in contextNextKey. Both live in the note's own
// frontmatter so they sync with the vault and any tool can read them.
// bn.contextCreate makes one under contextFolder; any note with either key
// counts, and archiving it ends it (Archive is ignored).
const (
	contextNotesKey = "context_notes"
	contextNextKey  = "context_next"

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
}

type contextsResult struct {
	Contexts []contextGroup `json:"contexts"`
}

// handleContexts answers bn/contexts: every note with a working set, by
// title.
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
	sort.Slice(out.Contexts, func(i, j int) bool {
		return strings.ToLower(out.Contexts[i].Hub.Title) < strings.ToLower(out.Contexts[j].Hub.Title)
	})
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
	// URI, when set, names a note the new context starts with.
	URI string `json:"uri,omitempty"`
}

// runContextCreate creates Contexts/<name>.md holding the first step and a
// working set that is empty or holds the note it started from, and answers
// its URI. An existing note is refused.
func (s *Server) runContextCreate(ctx context.Context, args []json.RawMessage) (any, error) {
	a, err := objectArg[contextCreateArgs](args)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(a.Name)
	if err := s.checkContextName(name); err != nil {
		return nil, err
	}
	// A JSON string is a YAML double-quoted scalar, so any text stays a string.
	next, err := json.Marshal(strings.TrimSpace(a.Next))
	if err != nil {
		return nil, errorf(codeInvalidParams, "next: %v", err)
	}
	notes, err := s.startingNotes(a.URI)
	if err != nil {
		return nil, err
	}
	rel := path.Join(contextFolder, name+".md")
	text := "---\n" + contextNotesKey + ": " + notes + "\n" + contextNextKey + ": " + string(next) + "\n---\n\n# " + name + "\n"
	write := noteops.TextRewrite{RelPath: rel, Content: []byte(text)}
	if err := s.commitTexts(ctx, "context-create", s.command("create the context %q", name), []noteops.TextRewrite{write}); err != nil {
		return nil, err
	}
	return map[string]string{"uri": pathToURI(s.ws.abs(rel))}, nil
}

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

// startingNotes is the YAML flow list a new context starts with: empty, or
// the link to the note uri names.
func (s *Server) startingNotes(uri string) (string, error) {
	if uri == "" {
		return "[]", nil
	}
	p, ok := uriToPath(uri)
	if !ok {
		return "", errorf(codeInvalidParams, "not a file URI: %s", uri)
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return "", err
	}
	n := snap.note(s.ws.canonical(p))
	if n == nil {
		return "", errorf(codeInvalidParams, "%s is not a note in the vault", relTo(s.ws.root(), p))
	}
	link, err := json.Marshal("[[" + snap.linkTarget(n) + "]]")
	return "[" + string(link) + "]", err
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
	return s.writeContext(ctx, hub, mutation, "add %q to the context %q", snap.relPath(path), hub.rel)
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
	return s.writeContext(ctx, hub, mutation, "remove %q from the context %q", relTo(s.ws.root(), path), hub.rel)
}

// runContextNext sets the step to resume a context with. Empty text is
// stored as an empty string rather than removed: a note can be a context
// through this key alone, and clearing its step must not end it.
func (s *Server) runContextNext(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[contextNextArgs](args)
	if err != nil {
		return err
	}
	hub, err := s.savedNote(a.Hub)
	if err != nil {
		return err
	}
	mutation := noteops.FrontmatterMutation{Key: contextNextKey, Op: noteops.FrontmatterSet, Value: strings.TrimSpace(a.Text)}
	return s.writeContext(ctx, hub, mutation, "set the next step of %q", hub.rel)
}

func (s *Server) writeContext(ctx context.Context, hub savedNote, m noteops.FrontmatterMutation, format string, args ...any) error {
	_, err := noteops.SetFrontmatter(s.ws.root(), hub.rel, []noteops.FrontmatterMutation{m}, &s.ws.cfg.Frontmatter,
		noteops.WithFrontmatterCommand(s.command(format, args...)),
		noteops.WithFrontmatterContext(ctx))
	s.afterWrite()
	if err != nil {
		return writeFailure(err)
	}
	return nil
}
