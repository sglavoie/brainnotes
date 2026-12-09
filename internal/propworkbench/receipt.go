package propworkbench

import (
	"os"
	"reflect"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/journal"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// CheckReceipt refuses an apply whose world moved on: a new
// configuration generation, a different set of files, or a plan that has since
// become blocked.
func (plan *Plan) CheckReceipt(generation int64, preview Revision) error {
	if generation != preview.Generation {
		return noteops.Errorf(noteops.CodePreviewStale, "properties: %s changed since the preview", config.FileName)
	}
	if err := plan.checkBlockers(); err != nil {
		return err
	}
	if !reflect.DeepEqual(plan.FileStates(), preview.Files) {
		return noteops.Errorf(noteops.CodePreviewStale, "properties: the vault changed since the preview")
	}
	return nil
}

// FileState pins one path to the exact bytes the preview was
// computed from.
type FileState struct {
	RelPath string
	AbsPath string
	Digest  string
}

// CheckFiles reports whether every recorded path still holds
// the exact bytes the preview was planned against.
func CheckFiles(expected []FileState) error {
	for _, state := range expected {
		digest, err := fileDigest(state.AbsPath)
		if err != nil {
			return err
		}
		if digest != state.Digest {
			return noteops.Errorf(noteops.CodePreviewStale, "properties: %s changed since the preview", state.RelPath)
		}
	}
	return nil
}

// fileDigest returns the hex SHA-256 of a regular file. A missing file
// digests to the empty string so an absent path stays comparable.
func fileDigest(absPath string) (string, error) {
	info, err := os.Lstat(absPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", noteops.WrapError(noteops.CodePreviewStale, "properties: stat preview path", err)
	}
	if !info.Mode().IsRegular() {
		return "", noteops.Errorf(noteops.CodePreviewStale, "properties: preview path is no longer a regular file")
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return "", noteops.WrapError(noteops.CodePreviewStale, "properties: read preview path", err)
	}
	return vault.HashBytes(data), nil
}

// Revision records the configuration generation and file digests observed at preview.
type Revision struct {
	Generation int64
	Files      []FileState
}

type checkedPlan interface {
	CheckReceipt(int64, Revision) error
	Commit(string, string, string, ConfigPin, func(), ...journal.RecorderOption) (*journal.Entry, error)
}

// Apply checks the redeemed revision before loading a new snapshot, then checks
// the resulting plan and commits it against the configuration used for that load.
func Apply[P checkedPlan](root, operation, command string, preview Revision, replan func() (P, ConfigPin, error), beforeCommit func(), opts ...journal.RecorderOption) (P, *journal.Entry, error) {
	var zero P
	if err := CheckFiles(preview.Files); err != nil {
		return zero, nil, err
	}
	plan, pin, err := replan()
	if err != nil {
		return zero, nil, err
	}
	if err := plan.CheckReceipt(pin.Generation, preview); err != nil {
		return zero, nil, err
	}
	entry, err := plan.Commit(root, operation, command, pin, beforeCommit, opts...)
	return plan, entry, err
}
