package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/threads"
)

// Commands and requests that carry the CLI's other verbs into the editor:
// capture, move, collecting a passage into an idea thread, a research
// context packet and full-text search. Writes go through the CLI (capture,
// move) or noteops (threads); the requests read only.
const (
	commandCapture     = "bn.capture"
	commandMoveNote    = "bn.moveNote"
	commandAddToThread = "bn.addToThread"
	// maxThreadActions bounds the threads a selection is offered.
	maxThreadActions = 3
	// threadGroupDefault is the group a code action collects a passage into.
	threadGroupDefault = "Evidence"
)

type captureArgs struct {
	Text string `json:"text"`
}

// runCapture appends a line to the inbox note through `bn capture`. It
// refuses while the inbox is open with unsaved changes, since the capture
// rewrites it on disk.
func (s *Server) runCapture(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[captureArgs](args)
	if err != nil {
		return err
	}
	text := strings.Join(strings.Fields(a.Text), " ")
	if text == "" {
		return errorf(codeInvalidParams, "nothing to capture")
	}
	inbox := s.ws.abs(s.ws.cfg.Capture.InboxNote)
	if doc := s.docs.byFilePath(inbox); doc != nil {
		if _, err := s.savedNote(doc.uri); err != nil {
			return err
		}
	}
	return s.runBn(ctx, "capture", text)
}

// captureAction offers to capture a body selection to the inbox.
func (c *docContext) captureAction(r Range) []codeAction {
	start, end := c.li.offset(r.Start), c.li.offset(r.End)
	if start >= end || start < c.layout.bodyStart {
		return nil
	}
	text := strings.Join(strings.Fields(c.text[start:end]), " ")
	if text == "" {
		return nil
	}
	title := fmt.Sprintf("Capture selection to %s", c.snap.cfg.Capture.InboxNote)
	return []codeAction{{Title: title, Kind: "source", Command: &command{
		Title: title, Command: commandCapture, Arguments: []any{captureArgs{Text: text}},
	}}}
}

type moveNoteArgs struct {
	URI    string `json:"uri"`
	Folder string `json:"folder"`
}

// runMoveNote moves a note to another folder through `bn move`, which
// rewrites folder-qualified links to it, then tells the client where the
// note went. Every open note must be saved: links are rewritten on disk.
func (s *Server) runMoveNote(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[moveNoteArgs](args)
	if err != nil {
		return err
	}
	note, err := s.savedNote(a.URI)
	if err != nil {
		return err
	}
	if dirty := s.unsavedNotes(); len(dirty) > 0 {
		return errorf(codeRequestFailed, "save these notes first, since the move rewrites links on disk: %s", strings.Join(dirty, ", "))
	}
	folder := strings.Trim(strings.TrimSpace(a.Folder), "/")
	if folder == "" {
		folder = "."
	}
	if err := s.runBn(ctx, "move", note.rel, folder); err != nil {
		return err
	}
	newRel := path.Join(folder, path.Base(note.rel))
	if err := s.out.notify("bn/noteRenamed", noteRenamedParams{OldURI: pathToURI(note.path), NewURI: pathToURI(s.ws.abs(newRel))}); err != nil {
		s.logf("lsp: notify move: %v", err)
	}
	return nil
}

// threadSummary is one idea thread, for a client's picker.
type threadSummary struct {
	URI   string `json:"uri"`
	Title string `json:"title"`
}

// handleThreads answers bn/threads: the vault's idea threads, read only.
func (s *Server) handleThreads(context.Context, json.RawMessage) (any, error) {
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	return snap.threads(), nil
}

func (s *snapshot) threads() []threadSummary {
	out := []threadSummary{}
	for _, n := range s.notes {
		if body, err := n.Body(); err == nil && threads.IsThread(body) {
			out = append(out, threadSummary{URI: pathToURI(n.Path), Title: n.Title()})
		}
	}
	return out
}

type addToThreadArgs struct {
	URI        string `json:"uri"`
	Range      Range  `json:"range"`
	Thread     string `json:"thread"`
	Group      string `json:"group"`
	Commentary string `json:"commentary,omitempty"`
}

// threadActions offer to collect a body selection into each idea thread, as
// evidence: the browser's passage-to-thread collect.
func (c *docContext) threadActions(r Range) []codeAction {
	start, end := c.li.offset(r.Start), c.li.offset(r.End)
	if start >= end || start < c.layout.bodyStart || strings.TrimSpace(c.text[start:end]) == "" {
		return nil
	}
	var out []codeAction
	for _, t := range c.snap.threads() {
		if t.URI == c.doc.uri || len(out) == maxThreadActions {
			continue
		}
		title := fmt.Sprintf("Collect selection into thread %s (%s)", t.Title, threadGroupDefault)
		out = append(out, codeAction{Title: title, Kind: "source", Command: &command{
			Title: title, Command: commandAddToThread, Arguments: []any{addToThreadArgs{
				URI: c.doc.uri, Range: r, Thread: t.URI, Group: threadGroupDefault,
			}},
		}})
	}
	return out
}

