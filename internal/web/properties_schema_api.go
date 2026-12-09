package web

import (
	"net/http"
	"time"

	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/propworkbench"
)

// handlePropertySchemaPreview plans a definition change and issues the one-use
// receipt that the schema apply endpoint redeems.
func (s *Server) handlePropertySchemaPreview(w http.ResponseWriter, r *http.Request) {
	if !requirePropertyPost(w, r, propertySchemaPreviewAPIRoutePath) {
		return
	}
	req, err := s.parsePropertySchemaRequest(r)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	if err := s.ensureConfigWritable(); err != nil {
		writeManagementError(w, err)
		return
	}

	plan, status, _, err := s.planPropertySchemaRequest(req)
	if err != nil {
		writeManagementError(w, err)
		return
	}

	response := propertySchemaResponseForPlan(plan, status)
	if plan.Config != nil {
		receipt, err := s.propertyPreviews.store(propertyPreviewRecord{
			Kind:       propertyPreviewSchema,
			Generation: status.Generation,
			Schema:     req,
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

// handlePropertySchemaApply redeems a schema receipt and writes brainnotes.toml.
func (s *Server) handlePropertySchemaApply(w http.ResponseWriter, r *http.Request) {
	if !requirePropertyPost(w, r, propertySchemaApplyAPIRoutePath) {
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
	record, err := s.propertyPreviews.consume(req.PreviewID, propertyPreviewSchema)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	replan := func() (*propertySchemaPlan, configPin, error) {
		plan, _, pin, err := s.planPropertySchemaRequest(record.Schema)
		return plan, pin, err
	}
	plan, entry, err := propworkbench.Apply(s.vault.Root, "property-schema", propertySchemaCommand(record.Schema.Op), record.revision(), replan, s.beforePropertyCommit, journalOptionsForOperation(req.OperationID)...)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	s.finishPropertyWrite(true)

	status := s.configState.Status()
	response := propertySchemaResponseForPlan(plan, status)
	response.JournalID = managementJournalID(entry)
	writeManagementJSON(w, http.StatusOK, response)
}

func (s *Server) planPropertySchemaRequest(req propertySchemaRequest) (*propertySchemaPlan, ConfigStatus, configPin, error) {
	cfg, status, pin := s.pinnedConfig()
	snapshot, err := s.state.refreshSnapshot()
	if err != nil {
		return nil, status, pin, noteops.WrapError(noteops.CodeInternal, "properties: snapshot failed", err)
	}
	plan, err := propworkbench.PlanSchema(s.vault.Root, workbenchNotes(s.vault.Root, snapshot), cfg, s.configState.sourcePath, req)
	if err != nil {
		return nil, status, pin, err
	}
	return plan, status, pin, nil
}

func propertySchemaResponseForPlan(plan *propertySchemaPlan, status ConfigStatus) propertyMutationResponse {
	response := propertyMutationResponse{
		OK:         true,
		Generation: status.Generation,
		Action:     "schema_" + string(plan.Op),
		Property:   plan.Property,
		Affected:   plan.Affected,
		Previews:   []noteops.NotePreview{},
		Blockers:   []propertyBlocker{},
		ConfigDiff: []propertyConfigDiffLine{},
		Projected:  plan.Projection,
		Config:     status,
	}
	if plan.Config != nil {
		response.ConfigDiff = propertyConfigDiffLines(plan.Config.Diff)
	}
	return response
}

func propertySchemaCommand(op propertySchemaOp) string {
	if op == propertySchemaOpDelete {
		return propertySchemaDeleteCommand
	}
	return propertySchemaUpsertCommand
}
