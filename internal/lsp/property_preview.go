package lsp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/properties"
	"github.com/sglavoie/brainnotes/internal/propworkbench"
	"github.com/sglavoie/brainnotes/internal/vault"
)

const (
	commandPropertyApply = "bn.propertyApply"
	commandSchemaApply   = "bn.schemaApply"
)

type propertyRequest struct {
	Action   string
	Key      string
	From, To json.RawMessage
}

func (p propertyRequest) mutation() (propworkbench.Mutation, error) {
	m := propworkbench.Mutation{Property: strings.TrimSpace(p.Key), Action: propworkbench.ReplaceValue}
	var err error
	switch p.Action {
	case "rename-key":
		m.Action = propworkbench.Rename
		m.NewName, err = decode[string](p.To)
		return m, err
	case "rename-value":
		m.Match, err = decode[*properties.TypedValue](p.From)
	case "merge-values":
		m.Sources, err = decode[[]properties.TypedValue](p.From)
		if err == nil && len(m.Sources) < 2 {
			return m, errorf(codeInvalidParams, "select at least two source values")
		}
	default:
		return m, errorf(codeInvalidParams, "unknown property action %q", p.Action)
	}
	if err != nil {
		return m, err
	}
	m.Value, err = decode[*properties.TypedValue](p.To)
	if err != nil {
		return m, err
	}
	if err := validatePropertyValues(m); err != nil {
		return m, err
	}
	return m, nil
}

func validatePropertyValues(m propworkbench.Mutation) error {
	if m.Value == nil || m.Value.Kind == config.KindList {
		return errorf(codeInvalidParams, "target must be a typed scalar")
	}
	sources := m.Sources
	if m.Match != nil {
		if m.Match.Kind == m.Value.Kind && m.Match.Text == m.Value.Text {
			return errorf(codeInvalidParams, "choose a different target value")
		}
		sources = []properties.TypedValue{*m.Match}
	}
	return validatePropertySources(sources)
}

func validatePropertySources(sources []properties.TypedValue) error {
	if len(sources) == 0 {
		return errorf(codeInvalidParams, "missing source value")
	}
	seen := map[valueID]bool{}
	for _, source := range sources {
		if source.Kind == config.KindList {
			return errorf(codeInvalidParams, "source must be a typed scalar")
		}
		if _, err := source.Decode(); err != nil {
			return writeFailure(err)
		}
		id := valueID{source.Kind, source.Text}
		if seen[id] {
			return errorf(codeInvalidParams, "duplicate source value")
		}
		seen[id] = true
	}
	return nil
}

func (s *Server) handlePropertyPreview(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[propertyRequest](params)
	if err != nil {
		return nil, err
	}
	m, err := p.mutation()
	if err != nil {
		return nil, err
	}
	return s.previewProperty(commandPropertyApply, propertyOperation{mutation: m})
}

func (s *Server) handleSchemaPreview(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[struct {
		Key        string
		Definition *propworkbench.Definition
		Delete     bool
	}](params)
	if err != nil {
		return nil, err
	}
	if p.Delete == (p.Definition != nil) {
		return nil, errorf(codeInvalidParams, "supply a definition or delete")
	}
	m := propworkbench.SchemaEdit{Property: p.Key, Definition: p.Definition, Op: propworkbench.Upsert}
	if p.Delete {
		m.Op = propworkbench.Delete
	}
	return s.previewProperty(commandSchemaApply, propertyOperation{schema: &m})
}

type propertyOperation struct {
	mutation propworkbench.Mutation
	schema   *propworkbench.SchemaEdit
}

func (op propertyOperation) plan(s *Server) (*propworkbench.Plan, propworkbench.ConfigPin, error) {
	root := s.ws.root()
	cfg, pin, err := s.workbenchConfig()
	if err != nil {
		return nil, pin, err
	}
	path := pin.Portable.Path
	notes, err := workbenchNotes(cfg)
	if err != nil {
		return nil, pin, err
	}
	if op.schema != nil {
		plan, err := propworkbench.PlanSchema(root, notes, cfg, path, *op.schema)
		if err != nil {
			return nil, pin, err
		}
		return &plan.Plan, pin, nil
	}
	plan, err := propworkbench.PlanVaultMutation(root, notes, cfg, path, op.mutation)
	return plan, pin, err
}

func (s *Server) workbenchConfig() (*config.Config, propworkbench.ConfigPin, error) {
	root := s.ws.root()
	sources, local, err := propworkbench.ReadConfigSources(root)
	if err != nil {
		return nil, propworkbench.ConfigPin{}, err
	}
	cfg, err := config.DecodeSources(root, s.ws.cfg.VaultOrigin, sources)
	if err != nil {
		return nil, propworkbench.ConfigPin{}, err
	}
	path := s.ws.abs(config.FileName)
	pin := propworkbench.ConfigPin{Local: local, Portable: propworkbench.LayerPin{Path: path, Hash: cfg.Fingerprint.Portable, Present: true}}
	return cfg, pin, nil
}

func workbenchNotes(cfg *config.Config) (propworkbench.NoteSet, error) {
	set := propworkbench.NoteSet{Notes: map[string]*vault.Note{}, ParseErrors: map[string]string{}}
	v, err := vault.Open(cfg)
	if err != nil {
		return set, err
	}
	notes, failed, err := v.NotesLenient()
	if err != nil {
		return set, err
	}
	for _, n := range notes {
		set.Notes[relTo(v.Root, n.Path)] = n
	}
	for _, f := range failed {
		set.ParseErrors[relTo(v.Root, f.Path)] = f.Err.Error()
	}
	return set, nil
}

type propertyReceipt struct {
	operation propertyOperation
	revision  propworkbench.Revision
	pin       propworkbench.ConfigPin
}

type propertyPreview struct {
	Notes    []noteops.NotePreview   `json:"notes"`
	Diff     []config.PatchLine      `json:"diff,omitempty"`
	Blockers []propworkbench.Blocker `json:"blockers,omitempty"`
	Receipt  string                  `json:"receipt,omitempty"`
}

func (s *Server) previewProperty(command string, op propertyOperation) (any, error) {
	plan, pin, err := op.plan(s)
	if err != nil {
		return nil, writeFailure(err)
	}
	out := propertyPreview{Notes: plan.Previews(), Blockers: plan.Blockers}
	if plan.Config != nil {
		out.Diff = plan.Config.Diff
	}
	if plan.Blocked() || len(out.Notes)+len(out.Diff) == 0 {
		return out, nil
	}
	record := propertyReceipt{operation: op, pin: pin, revision: propworkbench.Revision{Files: plan.FileStates()}}
	receipt, err := s.propertyReceipts.Issue(command, record)
	out.Receipt = receipt.ID
	return out, err
}
