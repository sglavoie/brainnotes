package lsp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// Synthesis: a new note drawn from chosen source notes, the browser's
// synthesis workbench without the browser. bn/synthesisPreview plans the
// note through noteops.PlanSynthesisNote and answers its exact bytes with a
// receipt; bn.createSynthesis plans again from the same input, refuses when
// the receipt no longer matches (a source, the configuration or the
// destination moved on), and writes the planned bytes through
// noteops.ApplySynthesisNote, which pins every source revision and the
// destination's absence at the commit.
const commandCreateSynthesis = "bn.createSynthesis"

// configLayers are the configuration files a synthesis is planned under,
// pinned as the browser pins them.
var configLayers = []string{"brainnotes.toml", "brainnotes.local.toml"}

type synthesisArgs struct {
	Title  string `json:"title"`
	Folder string `json:"folder,omitempty"`
	Draft  string `json:"draft"`
	// Sources are note URIs, the anchor first.
	Sources []string `json:"sources"`
	Receipt string   `json:"receipt,omitempty"`
}

type synthesisPreview struct {
	URI      string `json:"uri"`
	RelPath  string `json:"relPath"`
	Markdown string `json:"markdown"`
	Receipt  string `json:"receipt"`
}

func (s *Server) handleSynthesisPreview(_ context.Context, params json.RawMessage) (any, error) {
	a, err := decode[synthesisArgs](params)
	if err != nil {
		return nil, err
	}
	plan, err := s.planSynthesis(a)
	if err != nil {
		return nil, err
	}
	return synthesisPreview{
		URI: pathToURI(plan.Destination.AbsPath), RelPath: plan.Destination.RelPath,
		Markdown: string(plan.Content), Receipt: synthesisReceipt(plan),
	}, nil
}

func (s *Server) runCreateSynthesis(_ context.Context, args []json.RawMessage) error {
	a, err := objectArg[synthesisArgs](args)
	if err != nil {
		return err
	}
	if a.Receipt == "" {
		return errorf(codeInvalidParams, "a synthesis is created from its preview; ask bn/synthesisPreview first")
	}
	plan, err := s.planSynthesis(a)
	if err != nil {
		return err
	}
	if synthesisReceipt(plan) != a.Receipt {
		return writeFailure(noteops.Errorf(noteops.CodeConflict, "a source, the configuration or the destination changed since the preview; preview again"))
	}
	result, err := noteops.ApplySynthesisNote(s.ws.root(), plan,
		noteops.WithSynthesisCommand(s.command("synthesize %q from %d notes", plan.Destination.RelPath, len(plan.Sources))))
	s.afterWrite()
	if err != nil {
		return writeFailure(err)
	}
	s.noteCreated(pathToURI(result.Destination.AbsPath))
	return nil
}

// planSynthesis resolves the sources as saved (an unsaved source is
// refused, since the draft would cite text the vault does not hold) and
// plans the note.
func (s *Server) planSynthesis(a synthesisArgs) (*noteops.SynthesisPlan, error) {
	if len(a.Sources) == 0 {
		return nil, errorf(codeInvalidParams, "a synthesis needs at least one source note")
	}
	sources := make([]noteops.SynthesisSource, 0, len(a.Sources))
	for _, uri := range a.Sources {
		note, err := s.savedNote(uri)
		if err != nil {
			return nil, err
		}
		sources = append(sources, noteops.SynthesisSource{RelPath: note.rel, Title: noteTitle(note.rel), SHA256: note.revision})
	}
	req := noteops.SynthesisRequest{
		Title: strings.TrimSpace(a.Title), Folder: strings.TrimSpace(a.Folder), Draft: a.Draft,
		Sources: sources, Requires: s.configRequirements(),
	}
	plan, err := noteops.PlanSynthesisNote(s.ws.root(), s.ws.cfg, req)
	if err != nil {
		return nil, writeFailure(err)
	}
	return plan, nil
}

// configRequirements pins each configuration layer to its current bytes, or
// to its absence.
func (s *Server) configRequirements() []noteops.SynthesisRequirement {
	out := make([]noteops.SynthesisRequirement, 0, len(configLayers))
	for _, rel := range configLayers {
		expect := vault.ExpectMissing()
		if data, err := os.ReadFile(s.ws.abs(rel)); err == nil {
			expect = vault.ExpectHash(vault.HashBytes(data))
		}
		out = append(out, noteops.SynthesisRequirement{Path: rel, Expect: expect})
	}
	return out
}

// synthesisReceipt names everything the plan would write and depends on.
func synthesisReceipt(plan *noteops.SynthesisPlan) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%x\x00", plan.Destination.AbsPath, sha256.Sum256(plan.Content))
	reqs := make([]string, 0, len(plan.Requirements))
	for _, r := range plan.Requirements {
		reqs = append(reqs, fmt.Sprintf("%s\x00%t\x00%s", r.Path, r.Expect.Exists, r.Expect.SHA256))
	}
	sort.Strings(reqs)
	for _, r := range reqs {
		fmt.Fprintf(h, "%s\x00", r)
	}
	return hex.EncodeToString(h.Sum(nil))
}
