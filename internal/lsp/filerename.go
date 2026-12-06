package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/wikilink"
)

// didRenameFiles follows a note the editor renamed or moved itself, in its
// file explorer: the move already happened outside bn, so every link that
// named the old title or path is now broken. The server rewrites those links
// to the new name in one journaled transaction, as `bn rename` and `bn move`
// would have. The move itself is the editor's, so `bn undo` restores the
// links but not the file's name.
func (s *Server) didRenameFiles(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[renameFilesParams](params)
	if err != nil {
		return nil, err
	}
	if err := s.relinkRenamed(ctx, p.Files); err != nil {
		s.showMessage(messageWarning, "bn: links to the renamed note were not updated: "+err.Error())
	}
	return nil, nil
}

// runRelinkRenamed is didRenameFiles as a command, {files: [{oldUri,
// newUri}]}, for a client that does not send file-operation notifications;
// unlike the notification, it answers with the write's error.
func (s *Server) runRelinkRenamed(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[renameFilesParams](args)
	if err != nil {
		return err
	}
	return s.relinkRenamed(ctx, a.Files)
}

func (s *Server) relinkRenamed(ctx context.Context, files []fileRename) error {
	s.ws.invalidate()
	moves := s.expandRenames(files)
	if len(moves) == 0 {
		return nil
	}
	err := s.relinkMoves(ctx, moves)
	s.publishAll()
	return err
}

// noteMove is one note's old and new vault-relative path.
type noteMove struct{ oldRel, newRel string }

// expandRenames turns the editor's renames into note moves. A renamed folder
// arrives as one entry, so its notes are listed under the new name.
func (s *Server) expandRenames(files []fileRename) []noteMove {
	root := s.ws.root()
	var out []noteMove
	for _, f := range files {
		oldPath, ok1 := uriToPath(f.OldURI)
		newPath, ok2 := uriToPath(f.NewURI)
		if !ok1 || !ok2 {
			continue
		}
		oldPath, newPath = s.ws.canonical(oldPath), s.ws.canonical(newPath)
		if !within(root, oldPath) || !within(root, newPath) {
			continue
		}
		info, err := os.Stat(newPath)
		switch {
		case err != nil:
			continue
		case info.IsDir():
			out = append(out, folderMoves(root, oldPath, newPath)...)
		case isNotePath(newPath) && isNotePath(oldPath):
			out = append(out, noteMove{relTo(root, oldPath), relTo(root, newPath)})
		}
	}
	return out
}

func isNotePath(p string) bool { return strings.EqualFold(filepath.Ext(p), ".md") }

func folderMoves(root, oldDir, newDir string) []noteMove {
	var out []noteMove
	_ = filepath.WalkDir(newDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !isNotePath(p) {
			return nil
		}
		rel, _ := filepath.Rel(newDir, p)
		out = append(out, noteMove{relTo(root, filepath.Join(oldDir, rel)), relTo(root, p)})
		return nil
	})
	return out
}

// relinkMoves plans and commits the link rewrites for every move. Notes with
// unsaved changes are left alone and named, since the rewrite is on disk.
func (s *Server) relinkMoves(ctx context.Context, moves []noteMove) error {
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return err
	}
	moves = snap.indexedMoves(moves)
	if len(moves) == 0 {
		s.showMessage(messageInfo, "bn: the note moved into a folder the vault ignores, so links to it were left alone.")
		return nil
	}
	var writes []noteops.TextRewrite
	var skipped []string
	links := 0
	for _, n := range snap.notes {
		spans := snap.movedLinkSpans(n.Path, moves)
		if len(spans) == 0 {
			continue
		}
		note, err := s.savedNote(pathToURI(n.Path))
		if err != nil {
			skipped = append(skipped, noteTitle(n.Path))
			continue
		}
		w, err := rewriteFile(note, snap.movedLinkSpansIn(note.text, moves))
		if err != nil {
			skipped = append(skipped, noteTitle(n.Path))
			continue
		}
		writes = append(writes, w)
		links += len(spans)
	}
	if len(writes) > 0 {
		command := s.command("relink after renaming %s", describeMoves(moves))
		if err := s.commitTexts(ctx, "relink-renamed", command, writes); err != nil {
			return err
		}
		s.showMessage(messageInfo, fmt.Sprintf("Updated %s to %s.", plural(links, "link", "links"), describeMoves(moves)))
	}
	if len(skipped) > 0 {
		sort.Strings(skipped)
		return fmt.Errorf("save and re-link these notes by hand: %s", strings.Join(skipped, ", "))
	}
	return nil
}

// indexedMoves drops moves into a folder the vault does not index (Archive,
// Trash, [vault] ignore): a link rewritten to such a note would stay broken.
func (s *snapshot) indexedMoves(moves []noteMove) []noteMove {
	var out []noteMove
	for _, m := range moves {
		if s.note(s.absPath(m.newRel)) != nil {
			out = append(out, m)
		}
	}
	return out
}

func describeMoves(moves []noteMove) string {
	if len(moves) == 1 {
		return moves[0].newRel
	}
	return plural(len(moves), "note", "notes")
}

// movedLinkSpans plans the rewrites in the note at path, read from the
// snapshot.
func (s *snapshot) movedLinkSpans(path string, moves []noteMove) []span {
	text, ok := s.source(path)
	if !ok {
		return nil
	}
	return s.movedLinkSpansIn(text, moves)
}

// movedLinkSpansIn rewrites each link that no longer resolves and named a
// moved note by its old title or old path.
func (s *snapshot) movedLinkSpansIn(text string, moves []noteMove) []span {
	var out []span
	for _, dl := range parseDocLinks(text) {
		if dl.link.Target == "" || len(s.graph.ResolveLink(dl.link)) > 0 {
			continue
		}
		for _, m := range moves {
			if target, ok := s.movedTarget(dl.link, m); ok {
				out = append(out, span{dl.start, dl.end, dl.link.WithTarget(target)})
				break
			}
		}
	}
	return out
}

// movedTarget is the new target for a link that named m's old note: the new
// title when the link was a bare title that still names one note, the new
// path without its extension otherwise.
func (s *snapshot) movedTarget(link wikilink.Link, m noteMove) (string, bool) {
	oldStem := strings.TrimSuffix(m.oldRel, filepath.Ext(m.oldRel))
	newStem := strings.TrimSuffix(m.newRel, filepath.Ext(m.newRel))
	target := strings.TrimSuffix(link.Target, ".md")
	qualified := strings.Contains(target, "/")
	switch {
	case qualified && foldTitle(target) == foldTitle(oldStem):
		return newStem, true
	case !qualified && foldTitle(target) == foldTitle(noteTitle(m.oldRel)):
		newTitle := noteTitle(m.newRel)
		if len(s.graph.ResolveTarget(newTitle)) == 1 {
			return newTitle, true
		}
		return newStem, true
	}
	return "", false
}
