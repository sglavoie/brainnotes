package lsp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sglavoie/brainnotes/internal/frontmatter"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/pins"
	"github.com/sglavoie/brainnotes/internal/queryblock"
)

// The two ways to finish a note's next step from a list: name the one after
// it, or complete the note. Each is one journaled write.
const (
	commandNextStep     = "bn.nextStep"
	commandCompleteNote = "bn.completeNote"

	statusKey = "status"
)

type nextStepArgs struct {
	URI  string `json:"uri"`
	Text string `json:"text"`
}

// runNextStep sets the note's next step and marks it reviewed today.
func (s *Server) runNextStep(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[nextStepArgs](args)
	if err != nil {
		return err
	}
	step := strings.TrimSpace(a.Text)
	if step == "" {
		return errorf(codeInvalidParams, "no next step to set")
	}
	return s.writeStep(ctx, a.URI, "next-step", "set the next step of",
		noteops.FrontmatterMutation{Key: queryblock.NextProperty, Op: noteops.FrontmatterSet, Value: step})
}

// runCompleteNote gives the note the vault's finished status and drops what
// kept it on a list of open work: its next step and its pin.
func (s *Server) runCompleteNote(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[uriArg](args)
	if err != nil {
		return err
	}
	done := s.finishedStatus()
	if done == "" {
		return errorf(codeRequestFailed, "the %s property allows neither Completed nor Done: add one in brainnotes.toml", statusKey)
	}
	return s.writeStep(ctx, a.URI, "complete-note", "complete",
		noteops.FrontmatterMutation{Key: statusKey, Op: noteops.FrontmatterSet, Value: done}, queryblock.NextProperty, pins.PropertyName)
}

// finishedStatus is the allowed status spelled Completed or Done in any case,
// or "" when the vault declares neither.
func (s *Server) finishedStatus() string {
	for _, v := range s.ws.cfg.Frontmatter.Properties[statusKey].Allowed {
		if strings.EqualFold(v, "completed") || strings.EqualFold(v, "done") {
			return v
		}
	}
	return ""
}

// writeStep applies set and removes unset on one note in one write, stamping
// the review date when the vault declares that property.
func (s *Server) writeStep(ctx context.Context, uri, operation, verb string, set noteops.FrontmatterMutation, unset ...string) error {
	p, err := s.newContextPlan()
	if err != nil {
		return err
	}
	paths, err := p.paths([]string{uri})
	if err != nil {
		return err
	}
	fm := &s.ws.cfg.Frontmatter
	mutations := []noteops.FrontmatterMutation{set}
	reviewed := s.ws.cfg.Cockpit.ReviewDateProperty
	if _, declared := fm.Properties[reviewed]; declared {
		m, err := noteops.NewFrontmatterMutation(reviewed, "=", s.today(), "", fm)
		if err != nil {
			return writeFailure(err)
		}
		mutations = append(mutations, m)
	}
	err = p.edit(uri, func(front *frontmatter.Map) (bool, error) {
		for _, m := range mutations {
			if _, err := noteops.ApplyFrontmatterMutation(front, m, fm); err != nil {
				return false, writeFailure(err)
			}
		}
		for _, key := range unset {
			front.Unset(key)
		}
		return true, nil // the plan drops a note left byte-identical
	})
	if err != nil {
		return err
	}
	return p.commit(ctx, operation, s.command("%s %q", verb, p.snap.relPath(paths[0])))
}
