package web

import (
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/filing"
	"github.com/sglavoie/brainnotes/internal/frontmatter"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/propworkbench"
	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/recall"
	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/sglavoie/brainnotes/internal/wikilink"
)

// File-to-hub: the triage write that files an unfiled note by naming a hub in
// one of its hub properties. It is a previewed property write: preview plans
// the frontmatter change and issues a one-use receipt; apply replans, refuses
// if anything moved, and commits through commitPropertyPlan, journaled and
// undoable. The body is never touched. See docs/internals/home-triage.md.
const (
	filingSuggestAPIRoutePath = "/api/filing/suggestions"
	filingPreviewAPIRoutePath = "/api/filing/preview"
	filingApplyAPIRoutePath   = "/api/filing/apply"
)

// filingRequest files Note under Hub through Property. Property may be empty,
// meaning the hub's preferred property.
type filingRequest struct {
	Token    string `json:"token,omitempty"`
	Note     string `json:"note"`
	Hub      string `json:"hub"`
	Property string `json:"property,omitempty"`
}

type filingSuggestResponse struct {
	OK          bool                `json:"ok"`
	Note        string              `json:"note"`
	Suggestions []filing.Suggestion `json:"suggestions"`
	Hubs        []filing.HubRef     `json:"hubs"`
	Properties  []string            `json:"properties"`
}

type filingMutationResponse struct {
	OK         bool                  `json:"ok"`
	Note       string                `json:"note"`
	Hub        string                `json:"hub"`
	Property   string                `json:"property"`
	Value      string                `json:"value"`
	Affected   int                   `json:"affected"`
	Previews   []noteops.NotePreview `json:"previews"`
	PreviewID  string                `json:"preview_id,omitempty"`
	ExpiresAt  string                `json:"expires_at,omitempty"`
	JournalID  string                `json:"journal_id,omitempty"`
	Generation int64                 `json:"generation"`
}

