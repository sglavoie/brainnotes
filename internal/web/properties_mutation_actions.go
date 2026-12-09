package web

import (
	"path/filepath"
	"sort"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/journal"
	"github.com/sglavoie/brainnotes/internal/propworkbench"
	"github.com/sglavoie/brainnotes/internal/vault"
)

func snapshotNotesByRelPath(root string, snapshot vaultSnapshot) map[string]*vault.Note {
	out := make(map[string]*vault.Note, len(snapshot.notes))
	for _, note := range snapshot.notes {
		relPath := noteVaultPath(root, note)
		if relPath == "" {
			continue
		}
		out[relPath] = note
	}
	return out
}

// snapshotParseErrorsByRelPath keys the snapshot's parse failures the way
// snapshotNotesByRelPath keys its notes. A failure's Path is already
// vault-relative (both note sources record it so), so it is only normalized to
// slashes, never made relative a second time.
func snapshotParseErrorsByRelPath(snapshot vaultSnapshot) map[string]string {
	out := make(map[string]string, len(snapshot.parseErrors))
	for _, failure := range snapshot.parseErrors {
		if failure.Path == "" {
			continue
		}
		out[filepath.ToSlash(failure.Path)] = failure.Error
	}
	return out
}

func workbenchNotes(root string, snapshot vaultSnapshot) propworkbench.NoteSet {
	return propworkbench.NoteSet{Notes: snapshotNotesByRelPath(root, snapshot), ParseErrors: snapshotParseErrorsByRelPath(snapshot)}
}

func (s *Server) commitPropertyPlan(plan *propertyPlan, operation, command string, pin configPin, opts ...journal.RecorderOption) (*journal.Entry, error) {
	return plan.Commit(s.vault.Root, operation, command, pin, s.beforePropertyCommit, opts...)
}

// propertyMutationCommand names the journal entry for one action.
func propertyMutationCommand(action propertyActionKind) string {
	switch action {
	case propertyActionSet:
		return propertySetCommand
	case propertyActionUnset:
		return propertyUnsetCommand
	case propertyActionReplaceValue:
		return propertyReplaceCommand
	case propertyActionRename:
		return propertyRenameCommand
	case propertyActionRepair:
		return propertyRepairCommand
	}
	return "bn serve property"
}

// propertyConfigDiffLine is one previewable line of the brainnotes.toml change.
type propertyConfigDiffLine struct {
	Kind string `json:"kind"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

func propertyConfigDiffLines(diff []config.PatchLine) []propertyConfigDiffLine {
	out := make([]propertyConfigDiffLine, 0, len(diff))
	for _, line := range diff {
		out = append(out, propertyConfigDiffLine{
			Kind: string(line.Kind),
			Line: line.Line,
			Text: line.Text,
		})
	}
	return out
}

func sortedPropertyBlockers(blockers []propertyBlocker) []propertyBlocker {
	out := append([]propertyBlocker(nil), blockers...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].RelPath != out[j].RelPath {
			return out[i].RelPath < out[j].RelPath
		}
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Detail < out[j].Detail
	})
	if out == nil {
		return []propertyBlocker{}
	}
	return out
}
