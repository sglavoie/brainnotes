package lsp

import (
	"context"
	"encoding/json"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/propworkbench"
)

const commandBulkApply = "bn.bulkApply"

type bulkRequest struct {
	URIs    []string
	Op, Key string
	Value   *string
}

type bulkPlan struct {
	sources   []noteops.BulkSource
	files     []propworkbench.FileState
	pin       propworkbench.ConfigPin
	mutations []noteops.FrontmatterMutation
	unset     []string
}

func (p bulkRequest) plan(fm *config.FrontmatterConfig) (bulkPlan, error) {
	if !noteops.ValidFrontmatterKey(p.Key) {
		return bulkPlan{}, errorf(codeInvalidParams, "invalid property name %q", p.Key)
	}
	if p.Op == "unset" && p.Value == nil {
		return bulkPlan{unset: []string{p.Key}}, nil
	}
	op := map[string]string{"set": "=", "add": "+=", "remove": "-="}[p.Op]
	if op == "" || p.Value == nil {
		return bulkPlan{}, errorf(codeInvalidParams, "expected set, add or remove with a value, or unset without one")
	}
	m, err := noteops.NewFrontmatterMutation(p.Key, op, *p.Value, "", fm)
	if err != nil {
		return bulkPlan{}, writeFailure(err)
	}
	return bulkPlan{mutations: []noteops.FrontmatterMutation{m}}, nil
}

func (s *Server) handleBulkPreview(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[bulkRequest](params)
	if err != nil {
		return nil, err
	}
	cfg, pin, err := s.workbenchConfig()
	if err != nil {
		return nil, writeFailure(err)
	}
	plan, err := p.plan(&cfg.Frontmatter)
	if err != nil {
		return nil, err
	}
	plan.pin = pin
	paths, err := s.selectedPaths(p.URIs)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return propertyPreview{Notes: []noteops.NotePreview{}}, nil
	}
	for _, path := range paths {
		plan.sources = append(plan.sources, noteops.BulkSource{RelPath: relTo(s.ws.root(), path)})
	}
	return s.bulkPreview(plan, &cfg.Frontmatter)
}

func (s *Server) bulkPreview(plan bulkPlan, fm *config.FrontmatterConfig) (any, error) {
	result, err := plan.preview(s.ws.root(), fm)
	if err != nil {
		return nil, writeFailure(err)
	}
	if err := bulkFailures(result.Failures, 0); err != nil {
		return nil, err
	}
	out := propertyPreview{Notes: bulkNotes(result)}
	if result.Changed > 0 {
		plan.pinSources(s.ws.root(), result.Results)
		receipt, err := s.bulkReceipts.Issue(commandBulkApply, plan)
		if err != nil {
			return nil, err
		}
		out.Receipt = receipt.ID
	}
	return out, nil
}

func (p *bulkPlan) pinSources(root string, items []noteops.BulkPreviewItem) {
	for i, item := range items {
		p.files = append(p.files, propworkbench.FileState{AbsPath: item.Source.AbsPath, RelPath: item.Source.RelPath, Digest: item.SourceHash})
		p.sources[i].ExpectedHash = item.SourceHash
	}
	for _, layer := range p.pin.Layers() {
		p.files = append(p.files, propworkbench.FileState{AbsPath: layer.Path, RelPath: relTo(root, layer.Path), Digest: layer.Hash})
	}
}

func (p bulkPlan) preview(root string, fm *config.FrontmatterConfig) (*noteops.BulkPreviewResult, error) {
	if len(p.unset) > 0 {
		return noteops.BulkPreviewUnsetFrontmatter(root, p.sources, p.unset, fm)
	}
	return noteops.BulkPreviewSetFrontmatter(root, p.sources, p.mutations, fm)
}

func bulkNotes(result *noteops.BulkPreviewResult) []noteops.NotePreview {
	notes := []noteops.NotePreview{}
	for _, item := range result.Results {
		if !item.Changed {
			continue
		}
		note := noteops.NotePreview{RelPath: item.Source.RelPath}
		for _, c := range item.Frontmatter {
			if c.Changed {
				note.Changes = append(note.Changes, noteops.FrontmatterChange(c.Key, c.Before.Present, c.Before.Value, c.After.Present, c.After.Value))
			}
		}
		notes = append(notes, note)
	}
	return notes
}

func bulkFailures(failures []noteops.BulkFailure, changed int) error {
	if len(failures) == 0 {
		return nil
	}
	f := failures[0]
	return writeFailure(noteops.Errorf(f.Code, "%s: %s (%d failed, %d changed)", f.RelPath, f.Message, len(failures), changed))
}

func (s *Server) runBulkApply(_ context.Context, args []json.RawMessage) error {
	a, err := objectArg[struct{ Receipt string }](args)
	if err != nil {
		return err
	}
	p, err := s.bulkReceipts.ConsumeWhen(a.Receipt, commandBulkApply, func(p bulkPlan) error { return s.filesSaved(p.files) })
	if err != nil {
		return writeFailure(err)
	}
	if err := propworkbench.CheckFiles(p.files); err != nil {
		return writeFailure(err)
	}
	cfg, pin, err := s.workbenchConfig()
	if err != nil {
		return writeFailure(err)
	}
	if pin != p.pin {
		return writeFailure(noteops.Errorf(noteops.CodePreviewStale, "configuration changed since preview"))
	}
	result, err := p.apply(s.ws.root(), s.command("%s", commandBulkApply), &cfg.Frontmatter)
	s.afterWrite()
	if err != nil {
		return writeFailure(err)
	}
	return bulkFailures(result.Failures, result.Changed)
}

func (p bulkPlan) apply(root, command string, fm *config.FrontmatterConfig) (*noteops.BulkResult, error) {
	opts := []noteops.BulkOption{noteops.WithBulkCommand(command)}
	for _, layer := range p.pin.Layers() {
		opts = append(opts, noteops.WithBulkRequire(layer.Path, layer.Expectation()))
	}
	if len(p.unset) > 0 {
		return noteops.BulkUnsetFrontmatter(root, p.sources, p.unset, fm, opts...)
	}
	return noteops.BulkSetFrontmatter(root, p.sources, p.mutations, fm, opts...)
}
