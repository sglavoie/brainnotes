package lsp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/frontmatter"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/propworkbench"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// Inbox triage: list the capture inbox's entries, preview moving one into a
// new note (promote) or onto an existing note (append), and apply that
// preview through noteops.CommitCaptureSplit, which writes both files under
// one journal entry. See docs/internals/home-triage.md ("Inbox split").

const commandInboxApply = "bn.inboxApply"

type inboxEntryView struct {
	Fingerprint    string     `json:"fingerprint"`
	Text           string     `json:"text"`
	CapturedAt     *time.Time `json:"capturedAt,omitempty"`
	Line           int        `json:"line"`
	SuggestedTitle string     `json:"suggestedTitle"`
}

type inboxListing struct {
	Configured bool             `json:"configured"`
	URI        string           `json:"uri,omitempty"`
	Heading    string           `json:"heading"`
	Exists     bool             `json:"exists"`
	Entries    []inboxEntryView `json:"entries"`
}

type inboxRequest struct {
	Mode, Fingerprint, Title, Folder, Target, TargetHeading string
}

type inboxReceipt struct {
	request inboxRequest
	files   []propworkbench.FileState
	pin     propworkbench.ConfigPin
}

type inboxPreview struct {
	Notes   []noteops.NotePreview `json:"notes"`
	Receipt string                `json:"receipt,omitempty"`
}

// inboxDestination copies the web's captureDestination rule: the inbox is
// configured when the trimmed path and heading are both non-empty, defaults
// included (unlike Today's explicit-keys rule).
func inboxDestination(cfg *config.Config) (string, string, bool) {
	rel, heading := strings.TrimSpace(cfg.Capture.InboxNote), strings.TrimSpace(cfg.Capture.Heading)
	return rel, heading, rel != "" && heading != ""
}

func (s *Server) handleInbox(context.Context, json.RawMessage) (any, error) {
	cfg, _, err := s.workbenchConfig()
	if err != nil {
		return nil, writeFailure(err)
	}
	rel, heading, ok := inboxDestination(cfg)
	out := inboxListing{Configured: ok, Heading: heading, Entries: []inboxEntryView{}}
	if !ok {
		return out, nil
	}
	listing, prefixLines, err := s.readInbox(rel, heading)
	if err != nil {
		return nil, writeFailure(err)
	}
	out.URI, out.Exists = pathToURI(s.ws.abs(listing.RelPath)), listing.Exists
	for _, e := range listing.Entries {
		view := inboxEntryView{Fingerprint: e.Fingerprint, Text: e.Text, Line: prefixLines + e.LineNumber - 1,
			SuggestedTitle: noteops.SuggestCaptureTitle(e.Text)}
		if !e.At.IsZero() {
			view.CapturedAt = &e.At
		}
		out.Entries = append(out.Entries, view)
	}
	return out, nil
}

// readInbox lists the saved inbox with the number of lines its frontmatter
// takes in that same revision, retrying when a save lands between the reads.
func (s *Server) readInbox(rel, heading string) (noteops.InboxListing, int, error) {
	for attempt := 0; ; attempt++ {
		listing, err := noteops.ListInboxEntries(s.ws.root(), rel, heading, s.ws.now().Location())
		if err != nil || !listing.Exists {
			return listing, 0, err
		}
		data, err := os.ReadFile(s.ws.abs(listing.RelPath))
		if err == nil && vault.HashBytes(data) == listing.Revision {
			doc, err := frontmatter.Parse(data)
			if err != nil {
				return listing, 0, err
			}
			return listing, strings.Count(string(data[:len(data)-len(doc.Body)]), "\n"), nil
		}
		if attempt == 2 {
			return listing, 0, noteops.Errorf(noteops.CodeConflict, "capture: the inbox keeps changing; try again")
		}
	}
}

func (s *Server) handleInboxPreview(_ context.Context, params json.RawMessage) (any, error) {
	req, err := decode[inboxRequest](params)
	if err != nil {
		return nil, err
	}
	plan, pin, err := s.planInbox(req)
	if err != nil {
		return nil, writeFailure(err)
	}
	receipt, err := s.inboxReceipts.Issue(commandInboxApply, inboxReceipt{request: req, files: inboxFileStates(plan), pin: pin})
	return inboxPreview{Notes: inboxPreviewNotes(plan), Receipt: receipt.ID}, err
}

// inboxPreviewNotes lists the plan's previews with any heading the append
// creates placed before the capture it heads.
func inboxPreviewNotes(plan *noteops.CaptureSplitPlan) []noteops.NotePreview {
	notes := plan.Previews()
	if h := plan.Target.NewHeading; h != nil {
		notes[1].Changes = append([]noteops.PreviewChange{*h}, notes[1].Changes...)
	}
	return notes
}

