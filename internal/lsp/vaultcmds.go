package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/pins"
)

// More of the CLI's verbs, carried into the editor: today's daily note,
// unpin, removing a property, moving a note to Trash or Archive, relinking
// broken links and saved views. Writes go through the CLI (`bn today`,
// `bn unpin`, `bn remove`, `bn archive`, `bn relink`) or noteops (unset), so each is the CLI's own
// write, journaled and undoable; the views requests read only.
const (
	commandToday         = "bn.today"
	commandUnpinNote     = "bn.unpinNote"
	commandUnsetProperty = "bn.unsetProperty"
	commandRemoveNote    = "bn.removeNote"
	commandArchiveNote   = "bn.archiveNote"
	commandRelinkNote    = "bn.relinkNote"
	commandRelinkVault   = "bn.relinkVault"
)

type todayArgs struct {
	Template string `json:"template,omitempty"`
}

// runToday opens today's daily note through `bn today --print`, which
// creates it from its template first when it does not exist, then asks the
// client to open it.
func (s *Server) runToday(ctx context.Context, args []json.RawMessage) error {
	var a todayArgs
	if len(args) > 0 {
		var err error
		if a, err = objectArg[todayArgs](args); err != nil {
			return err
		}
	}
	if s.opts.Bn == nil {
		return errorf(codeRequestFailed, "bn today is not available")
	}
	cliArgs := []string{"today", "--print"}
	if a.Template != "" {
		cliArgs = append(cliArgs, "--template", a.Template)
	}
	output, err := s.opts.Bn(ctx, cliArgs...)
	s.afterWrite()
	if err != nil {
		return writeFailure(err)
	}
	created := lastLine(output)
	if created == "" {
		return errorf(codeRequestFailed, "bn today printed no path")
	}
	if !filepath.IsAbs(created) {
		created = s.ws.abs(created)
	}
	s.noteCreated(pathToURI(created))
	return nil
}

func lastLine(output string) string {
	out := strings.TrimSpace(output)
	if i := strings.LastIndexByte(out, '\n'); i >= 0 {
		out = strings.TrimSpace(out[i+1:])
	}
	return out
}

// runUnpinNote unpins a note through `bn unpin`, which removes the property
// rather than writing false.
func (s *Server) runUnpinNote(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[uriArg](args)
	if err != nil {
		return err
	}
	note, err := s.savedNote(a.URI)
	if err != nil {
		return err
	}
	return s.runBn(ctx, "unpin", note.rel)
}

// unpinAction offers to unpin a pinned note.
func (c *docContext) unpinAction() (codeAction, bool) {
	if c.front == nil || c.snap.note(c.path) == nil {
		return codeAction{}, false
	}
	raw, present := c.front.Get(pins.PropertyName)
	if _, kind := pins.Classify(raw, present); kind == pins.NotPinned {
		return codeAction{}, false
	}
	title := fmt.Sprintf("Unpin this note (removes %s: %s)", pins.PropertyName, noteops.FormatPreviewValue(raw))
	return codeAction{Title: title, Kind: "source", Command: &command{
		Title: title, Command: commandUnpinNote, Arguments: []any{uriArg{URI: c.doc.uri}},
	}}, true
}

type unsetPropertyArgs struct {
	URI string `json:"uri"`
	Key string `json:"key"`
}

// runUnsetProperty removes one property from a note, as `bn unset` does.
func (s *Server) runUnsetProperty(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[unsetPropertyArgs](args)
	if err != nil {
		return err
	}
	if strings.TrimSpace(a.Key) == "" {
		return errorf(codeInvalidParams, "no property to remove")
	}
	note, err := s.savedNote(a.URI)
	if err != nil {
		return err
	}
	_, err = noteops.UnsetFrontmatter(s.ws.root(), note.rel, []string{a.Key}, &s.ws.cfg.Frontmatter,
		noteops.WithFrontmatterCommand(s.command("unset %q %q", note.rel, a.Key)),
		noteops.WithFrontmatterContext(ctx))
	s.afterWrite()
	if err != nil {
		return writeFailure(err)
	}
	return nil
}

