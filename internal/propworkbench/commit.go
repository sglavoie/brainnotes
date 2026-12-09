package propworkbench

import (
	"path/filepath"
	"strings"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/journal"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// Commit writes every planned file in one transaction. Each write
// is pinned to the bytes the plan was computed from, so a concurrent edit is a
// conflict, and a failure mid-commit rolls the earlier writes back. pin adds the
// configuration the plan was validated against to that set of preconditions.
func (plan *Plan) Commit(root, operation, command string, pin ConfigPin, beforeCommit func(), opts ...journal.RecorderOption) (*journal.Entry, error) {
	if plan == nil {
		return nil, nil
	}
	if err := plan.checkBlockers(); err != nil {
		return nil, err
	}
	if len(plan.Notes) == 0 && plan.Config == nil {
		return nil, nil
	}
	// Before the transaction rather than just before its commit: the location and
	// Git safety refusals both belong ahead of the first artifact, and a property
	// plan's first artifact is the transaction's staged temp files.
	entry, err := noteops.BeginOperation(root, operation, command, propertyPlanPaths(plan), opts...)
	if err != nil {
		return nil, err
	}
	defer entry.Release()
	return plan.commitFiles(root, pin, entry, beforeCommit)
}

func (plan *Plan) commitFiles(root string, pin ConfigPin, entry *noteops.Journal, beforeCommit func()) (*journal.Entry, error) {
	txn, err := vault.NewFileTxn(root)
	if err != nil {
		return nil, noteops.WrapError(noteops.CodeInternal, "properties: open transaction", err)
	}
	if err := stagePropertyPlan(txn, plan, pin); err != nil {
		return nil, err
	}

	if beforeCommit != nil {
		beforeCommit()
	}
	if err := txn.Commit(entry); err != nil {
		return nil, noteops.ClassifyTxnError("properties: write", err)
	}
	return entry.Finalize()
}

// stagePropertyPlan stages every planned write onto txn, each pinned to the
// bytes the plan was computed from, and then pins the configuration the plan was
// validated against. Nothing is written until the caller commits.
func stagePropertyPlan(txn *vault.FileTxn, plan *Plan, pin ConfigPin) error {
	for _, note := range plan.Notes {
		if err := txn.Write(note.AbsPath, note.Data, 0, vault.ExpectHash(note.SourceHash)); err != nil {
			return noteops.ClassifyTxnError("properties: plan write", err)
		}
	}
	if plan.Config != nil {
		if err := txn.Write(plan.Config.AbsPath, plan.Config.Data, 0, vault.ExpectHash(plan.Config.SourceHash)); err != nil {
			return noteops.ClassifyTxnError("properties: plan configuration write", err)
		}
	}
	return pinPlanConfig(txn, plan, pin)
}

// propertyPlanPaths lists every file a property plan will write, so the
// operation's preflight names them before anything is staged.
func propertyPlanPaths(plan *Plan) []string {
	paths := make([]string, 0, len(plan.Notes)+1)
	for _, note := range plan.Notes {
		paths = append(paths, note.AbsPath)
	}
	if plan.Config != nil {
		paths = append(paths, plan.Config.AbsPath)
	}
	return paths
}

// pinPlanConfig ties the transaction to the configuration the plan was validated
// against — both layers, because either one decides what a declaration means.
// The file a plan rewrites is already pinned by its own write precondition and
// only has to agree with the pin; every other layer takes a read-only
// precondition, which is what stops a note-only write from landing under
// declarations that were replaced after planning.
//
// A plan disagreeing with the pin is a race between publication and planning
// rather than a race at the commit boundary, so it is refused here instead of
// being handed to the transaction, which would have nothing to compare it to.
func pinPlanConfig(txn *vault.FileTxn, plan *Plan, pin ConfigPin) error {
	if !pin.tracked() {
		return nil
	}
	written := ""
	if plan.Config != nil {
		if plan.Config.SourceHash != pin.Portable.Hash {
			return configPlanRaceError(config.FileName)
		}
		if plan.Config.Local != pin.Local {
			return configPlanRaceError(config.LocalFileName)
		}
		written = plan.Config.AbsPath
	}
	for _, layer := range pin.Layers() {
		if layer.Path == written {
			continue
		}
		if err := txn.Require(layer.Path, layer.Expectation()); err != nil {
			return noteops.WrapError(noteops.CodeInternal, "properties: pin "+filepath.Base(layer.Path), err)
		}
	}
	return nil
}

func configPlanRaceError(name string) error {
	return noteops.Errorf(noteops.CodeConflict,
		"properties: %s changed while the change was being planned", name)
}

// propertyBlockerSummary renders the fatal blockers into one refusal message.
func propertyBlockerSummary(blockers []Blocker) string {
	details := make([]string, 0, len(blockers))
	for _, blocker := range blockers {
		if !blocker.fatal() {
			continue
		}
		if blocker.RelPath != "" {
			details = append(details, blocker.RelPath+": "+blocker.Detail)
			continue
		}
		details = append(details, blocker.Detail)
	}
	return strings.Join(details, "; ")
}
