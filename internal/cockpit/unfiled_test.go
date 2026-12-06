package cockpit

import (
	"strings"
	"testing"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/vaultfixture"
)

func unfiledConfig() *config.Config {
	cfg := &config.Config{}
	cfg.Home.Note = "Home.md"
	cfg.Home.HubProperties = config.DefaultHomeHubProperties
	cfg.Home.TriageExclude = config.DefaultHomeTriageExclude
	cfg.Cockpit.HubTypeValues = []string{"hub"}
	return cfg
}

func TestUnfiledRuleReportsUnfiledNotesAndDisconnectedHubs(t *testing.T) {
	files := vaultfixture.FilingFiles()
	files["Health.md"] = "---\ntype: hub\n---\n"
	files["Running.md"] = "---\narea: \"[[Health]]\"\n---\n"
	q := buildQueueAt(t, unfiledConfig(), fixedNow, files)

	task := findTask(t, q, RuleUnfiledNotes, "unfiled notes: Home.md")
	if task.Title != "Triage: 4 unfiled notes, 1 disconnected hub" {
		t.Fatalf("title = %q", task.Title)
	}
	if task.Priority != 55 || !task.TriageOnly {
		t.Fatalf("task = %#v", task)
	}
	locations := map[string]string{}
	for _, note := range task.Affected {
		locations[note.RelPath] = note.Location
	}
	// Health.md is both unfiled (not reached) and a disconnected hub: it counts
	// among the 4, matching filed:false, but is listed once, as the hub.
	if len(task.Affected) != 4 {
		t.Fatalf("affected = %v, want 4 distinct notes", task.Affected)
	}
	for rel, want := range map[string]string{
		"Aaron Parecki.md": "unfiled",
		"Loose.md":         "unfiled",
		"Running.md":       "unfiled",
	} {
		if locations[rel] != want {
			t.Errorf("%s location = %q, want %q (all: %v)", rel, locations[rel], want, locations)
		}
	}
	if !strings.Contains(locations["Health.md"], "linking it files 2") {
		t.Errorf("Health.md location = %q", locations["Health.md"])
	}
	if !strings.Contains(task.Summary, "/triage") {
		t.Errorf("summary should point at /triage: %q", task.Summary)
	}
}

func TestUnfiledRuleOffWithoutAResolvingHome(t *testing.T) {
	for name, mutate := range map[string]func(*config.Config, map[string]string){
		"home.note unset": func(cfg *config.Config, _ map[string]string) { cfg.Home.Note = "" },
		"home missing":    func(_ *config.Config, files map[string]string) { delete(files, "Home.md") },
	} {
		t.Run(name, func(t *testing.T) {
			cfg, files := unfiledConfig(), vaultfixture.FilingFiles()
			mutate(cfg, files)
			if _, ok := taskByKind(buildQueueAt(t, cfg, fixedNow, files), RuleUnfiledNotes); ok {
				t.Fatal("unfiled rule fired")
			}
		})
	}
}

func TestUnfiledRuleQuietWhenEverythingIsFiled(t *testing.T) {
	files := map[string]string{
		"Home.md":      "[[Career]]\n",
		"Career.md":    "---\ntype: hub\n---\n[[Promotion]]\n",
		"Promotion.md": "Body.\n",
	}
	if _, ok := taskByKind(buildQueueAt(t, unfiledConfig(), fixedNow, files), RuleUnfiledNotes); ok {
		t.Fatal("unfiled rule fired with nothing unfiled")
	}
}
