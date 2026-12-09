package web

import (
	"net/http"
	"strings"
	"time"

	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/propworkbench"
)

// Inbox split: promote one capture entry to a new note, or append it to an
// existing note, removing it from the inbox in the same journaled transaction.
// It is a previewed write: preview plans both files and issues a one-use
// receipt pinned to both revisions; apply replans and refuses if either file
// moved. See docs/internals/home-triage.md.
const (
	inboxEntriesAPIRoutePath = "/api/inbox/entries"
	inboxPreviewAPIRoutePath = "/api/inbox/preview"
	inboxApplyAPIRoutePath   = "/api/inbox/apply"

	inboxSplitPromote = "promote"
	inboxSplitAppend  = "append"
)

// inboxSplitRequest names an entry by fingerprint and where it goes.
type inboxSplitRequest struct {
	Token         string `json:"token,omitempty"`
	Mode          string `json:"mode"`
	Fingerprint   string `json:"fingerprint"`
	Title         string `json:"title,omitempty"`
	Folder        string `json:"folder,omitempty"`
	Target        string `json:"target,omitempty"`
	TargetHeading string `json:"target_heading,omitempty"`
}

type inboxEntryView struct {
	noteops.InboxEntry
	SuggestedTitle string `json:"suggested_title"`
}

type inboxEntriesResponse struct {
	OK         bool             `json:"ok"`
	Configured bool             `json:"configured"`
	RelPath    string           `json:"rel_path"`
	Heading    string           `json:"heading"`
	Exists     bool             `json:"exists"`
	Entries    []inboxEntryView `json:"entries"`
}

type inboxSplitResponse struct {
	OK        bool                  `json:"ok"`
	Mode      string                `json:"mode"`
	Target    string                `json:"target"`
	Previews  []noteops.NotePreview `json:"previews"`
	PreviewID string                `json:"preview_id,omitempty"`
	ExpiresAt string                `json:"expires_at,omitempty"`
	JournalID string                `json:"journal_id,omitempty"`
}