// planInbox plans the split against the configuration on disk and returns the
// pin that configuration was read under.
func (s *Server) planInbox(req inboxRequest) (*noteops.CaptureSplitPlan, propworkbench.ConfigPin, error) {
	cfg, pin, err := s.workbenchConfig()
	if err != nil {
		return nil, pin, err
	}
	rel, heading, ok := inboxDestination(cfg)
	if !ok {
		return nil, pin, noteops.Errorf(noteops.CodeInvalidRequest, "capture: the capture inbox is not configured")
	}
	split := noteops.CaptureSplitRequest{InboxRel: rel, Heading: heading, Fingerprint: strings.TrimSpace(req.Fingerprint),
		Title: req.Title, Folder: req.Folder, TargetHeading: req.TargetHeading, Location: s.ws.now().Location()}
	switch req.Mode {
	case "promote":
		plan, err := noteops.PlanCapturePromote(s.ws.root(), split, &cfg.Frontmatter)
		return plan, pin, err
	case "append":
		path, ok := uriToPath(req.Target)
		if !ok {
			return nil, pin, noteops.Errorf(noteops.CodeInvalidRequest, "capture: target must be a note URI")
		}
		split.TargetRel = relTo(s.ws.root(), s.ws.canonical(path))
		plan, err := noteops.PlanCaptureAppend(s.ws.root(), split, &cfg.Frontmatter)
		return plan, pin, err
	}
	return nil, pin, noteops.Errorf(noteops.CodeInvalidRequest, "capture: mode must be \"promote\" or \"append\"")
}

// inboxFileStates pins the inbox to its revision and the target to its
// revision, or to absence for a promoted note.
func inboxFileStates(plan *noteops.CaptureSplitPlan) []propworkbench.FileState {
	return []propworkbench.FileState{
		{RelPath: plan.Inbox.Path.RelPath, AbsPath: plan.Inbox.Path.AbsPath, Digest: plan.Inbox.Revision},
		{RelPath: plan.Target.Path.RelPath, AbsPath: plan.Target.Path.AbsPath, Digest: plan.Target.Revision},
	}
}

func (s *Server) runInboxApply(ctx context.Context, args []json.RawMessage) (any, error) {
	p, err := objectArg[struct{ Receipt string }](args)
	if err != nil {
		return nil, err
	}
	record, err := s.inboxReceipts.ConsumeWhen(p.Receipt, commandInboxApply, func(r inboxReceipt) error { return s.filesSaved(r.files) })
	if err != nil {
		return nil, writeFailure(err)
	}
	plan, err := s.replanInbox(record)
	if err != nil {
		return nil, writeFailure(err)
	}
	opts := []noteops.CaptureOption{noteops.WithCaptureContext(ctx),
		noteops.WithCaptureCommand(s.command("%s %q", plan.Operation, plan.Target.Path.RelPath))}
	for _, layer := range record.pin.Layers() {
		opts = append(opts, noteops.WithCaptureRequire(layer.Path, layer.Expectation()))
	}
	if inboxCommitHook != nil {
		inboxCommitHook()
	}
	_, err = noteops.CommitCaptureSplit(s.ws.root(), plan, opts...)
	s.afterWrite()
	if err != nil {
		return nil, writeFailure(staleAtCommit(err))
	}
	uri := pathToURI(plan.Target.Path.AbsPath)
	if plan.Operation == noteops.CapturePromoteOperation {
		s.noteCreated(uri)
	}
	return map[string]string{"uri": uri}, nil
}

// inboxCommitHook runs between replanning and the commit, so a test can change
// a pinned file inside that window.
var inboxCommitHook func()

// staleAtCommit reports a pinned revision mismatch found by the transaction as
// a stale preview, the same answer replanInbox gives before it. Lock contention
// and recovery failures keep their own codes.
func staleAtCommit(err error) error {
	if noteops.CodeOf(err) == noteops.CodeConflict && vault.IsTxnConflict(err) {
		return noteops.WrapError(noteops.CodePreviewStale, "capture: the vault changed since the preview", err)
	}
	return err
}

// replanInbox checks the pinned configuration layers and the recorded files
// before replanning, so a broken configuration, a destination that appeared or
// a target that vanished is a stale preview rather than the planner's own
// refusal, then requires the new plan to match the receipt.
func (s *Server) replanInbox(record inboxReceipt) (*noteops.CaptureSplitPlan, error) {
	if err := propworkbench.CheckFiles(append(pinFileStates(record.pin), record.files...)); err != nil {
		return nil, err
	}
	plan, pin, err := s.planInbox(record.request)
	switch {
	case err != nil:
		return nil, err
	case pin != record.pin:
		return nil, noteops.Errorf(noteops.CodePreviewStale, "capture: the configuration changed since the preview")
	case !reflect.DeepEqual(inboxFileStates(plan), record.files):
		return nil, noteops.Errorf(noteops.CodePreviewStale, "capture: the vault changed since the preview")
	}
	return plan, nil
}

// pinFileStates states each pinned configuration layer as a file digest; an
// absent layer digests to "" like a missing file.
func pinFileStates(pin propworkbench.ConfigPin) []propworkbench.FileState {
	var states []propworkbench.FileState
	for _, layer := range pin.Layers() {
		states = append(states, propworkbench.FileState{RelPath: filepath.Base(layer.Path), AbsPath: layer.Path, Digest: layer.Hash})
	}
	return states
}
