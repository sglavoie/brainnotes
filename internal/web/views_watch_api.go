package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/textnorm"
	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/sglavoie/brainnotes/internal/watch"
)

// Watched saved views keep personal review state in .bnotes/watches.json (or
// under --state-dir) through internal/watch; see docs/internals/watched-views.md.
// Like /api/related/item it is a runtime-state sidecar write: CSRF-protected,
// never Markdown, never journaled, and outside vaultgit.InScope.
const (
	viewsWatchesAPIRoutePath = "/api/views/watches"
	viewsWatchAPIRoutePath   = "/api/views/watch"
)

// watchReviewNote is one note that newly entered a watched view.
type watchReviewNote struct {
	RelPath string `json:"rel_path"`
	Title   string `json:"title"`
	Path    string `json:"path,omitempty"`
}

// watchReview is one watched view's evaluation, shared by the watches API and
// the Daily Brief's "Since your last review" section.
type watchReview struct {
	View    string       `json:"view"`
	Status  watch.Status `json:"status"`
	Error   string       `json:"error,omitempty"`
	Matches int          `json:"matches"`
	// Href opens the full saved view in the Library; empty when it is missing.
	Href string `json:"href,omitempty"`
	// Fingerprint is the current definition's, empty when missing or disabled.
	// The Brief sends it back so an acknowledgement binds to what it showed.
	Fingerprint    string            `json:"fingerprint,omitempty"`
	New            []watchReviewNote `json:"new"`
	WatchedAt      time.Time         `json:"watched_at"`
	AcknowledgedAt time.Time         `json:"acknowledged_at"`
}

type watchesResponse struct {
	OK      bool          `json:"ok"`
	Action  string        `json:"action"`
	View    string        `json:"view,omitempty"`
	Watches []watchReview `json:"watches"`
}

// watchRequest is one POST to viewsWatchAPIRoutePath. Paths, when present,
// acknowledges only those notes — the list the reader was actually shown.
// Fingerprint, when present, is the definition the list was rendered from; an
// acknowledgement against a since-changed definition is refused.
type watchRequest struct {
	Token       string   `json:"token"`
	Action      string   `json:"action"`
	Name        string   `json:"name"`
	Paths       []string `json:"paths"`
	Fingerprint string   `json:"fingerprint"`
}

// handleViewWatches lists every watched view with its new matches, evaluated
// on demand against the current snapshot. Reading never acknowledges.
func (s *Server) handleViewWatches(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != viewsWatchesAPIRoutePath {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeManagementErrorStatus(w, http.StatusMethodNotAllowed, noteops.Errorf(noteops.CodeInvalidRequest, "method not allowed"))
		return
	}
	// Nothing watched needs no snapshot: the opt-out path stays off the vault.
	if records, err := s.watches.List(); err == nil && len(records) == 0 {
		writeManagementJSON(w, http.StatusOK, watchesResponse{OK: true, Action: "list", Watches: []watchReview{}})
		return
	}
	snapshot, err := s.state.currentSnapshot()
	if err != nil {
		writeManagementError(w, noteops.WrapError(noteops.CodeInternal, "snapshot error", err))
		return
	}
	reviews, err := s.watchReviews(r.Context(), snapshot)
	if err != nil {
		writeManagementError(w, noteops.WrapError(noteops.CodeInternal, "evaluate watched views", err))
		return
	}
	writeManagementJSON(w, http.StatusOK, watchesResponse{OK: true, Action: "list", Watches: reviews})
}

// handleViewWatch watches, unwatches or acknowledges one saved view and answers
// with the re-evaluated watch list.
func (s *Server) handleViewWatch(w http.ResponseWriter, r *http.Request) {
	if !requirePropertyPost(w, r, viewsWatchAPIRoutePath) {
		return
	}
	req, err := s.parseWatchRequest(r)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	// The request middleware refreshes the configuration only every
	// configRefreshInterval; reload now so a hand edit inside that window cannot
	// let a stale fingerprint match the old published definition.
	if err := s.reloadWatchConfig(req.Action); err != nil {
		writeManagementError(w, err)
		return
	}
	snapshot, err := s.state.currentSnapshot()
	if err != nil {
		writeManagementError(w, noteops.WrapError(noteops.CodeInternal, "snapshot error", err))
		return
	}
	view, err := s.applyWatchRequest(r.Context(), snapshot, req)
	if err != nil {
		writeManagementError(w, err)
		return
	}
	reviews, err := s.watchReviews(r.Context(), snapshot)
	if err != nil {
		writeManagementError(w, noteops.WrapError(noteops.CodeInternal, "evaluate watched views", err))
		return
	}
	writeManagementJSON(w, http.StatusOK, watchesResponse{OK: true, Action: req.Action, View: view, Watches: reviews})
}

