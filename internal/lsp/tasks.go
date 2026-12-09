package lsp

import (
	"context"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"time"
)

// openTask is one unchecked task line in a note body.
type openTask struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

// taskNote is a note with its open tasks, in line order.
type taskNote struct {
	viewNote
	Modified time.Time  `json:"modified"`
	Tasks    []openTask `json:"tasks"`
}

// handleTasks lists every unchecked task in the vault, grouped by note, the
// most recently modified note first. A task is a line taskLine matches, in
// the body and outside fenced code, as the tick action reads it.
func (s *Server) handleTasks(ctx context.Context, _ json.RawMessage) (any, error) {
	s.ws.invalidate()
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	out := []taskNote{}
	for _, n := range snap.notes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		text, ok := snap.source(n.Path)
		if !ok {
			continue
		}
		tasks := openTasks(text)
		if len(tasks) == 0 {
			continue
		}
		var mod time.Time
		if info, err := os.Stat(n.Path); err == nil {
			mod = info.ModTime()
		}
		out = append(out, taskNote{viewNote: s.viewNote(snap.relPath(n.Path), n.Title(), ""), Modified: mod, Tasks: tasks})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Modified.Equal(out[j].Modified) {
			return out[i].RelPath < out[j].RelPath
		}
		return out[i].Modified.After(out[j].Modified)
	})
	return out, nil
}

// openTasks returns the unchecked tasks of a note's text with their file lines.
func openTasks(text string) []openTask {
	bodyStart := noteLayout(text).bodyStart
	fences := codeFences(text, bodyStart)
	line := strings.Count(text[:bodyStart], "\n")
	var out []openTask
	forEachLine(text, bodyStart, len(text), func(start int, l string) {
		defer func() { line++ }()
		m := taskLine.FindStringSubmatchIndex(l)
		if m == nil || l[m[4]] != ' ' {
			return
		}
		for _, f := range fences {
			if start >= f.start && start <= f.end {
				return
			}
		}
		out = append(out, openTask{Line: line, Text: strings.TrimSpace(l[m[7]:])})
	})
	return out
}
