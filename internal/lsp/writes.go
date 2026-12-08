package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/filing"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/recall"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// Commands added beside create and repair. Each takes one object argument.
const (
	commandFileUnderHub    = "bn.fileUnderHub"
	commandSetProperty     = "bn.setProperty"
	commandPinNote         = "bn.pinNote"
	commandRetargetLink    = "bn.retargetLink"
	commandExtractNote     = "bn.extractNote"
	commandRelatedFeedback = "bn.relatedFeedback"
	commandNewNote         = "bn.newNote"
	commandRelinkRenamed   = "bn.relinkRenamed"
)

// objectArg decodes a command's single object argument.
func objectArg[T any](args []json.RawMessage) (T, error) {
	var v T
	if len(args) != 1 {
		return v, errorf(codeInvalidParams, "want one argument, got %d", len(args))
	}
	if err := json.Unmarshal(args[0], &v); err != nil {
		return v, errorf(codeInvalidParams, "argument: %v", err)
	}
	return v, nil
}

// savedNote is a note as it is on disk, after checking the editor holds no
// unsaved change to it: the server writes the disk, and a buffer that
// disagreed with it would be overwritten on its next save.
type savedNote struct {
	path, rel, text, revision string
}

func (s *Server) savedNote(uri string) (savedNote, error) {
	path, ok := uriToPath(uri)
	if !ok {
		return savedNote{}, errorf(codeInvalidParams, "not a file URI: %s", uri)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return savedNote{}, errorf(codeRequestFailed, "read %s: %v", noteTitle(path), err)
	}
	if doc := s.docs.byFilePath(path); doc != nil && doc.text != string(data) {
		return savedNote{}, unsavedError([]*document{doc}, "save %s first: this change is written to disk", noteTitle(path))
	}
	canonical := s.ws.canonical(path)
	return savedNote{path: canonical, rel: relTo(s.ws.root(), canonical), text: string(data), revision: vault.HashBytes(data)}, nil
}

// codeUnsaved is the data code of a write refused because open documents
// differ from the disk. data.uris names them in the editor's spelling, so a
// client can save them and send the same request again.
const codeUnsaved = "unsaved"

func unsavedError(docs []*document, format string, args ...any) *rpcError {
	rerr := errorf(codeRequestFailed, format, args...)
	rerr.Data = &rpcErrorData{Code: codeUnsaved}
	for _, d := range docs {
		rerr.Data.URIs = append(rerr.Data.URIs, d.uri)
	}
	return rerr
}

// unsavedOf is the unsaved-error behind err, if any.
func unsavedOf(err error) (*rpcError, bool) {
	var rerr *rpcError
	if errors.As(err, &rerr) && rerr.Data != nil && rerr.Data.Code == codeUnsaved {
		return rerr, true
	}
	return nil, false
}

// titles lists the documents' note titles for a message.
func titles(docs []*document) string {
	out := make([]string, len(docs))
	for i, d := range docs {
		out[i] = noteTitle(d.path)
	}
	return strings.Join(out, ", ")
}

// command spells the journal command for a write.
func (s *Server) command(format string, args ...any) string {
	return s.opts.Command + " " + fmt.Sprintf(format, args...)
}

// commitTexts writes planned files through noteops.RewriteNoteTexts: one
// transaction, one journal entry, one Git snapshot.
func (s *Server) commitTexts(ctx context.Context, operation, command string, writes []noteops.TextRewrite) error {
	_, err := noteops.RewriteNoteTexts(s.ws.root(), operation, writes,
		noteops.WithTextRewriteCommand(command), noteops.WithTextRewriteContext(ctx))
	s.afterWrite()
	if err != nil {
		return writeFailure(err)
	}
	return nil
}

type fileUnderHubArgs struct {
	URI      string `json:"uri"`
	Hub      string `json:"hub"`
	Property string `json:"property"`
}

