package web

import (
	"net/http"
	"time"

	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/propworkbench"
)

// propertyMutationResponse is the shared shape of every property write surface.
// A preview fills PreviewID and ExpiresAt; an apply fills JournalID instead, so
// a client reads one contract either way.
type propertyMutationResponse struct {
	OK         bool                        `json:"ok"`
	Generation int64                       `json:"generation"`
	Action     string                      `json:"action"`
	Property   string                      `json:"property"`
	NewName    string                      `json:"new_name,omitempty"`
	Selected   int                         `json:"selected"`
	Affected   int                         `json:"affected"`
	Previews   []noteops.NotePreview       `json:"previews"`
	Blockers   []propertyBlocker           `json:"blockers"`
	ConfigDiff []propertyConfigDiffLine    `json:"config_diff"`
	Projected  propertyViolationProjection `json:"projected_violations"`
	PreviewID  string                      `json:"preview_id,omitempty"`
	ExpiresAt  string                      `json:"expires_at,omitempty"`
	JournalID  string                      `json:"journal_id,omitempty"`
	Config     ConfigStatus                `json:"config"`
}

// handlePropertyValue performs one immediate single-note edit. Only the two
// safe operations reach it: replacing a value the browser already rendered and
// adding one element to a list. The expected note hash makes the edit a
// no-op-or-conflict when the note moved on.
func (s *Server) handlePropertyValue(w http.ResponseWriter, r *http.Request) {
	if !requirePropertyPost(w, r, propertyValueAPIRoutePath) {
		return
	}
	req, err := s.parsePropertyValueRequest(r)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	if err := s.ensureConfigWritable(); err != nil {
		writeManagementError(w, err)
		return
	}

	snapshot, err := s.state.refreshSnapshot()
	if err != nil {
		writeManagementError(w, noteops.WrapError(noteops.CodeInternal, "properties: snapshot failed", err))
		return
	}
	cfg, _, pin := s.pinnedConfig()
	plan, err := propworkbench.PlanValueEdit(snapshotNotesByRelPath(s.vault.Root, snapshot), req, &cfg.Frontmatter)
	if err != nil {
		writeManagementError(w, err)
		return
	}

	command := propertyListAddCommand
	if req.Op == propertyValueOpReplace {
		command = propertySetCommand
	}
	entry, err := s.commitPropertyPlan(plan, "property-value", command, pin,
		journalOptionsForOperation(req.OperationID)...)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	s.finishPropertyWrite(len(plan.Notes) > 0)

	status := s.configState.Status()
	writeManagementJSON(w, http.StatusOK, propertyMutationResponse{
		OK:         true,
		Generation: status.Generation,
		Action:     string(req.Op),
		Property:   req.Property,
		Selected:   1,
		Affected:   len(plan.Notes),
		Previews:   plan.Previews(),
		Blockers:   []propertyBlocker{},
		ConfigDiff: []propertyConfigDiffLine{},
		JournalID:  managementJournalID(entry),
		Config:     status,
	})
}

// handlePropertiesPreview plans a multi-note property change and, when nothing
// blocks it, issues the one-use receipt that apply redeems.
func (s *Server) handlePropertiesPreview(w http.ResponseWriter, r *http.Request) {
	if !requirePropertyPost(w, r, propertyPreviewAPIRoutePath) {
		return
	}
	req, err := s.parsePropertyMutationRequest(r)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	if err := s.ensureConfigWritable(); err != nil {
		writeManagementError(w, err)
		return
	}

	plan, status, _, err := s.planPropertyMutationRequest(req)
	if err != nil {
		writeManagementError(w, err)
		return
	}

	response := propertyMutationResponseForPlan(w, plan, status)
	if !plan.Blocked() {
		receipt, err := s.propertyPreviews.store(propertyPreviewRecord{
			Kind:       propertyPreviewNotes,
			Generation: status.Generation,
			Mutation:   req,
			Files:      plan.FileStates(),
		})
		if err != nil {
			writeManagementError(w, err)
			return
		}
		response.PreviewID = receipt.ID
		response.ExpiresAt = receipt.ExpiresAt.Format(time.RFC3339)
	}
	writeManagementJSON(w, http.StatusOK, response)
}

// handlePropertiesApply redeems a receipt. It accepts no plan of its own: the
// stored request is replanned and must reproduce exactly the files the preview
// was pinned to, so an apply can never write what the preview did not show.
func (s *Server) handlePropertiesApply(w http.ResponseWriter, r *http.Request) {
	if !requirePropertyPost(w, r, propertyApplyAPIRoutePath) {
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
	record, err := s.propertyPreviews.consume(req.PreviewID, propertyPreviewNotes)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	replan := func() (*propertyPlan, configPin, error) {
		plan, _, pin, err := s.planPropertyMutationRequest(record.Mutation)
		return plan, pin, err
	}
	plan, entry, err := propworkbench.Apply(s.vault.Root, "property-apply", propertyMutationCommand(record.Mutation.Action), record.revision(), replan, s.beforePropertyCommit, journalOptionsForOperation(req.OperationID)...)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	s.finishPropertyWrite(true)

	status := s.configState.Status()
	response := propertyMutationResponseForPlan(w, plan, status)
	response.JournalID = managementJournalID(entry)
	writeManagementJSON(w, http.StatusOK, response)
}

// planPropertyMutationRequest refreshes the vault view and plans req against it.
// The returned pin names the configuration the plan used, so the commit can
// verify it is still the one on disk.
func (s *Server) planPropertyMutationRequest(req propertyMutationRequest) (*propertyPlan, ConfigStatus, configPin, error) {
	cfg, status, pin := s.pinnedConfig()
	snapshot, err := s.state.refreshSnapshot()
	if err != nil {
		return nil, status, pin, noteops.WrapError(noteops.CodeInternal, "properties: snapshot failed", err)
	}
	plan, err := propworkbench.PlanMutation(s.vault.Root, workbenchNotes(s.vault.Root, snapshot), cfg, s.configState.sourcePath, req)
	if err != nil {
		return nil, status, pin, err
	}
	return plan, status, pin, nil
}

// propertyMutationResponseForPlan renders a plan for the reader w answers. A
// blocker's detail is often an error's text — a configuration patch or parse
// failure — and so is redacted the way a management error message is.
func propertyMutationResponseForPlan(w http.ResponseWriter, plan *propertyPlan, status ConfigStatus) propertyMutationResponse {
	blockers := sortedPropertyBlockers(plan.Blockers)
	for i := range blockers {
		blockers[i].Detail = redactForReader(w, blockers[i].Detail)
	}
	response := propertyMutationResponse{
		OK:         true,
		Generation: status.Generation,
		Action:     string(plan.Action),
		Property:   plan.Property,
		NewName:    plan.NewName,
		Selected:   plan.Selected,
		Affected:   len(plan.Notes),
		Previews:   plan.Previews(),
		Blockers:   blockers,
		ConfigDiff: []propertyConfigDiffLine{},
		Projected:  plan.Projection,
		Config:     status,
	}
	if plan.Config != nil {
		response.ConfigDiff = propertyConfigDiffLines(plan.Config.Diff)
	}
	return response
}

// finishPropertyWrite republishes the configuration and drops the cached vault
// view so the next read reflects what was just written.
func (s *Server) finishPropertyWrite(changed bool) {
	if !changed {
		return
	}
	_ = s.reloadConfig()
	s.state.invalidate()
}