// runAddToThread appends a passage (quotation, source link, the source's
// revision as provenance, optional commentary) to an idea thread through
// threads.Document, the format the browser writes, in one journaled rewrite
// pinned to both notes' saved revisions.
func (s *Server) runAddToThread(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[addToThreadArgs](args)
	if err != nil {
		return err
	}
	source, err := s.savedNote(a.URI)
	if err != nil {
		return err
	}
	thread, err := s.savedNote(a.Thread)
	if err != nil {
		return err
	}
	quote, err := selectedBody(source.text, a.Range)
	if err != nil {
		return err
	}
	content, err := s.threadWithPassage(thread, source, quote, a)
	if err != nil {
		return err
	}
	w := noteops.TextRewrite{RelPath: thread.rel, Content: []byte(content), Revision: thread.revision}
	return s.commitTexts(ctx, "thread-add", s.command("collect %q into thread %q", source.rel, thread.rel), []noteops.TextRewrite{w})
}

func (s *Server) threadWithPassage(thread, source savedNote, quote string, a addToThreadArgs) (string, error) {
	doc, err := threads.Parse(thread.text)
	if err != nil {
		return "", errorf(codeRequestFailed, "%s is not an idea thread: %v", thread.rel, err)
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return "", err
	}
	n := snap.note(source.path)
	if n == nil {
		return "", errorf(codeInvalidParams, "%s is not a note in the vault", source.rel)
	}
	group := a.Group
	if group == "" {
		group = threadGroupDefault
	}
	item := threads.Item{Group: group, Link: "[[" + snap.linkTarget(n) + "]]", Quote: quote, Commentary: a.Commentary, Revision: source.revision}
	if err := doc.Add(item); err != nil {
		return "", writeFailure(noteops.Errorf(noteops.CodeInvalidRequest, "%s", err))
	}
	content := doc.String()
	if err := noteops.ValidateSource(content); err != nil {
		return "", writeFailure(err)
	}
	return content, nil
}

// selectedBody is the trimmed body text a range covers.
func selectedBody(text string, r Range) (string, error) {
	li := newLineIndex(text)
	start, end := li.offset(r.Start), li.offset(r.End)
	if start > end {
		start, end = end, start
	}
	if start < noteLayout(text).bodyStart {
		return "", errorf(codeRequestFailed, "select text in the body, not the frontmatter")
	}
	quote := strings.Trim(text[start:end], "\n")
	if strings.TrimSpace(quote) == "" {
		return "", errorf(codeRequestFailed, "select the passage to collect first")
	}
	return quote, nil
}

type contextArgs struct {
	URI     string `json:"uri"`
	Purpose string `json:"purpose,omitempty"`
}

// handleContext answers bn/context: the Markdown research packet `bn context`
// exports for a note, for a client to show as a read-only document.
func (s *Server) handleContext(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[contextArgs](params)
	if err != nil {
		return nil, err
	}
	path, ok := uriToPath(p.URI)
	if !ok {
		return nil, errorf(codeInvalidParams, "not a file URI: %s", p.URI)
	}
	if s.opts.Bn == nil {
		return nil, errorf(codeRequestFailed, "bn context is not available")
	}
	args := []string{"context", relTo(s.ws.root(), s.ws.canonical(path))}
	if p.Purpose != "" {
		args = append(args, "--purpose", p.Purpose)
	}
	out, err := s.opts.Bn(ctx, args...)
	if err != nil {
		return nil, errorf(codeRequestFailed, "%v", err)
	}
	return map[string]string{"markdown": out}, nil
}

type searchArgs struct {
	Query string `json:"query"`
	Regex bool   `json:"regex,omitempty"`
}

// searchHit is one matching line, as `bn search --json` reports it.
type searchHit struct {
	URI   string `json:"uri"`
	Title string `json:"title"`
	Line  int    `json:"line"` // 0-based, as LSP positions are
	Text  string `json:"text"`
}

// handleSearch answers bn/search: full-text search over note bodies through
// `bn search --json`, read only. No match is an empty list.
func (s *Server) handleSearch(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[searchArgs](params)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.Query) == "" {
		return []searchHit{}, nil
	}
	if s.opts.Bn == nil {
		return nil, errorf(codeRequestFailed, "bn search is not available")
	}
	args := []string{"search", "--json"}
	if p.Regex {
		args = append(args, "--regex")
	}
	out, runErr := s.opts.Bn(ctx, append(args, "--", p.Query)...)
	var notes []struct {
		AbsPath string `json:"abs_path"`
		Title   string `json:"title"`
		Matches []struct {
			Line int    `json:"line"`
			Text string `json:"text"`
		} `json:"matches"`
	}
	if err := json.Unmarshal([]byte(firstJSON(out)), &notes); err != nil {
		if runErr != nil {
			return nil, errorf(codeRequestFailed, "%v", runErr)
		}
		return nil, errorf(codeRequestFailed, "read bn search output: %v", err)
	}
	hits := []searchHit{}
	for _, n := range notes {
		for _, m := range n.Matches {
			hits = append(hits, searchHit{URI: pathToURI(n.AbsPath), Title: n.Title, Line: max(m.Line-1, 0), Text: m.Text})
		}
	}
	return hits, nil
}

// firstJSON trims output to its JSON array, dropping trailing stderr lines
// runBnForLsp appends.
func firstJSON(out string) string {
	start := strings.IndexByte(out, '[')
	end := strings.LastIndexByte(out, ']')
	if start < 0 || end < start {
		return out
	}
	return out[start : end+1]
}
