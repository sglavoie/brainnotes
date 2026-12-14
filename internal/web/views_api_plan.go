package web

import (
	"net/http"
	"slices"
	"strings"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/queryexpr"
	"github.com/sglavoie/brainnotes/internal/savedviews"
)

// planViewsRequest pins the configuration the plan was built from, so the commit
// can verify it is still the one on disk. It reads no snapshot: a saved view is
// a config-only change and nothing about it is measured against the notes.
func (s *Server) planViewsRequest(req viewMutationRequest) (*config.Config, *viewsPlan, ConfigStatus, error) {
	cfg, status := s.configState.publication()
	plan, err := planViewsMutation(cfg, req)
	return cfg, plan, status, err
}

func planViewsMutation(cfg *config.Config, req viewMutationRequest) (*viewsPlan, error) {
	patch, created, err := viewPatchForRequest(cfg, req)
	if err != nil {
		return nil, err
	}
	sources, err := config.ReadSources(cfg.Vault)
	if err != nil {
		return nil, noteops.WrapError(noteops.CodeInternal, "config: read the vault configuration", err)
	}
	plan, err := savedviews.Prepare(cfg, sources, patch)
	if err != nil {
		return nil, err
	}
	return &viewsPlan{Plan: plan, Op: req.Op, Name: req.Name, NewName: req.NewName, Created: created}, nil
}

// viewPatchForRequest turns one request into the patch it asks for, and reports
// whether an upsert creates the view or replaces one.
//
// Renaming or deleting a view that was never declared is refused rather than
// patched: the patcher would report no change for either, and "nothing
// happened" read back as a success is the wrong answer to a request naming a
// view that does not exist.
func viewPatchForRequest(cfg *config.Config, req viewMutationRequest) (config.ViewPatch, bool, error) {
	_, exists := cfg.View(req.Name)
	patch := config.ViewPatch{Name: req.Name}
	switch req.Op {
	case viewOpUpsert:
		patch.Op = config.PatchUpsert
		patch.View = req.View.savedView(req.Name)
		return patch, !exists, nil
	case viewOpRename:
		if !exists {
			return config.ViewPatch{}, false, viewNotDeclaredError(req.Name)
		}
		patch.Op = config.PatchRename
		patch.NewName = req.NewName
	case viewOpDelete:
		if !exists {
			return config.ViewPatch{}, false, viewNotDeclaredError(req.Name)
		}
		patch.Op = config.PatchDelete
	}
	return patch, false, nil
}

func viewsResponseForPlan(s *Server, cfg *config.Config, plan *viewsPlan, views []config.SavedView, status ConfigStatus) viewsResponse {
	response := viewsResponse{
		OK:         true,
		Generation: status.Generation,
		Action:     string(plan.Op),
		Name:       plan.Name,
		NewName:    plan.NewName,
		Views:      s.viewSummaries(cfg, views),
		Created:    plan.Created,
		ConfigDiff: propertyConfigDiffLines(plan.Diff),
		Config:     status,
	}
	return response
}

// viewSummaries resolves views against the declared properties in cfg. cfg is
// the configuration the frontmatter table is read from; views may be a projected
// list that does not belong to it yet, which is exactly what a preview renders.
func (s *Server) viewSummaries(cfg *config.Config, views []config.SavedView) []viewSummary {
	resolved := queryexpr.ResolveViews(views, queryexpr.Env{
		Root:        s.vault.Root,
		Frontmatter: &cfg.Frontmatter,
	})
	watched := s.watchedViewNames()
	out := make([]viewSummary, 0, len(resolved))
	for _, view := range resolved {
		summary := viewSummary{
			Name:        view.Saved.Name,
			Description: view.Saved.Description,
			Query:       view.Saved.Query,
			Search:      view.Saved.Search,
			Sort:        view.Saved.Sort,
			RelativeTo:  view.Saved.RelativeTo,
			Limit:       view.Saved.Limit,
			Enabled:     view.Enabled(),
			Detail:      view.Detail(),
			Watched: slices.ContainsFunc(watched, func(name string) bool {
				return strings.EqualFold(name, strings.TrimSpace(view.Saved.Name))
			}),
		}
		if view.Plan != nil {
			summary.NeedsGraph = view.Plan.NeedsGraph()
			if view.Plan.Expr != nil {
				summary.Normalized = view.Plan.Expr.String()
			}
		}
		out = append(out, summary)
	}
	return out
}