// unsetPropertyAction offers to remove the property declared on the caret's
// frontmatter line, naming the value it removes.
func (c *docContext) unsetPropertyAction(pos Position) []codeAction {
	if c.front == nil || !c.inFrontmatter(c.li.offset(pos)) {
		return nil
	}
	for key, line := range frontKeyLines(c.text) {
		if line != pos.Line {
			continue
		}
		value, present := c.front.Get(key)
		if !present {
			return nil
		}
		title := fmt.Sprintf("Remove property %s (was %s)", key, noteops.FormatPreviewValue(value))
		return []codeAction{{Title: title, Kind: "refactor.rewrite", Command: &command{
			Title: title, Command: commandUnsetProperty, Arguments: []any{unsetPropertyArgs{URI: c.doc.uri, Key: key}},
		}}}
	}
	return nil
}

// noteRemovedParams is sent after a note moved to Trash, so a client can
// close its tab.
type noteRemovedParams struct {
	URI      string `json:"uri"`
	TrashURI string `json:"trashUri"`
}

// runRemoveNote moves a note to Trash/ through `bn remove --yes`, keeping its
// folder below Trash/ and leaving links to it alone, as the CLI does. The
// code action's title is the preview; `bn undo` restores the note.
func (s *Server) runRemoveNote(ctx context.Context, args []json.RawMessage) error {
	return s.moveNoteAway(ctx, args, "Trash", "bn undo restores it", "remove", "--yes")
}

// runArchiveNote moves a note to Archive/ through `bn archive`, which every
// vault walk skips; restoring it is a manual move back out.
func (s *Server) runArchiveNote(ctx context.Context, args []json.RawMessage) error {
	return s.moveNoteAway(ctx, args, "Archive", "move it back out to restore it", "archive")
}

// moveNoteAway runs the CLI move into folder, then tells the client the note
// is gone with bn/noteRemoved.
func (s *Server) moveNoteAway(ctx context.Context, args []json.RawMessage, folder, hint string, cliArgs ...string) error {
	a, err := objectArg[uriArg](args)
	if err != nil {
		return err
	}
	note, err := s.savedNote(a.URI)
	if err != nil {
		return err
	}
	if s.opts.Bn == nil {
		return errorf(codeRequestFailed, "bn %s is not available", cliArgs[0])
	}
	output, err := s.opts.Bn(ctx, append(cliArgs, note.rel)...)
	s.afterWrite()
	if err != nil {
		return writeFailure(err)
	}
	trash := movedTo(output)
	if trash == "" {
		trash = path.Join(folder, note.rel)
	}
	s.showMessage(messageInfo, fmt.Sprintf("Moved %s to %s; %s", note.rel, trash, hint))
	params := noteRemovedParams{URI: pathToURI(note.path), TrashURI: pathToURI(s.ws.abs(trash))}
	if err := s.out.notify("bn/noteRemoved", params); err != nil {
		s.logf("lsp: notify %s: %v", cliArgs[0], err)
	}
	return nil
}

// movedTo reads the destination from the `removed:` or `archived:` line.
func movedTo(output string) string {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(line, "removed: ")
		if !ok {
			rest, ok = strings.CutPrefix(line, "archived: ")
		}
		if !ok {
			rest, ok = strings.CutPrefix(line, "path: ")
		}
		if ok {
			if _, dest, ok := strings.Cut(rest, " -> "); ok {
				return strings.TrimSpace(dest)
			}
		}
	}
	return ""
}

// trashRel is where `bn remove` moves a note: its own path below Trash/.
func trashRel(rel string) string { return path.Join("Trash", rel) }

// removeAction offers to move the note to Trash, naming where it goes.
func (c *docContext) removeAction() (codeAction, bool) {
	if c.snap.note(c.path) == nil {
		return codeAction{}, false
	}
	rel := c.snap.relPath(c.path)
	title := fmt.Sprintf("Move this note to %s (links to it are left as they are)", trashRel(rel))
	return codeAction{Title: title, Kind: "source", Command: &command{
		Title: title, Command: commandRemoveNote, Arguments: []any{uriArg{URI: c.doc.uri}},
	}}, true
}

