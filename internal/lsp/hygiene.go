package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/sglavoie/brainnotes/internal/cockpit"
	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/vault"
)

const (
	codeHygienePrefix = "hygiene-"
	commandCockpit    = "bn.cockpitTask"
)

// Cockpit actions the language server offers. The first two write notes; the
// last two write only the cockpit's workflow state.
const (
	cockpitExemptDeadEnd = string(cockpit.ActionExemptDeadEnd)
	cockpitCleanLongTail = string(cockpit.ActionCleanLongTail)
	cockpitMarkDone      = string(cockpit.ActionMarkDone)
	cockpitSnooze        = string(cockpit.ActionSnooze)
)

// coveredRules are the cockpit rules the server already reports in its own
// words (broken links, schema, duplicate titles, orphans, unfiled notes), or
// that concern no note (the AI review prompt). Every other rule becomes a
// diagnostic on the notes its task names.
var coveredRules = map[cockpit.RuleKind]bool{
	cockpit.RuleFrontmatterError: true,
	cockpit.RuleSchemaViolation:  true,
	cockpit.RuleBrokenTarget:     true,
	cockpit.RuleDuplicateTitle:   true,
	cockpit.RuleOrphanNote:       true,
	cockpit.RuleUnfiledNotes:     true,
	cockpit.RuleAIDailyReview:    true,
}

// hygiene is the cockpit queue over the notes as saved, built at most once
// per disk load and shared by every snapshot built from that load: the
// cockpit judges files, and its task signatures hash them, so the editor's
// unsaved text has no say. Done and snoozed tasks are left out, read from the
// cockpit state without pruning it, so the read path writes nothing.
type hygiene struct {
	root string
	cfg  *config.Config
	disk []*vault.Note
	logf func(string, ...any)

	once  sync.Once
	byRel map[string][]cockpit.Task
	byID  map[string]cockpit.Task
}

func newHygiene(root string, cfg *config.Config, disk []*vault.Note, logf func(string, ...any)) *hygiene {
	return &hygiene{root: root, cfg: cfg, disk: disk, logf: logf}
}

func (h *hygiene) build() {
	h.once.Do(func() {
		h.byRel, h.byID = map[string][]cockpit.Task{}, map[string]cockpit.Task{}
		loaded := make([]cockpit.LoadedNote, 0, len(h.disk))
		notes := make([]*vault.Note, 0, len(h.disk))
		for _, n := range h.disk {
			if _, err := n.Front(); err != nil {
				continue // the cockpit's own loader leaves unparseable notes out of the graph
			}
			loaded = append(loaded, cockpit.LoadedNote{Note: n, RelPath: relTo(h.root, n.Path)})
			notes = append(notes, n)
		}
		queue := cockpit.BuildQueueFromSnapshot(cockpit.Snapshot{
			Notes: loaded, Graph: query.BuildGraphForRoot(h.root, notes),
		}, h.cfg, h.root)
		var tasks []cockpit.Task
		for _, t := range queue.Tasks {
			if !coveredRules[t.Kind] {
				tasks = append(tasks, t)
			}
		}
		visible, err := cockpit.NewStateStore(h.root).Visible(tasks)
		if err != nil {
			if h.logf != nil {
				h.logf("lsp: cockpit state: %v", err)
			}
			visible = tasks
		}
		for _, t := range visible {
			h.byID[t.ID] = t
			for _, a := range t.Affected {
				h.byRel[a.RelPath] = append(h.byRel[a.RelPath], t)
			}
		}
	})
}

func (h *hygiene) tasksFor(rel string) []cockpit.Task {
	if h == nil {
		return nil
	}
	h.build()
	return h.byRel[rel]
}

