package lsp

import (
	"context"
	"encoding/json"
	"os"

	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/propworkbench"
)

func (s *Server) applyProperty(command string) func(context.Context, []json.RawMessage) error {
	return func(_ context.Context, args []json.RawMessage) error {
		p, err := objectArg[struct{ Receipt string }](args)
		if err != nil {
			return err
		}
		record, err := s.propertyReceipts.ConsumeWhen(p.Receipt, command, s.propertyFilesSaved)
		if err != nil {
			return writeFailure(err)
		}
		plan, _, err := propworkbench.Apply(s.ws.root(), command, s.command("%s", command), record.revision, func() (*propworkbench.Plan, propworkbench.ConfigPin, error) {
			plan, pin, err := record.operation.plan(s)
			if err == nil && pin != record.pin {
				err = noteops.Errorf(noteops.CodePreviewStale, "property configuration changed since preview")
			}
			return plan, pin, err
		}, nil)
		if plan != nil && plan.Config != nil {
			if reloadErr := s.ws.reloadConfig(); reloadErr != nil {
				s.logf("reload property config: %v", reloadErr)
			}
		}
		s.afterWrite()
		if err != nil {
			return writeFailure(err)
		}
		return nil
	}
}

func (s *Server) propertyFilesSaved(record propertyReceipt) error {
	return s.filesSaved(record.revision.Files)
}

func (s *Server) filesSaved(files []propworkbench.FileState) error {
	affected := map[string]bool{}
	for _, f := range files {
		affected[f.AbsPath] = true
	}
	var dirty []*document
	for _, doc := range s.docs.all() {
		if !affected[s.ws.canonical(doc.path)] {
			continue
		}
		data, err := os.ReadFile(doc.path)
		if err != nil || string(data) != doc.text {
			dirty = append(dirty, doc)
		}
	}
	if len(dirty) > 0 {
		sortDocs(dirty)
		return unsavedError(dirty, "save the previewed files before applying: %s", titles(dirty))
	}
	return nil
}
