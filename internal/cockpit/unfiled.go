package cockpit

import (
	"fmt"
	"path/filepath"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/filing"
	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// unfiledTasks builds the single advisory triage task: how many notes do not
// reach the Home note through hub links, and which hubs Home does not reach.
// It is off unless home.note is set and resolves: with no Home there is no
// filing tree to be outside of. The counts come from internal/filing, the same
// index behind `filed:false`, /triage and the graph, so the task and the
// queue it points at never disagree. Triage-only: filing a note is a choice
// of hub, made on /triage.
func unfiledTasks(notes []loadedNote, g *query.Graph, cfg *config.Config, root string) []Task {
	if cfg == nil || cfg.Home.Note == "" || g == nil {
		return nil
	}
	ix, byRel := buildFilingIndex(notes, g, cfg, root)
	if !ix.Active() {
		return nil
	}
	unfiled := ix.UnfiledNotes()
	hubs := ix.DisconnectedHubs()
	if len(unfiled) == 0 && len(hubs) == 0 {
		return nil
	}
	title := fmt.Sprintf("%s, %s", countNoun(len(unfiled), "unfiled note", "unfiled notes"), countNoun(len(hubs), "disconnected hub", "disconnected hubs"))
	return []Task{newTask(
		RuleUnfiledNotes,
		"Triage: "+title,
		title+" outside the tree "+cfg.Home.Note+" reaches; file them on /triage, or link a disconnected hub from Home",
		"unfiled notes: "+cfg.Home.Note,
		unfiledAffected(unfiled, hubs, byRel),
	)}
}

// buildFilingIndex builds the filing index over the loaded notes, and indexes
// them by slash relative path.
func buildFilingIndex(notes []loadedNote, g *query.Graph, cfg *config.Config, root string) (*filing.Index, map[string]loadedNote) {
	opts := filing.OptionsFromConfig(cfg)
	opts.Root = root
	handles := make([]*vault.Note, 0, len(notes))
	byRel := make(map[string]loadedNote, len(notes))
	for _, item := range notes {
		handles = append(handles, item.note)
		byRel[filepath.ToSlash(item.rel)] = item
	}
	return filing.Build(handles, g, opts), byRel
}

// unfiledAffected lists each disconnected hub, then each other unfiled note.
// A disconnected hub is unfiled too, and counts as such; it is listed once,
// under the location that says what linking it would file.
func unfiledAffected(unfiled []filing.NoteRef, hubs []filing.DisconnectedHub, byRel map[string]loadedNote) []AffectedNote {
	affected := make([]AffectedNote, 0, len(unfiled))
	hubRels := make(map[string]bool, len(hubs))
	for _, hub := range hubs {
		hubRels[hub.RelPath] = true
		if item, ok := byRel[hub.RelPath]; ok {
			affected = append(affected, affectedForNote(item, fmt.Sprintf("hub Home does not reach; linking it files %d", hub.WouldFile)))
		}
	}
	for _, ref := range unfiled {
		if item, ok := byRel[ref.RelPath]; ok && !hubRels[ref.RelPath] {
			affected = append(affected, affectedForNote(item, "unfiled"))
		}
	}
	return affected
}

func countNoun(n int, one, many string) string {
	return fmt.Sprintf("%d %s", n, pluralize(n, one, many))
}
