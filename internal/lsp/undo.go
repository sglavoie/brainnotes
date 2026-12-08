package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sglavoie/brainnotes/internal/journal"
	"github.com/sglavoie/brainnotes/internal/noteops"
)

const (
	commandUndo = "bn.undo"
	// maxHistoryEntries bounds the bn/history answer.
	maxHistoryEntries = 30
)

// historyEntry is one journal entry as bn/history lists it, newest first.
type historyEntry struct {
	ID        string    `json:"id"`
	Command   string    `json:"command"`
	Timestamp time.Time `json:"timestamp"`
	Paths     []string  `json:"paths"`
}

// handleHistory answers bn/history: the most recent journal entries, the list
// `bn history` prints. Read only.
func (s *Server) handleHistory(context.Context, json.RawMessage) (any, error) {
	entries, _, err := journal.ListEntries(noteops.JournalRoot(s.ws.root()))
	if err != nil {
		return nil, errorf(codeRequestFailed, "history: %v", err)
	}
	out := []historyEntry{}
	for _, e := range entries[:min(len(entries), maxHistoryEntries)] {
		paths := make([]string, 0, len(e.Files))
		for _, f := range e.Files {
			paths = append(paths, f.Path)
		}
		out = append(out, historyEntry{ID: e.ID, Command: e.Command, Timestamp: e.Timestamp, Paths: paths})
	}
	return out, nil
}

type undoArgs struct {
	// EntryID names the entry; empty means the most recent one.
	EntryID string `json:"entryId,omitempty"`
}

// undoChange is one path an undo would restore.
type undoChange struct {
	Path     string `json:"path"`
	Current  string `json:"current"`
	Restored string `json:"restored"`
}

// undoPreview is what `bn undo --dry-run` prints, as data: the entry, the
// command that made it, and each path's current and restored state. Blocked
// is set instead of Changes when the restore would refuse.
type undoPreview struct {
	EntryID   string       `json:"entryId"`
	Command   string       `json:"command"`
	Timestamp time.Time    `json:"timestamp"`
	Changes   []undoChange `json:"changes"`
	Blocked   string       `json:"blocked,omitempty"`
}

// handleUndoPreview answers bn/undoPreview: the restore `bn undo` would make
// for an entry, without making it. A client shows it, then sends bn.undo
// with the same entry ID, so what runs is what was shown.
func (s *Server) handleUndoPreview(_ context.Context, params json.RawMessage) (any, error) {
	var a undoArgs
	if len(params) > 0 && string(params) != "null" {
		var err error
		if a, err = decode[undoArgs](params); err != nil {
			return nil, err
		}
	}
	id, err := s.undoEntryID(a.EntryID)
	if err != nil {
		return nil, err
	}
	plan, err := noteops.Undo(s.ws.root(), id, noteops.UndoOptions{DryRun: true})
	var conflict *journal.RestoreConflictError
	if errors.As(err, &conflict) {
		return undoPreview{EntryID: id, Changes: []undoChange{}, Blocked: conflictSummary(conflict)}, nil
	}
	if err != nil {
		return nil, writeFailure(err)
	}
	out := undoPreview{EntryID: plan.EntryID, Command: plan.Command, Timestamp: plan.Timestamp, Changes: []undoChange{}}
	for _, c := range plan.Changes {
		out.Changes = append(out.Changes, undoChange{Path: c.Path, Current: c.CurrentState, Restored: c.RestoredState})
	}
	return out, nil
}

func conflictSummary(err *journal.RestoreConflictError) string {
	paths := make([]string, 0, len(err.Conflicts))
	for _, c := range err.Conflicts {
		paths = append(paths, c.Path)
	}
	return "changed since that entry, so bn undo refuses: " + strings.Join(paths, ", ")
}

// undoEntryID resolves an entry ID: the one given, if the journal holds it,
// or the most recent readable entry.
func (s *Server) undoEntryID(id string) (string, error) {
	root := noteops.JournalRoot(s.ws.root())
	if id = strings.TrimSpace(id); id != "" {
		if strings.ContainsAny(id, `/\`) || id == "." || id == ".." {
			return "", errorf(codeInvalidParams, "no journal entry %q", id)
		}
		if _, err := journal.LoadEntry(root, id); err != nil {
			return "", errorf(codeRequestFailed, "no journal entry %q: %v", id, err)
		}
		return id, nil
	}
	entries, _, err := journal.ListEntries(root)
	if err != nil {
		return "", errorf(codeRequestFailed, "history: %v", err)
	}
	if len(entries) == 0 {
		return "", errorf(codeRequestFailed, "nothing to undo: the journal is empty")
	}
	return entries[0].ID, nil
}

// refuseUnsavedRestore refuses an undo while a path it restores is open with
// unsaved changes.
func (s *Server) refuseUnsavedRestore(entry *journal.Entry) error {
	for _, f := range entry.Files {
		doc := s.docs.byFilePath(s.ws.abs(f.Path))
		if doc == nil {
			continue
		}
		if _, err := s.savedNote(doc.uri); err != nil {
			if _, ok := unsavedOf(err); ok {
				return unsavedError([]*document{doc}, "save %s first: undo rewrites it on disk", f.Path)
			}
			return err
		}
	}
	return nil
}

// runUndo restores one journal entry, the same operation as `bn undo <id>`:
// unforced, so it refuses when a path moved on since the entry, and journaled
// itself, so it can be undone in turn. It refuses while a note it would
// restore has unsaved changes in the editor.
func (s *Server) runUndo(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[undoArgs](args)
	if err != nil {
		return err
	}
	if strings.TrimSpace(a.EntryID) == "" {
		return errorf(codeInvalidParams, "bn.undo needs the entryId bn/undoPreview returned")
	}
	id, err := s.undoEntryID(a.EntryID)
	if err != nil {
		return err
	}
	entry, err := journal.LoadEntry(noteops.JournalRoot(s.ws.root()), id)
	if err != nil {
		return errorf(codeRequestFailed, "no journal entry %q: %v", id, err)
	}
	if err := s.refuseUnsavedRestore(entry); err != nil {
		return err
	}
	plan, err := noteops.Undo(s.ws.root(), id, noteops.UndoOptions{Command: s.command("undo %s", id), Context: ctx})
	s.afterWrite()
	if err != nil {
		return writeFailure(err)
	}
	message := fmt.Sprintf("Undid %s (%d path(s) restored)", plan.Command, len(plan.Changes))
	if plan.Cleanup != nil {
		message += "; warning: " + plan.Cleanup.Error()
	}
	s.showMessage(messageInfo, message)
	return nil
}