func (s *Server) parseViewMutationRequest(r *http.Request) (viewMutationRequest, error) {
	var req viewMutationRequest
	if err := decodePropertyRequest(r, &req); err != nil {
		return viewMutationRequest{}, err
	}
	if err := s.checkPropertyCSRF(r, req.Token); err != nil {
		return viewMutationRequest{}, err
	}
	req.Token = ""
	req.Name = strings.TrimSpace(req.Name)
	req.NewName = strings.TrimSpace(req.NewName)
	if req.Name == "" {
		return viewMutationRequest{}, noteops.Errorf(noteops.CodeInvalidRequest, "views: name is required")
	}

	switch req.Op {
	case viewOpUpsert:
		if err := s.normalizeViewUpsert(&req); err != nil {
			return viewMutationRequest{}, err
		}
	case viewOpRename:
		if req.NewName == "" {
			return viewMutationRequest{}, noteops.Errorf(noteops.CodeInvalidRequest, "views: rename requires new_name")
		}
		req.View = nil
	case viewOpDelete:
		req.NewName = ""
		req.View = nil
	default:
		return viewMutationRequest{}, noteops.Errorf(noteops.CodeInvalidRequest, "views: unsupported op %q", string(req.Op))
	}
	return req, nil
}

func viewsCommand(op viewMutationOp) string {
	switch op {
	case viewOpRename:
		return viewsRenameCommand
	case viewOpDelete:
		return viewsDeleteCommand
	}
	return viewsUpsertCommand
}

func viewNotDeclaredError(name string) error {
	return noteops.Errorf(noteops.CodeNotFound, "views: %q is not declared in %s", name, config.FileName)
}

// viewsStaleConfigError is the one message every stale-preview path returns.
// brainnotes.toml has four independent writers — /api/properties/apply,
// /api/properties/schema/apply, /api/views/apply, and /api/settings/apply — and
// they cannot corrupt each other, because configPin's ExpectHash makes the loser
// a 409. Naming the remedy is what keeps that correct outcome from reading as a
// generic failure.
func viewsStaleConfigError() error {
	return noteops.Errorf(noteops.CodePreviewStale,
		"views: %s changed, re-check the diff", config.FileName)
}

// viewsWriteError rewrites the losing side of that race into the same message,
// wherever it surfaced: the receipt's file digests, the replan, or the
// transaction precondition at the commit boundary.
func viewsWriteError(err error) error {
	switch noteops.CodeOf(err) {
	case noteops.CodePreviewStale, noteops.CodeConflict:
		return noteops.WrapError(noteops.CodePreviewStale,
			"views: "+config.FileName+" changed, re-check the diff", err)
	}
	return err
}

func (s *Server) normalizeViewUpsert(req *viewMutationRequest) error {
	if req.View == nil {
		return noteops.Errorf(noteops.CodeInvalidRequest, "views: upsert requires a view")
	}
	if err := s.normalizeViewSearch(req.View); err != nil {
		return err
	}
	normalized := req.View.savedView(req.Name)
	if normalized.Query == "" {
		return noteops.Errorf(noteops.CodeInvalidRequest, "views: query is required")
	}
	req.View = &viewDefinition{
		Query:       normalized.Query,
		Search:      normalized.Search,
		Sort:        normalized.Sort,
		RelativeTo:  normalized.RelativeTo,
		Limit:       normalized.Limit,
		Description: normalized.Description,
	}
	req.NewName = ""
	return nil
}
