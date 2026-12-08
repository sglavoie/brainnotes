package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"time"

	"github.com/sglavoie/brainnotes/internal/cockpit"
	"github.com/sglavoie/brainnotes/internal/journal"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/template"
)

type dailyNote struct {
	URI     string `json:"uri"`
	Exists  bool   `json:"exists"`
	Refused string `json:"refused,omitempty"`
}

type touchedNote struct {
	viewNote
	Timestamp time.Time `json:"timestamp"`
	Journaled bool      `json:"journaled"`
}

type openLoops struct {
	Configured bool       `json:"configured"`
	MaxWIP     int        `json:"maxWip"`
	Notes      []viewNote `json:"notes"`
}

type panelInbox struct {
	URI   string `json:"uri"`
	Count int    `json:"count"`
}

type todayPanel struct {
	Today     *dailyNote    `json:"today"`
	Touched   []touchedNote `json:"touched"`
	OpenLoops openLoops     `json:"openLoops"`
	Inbox     *panelInbox   `json:"inbox,omitempty"`
}

func (s *Server) handleTodayPanel(context.Context, json.RawMessage) (any, error) {
	// A focus refresh can precede the editor's batched watched-file notification.
	s.ws.invalidate()
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	now := snap.now()
	path, exists, err := noteops.TodayNotePath(snap.cfg, "daily", now)
	panel := todayPanel{}
	switch {
	case err == nil:
		panel.Today = &dailyNote{URI: pathToURI(path), Exists: exists}
		if !exists {
			panel.Today.Refused = writesRefused(snap.root)
		}
	case !errors.Is(err, template.ErrTemplateNotFound):
		return nil, err
	}
	panel.Touched, err = s.touchedToday(snap, now)
	if err != nil {
		return nil, err
	}
	panel.OpenLoops = s.openLoops(snap)
	panel.Inbox, err = s.panelInbox(now.Location())
	return panel, err
}

func (s *Server) panelInbox(loc *time.Location) (*panelInbox, error) {
	cfg := s.ws.cfg
	_, pathSet := cfg.SourceOf("capture.inbox_note")
	_, headingSet := cfg.SourceOf("capture.heading")
	if !pathSet || !headingSet {
		return nil, nil
	}
	listing, err := noteops.ListInboxEntries(s.ws.root(), cfg.Capture.InboxNote, cfg.Capture.Heading, loc)
	if err != nil {
		return nil, err
	}
	return &panelInbox{URI: pathToURI(s.ws.abs(listing.RelPath)), Count: len(listing.Entries)}, nil
}

func (s *Server) openLoops(snap *snapshot) openLoops {
	cfg := snap.cfg.Cockpit
	loops := openLoops{Configured: len(cfg.WIPStatuses) > 0, MaxWIP: cfg.MaxWIP, Notes: []viewNote{}}
	if !loops.Configured {
		return loops
	}
	for _, n := range snap.notes {
		front, err := n.Front()
		if err == nil && cockpit.IsWIP(front, cfg.WIPStatuses) {
			loops.Notes = append(loops.Notes, s.viewNote(snap.relPath(n.Path), n.Title(), ""))
		}
	}
	return loops
}

// journalTouches returns the latest entry time for each path on this local date.
func journalTouches(root string, start, end time.Time) (map[string]time.Time, error) {
	entries, _, err := journal.ListEntries(noteops.JournalRoot(root))
	if err != nil {
		return nil, err
	}
	latest := map[string]time.Time{}
	for _, entry := range entries {
		if entry.Timestamp.Before(start) {
			break // ListEntries is newest first.
		}
		if !entry.Timestamp.Before(end) {
			continue
		}
		for _, f := range entry.Files {
			if _, ok := latest[f.Path]; !ok {
				latest[f.Path] = entry.Timestamp
			}
		}
	}
	return latest, nil
}

func (s *Server) touchedToday(snap *snapshot, now time.Time) ([]touchedNote, error) {
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	end := start.AddDate(0, 0, 1)
	journaled, err := journalTouches(snap.root, start, end)
	if err != nil {
		return nil, err
	}
	touched := []touchedNote{}
	for _, n := range snap.notes {
		info, err := os.Stat(n.Path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		rel := snap.relPath(n.Path)
		ts, ok := journaled[rel]
		if m := info.ModTime(); !m.Before(start) && m.Before(end) && m.After(ts) {
			ts = m
		}
		if !ts.IsZero() {
			touched = append(touched, touchedNote{viewNote: s.viewNote(rel, n.Title(), ""), Timestamp: ts, Journaled: ok})
		}
	}
	sort.Slice(touched, func(i, j int) bool {
		if touched[i].Timestamp.Equal(touched[j].Timestamp) {
			return touched[i].RelPath < touched[j].RelPath
		}
		return touched[i].Timestamp.After(touched[j].Timestamp)
	})
	return touched[:min(len(touched), 30)], nil
}