func (s *Server) handleInboxEntries(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != inboxEntriesAPIRoutePath {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	payload, err := s.inboxEntries()
	if err != nil {
		writeManagementError(w, err)
		return
	}
	writeManagementJSON(w, http.StatusOK, payload)
}

func (s *Server) inboxEntries() (inboxEntriesResponse, error) {
	cfg := s.config()
	relPath, heading, configured := captureDestination(cfg.Capture.InboxNote, cfg.Capture.Heading)
	payload := inboxEntriesResponse{OK: true, Configured: configured, RelPath: relPath, Heading: heading, Entries: []inboxEntryView{}}
	if !configured {
		return payload, nil
	}
	listing, err := noteops.ListInboxEntries(s.vault.Root, relPath, heading, time.Local)
	if err != nil {
		return payload, err
	}
	payload.Exists = listing.Exists
	for _, entry := range listing.Entries {
		payload.Entries = append(payload.Entries, inboxEntryView{InboxEntry: entry, SuggestedTitle: noteops.SuggestCaptureTitle(entry.Text)})
	}
	return payload, nil
}

func (s *Server) handleInboxPreview(w http.ResponseWriter, r *http.Request) {
	if !requirePropertyPost(w, r, inboxPreviewAPIRoutePath) {
		return
	}
	var req inboxSplitRequest
	if err := decodePropertyRequest(r, &req); err != nil {
		writeManagementError(w, err)
		return
	}
	if err := s.checkPropertyCSRF(r, req.Token); err != nil {
		writeManagementError(w, err)
		return
	}
	req.Token = ""
	if err := s.ensureConfigWritable(); err != nil {
		writeManagementError(w, err)
		return
	}
	plan, generation, err := s.planInboxSplit(req)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	receipt, err := s.propertyPreviews.store(propertyPreviewRecord{
		Kind:       propertyPreviewInboxSplit,
		Generation: generation,
		InboxSplit: req,
		Files:      inboxSplitFileStates(plan),
	})
	if err != nil {
		writeManagementError(w, err)
		return
	}
	response := inboxSplitResponseFor(req, plan)
	response.PreviewID = receipt.ID
	response.ExpiresAt = receipt.ExpiresAt.Format(time.RFC3339)
	writeManagementJSON(w, http.StatusOK, response)
}

func (s *Server) handleInboxApply(w http.ResponseWriter, r *http.Request) {
	if !requirePropertyPost(w, r, inboxApplyAPIRoutePath) {
		return
	}
	req, err := s.parsePropertyApplyRequest(r)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	if err := s.ensureConfigWritable(); err != nil {
		writeManagementError(w, err)
		return
	}
	record, err := s.propertyPreviews.consume(req.PreviewID, propertyPreviewInboxSplit)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	if err := propworkbench.CheckFiles(record.Files); err != nil {
		writeManagementError(w, err)
		return
	}
	plan, generation, err := s.planInboxSplit(record.InboxSplit)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	if generation != record.Generation {
		writeManagementError(w, noteops.Errorf(noteops.CodePreviewStale, "capture: the configuration changed since the preview"))
		return
	}
	if !sameFileStates(inboxSplitFileStates(plan), record.Files) {
		writeManagementError(w, noteops.Errorf(noteops.CodePreviewStale, "capture: the vault changed since the preview"))
		return
	}
	entry, err := noteops.CommitCaptureSplit(s.vault.Root, plan,
		noteops.WithCaptureCommand("bn web "+plan.Operation),
		noteops.WithCaptureJournalOptions(journalOptionsForOperation(req.OperationID)...))
	s.state.invalidate()
	if err != nil {
		writeManagementError(w, err)
		return
	}
	response := inboxSplitResponseFor(record.InboxSplit, plan)
	response.JournalID = managementJournalID(entry)
	writeManagementJSON(w, http.StatusOK, response)
}

func (s *Server) planInboxSplit(req inboxSplitRequest) (*noteops.CaptureSplitPlan, int64, error) {
	cfg, status, _ := s.pinnedConfig()
	relPath, heading, configured := captureDestination(cfg.Capture.InboxNote, cfg.Capture.Heading)
	if !configured {
		return nil, status.Generation, noteops.Errorf(noteops.CodeInvalidRequest, "capture: the capture inbox is not configured")
	}
	split := noteops.CaptureSplitRequest{
		InboxRel:      relPath,
		Heading:       heading,
		Fingerprint:   strings.TrimSpace(req.Fingerprint),
		Title:         req.Title,
		Folder:        req.Folder,
		TargetRel:     req.Target,
		TargetHeading: req.TargetHeading,
		Location:      time.Local,
	}
	var (
		plan *noteops.CaptureSplitPlan
		err  error
	)
	switch req.Mode {
	case inboxSplitPromote:
		plan, err = noteops.PlanCapturePromote(s.vault.Root, split, &cfg.Frontmatter)
	case inboxSplitAppend:
		plan, err = noteops.PlanCaptureAppend(s.vault.Root, split, &cfg.Frontmatter)
	default:
		err = noteops.Errorf(noteops.CodeInvalidRequest, "capture: mode must be %q or %q", inboxSplitPromote, inboxSplitAppend)
	}
	return plan, status.Generation, err
}

// inboxSplitFileStates pins both files: the inbox to its revision and the
// target to its revision, or to absence for a promoted note.
func inboxSplitFileStates(plan *noteops.CaptureSplitPlan) []propertyPreviewFileState {
	return []propertyPreviewFileState{
		{RelPath: plan.Inbox.Path.RelPath, AbsPath: plan.Inbox.Path.AbsPath, Digest: plan.Inbox.Revision},
		{RelPath: plan.Target.Path.RelPath, AbsPath: plan.Target.Path.AbsPath, Digest: plan.Target.Revision},
	}
}

func sameFileStates(a, b []propertyPreviewFileState) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func inboxSplitResponseFor(req inboxSplitRequest, plan *noteops.CaptureSplitPlan) inboxSplitResponse {
	return inboxSplitResponse{
		OK:       true,
		Mode:     req.Mode,
		Target:   plan.Target.Path.RelPath,
		Previews: plan.Previews(),
	}
}