// archiveAction offers to move the note to Archive, out of every bn view.
func (c *docContext) archiveAction() (codeAction, bool) {
	if c.snap.note(c.path) == nil {
		return codeAction{}, false
	}
	rel := path.Join("Archive", c.snap.relPath(c.path))
	title := fmt.Sprintf("Archive this note to %s (hidden from bn until moved back)", rel)
	return codeAction{Title: title, Kind: "source", Command: &command{
		Title: title, Command: commandArchiveNote, Arguments: []any{uriArg{URI: c.doc.uri}},
	}}, true
}

// relinkPreview is what `bn relink --dry-run` would change.
type relinkPreview struct {
	// Text is the dry run's output, which is also the receipt the apply
	// step checks: a vault that would now relink differently refuses.
	Text  string `json:"text"`
	Files int    `json:"files"`
	// Skipped counts the unresolved links with no deterministic target.
	Skipped int `json:"skipped"`
}

var relinkSummary = regexp.MustCompile(`would relink (\d+) file\(s\)(?:, (\d+) unresolved skipped)?`)

// planRelink runs `bn relink --dry-run` over one note, or the vault when rel
// is empty.
func (s *Server) planRelink(ctx context.Context, rel string) (relinkPreview, error) {
	if s.opts.Bn == nil {
		return relinkPreview{}, errorf(codeRequestFailed, "bn relink is not available")
	}
	args := []string{"relink", "--dry-run"}
	if rel != "" {
		args = append(args, rel)
	}
	out, err := s.opts.Bn(ctx, args...)
	if err != nil {
		return relinkPreview{}, errorf(codeRequestFailed, "%v", err)
	}
	p := relinkPreview{Text: strings.TrimSpace(out)}
	if m := relinkSummary.FindStringSubmatch(out); m != nil {
		p.Files, _ = strconv.Atoi(m[1])
		p.Skipped, _ = strconv.Atoi(m[2])
	}
	return p, nil
}

