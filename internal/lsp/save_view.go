package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/savedviews"
	"github.com/sglavoie/brainnotes/internal/vault"
)

const commandSaveView = "bn.saveView"

type saveViewArgs struct {
	Name    string `json:"name"`
	Expr    string `json:"expr"`
	Replace bool   `json:"replace,omitempty"`
	Receipt string `json:"receipt,omitempty"`
}

func (s *Server) runSaveView(_ context.Context, args []json.RawMessage) error {
	a, err := objectArg[saveViewArgs](args)
	if err != nil {
		return err
	}
	a.Name, a.Expr = strings.TrimSpace(a.Name), strings.TrimSpace(a.Expr)
	if a.Name == "" || a.Expr == "" {
		return errorf(codeInvalidParams, "a saved view needs a name and a query")
	}
	cfg, sources, err := s.viewSources()
	if err != nil {
		return err
	}
	view := config.SavedView{Name: a.Name, Query: a.Expr}
	plan, err := savedviews.Prepare(cfg, sources, config.ViewPatch{Op: config.PatchUpsert, Name: a.Name, View: view})
	if err != nil {
		return writeFailure(err)
	}
	_, exists := cfg.View(a.Name)
	if err := confirmViewReplacement(a, plan, exists); err != nil {
		return err
	}
	if _, err := plan.Commit(s.ws.root(), s.command("save view %q", a.Name)); err != nil {
		s.afterWrite()
		return writeFailure(err)
	}
	s.afterWrite()
	return nil
}

func confirmViewReplacement(a saveViewArgs, plan *savedviews.Plan, exists bool) error {
	receipt := vault.HashBytes([]byte(plan.Before.Composite + "\x00" + vault.HashBytes(plan.Patched)))
	if a.Replace {
		if !exists || receipt != a.Receipt {
			return writeFailure(noteops.Errorf(noteops.CodeConflict, "view or configuration changed; confirm replacement again"))
		}
	} else if exists {
		dup := errorf(codeRequestFailed, "view %q already exists", a.Name)
		var diff strings.Builder
		for _, line := range plan.Diff {
			fmt.Fprintf(&diff, "%s %s\n", line.Kind, line.Text)
		}
		dup.Data = &rpcErrorData{Code: "duplicateView", Receipt: receipt, Diff: diff.String()}
		return dup
	}
	return nil
}

func (s *Server) viewSources() (*config.Config, config.Sources, error) {
	root := s.ws.root()
	sources, err := config.ReadSources(root)
	if err != nil {
		return nil, sources, writeFailure(err)
	}
	if doc := s.docs.byFilePath(s.ws.abs(config.FileName)); doc != nil && doc.text != string(sources.Portable) {
		return nil, sources, unsavedError([]*document{doc}, "save the open %s before changing a view", config.FileName)
	}
	cfg, err := config.DecodeSources(root, s.ws.cfg.VaultOrigin, sources)
	if err != nil {
		return nil, sources, writeFailure(err)
	}
	return cfg, sources, nil
}