// runFileUnderHub adds `[[Hub]]` to one hub property of a note: the browser's
// file-to-hub change (a scalar becomes a two-item list, a missing property a
// one-item list), written through noteops.SetFrontmatter.
func (s *Server) runFileUnderHub(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[fileUnderHubArgs](args)
	if err != nil {
		return err
	}
	note, err := s.savedNote(a.URI)
	if err != nil {
		return err
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return err
	}
	mutation, err := snap.filingMutation(note, a.Hub, a.Property)
	if err != nil {
		return err
	}
	_, err = noteops.SetFrontmatter(s.ws.root(), note.rel, []noteops.FrontmatterMutation{mutation}, &s.ws.cfg.Frontmatter,
		noteops.WithFrontmatterCommand(s.command("file %q under %q", note.rel, a.Hub)),
		noteops.WithFrontmatterContext(ctx))
	s.afterWrite()
	if err != nil {
		return writeFailure(err)
	}
	s.showMessage(messageInfo, fmt.Sprintf("Filed %s under %s (%s)", noteTitle(note.rel), noteTitle(a.Hub), a.Property))
	return nil
}

// filingMutation plans the frontmatter change that files note under hubRel.
func (s *snapshot) filingMutation(note savedNote, hubRel, prop string) (noteops.FrontmatterMutation, error) {
	hub, err := s.checkFiling(note, hubRel, prop)
	if err != nil {
		return noteops.FrontmatterMutation{}, err
	}
	link := "[[" + s.linkTarget(hub) + "]]"
	n := s.note(note.path)
	if n == nil {
		return noteops.FrontmatterMutation{}, errorf(codeInvalidParams, "%s is not a note in the vault", note.rel)
	}
	front, err := n.Front()
	if err != nil {
		return noteops.FrontmatterMutation{}, errorf(codeRequestFailed, "%s: %v", note.rel, err)
	}
	if before, present := front.Get(prop); present {
		if scalar, ok := before.(string); ok && strings.TrimSpace(scalar) != "" {
			return noteops.FrontmatterMutation{Key: prop, Op: noteops.FrontmatterSet, Value: []any{scalar, link}}, nil
		}
	}
	return noteops.FrontmatterMutation{Key: prop, Op: noteops.FrontmatterListAdd, Value: []any{link}}, nil
}

// checkFiling refuses what the browser's filing write refuses: a property
// that is not a hub property or is declared non-list, a missing hub, and
// filing a note under itself.
func (s *snapshot) checkFiling(note savedNote, hubRel, prop string) (*vault.Note, error) {
	if prop == "" || !containsString(filing.Properties(s.cfg), prop) {
		return nil, errorf(codeInvalidParams, "%q is not a hub property", prop)
	}
	if def, ok := s.cfg.Frontmatter.Definition(prop); ok && def.Type != "" && def.Type != config.KindList {
		return nil, errorf(codeRequestFailed, "%s is declared as %s, not a list", prop, def.Type)
	}
	hub := s.note(s.absPath(hubRel))
	switch {
	case hub == nil:
		return nil, errorf(codeInvalidParams, "no hub at %s", hubRel)
	case hub.Path == note.path:
		return nil, errorf(codeInvalidParams, "a note cannot be filed under itself")
	}
	return hub, nil
}

// linkTarget is the link text for a note: its title when the title alone
// resolves to it, otherwise its path without the extension.
func (s *snapshot) linkTarget(n *vault.Note) string {
	title := n.Title()
	if keys := s.graph.ResolveTarget(title); len(keys) == 1 && keys[0] == s.graph.KeyForNote(n) {
		return title
	}
	rel := s.relPath(n.Path)
	return strings.TrimSuffix(rel, extOf(rel))
}

func extOf(rel string) string {
	if i := strings.LastIndexByte(rel, '.'); i > strings.LastIndexByte(rel, '/') {
		return rel[i:]
	}
	return ""
}

func (s *snapshot) absPath(rel string) string { return filepath.Join(s.root, filepath.FromSlash(rel)) }

type setPropertyArgs struct {
	URI   string `json:"uri"`
	Key   string `json:"key"`
	Value string `json:"value"`
}