// all lists the visible tasks, highest priority first.
func (h *hygiene) all() []cockpit.Task {
	if h == nil {
		return nil
	}
	h.build()
	out := make([]cockpit.Task, 0, len(h.byID))
	for _, t := range h.byID {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority > out[j].Priority
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (h *hygiene) task(id string) (cockpit.Task, bool) {
	if h == nil {
		return cockpit.Task{}, false
	}
	h.build()
	t, ok := h.byID[id]
	return t, ok
}

// hygieneData travels with a cockpit diagnostic.
type hygieneData struct {
	TaskID string `json:"taskId"`
}

// hygieneDiagnostics reports each cockpit task that names this note, on the
// line its location points at: the frontmatter key, the body line, or the
// opening delimiter.
func (c *docContext) hygieneDiagnostics() []Diagnostic {
	rel := c.snap.relPath(c.path)
	var out []Diagnostic
	for _, t := range c.snap.hygiene.tasksFor(rel) {
		severity := severityInfo
		switch t.Kind {
		case cockpit.RuleSensitiveContent:
			severity = severityWarning
		case cockpit.RuleDeadEndNote, cockpit.RuleLongTailValue:
			severity = severityHint // common, and a matter of taste: shown in place, not in the problems list
		}
		out = append(out, Diagnostic{
			Range: c.li.lineRange(c.taskLine(t, rel)), Severity: severity, Code: codeHygienePrefix + string(t.Kind),
			Source: diagnosticSource, Message: cockpit.KindLabel(t.Kind) + ": " + t.Summary,
			Data: mustJSON(hygieneData{TaskID: t.ID}),
		})
	}
	return out
}

// taskLine finds the line an affected note's location names.
func (c *docContext) taskLine(t cockpit.Task, rel string) int {
	for _, a := range t.Affected {
		if a.RelPath != rel {
			continue
		}
		if key, ok := strings.CutPrefix(a.Location, "frontmatter."); ok {
			return frontKeyLines(c.text)[key]
		}
		if rest, ok := strings.CutPrefix(a.Location, "line "); ok {
			number, _, _ := strings.Cut(rest, ":")
			if n, err := strconv.Atoi(number); err == nil && n > 0 {
				return strings.Count(c.text[:c.layout.bodyStart], "\n") + n - 1
			}
		}
	}
	return 0
}

type cockpitTaskArgs struct {
	URI    string `json:"uri"`
	TaskID string `json:"taskId"`
	Action string `json:"action"`
}

// hygieneActions offer a cockpit task's fix, when it has one the cockpit
// defines, and the two triage decisions every task takes. Each title names
// what it writes.
func (c *docContext) hygieneActions(d Diagnostic) []codeAction {
	var data hygieneData
	if err := json.Unmarshal(d.Data, &data); err != nil {
		return nil
	}
	t, ok := c.snap.hygiene.task(data.TaskID)
	if !ok {
		return nil
	}
	var out []codeAction
	for _, a := range taskActions(t) {
		out = append(out, codeAction{
			Title: a.title, Kind: "quickfix", Diagnostics: []Diagnostic{d},
			Command: &command{Title: a.title, Command: commandCockpit, Arguments: []any{cockpitTaskArgs{
				URI: c.doc.uri, TaskID: t.ID, Action: a.action,
			}}},
		})
	}
	return out
}

type taskAction struct{ action, title string }

// taskActions are the cockpit actions a task takes: its fix, when the
// cockpit defines one, then the two triage decisions every task takes.
func taskActions(t cockpit.Task) []taskAction {
	var out []taskAction
	switch t.Kind {
	case cockpit.RuleDeadEndNote:
		out = append(out, taskAction{cockpitExemptDeadEnd, fmt.Sprintf("Mark as an intentional dead end (sets %s: false)", cockpit.DeadEndProperty)})
	case cockpit.RuleLongTailValue:
		if prop, ok := cockpit.LongTailProperty(t); ok {
			out = append(out, taskAction{cockpitCleanLongTail, fmt.Sprintf("Remove %s from the %s that use %s", prop, countNotes(len(t.Affected)), t.Detail)})
		}
	}
	return append(out,
		taskAction{cockpitMarkDone, "Mark done in the cockpit (hidden until the note changes)"},
		taskAction{cockpitSnooze, "Snooze in the cockpit until tomorrow"})
}

func countNotes(n int) string {
	if n == 1 {
		return "1 note"
	}
	return fmt.Sprintf("%d notes", n)
}

// runCockpitTask carries out one cockpit action on a task the server reports.
// The queue is rebuilt from disk first, so a task resolved or changed since
// the action was offered is refused rather than acted on.
func (s *Server) runCockpitTask(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[cockpitTaskArgs](args)
	if err != nil {
		return err
	}
	s.ws.invalidate()
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return err
	}
	t, ok := snap.hygiene.task(a.TaskID)
	if !ok {
		return writeFailure(noteops.Errorf(noteops.CodeNotFound, "this cockpit task was resolved or changed; refresh and retry"))
	}
	store := cockpit.NewStateStore(s.ws.root())
	switch a.Action {
	case cockpitMarkDone:
		err = store.MarkDone(t)
	case cockpitSnooze:
		err = store.Snooze(t, cockpit.SnoozeTomorrow)
	case cockpitExemptDeadEnd:
		err = s.exemptDeadEnd(ctx, t)
	case cockpitCleanLongTail:
		err = s.cleanLongTail(t)
	default:
		return errorf(codeInvalidParams, "unknown cockpit action %q", a.Action)
	}
	s.afterWrite()
	if err != nil {
		return writeFailure(err)
	}
	return nil
}

// checkAffected refuses a note write while an affected note has unsaved
// changes in the editor, or no longer holds the revision the task hashed.
func (s *Server) checkAffected(t cockpit.Task) error {
	for _, a := range t.Affected {
		abs := s.ws.abs(a.RelPath)
		if doc := s.docs.byFilePath(abs); doc != nil {
			if _, err := s.savedNote(pathToURI(abs)); err != nil {
				if _, ok := unsavedOf(err); ok {
					return unsavedError([]*document{doc}, "save %s first: this change is written to disk", a.Title)
				}
				return err
			}
		}
		if a.FileHash == "" {
			continue
		}
		if err := vault.VerifyState(abs, vault.ExpectHash(a.FileHash)); err != nil {
			return noteops.WrapError(noteops.CodeConflict, "cockpit: an affected note changed since the task was generated; refresh and retry", err)
		}
	}
	return nil
}

// exemptDeadEnd sets dead_end: false on the one note a dead-end task names,
// the change the browser's cockpit makes.
func (s *Server) exemptDeadEnd(ctx context.Context, t cockpit.Task) error {
	if t.Kind != cockpit.RuleDeadEndNote || len(t.Affected) != 1 {
		return noteops.Errorf(noteops.CodeInvalidRequest, "dead-end exemption is unavailable for this task")
	}
	if err := s.checkAffected(t); err != nil {
		return err
	}
	rel := t.Affected[0].RelPath
	result, err := noteops.SetFrontmatter(s.ws.root(), rel,
		[]noteops.FrontmatterMutation{{Key: cockpit.DeadEndProperty, Op: noteops.FrontmatterSet, Value: false}},
		&s.ws.cfg.Frontmatter,
		noteops.WithFrontmatterCommand(s.command("exempt dead end %q", rel)), noteops.WithFrontmatterContext(ctx))
	if err != nil {
		return err
	}
	if !result.Changed {
		return noteops.Errorf(noteops.CodeConflict, "dead-end exemption did not change the note")
	}
	s.showMessage(messageInfo, "Marked "+t.Affected[0].Title+" as an intentional dead end")
	return nil
}

// cleanLongTail removes a long-tail task's property from every note it names,
// in one journal entry, as the browser's cockpit cleanup does.
func (s *Server) cleanLongTail(t cockpit.Task) error {
	prop, ok := cockpit.LongTailProperty(t)
	if !ok {
		return noteops.Errorf(noteops.CodeInvalidRequest, "long-tail cleanup is unavailable for this task")
	}
	if err := s.checkAffected(t); err != nil {
		return err
	}
	sources := make([]noteops.BulkSource, 0, len(t.Affected))
	for _, a := range t.Affected {
		sources = append(sources, noteops.BulkSource{Key: a.RelPath, RelPath: a.RelPath})
	}
	result, err := noteops.BulkUnsetFrontmatter(s.ws.root(), sources, []string{prop}, &s.ws.cfg.Frontmatter,
		noteops.WithBulkCommand(s.command("clean long tail %q", t.Detail)))
	if err != nil {
		return err
	}
	if result.Changed == 0 {
		return noteops.Errorf(noteops.CodeConflict, "long-tail cleanup did not change any affected note")
	}
	message := fmt.Sprintf("Removed %s from %s", prop, countNotes(result.Changed))
	if len(result.Failures) > 0 {
		message += fmt.Sprintf("; %d failed (the removals that landed undo as one entry)", len(result.Failures))
	}
	s.showMessage(messageInfo, message)
	return nil
}
