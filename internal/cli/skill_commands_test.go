package cli

import (
	"os"
	"regexp"
	"testing"
)

// The bn skill tells agents which commands are read-only, mutating or
// interactive; a command it does not name would be run without that guidance.
func TestBnSkillNamesEveryCommand(t *testing.T) {
	skill, err := os.ReadFile("../../skills/bn/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, cmd := range NewRootCmd().Commands() {
		name := cmd.Name()
		// Shell plumbing, not vault operations.
		if !cmd.IsAvailableCommand() || name == "completion" || name == "help" {
			continue
		}
		// The trailing class keeps `rename-key` from counting as `rename`.
		if !regexp.MustCompile("`(?:bn )?" + regexp.QuoteMeta(name) + `[^\w-]`).Match(skill) {
			t.Errorf("classify bn %s in skills/bn/SKILL.md as read-only, mutating or interactive", name)
		}
	}
}