// runSetProperty sets one property the way `bn set note key=value` does,
// coercing the value by the property's declared type.
func (s *Server) runSetProperty(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[setPropertyArgs](args)
	if err != nil {
		return err
	}
	note, err := s.savedNote(a.URI)
	if err != nil {
		return err
	}
	mutation, err := noteops.NewFrontmatterMutation(a.Key, "=", a.Value, "", &s.ws.cfg.Frontmatter)
	if err != nil {
		return writeFailure(err)
	}
	_, err = noteops.SetFrontmatter(s.ws.root(), note.rel, []noteops.FrontmatterMutation{mutation}, &s.ws.cfg.Frontmatter,
		noteops.WithFrontmatterCommand(s.command("set %q %q", note.rel, a.Key+"="+a.Value)),
		noteops.WithFrontmatterContext(ctx))
	s.afterWrite()
	if err != nil {
		return writeFailure(err)
	}
	return nil
}

type uriArg struct {
	URI string `json:"uri"`
}

// runPinNote pins a note through `bn pin`, which ranks it after the last pin.
func (s *Server) runPinNote(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[uriArg](args)
	if err != nil {
		return err
	}
	note, err := s.savedNote(a.URI)
	if err != nil {
		return err
	}
	return s.runBn(ctx, "pin", note.rel)
}

// runBn runs a bn subcommand through Options.Bn and reports its output.
func (s *Server) runBn(ctx context.Context, args ...string) error {
	if s.opts.Bn == nil {
		return errorf(codeRequestFailed, "bn %s is not available", args[0])
	}
	output, err := s.opts.Bn(ctx, args...)
	s.afterWrite()
	if err != nil {
		return writeFailure(err)
	}
	if summary := strings.TrimSpace(output); summary != "" {
		s.showMessage(messageInfo, summary)
	}
	return nil
}

type newNoteArgs struct {
	Template string `json:"template"`
	Title    string `json:"title"`
}

// runNewNote creates a note from a template through `bn new`, then asks the
// client to open it.
func (s *Server) runNewNote(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[newNoteArgs](args)
	if err != nil {
		return err
	}
	if s.opts.Bn == nil {
		return errorf(codeRequestFailed, "bn new is not available")
	}
	output, err := s.opts.Bn(ctx, "new", a.Template, a.Title)
	s.afterWrite()
	if err != nil {
		return writeFailure(err)
	}
	created := strings.TrimSpace(output)
	if i := strings.LastIndexByte(created, '\n'); i >= 0 {
		created = strings.TrimSpace(created[i+1:])
	}
	if created != "" {
		if !filepath.IsAbs(created) {
			created = s.ws.abs(created)
		}
		s.noteCreated(pathToURI(created))
	}
	return nil
}

type relatedFeedbackArgs struct {
	Source    string `json:"source"`
	Candidate string `json:"candidate"`
	State     string `json:"state"`
	// Until is the local date (YYYY-MM-DD) a "later" snooze ends.
	Until string `json:"until,omitempty"`
}

// runRelatedFeedback records useful, dismissed, later or clear for a pair, as
// `bn related feedback` does, in the recall sidecar.
func (s *Server) runRelatedFeedback(args []json.RawMessage) error {
	a, err := objectArg[relatedFeedbackArgs](args)
	if err != nil {
		return err
	}
	source, ok1 := uriToPath(a.Source)
	candidate, ok2 := uriToPath(a.Candidate)
	if !ok1 || !ok2 {
		return errorf(codeInvalidParams, "source and candidate must be file URIs")
	}
	state := recall.FeedbackState(a.State)
	if !state.Valid() {
		return errorf(codeInvalidParams, "unknown feedback state %q", a.State)
	}
	now := s.ws.now()
	var until time.Time
	if state == recall.FeedbackLater {
		day, err := time.ParseInLocation("2006-01-02", a.Until, now.Location())
		if err != nil {
			return errorf(codeInvalidParams, "until: want a YYYY-MM-DD date: %v", err)
		}
		until = day
	}
	store := recall.NewStateStore(s.ws.root(), recall.WithClock(func() time.Time { return now }))
	root := s.ws.root()
	err = store.SetFeedback(relTo(root, s.ws.canonical(source)), relTo(root, s.ws.canonical(candidate)), state, until)
	s.ws.recall = nil // the ranker reads the feedback it just changed
	if err != nil {
		return writeFailure(fmt.Errorf("related feedback: %w", err))
	}
	return nil
}