// handleFilingSuggestions ranks the connected hubs for one note: recall
// relatedness between the note and each hub, plus a vote from the hubs the
// note's most related notes are already filed under.
func (s *Server) handleFilingSuggestions(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != filingSuggestAPIRoutePath {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rel := strings.TrimSpace(r.URL.Query().Get("note"))
	if err := s.reloadConfig(); err != nil {
		writeManagementError(w, noteops.WrapError(noteops.CodeInternal, "config: reload failed", err))
		return
	}
	snapshot, err := s.state.currentSnapshot()
	if err != nil {
		writeManagementError(w, noteops.WrapError(noteops.CodeInternal, "filing: snapshot failed", err))
		return
	}
	if _, ok := snapshotNotesByRelPath(s.vault.Root, snapshot)[rel]; !ok {
		writeManagementError(w, noteops.Errorf(noteops.CodeNotFound, "filing: %s is not in the vault", rel))
		return
	}
	cfg, status := s.configState.publication()
	ix := s.filingIndex(snapshot)
	suggestions, err := s.filingSuggestions(snapshot, cfg, status.Generation, ix, rel)
	if err != nil {
		writeManagementError(w, noteops.WrapError(noteops.CodeInternal, "filing: rank hubs", err))
		return
	}
	writeManagementJSON(w, http.StatusOK, filingSuggestResponse{
		OK:          true,
		Note:        rel,
		Suggestions: suggestions,
		Hubs:        ix.Hubs(),
		Properties:  filing.Properties(cfg),
	})
}

func (s *Server) filingSuggestions(snapshot vaultSnapshot, cfg *config.Config, generation int64, ix *filing.Index, rel string) ([]filing.Suggestion, error) {
	if len(ix.ConnectedHubs()) == 0 {
		return []filing.Suggestion{}, nil
	}
	corpus, err := s.state.relatedCorpusFor(snapshot, cfg.Related.MetadataProperties, generation)
	if err != nil {
		return nil, err
	}
	now := s.briefNow()
	ranker := corpus.ranker.WithOptions(recall.RankOptions{Now: func() time.Time { return now }})
	return filing.Suggest(ranker, corpus.documents, ix, cfg, rel)
}

// handleFilingPreview plans the change and issues the receipt apply redeems.
func (s *Server) handleFilingPreview(w http.ResponseWriter, r *http.Request) {
	if !requirePropertyPost(w, r, filingPreviewAPIRoutePath) {
		return
	}
	var req filingRequest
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
	plan, resolved, status, _, err := s.planFiling(req)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	receipt, err := s.propertyPreviews.store(propertyPreviewRecord{
		Kind:       propertyPreviewFiling,
		Generation: status.Generation,
		Filing:     resolved.request,
		Files:      plan.FileStates(),
	})
	if err != nil {
		writeManagementError(w, err)
		return
	}
	response := filingResponse(plan, resolved, status)
	response.PreviewID = receipt.ID
	response.ExpiresAt = receipt.ExpiresAt.Format(time.RFC3339)
	writeManagementJSON(w, http.StatusOK, response)
}

// handleFilingApply redeems a receipt. The stored request is replanned and
// must reproduce exactly the bytes the preview was pinned to.
func (s *Server) handleFilingApply(w http.ResponseWriter, r *http.Request) {
	if !requirePropertyPost(w, r, filingApplyAPIRoutePath) {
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
	record, err := s.propertyPreviews.consume(req.PreviewID, propertyPreviewFiling)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	if err := propworkbench.CheckFiles(record.Files); err != nil {
		writeManagementError(w, err)
		return
	}
	plan, resolved, status, pin, err := s.planFiling(record.Filing)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	if err := plan.CheckReceipt(status.Generation, record.revision()); err != nil {
		writeManagementError(w, err)
		return
	}
	entry, err := s.commitPropertyPlan(plan, "filing-apply", propertyListAddCommand, pin,
		journalOptionsForOperation(req.OperationID)...)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	s.finishPropertyWrite(len(plan.Notes) > 0)
	response := filingResponse(plan, resolved, s.configState.Status())
	response.JournalID = managementJournalID(entry)
	writeManagementJSON(w, http.StatusOK, response)
}

func filingResponse(plan *propertyPlan, resolved filingResolved, status ConfigStatus) filingMutationResponse {
	return filingMutationResponse{
		OK:         true,
		Note:       resolved.request.Note,
		Hub:        resolved.request.Hub,
		Property:   resolved.request.Property,
		Value:      resolved.value,
		Affected:   len(plan.Notes),
		Previews:   plan.Previews(),
		Generation: status.Generation,
	}
}

// filingResolved is a request with its property chosen and the exact list
// value it adds.
type filingResolved struct {
	request filingRequest
	value   string
}

// planFiling refreshes the vault view and plans the frontmatter change. A note
// already naming the hub in that property plans no write, which makes apply a
// journaled no-op rather than a duplicate entry.
func (s *Server) planFiling(req filingRequest) (*propertyPlan, filingResolved, ConfigStatus, configPin, error) {
	cfg, status, pin := s.pinnedConfig()
	snapshot, err := s.state.refreshSnapshot()
	if err != nil {
		return nil, filingResolved{}, status, pin, noteops.WrapError(noteops.CodeInternal, "filing: snapshot failed", err)
	}
	req.Note, req.Hub, req.Property = strings.TrimSpace(req.Note), strings.TrimSpace(req.Hub), strings.TrimSpace(req.Property)
	byRel := snapshotNotesByRelPath(s.vault.Root, snapshot)
	note, ok := byRel[req.Note]
	if !ok {
		return nil, filingResolved{}, status, pin, noteops.Errorf(noteops.CodeNotFound, "filing: %s is not in the vault", req.Note)
	}
	hub, ok := byRel[req.Hub]
	if !ok {
		return nil, filingResolved{}, status, pin, noteops.Errorf(noteops.CodeNotFound, "filing: hub %s is not in the vault", req.Hub)
	}
	if req.Hub == req.Note {
		return nil, filingResolved{}, status, pin, noteops.Errorf(noteops.CodeInvalidRequest, "filing: a note cannot be filed under itself")
	}
	props := filing.Properties(cfg)
	if req.Property == "" {
		req.Property = s.filingIndex(snapshot).PreferredHubProperty(cfg, req.Hub)
	} else if !containsString(props, req.Property) {
		return nil, filingResolved{}, status, pin, noteops.Errorf(noteops.CodeInvalidRequest,
			"filing: %s is not a hub property; use one of %s", req.Property, strings.Join(props, ", "))
	}
	value := "[[" + filingLinkTarget(s.vault.Root, snapshot.graph, hub) + "]]"
	resolved := filingResolved{request: req, value: value}
	planned, err := planFilingNote(note.Path, req.Note, req.Property, value, snapshot.graph.KeyForNote(hub), snapshot.graph, &cfg.Frontmatter)
	if err != nil {
		return nil, resolved, status, pin, err
	}
	plan := &propertyPlan{Action: propertyActionSet, Property: req.Property, Selected: 1}
	if planned != nil {
		plan.Notes = []propertyPlanNote{*planned}
	}
	return plan, resolved, status, pin, nil
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// filingLinkTarget is the link text for hub: its title when the title alone
// resolves to it, as hand-written links usually are, otherwise its path.
func filingLinkTarget(root string, graph *query.Graph, hub *vault.Note) string {
	title := hub.Title()
	if keys := graph.ResolveTarget(title); len(keys) == 1 && keys[0] == graph.KeyForNote(hub) {
		return title
	}
	return wikilinkTargetForNote(root, hub)
}

// planFilingNote adds value to the list property prop of the note at absPath,
// or returns nil when the property already names the hub. A single value that
// names another note becomes a two-item list; a property the schema declares
// as a single value is refused rather than reshaped.
func planFilingNote(absPath, relPath, prop, value, hubKey string, graph *query.Graph, fm *config.FrontmatterConfig) (*propertyPlanNote, error) {
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, noteops.WrapError(noteops.CodeInternal, "filing: read note", err)
	}
	sourceHash := vault.HashBytes(data)
	doc, err := frontmatter.Parse(data)
	if err != nil {
		return nil, noteops.WrapError(noteops.CodeInvalidRequest, "filing: parse note", err)
	}
	if def, defined := fm.Definition(prop); defined && def.Type != "" && def.Type != config.KindList {
		return nil, noteops.Errorf(noteops.CodeInvalidRequest,
			"filing: %s is declared as %s, not a list, so a hub cannot be added to it", prop, def.Type)
	}
	front := &doc.Front
	before, present := front.Get(prop)
	if present && valueNamesHub(before, hubKey, graph) {
		return nil, nil
	}
	if err := addFilingValue(front, prop, before, present, value, relPath); err != nil {
		return nil, err
	}
	after, _ := front.Get(prop)
	next, err := frontmatter.Marshal(doc, fm)
	if err != nil {
		return nil, noteops.WrapError(noteops.CodeInternal, "filing: marshal note", err)
	}
	return &propertyPlanNote{
		RelPath:    relPath,
		AbsPath:    absPath,
		SourceHash: sourceHash,
		Data:       next,
		Front:      front,
		Preview: noteops.NotePreview{RelPath: relPath, Changes: []noteops.PreviewChange{
			noteops.FrontmatterChange(prop, present, before, true, after),
		}},
	}, nil
}

// addFilingValue puts value into prop: a new one-item list when prop is
// absent, empty or null, a two-item list beside an existing single value, or
// one more item of an existing list.
func addFilingValue(front *frontmatter.Map, prop string, before any, present bool, value, relPath string) error {
	if scalar, ok := before.(string); ok && present && strings.TrimSpace(scalar) != "" {
		front.Set(prop, []any{scalar, value})
		return nil
	}
	if _, isString := before.(string); !present || before == nil || isString {
		front.Set(prop, []any{value})
		return nil
	}
	if _, err := front.ListAdd(prop, value); err != nil {
		if errors.Is(err, frontmatter.ErrNotAList) {
			return noteops.Errorf(noteops.CodeConflict, "filing: %s in %s is neither a list nor a single link", prop, relPath)
		}
		return noteops.WrapError(noteops.CodeInternal, "filing: add list item", err)
	}
	return nil
}

// valueNamesHub reports whether a frontmatter value already links to hubKey,
// whatever spelling the link uses.
func valueNamesHub(raw any, hubKey string, graph *query.Graph) bool {
	var texts []string
	switch v := raw.(type) {
	case string:
		texts = []string{v}
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				texts = append(texts, s)
			}
		}
	}
	for _, text := range texts {
		for _, link := range wikilink.Parse(text) {
			for _, key := range graph.ResolveTarget(link.Target) {
				if key == hubKey {
					return true
				}
			}
		}
	}
	return false
}