// rewriteLines are the dry run's `body:` and `frontmatter` change lines.
func (p relinkPreview) rewriteLines() []string {
	var out []string
	for _, line := range strings.Split(p.Text, "\n") {
		if strings.Contains(line, " -> ") && !strings.HasPrefix(line, "SKIP") {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return out
}

type relinkArgs struct {
	URI     string `json:"uri,omitempty"`
	Preview string `json:"preview"`
}

// relinkNoteAction offers the safe rewrites `bn relink` would make in this
// note, titled with each one. It runs a dry run, so it is offered only when
// a broken link is among the diagnostics the editor asks about.
func (s *Server) relinkNoteAction(ctx context.Context, c *docContext, diags []Diagnostic) []codeAction {
	if s.opts.Bn == nil {
		return nil
	}
	var broken []Diagnostic
	for _, d := range diags {
		if d.Code == codeBrokenLink {
			broken = append(broken, d)
		}
	}
	if len(broken) == 0 {
		return nil
	}
	if _, err := s.savedNote(c.doc.uri); err != nil {
		return nil // the dry run reads the disk, which the buffer disagrees with
	}
	preview, err := s.cachedRelink(ctx, c.snap, c.snap.relPath(c.path))
	if err != nil || preview.Files == 0 {
		return nil
	}
	title := "Relink safely (" + strings.Join(preview.rewriteLines(), "; ") + ")"
	return []codeAction{{Title: title, Kind: "quickfix", Diagnostics: broken, Command: &command{
		Title: title, Command: commandRelinkNote, Arguments: []any{relinkArgs{URI: c.doc.uri, Preview: preview.Text}},
	}}}
}

// relinkCache keeps a note's relink dry run for as long as the snapshot it
// was made against: an editor asks for code actions on every caret move, and
// the dry run is a CLI run. Any change to the vault or an open note builds a
// new snapshot, and with it an empty cache.
type relinkCache struct {
	snap  *snapshot
	byRel map[string]relinkPreview
}

func (s *Server) cachedRelink(ctx context.Context, snap *snapshot, rel string) (relinkPreview, error) {
	if s.relinks.snap != snap {
		s.relinks = relinkCache{snap: snap, byRel: map[string]relinkPreview{}}
	}
	if p, ok := s.relinks.byRel[rel]; ok {
		return p, nil
	}
	p, err := s.planRelink(ctx, rel)
	if err == nil {
		s.relinks.byRel[rel] = p
	}
	return p, err
}

// runRelinkNote applies `bn relink` to one note after checking the dry run
// still says what the action previewed.
func (s *Server) runRelinkNote(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[relinkArgs](args)
	if err != nil {
		return err
	}
	note, err := s.savedNote(a.URI)
	if err != nil {
		return err
	}
	return s.applyRelink(ctx, note.rel, a.Preview)
}

// handleRelinkPreview answers bn/relinkPreview: the dry run of `bn relink`
// over the whole vault, read only. Its text is the receipt bn.relinkVault
// takes.
func (s *Server) handleRelinkPreview(ctx context.Context, _ json.RawMessage) (any, error) {
	return s.planRelink(ctx, "")
}

// runRelinkVault applies `bn relink` to the vault after checking the dry run
// still matches the preview the client showed. Every open note must be
// saved, since relink rewrites any of them on disk.
func (s *Server) runRelinkVault(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[relinkArgs](args)
	if err != nil {
		return err
	}
	if dirty := s.unsavedNotes(); len(dirty) > 0 {
		return unsavedError(dirty, "save these notes first, since relink rewrites links on disk: %s", titles(dirty))
	}
	return s.applyRelink(ctx, "", a.Preview)
}

func (s *Server) applyRelink(ctx context.Context, rel, preview string) error {
	if strings.TrimSpace(preview) == "" {
		return errorf(codeInvalidParams, "relink needs the preview it applies; ask for one first")
	}
	current, err := s.planRelink(ctx, rel)
	if err != nil {
		return err
	}
	if current.Text != strings.TrimSpace(preview) {
		return writeFailure(noteops.Errorf(noteops.CodeConflict, "the vault changed since the relink preview; preview again"))
	}
	if current.Files == 0 {
		return errorf(codeRequestFailed, "nothing to relink")
	}
	args := []string{"relink"}
	if rel != "" {
		args = append(args, rel)
	}
	return s.runBn(ctx, args...)
}

// savedView is one [[views]] entry, as `bn views --json` reports it.
type savedView struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Query       string `json:"query"`
	Status      string `json:"status"`
	Error       string `json:"error,omitempty"`
}

// handleViews answers bn/views: the saved views and whether each still
// compiles, through `bn views --json`. Read only.
func (s *Server) handleViews(ctx context.Context, _ json.RawMessage) (any, error) {
	if s.opts.Bn == nil {
		return nil, errorf(codeRequestFailed, "bn views is not available")
	}
	out, runErr := s.opts.Bn(ctx, "views", "--json")
	views := []savedView{}
	if err := json.Unmarshal([]byte(firstJSON(out)), &views); err != nil {
		if runErr != nil {
			return nil, errorf(codeRequestFailed, "%v", runErr)
		}
		return nil, errorf(codeRequestFailed, "read bn views output: %v", err)
	}
	return views, nil
}

type viewNotesArgs struct {
	Name string `json:"name"`
}

// savedViewNote is one note a saved view selects.
type savedViewNote struct {
	URI     string `json:"uri"`
	Title   string `json:"title"`
	RelPath string `json:"relPath"`
}

// handleViewNotes answers bn/viewNotes: the notes a saved view selects, in
// its order, through `bn find --view <name> --json`, the CLI's own view
// execution. Read only.
func (s *Server) handleViewNotes(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[viewNotesArgs](params)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.Name) == "" {
		return nil, errorf(codeInvalidParams, "no view named")
	}
	if s.opts.Bn == nil {
		return nil, errorf(codeRequestFailed, "bn find is not available")
	}
	out, runErr := s.opts.Bn(ctx, "find", "--view", p.Name, "--json")
	if runErr != nil {
		return nil, errorf(codeRequestFailed, "%v", runErr)
	}
	var found []struct {
		Path    string `json:"path"`
		AbsPath string `json:"abs_path"`
		Title   string `json:"title"`
	}
	if err := json.Unmarshal([]byte(firstJSON(out)), &found); err != nil {
		return nil, errorf(codeRequestFailed, "read bn find output: %v", err)
	}
	notes := make([]savedViewNote, 0, len(found))
	for _, f := range found {
		notes = append(notes, savedViewNote{URI: pathToURI(f.AbsPath), Title: f.Title, RelPath: f.Path})
	}
	return notes, nil
}
