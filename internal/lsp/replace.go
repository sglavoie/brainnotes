package lsp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/sglavoie/brainnotes/internal/noteops"
)

const commandReplaceValues = "bn.replaceValues"
const emptyReplace = "would replace 0 file(s)"

type replaceRequest struct {
	Key        string
	From, To   *string
	URIs, Expr json.RawMessage // Distinguish an omitted scope from an empty or malformed one.
}
type replaceReceipt struct {
	request replaceRequest
	text    string
}
type replacePreview struct {
	Text    string `json:"text"`
	Changed bool   `json:"changed"`
	Receipt string `json:"receipt"`
}

// handleFolderNotes enumerates an entire folder using the vault's own walk exclusions.
func (s *Server) handleFolderNotes(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[struct{ URI string }](params)
	if err != nil {
		return nil, err
	}
	folder, ok := uriToPath(p.URI)
	folder = s.ws.canonical(folder)
	if !ok || (folder != s.ws.root() && !within(s.ws.root(), folder)) {
		return nil, errorf(codeInvalidParams, "choose a folder in the vault")
	}
	s.ws.invalidate()
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	uris := []string{}
	for _, n := range snap.notes {
		if within(folder, n.Path) {
			uris = append(uris, pathToURI(n.Path))
		}
	}
	return uris, nil
}

func (s *Server) selectedPaths(uris []string) ([]string, error) {
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(uris))
	for _, uri := range uris {
		path, ok := uriToPath(uri)
		path = s.ws.canonical(path)
		if !ok || snap.byPath[path] == nil {
			return nil, errorf(codeInvalidParams, "selection is not a vault note: %s", uri)
		}
		paths = append(paths, path)
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

func (p replaceRequest) paths(ctx context.Context, s *Server) ([]string, error) {
	if p.URIs != nil && p.Expr != nil {
		return nil, errorf(codeInvalidParams, "choose one replace scope")
	}
	if p.URIs != nil {
		uris, err := decode[[]string](p.URIs)
		if err != nil || uris == nil {
			return nil, errorf(codeInvalidParams, "uris must be an array")
		}
		return s.selectedPaths(uris)
	}
	if p.Expr == nil {
		return nil, nil
	}
	expr, err := decode[*string](p.Expr)
	if err != nil || expr == nil {
		return nil, errorf(codeInvalidParams, "expr must be a query string")
	}
	return s.queryPaths(ctx, *expr)
}

func (s *Server) queryPaths(ctx context.Context, expr string) ([]string, error) {
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	result, err := snap.runQuery(ctx, queryParams{Expr: expr})
	if err != nil {
		return nil, err
	}
	if !result.Valid {
		return nil, errorf(codeInvalidParams, "%s", result.Error.Message)
	}
	paths := make([]string, 0, len(result.Matches))
	for _, m := range result.Matches {
		path, _ := uriToPath(m.URI)
		paths = append(paths, path)
	}
	return paths, nil
}

// bn expands positional note globs. Quote metacharacters even in the vault root.
func literalNoteArg(path string) string {
	if !strings.ContainsAny(path, "*?[") {
		return path
	}
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(path)
}

func (p replaceRequest) args(paths []string, dry bool) []string {
	args := []string{"replace"}
	if dry {
		args = append(args, "--dry-run")
	}
	args = append(args, "--", p.Key, *p.From, *p.To)
	for _, path := range paths {
		args = append(args, literalNoteArg(path))
	}
	return args
}

func (s *Server) replaceDryRun(ctx context.Context, p replaceRequest, paths []string) (string, error) {
	if paths != nil && len(paths) == 0 {
		return emptyReplace, nil
	}
	if s.opts.Bn == nil {
		return "", errorf(codeRequestFailed, "bn replace is unavailable")
	}
	out, err := s.opts.Bn(ctx, p.args(paths, true)...)
	if err != nil {
		return "", writeFailure(err)
	}
	return strings.TrimSpace(out), nil
}

func (s *Server) handleReplacePreview(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[replaceRequest](params)
	if err != nil {
		return nil, err
	}
	if !noteops.ValidFrontmatterKey(p.Key) || p.From == nil || p.To == nil {
		return nil, errorf(codeInvalidParams, "replace needs a property name and both values")
	}
	s.ws.invalidate()
	paths, err := p.paths(ctx, s)
	if err != nil {
		return nil, err
	}
	text, err := s.replaceDryRun(ctx, p, paths)
	if err != nil {
		return nil, err
	}
	receipt, err := s.replaceReceipts.Issue(commandReplaceValues, replaceReceipt{p, text})
	return replacePreview{Text: text, Changed: text != emptyReplace, Receipt: receipt.ID}, err
}

func (s *Server) runReplaceValues(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[struct{ Receipt string }](args)
	if err != nil {
		return err
	}
	s.ws.invalidate()
	var paths []string
	record, err := s.replaceReceipts.ConsumeWhen(a.Receipt, commandReplaceValues, func(r replaceReceipt) error {
		var err error
		paths, err = r.request.paths(ctx, s)
		if err != nil {
			return noteops.WrapError(noteops.CodeConflict, "the replace scope changed since preview", err)
		}
		return s.replaceFilesSaved(paths)
	})
	if err != nil {
		return writeFailure(err)
	}
	current, err := s.replaceDryRun(ctx, record.request, paths)
	if err != nil {
		return err
	}
	if current != record.text {
		return writeFailure(noteops.Errorf(noteops.CodeConflict, "the replacement changed since preview; preview again"))
	}
	if current == emptyReplace {
		return nil
	}
	return s.runBn(ctx, record.request.args(paths, false)...)
}

func (s *Server) replaceFilesSaved(paths []string) error {
	dirty := s.unsavedNotes()
	if paths != nil {
		selected := map[string]bool{}
		for _, p := range paths {
			selected[p] = true
		}
		dirty = slices.DeleteFunc(dirty, func(d *document) bool { return !selected[s.ws.canonical(d.path)] })
	}
	if len(dirty) > 0 {
		return unsavedError(dirty, "save the selected notes before replacing: %s", titles(dirty))
	}
	return nil
}