// reloadWatchConfig reloads the configuration and refuses a baseline write while
// it is invalid: Refresh keeps the last valid definition published, so a stale
// fingerprint would still match it. Unwatch needs no definition and stays open.
func (s *Server) reloadWatchConfig(action string) error {
	if action == "unwatch" {
		_ = s.reloadConfig()
		return nil
	}
	if err := s.reloadConfig(); err != nil {
		return noteops.WrapError(noteops.CodeConflict,
			"the configuration could not be reloaded; fix it, then reload this page", err)
	}
	if status := s.configState.Status(); status.Status != ReloadOK {
		return noteops.Errorf(noteops.CodeConflict,
			"this vault's configuration is invalid; fix it, then reload this page: %s", status.Error)
	}
	return nil
}

func (s *Server) parseWatchRequest(r *http.Request) (watchRequest, error) {
	var req watchRequest
	if err := decodePropertyRequest(r, &req); err != nil {
		return watchRequest{}, err
	}
	if err := s.checkPropertyCSRF(r, req.Token); err != nil {
		return watchRequest{}, err
	}
	// The replica guard already refuses this route; the capability is asked
	// here too so a future mode without document writes cannot reach the store.
	if !s.caps.documentWrites {
		return watchRequest{}, noteops.Errorf(noteops.CodeForbidden,
			"watching views is unavailable in %s mode", s.caps.mode)
	}
	req.Action = strings.ToLower(strings.TrimSpace(req.Action))
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		return watchRequest{}, noteops.Errorf(noteops.CodeInvalidRequest, "view name is required")
	}
	switch req.Action {
	case "watch", "unwatch", "acknowledge":
	default:
		return watchRequest{}, noteops.Errorf(noteops.CodeInvalidRequest, "unsupported watch action %q", req.Action)
	}
	return req, nil
}

// applyWatchRequest performs one watch write and returns the view's name.
// Watch and acknowledge take a baseline from the snapshot, so they refuse a
// partial one: a note that failed to load would otherwise drop out of the
// baseline and come back later as new.
func (s *Server) applyWatchRequest(ctx context.Context, snapshot vaultSnapshot, req watchRequest) (string, error) {
	if req.Action == "unwatch" {
		removed, err := s.watches.Unwatch(req.Name)
		if err != nil {
			return "", noteops.WrapError(noteops.CodeInternal, "unwatch view", err)
		}
		if !removed {
			return "", noteops.Errorf(noteops.CodeNotFound, "view %q is not watched", req.Name)
		}
		return req.Name, nil
	}
	if n := len(snapshot.parseErrors) + len(snapshot.skipped); n > 0 {
		return "", noteops.Errorf(noteops.CodeConflict,
			"%d notes could not be read; fix them before changing a watch baseline", n)
	}
	snap := s.watchSnapshot(snapshot)
	if err := staleDefinition(snap, req); err != nil {
		return "", err
	}
	var record watch.Record
	var err error
	if req.Action == "watch" {
		record, _, err = watch.WatchView(ctx, s.watches, snap, req.Name)
	} else {
		record, err = watch.AcknowledgeView(ctx, s.watches, snap, req.Name, req.Paths)
	}
	return record.View, watchWriteError(err)
}

// staleDefinition refuses an acknowledgement rendered from a definition that
// has since changed: the store would re-baseline on the new query and silently
// clear notes the reader never saw.
func staleDefinition(snap *watch.Snapshot, req watchRequest) error {
	if req.Action != "acknowledge" || req.Fingerprint == "" {
		return nil
	}
	saved, ok := snap.Config.View(req.Name)
	if ok && watch.Fingerprint(saved) == req.Fingerprint {
		return nil
	}
	return noteops.Errorf(noteops.CodeConflict,
		"view %q changed since this page loaded; reload to review its current matches", req.Name)
}

func watchWriteError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, watch.ErrNotWatched), errors.Is(err, watch.ErrUnavailable):
		return noteops.WrapError(noteops.CodeNotFound, err.Error(), err)
	case errors.Is(err, watch.ErrRedefined):
		return noteops.WrapError(noteops.CodeConflict, "view changed since this page loaded; reload to review its current matches", err)
	default:
		return noteops.WrapError(noteops.CodeInternal, "update watch", err)
	}
}

func (s *Server) watchSnapshot(snapshot vaultSnapshot) *watch.Snapshot {
	return &watch.Snapshot{Root: s.vault.Root, Notes: snapshot.notes, Config: s.config(), Now: s.briefNow, Graph: snapshot.graph}
}

