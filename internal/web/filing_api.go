package web

import (
	"errors"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/filing"
	"github.com/sglavoie/brainnotes/internal/frontmatter"
	"github.com/sglavoie/brainnotes/internal/noteops"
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

	// filingSuggestionLimit is how many hubs a note is offered.
	filingSuggestionLimit = 5
	// filingRelatedNeighbours is how many related notes vote for their hubs.
	filingRelatedNeighbours = 10
	// filingDefaultProperty is the property a hub goes into when the vault has
	// never named that hub in any hub property.
	filingDefaultProperty = "categories"
)

// filingRequest files Note under Hub through Property. Property may be empty,
// meaning the hub's preferred property.
type filingRequest struct {
	Token    string `json:"token,omitempty"`
	Note     string `json:"note"`
	Hub      string `json:"hub"`
	Property string `json:"property,omitempty"`
}

type filingSuggestion struct {
	filing.NoteRef
	Property string   `json:"property"`
	Reasons  []string `json:"reasons"`
}

type filingSuggestResponse struct {
	OK          bool               `json:"ok"`
	Note        string             `json:"note"`
	Suggestions []filingSuggestion `json:"suggestions"`
	Hubs        []filing.HubRef    `json:"hubs"`
	Properties  []string           `json:"properties"`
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
		Properties:  filingProperties(cfg),
	})
}

func filingProperties(cfg *config.Config) []string {
	if len(cfg.Home.HubProperties) == 0 {
		return []string{filingDefaultProperty}
	}
	return append([]string(nil), cfg.Home.HubProperties...)
}

func filingPreferredProperty(ix *filing.Index, cfg *config.Config, hubRel string) string {
	props := filingProperties(cfg)
	return ix.PreferredProperty(hubRel, props, props[0])
}

func (s *Server) filingSuggestions(snapshot vaultSnapshot, cfg *config.Config, generation int64, ix *filing.Index, rel string) ([]filingSuggestion, error) {
	hubs := ix.ConnectedHubs()
	if len(hubs) == 0 {
		return []filingSuggestion{}, nil
	}
	corpus, err := s.state.relatedCorpusFor(snapshot, cfg.Related.MetadataProperties, generation)
	if err != nil {
		return nil, err
	}
	now := s.briefNow()
	ranker := corpus.ranker.WithOptions(recall.RankOptions{Now: func() time.Time { return now }})
	votes := filingVotes{scores: map[string]float64{}, reasons: map[string][]string{}}
	candidates := filingCandidates(corpus.documents, hubs, rel)
	if _, indexed := documentByPath(corpus.documents, rel); indexed && len(candidates) > 0 {
		if err := votes.addDirect(ranker, rel, candidates); err != nil {
			return nil, err
		}
		if err := votes.addNeighbours(ranker, ix, rel); err != nil {
			return nil, err
		}
	}
	return votes.suggestions(hubs, ix, cfg), nil
}

// filingVotes accumulates each hub's score and the reasons behind it.
type filingVotes struct {
	scores  map[string]float64
	reasons map[string][]string
}

// filingCandidates are the connected hubs other than rel that the related
// corpus indexes, so the ranker can score them.
func filingCandidates(documents []recall.Document, hubs []filing.NoteRef, rel string) []string {
	candidates := make([]string, 0, len(hubs))
	for _, hub := range hubs {
		if hub.RelPath == rel {
			continue
		}
		if _, ok := documentByPath(documents, hub.RelPath); ok {
			candidates = append(candidates, hub.RelPath)
		}
	}
	return candidates
}

// addDirect scores each candidate hub by its own similarity to rel.
func (v filingVotes) addDirect(ranker *recall.Ranker, rel string, candidates []string) error {
	results, err := ranker.RankSelected(rel, candidates)
	if err != nil {
		return err
	}
	for _, result := range results {
		if result.Score > 0 {
			v.scores[result.Path] += result.Score
			v.reasons[result.Path] = append(v.reasons[result.Path], "related to this note")
		}
	}
	return nil
}

// addNeighbours lets the hubs around rel's most related notes vote, at half
// the weight of the related note's score.
func (v filingVotes) addNeighbours(ranker *recall.Ranker, ix *filing.Index, rel string) error {
	related, err := ranker.Rank(rel, recall.ModeBalanced)
	if err != nil {
		return err
	}
	if len(related) > filingRelatedNeighbours {
		related = related[:filingRelatedNeighbours]
	}
	for _, result := range related {
		for _, hub := range ix.ConnectedHubsAround(result.Path) {
			if hub == rel {
				continue
			}
			v.scores[hub] += 0.5 * result.Score
			v.reasons[hub] = appendUnique(v.reasons[hub], "used by related notes")
		}
	}
	return nil
}

// suggestions orders the positively scored hubs, best first, and keeps the
// top filingSuggestionLimit.
func (v filingVotes) suggestions(hubs []filing.NoteRef, ix *filing.Index, cfg *config.Config) []filingSuggestion {
	out := make([]filingSuggestion, 0, len(v.scores))
	for _, hub := range hubs {
		score, ok := v.scores[hub.RelPath]
		if !ok || score <= 0 {
			continue
		}
		out = append(out, filingSuggestion{
			NoteRef:  hub,
			Property: filingPreferredProperty(ix, cfg, hub.RelPath),
			Reasons:  v.reasons[hub.RelPath],
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return v.scores[out[i].RelPath] > v.scores[out[j].RelPath]
	})
	if len(out) > filingSuggestionLimit {
		out = out[:filingSuggestionLimit]
	}
	return out
}

func appendUnique(list []string, value string) []string {
	for _, v := range list {
		if v == value {
			return list
		}
	}
	return append(list, value)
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
		Files:      plan.fileStates(),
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
	if err := propertyPreviewFilesUnchanged(record.Files); err != nil {
		writeManagementError(w, err)
		return
	}
	plan, resolved, status, pin, err := s.planFiling(record.Filing)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	if err := propertyPlanMatchesReceipt(plan, record, status.Generation); err != nil {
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
		Previews:   plan.previews(),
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
	props := filingProperties(cfg)
	if req.Property == "" {
		req.Property = filingPreferredProperty(s.filingIndex(snapshot), cfg, req.Hub)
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
