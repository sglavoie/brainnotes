package web

import (
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/sglavoie/brainnotes/internal/filing"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// The /triage page: the two triage queues, unfiled notes and inbox captures,
// with the file-to-hub and inbox-split actions. Read-only replicas do not
// serve it; their route allowlist leaves it out.
const (
	triageRoutePath = "/triage"
	triagePageTitle = "Triage"
	// triageExcerptRunes bounds the first-line excerpt shown under a title.
	triageExcerptRunes = 140
)

type triageUnfiledRow struct {
	RelPath string
	Title   string
	Path    string
	Folder  string
	Excerpt string
}

type triageHubRow struct {
	Title     string
	Path      string
	WouldFile int
}

type triagePageData struct {
	Title        string
	CSRFToken    string
	Diagnostic   string
	HomeNote     string
	HomePath     string
	Unfiled      []triageUnfiledRow
	Disconnected []triageHubRow
	InboxNote    string
}

func (s *Server) handleTriagePage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != triageRoutePath {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := s.reloadConfig(); err != nil {
		http.Error(w, "config error", http.StatusInternalServerError)
		return
	}
	snapshot, err := s.state.currentSnapshot()
	if err != nil {
		http.Error(w, "snapshot error", http.StatusInternalServerError)
		return
	}
	data := s.triagePage(snapshot)
	if err := s.templates.ExecuteTemplate(w, "triage", data); err != nil {
		http.Error(w, "render error", http.StatusInternalServerError)
	}
}

// triagePage builds the /triage view: the Home diagnostic, the unfiled notes
// with an excerpt each, and the hubs Home does not reach.
func (s *Server) triagePage(snapshot vaultSnapshot) triagePageData {
	cfg := s.config()
	ix := s.filingIndex(snapshot)
	data := triagePageData{
		Title:      triagePageTitle,
		CSRFToken:  s.csrfToken,
		HomeNote:   cfg.Home.Note,
		InboxNote:  cfg.Capture.InboxNote,
		Diagnostic: triageDiagnostic(ix.Diagnostic, cfg.Home.Note),
	}
	if cfg.Home.Note != "" && ix.Active() {
		data.HomePath, _ = notePathForKey(managementRouteKeyForRelPath(cfg.Home.Note))
	}
	data.Unfiled = triageUnfiledRows(ix, snapshotNotesByRelPath(s.vault.Root, snapshot))
	for _, hub := range ix.DisconnectedHubs() {
		path, _ := notePathForKey(managementRouteKeyForRelPath(hub.RelPath))
		data.Disconnected = append(data.Disconnected, triageHubRow{Title: hub.Title, Path: path, WouldFile: hub.WouldFile})
	}
	return data
}

// triageDiagnostic explains why nothing can be listed as unfiled, or is ""
// when the filing index is active.
func triageDiagnostic(diagnostic, homeNote string) string {
	switch diagnostic {
	case filing.DiagnosticDisabled:
		return "Set home.note in Settings to choose the Home note. Until then nothing is listed as unfiled."
	case filing.DiagnosticMissing:
		return "The Home note " + homeNote + " does not exist, so nothing is listed as unfiled. Create it or change home.note in Settings."
	}
	return ""
}

func triageUnfiledRows(ix *filing.Index, byRel map[string]*vault.Note) []triageUnfiledRow {
	var rows []triageUnfiledRow
	for _, ref := range ix.UnfiledNotes() {
		row := triageUnfiledRow{RelPath: ref.RelPath, Title: ref.Title, Folder: folderFromSlashPath(ref.RelPath)}
		row.Path, _ = notePathForKey(managementRouteKeyForRelPath(ref.RelPath))
		if note, ok := byRel[ref.RelPath]; ok {
			if body, err := note.Body(); err == nil {
				row.Excerpt = firstLineExcerpt(body)
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// noteTriagePath links a note page's "File…" action to the note's row on
// /triage: only for an unfiled note, and only when the server can write.
func (s *Server) noteTriagePath(snapshot vaultSnapshot, note *vault.Note, vaultPath string) string {
	if !s.caps.documentWrites || !s.filingIndex(snapshot).Unfiled(note) {
		return ""
	}
	return triageRoutePath + "?note=" + url.QueryEscape(vaultPath)
}

// firstLineExcerpt is the first line of prose in body: headings, fences and
// blank lines are skipped, and the result is cut at a word boundary.
func firstLineExcerpt(body string) string {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "```") || line == "---" {
			continue
		}
		line = strings.TrimLeft(line, "-*+> ")
		if utf8.RuneCountInString(line) <= triageExcerptRunes {
			return line
		}
		runes := []rune(line)[:triageExcerptRunes]
		cut := string(runes)
		if i := strings.LastIndex(cut, " "); i > triageExcerptRunes/2 {
			cut = cut[:i]
		}
		return cut + "…"
	}
	return ""
}

// briefRoutePath is the Daily Brief's own address. "/" is the landing page,
// which is Home when home.note names a note.
const briefRoutePath = "/brief"

// homeHref is the Home note's page, or "" when home.note is unset or names no
// note. Templates use it to show the Home link and the landing page.
func (s *Server) homeHref() string {
	snapshot, err := s.state.currentSnapshot()
	if err != nil {
		return ""
	}
	ix := s.filingIndex(snapshot)
	if !ix.Active() || ix.HomeRelPath == "" {
		return ""
	}
	path, err := notePathForKey(managementRouteKeyForRelPath(ix.HomeRelPath))
	if err != nil {
		return ""
	}
	return path
}

// briefHref is where the Brief link goes: "/" while Brief is the landing page,
// /brief once Home is.
func (s *Server) briefHref() string {
	if s.homeHref() != "" {
		return briefRoutePath
	}
	return "/"
}