// watchReviews evaluates every watched view against snapshot. With nothing
// watched, or nothing new, it never walks the snapshot's notes.
func (s *Server) watchReviews(ctx context.Context, snapshot vaultSnapshot) ([]watchReview, error) {
	results, err := watch.Pending(ctx, s.watches, s.watchSnapshot(snapshot))
	if err != nil {
		return nil, err
	}
	var byRel map[string]*vault.Note
	if slices.ContainsFunc(results, func(r watch.Result) bool { return len(r.New) > 0 }) {
		byRel = make(map[string]*vault.Note, len(snapshot.notes))
		for _, note := range snapshot.notes {
			// Watch paths are NFC; the filesystem may report a decomposed name.
			byRel[textnorm.NFC(noteVaultPath(s.vault.Root, note))] = note
		}
	}
	cfg := s.config()
	out := make([]watchReview, 0, len(results))
	for _, result := range results {
		review := watchReview{
			View: result.View, Status: result.Status, Matches: len(result.Matches),
			New: make([]watchReviewNote, 0, len(result.New)), WatchedAt: result.Record.WatchedAt,
			AcknowledgedAt: result.Record.AcknowledgedAt, Fingerprint: result.Fingerprint,
		}
		if result.Err != nil {
			review.Error = result.Err.Error()
		}
		if saved, ok := cfg.View(result.View); ok {
			review.Href = savedViewLibraryHref(saved)
		}
		for _, rel := range result.New {
			review.New = append(review.New, watchReviewNoteFor(s.vault.Root, byRel[rel], rel))
		}
		out = append(out, review)
	}
	return out, nil
}

// savedViewLibraryHref mirrors savedViewHref in saved-views-model.ts, so the
// brief opens a view exactly as the nav strip does: the shape plus its name,
// since two views may share one shape and only the name picks the watch.
func savedViewLibraryHref(view config.SavedView) string {
	params := url.Values{}
	if view.Query != "" && (view.Search == "" || view.Query != `""`) {
		params.Set("expr", view.Query)
	}
	for key, value := range map[string]string{"sort": view.Sort, "relative_to": view.RelativeTo, "q": view.Search} {
		if value != "" {
			params.Set(key, value)
		}
	}
	if view.Limit > 0 {
		params.Set("limit", strconv.Itoa(view.Limit))
	}
	params.Set("saved_view", view.Name)
	return libraryRoutePath + "?" + params.Encode()
}

// SinceReviewItems is what the brief's section lists: views with new matches
// or needing attention. An all-quiet watch list renders nothing.
func (d rootPageData) SinceReviewItems() []watchReview {
	var out []watchReview
	for _, review := range d.SinceReview {
		if len(review.New) > 0 || review.Status != watch.StatusActive {
			out = append(out, review)
		}
	}
	return out
}

// Summary is the brief's one-line state for a watched view.
func (r watchReview) Summary() string {
	switch r.Status {
	case watch.StatusRedefined:
		return "query changed; mark reviewed to start from its current matches"
	case watch.StatusDisabled:
		return "query no longer runs"
	case watch.StatusMissing:
		return "saved view no longer exists"
	}
	if len(r.New) == 1 {
		return "1 new match"
	}
	return strconv.Itoa(len(r.New)) + " new matches"
}

func watchReviewNoteFor(root string, note *vault.Note, rel string) watchReviewNote {
	title, link := "", rel
	if note != nil {
		// Link the on-disk name: a case- or form-sensitive filesystem
		// resolves only that spelling.
		title, link = strings.TrimSpace(note.Title()), noteVaultPath(root, note)
	}
	if title == "" {
		title = rel
	}
	return watchReviewNote{RelPath: rel, Title: title, Path: mustManagementNotePath(link)}
}

// watchedViewNames lists the watched view names, for the views list. Match
// them with strings.EqualFold, the rule config.View resolves names by. It
// reads only the state file; an unreadable file reports nothing watched
// rather than failing the list.
func (s *Server) watchedViewNames() []string {
	records, err := s.watches.List()
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(records))
	for _, record := range records {
		names = append(names, strings.TrimSpace(record.View))
	}
	return names
}

// configureSinceReview fills the Daily Brief's "Since your last review"
// section. A failure is reported in the section, not as a broken brief.
func (s *Server) configureSinceReview(ctx context.Context, data *rootPageData, snapshot vaultSnapshot) {
	data.ViewWatchesEndpoint = viewsWatchesAPIRoutePath
	data.ViewWatchEndpoint = viewsWatchAPIRoutePath
	reviews, err := s.watchReviews(ctx, snapshot)
	if err != nil {
		data.SinceReviewError = "Watched views could not be evaluated: " + err.Error()
		return
	}
	data.SinceReview = reviews
}
