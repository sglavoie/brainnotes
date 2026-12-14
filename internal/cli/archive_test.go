package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchive_MovesNoteOutOfEveryViewAndJournals(t *testing.T) {
	root := buildRemoveFixture(t)

	out, err := runCLI(t, "", "archive", "--dry-run", "Remove me")
	if err != nil || !strings.Contains(out, "path: Projects/Nested/Remove me.md -> Archive/Projects/Nested/Remove me.md") {
		t.Fatalf("archive --dry-run: %v\n%s", err, out)
	}

	out, err = runCLI(t, "", "archive", "Remove me")
	if err != nil {
		t.Fatalf("archive: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, "Archive", "Projects", "Nested", "Remove me.md")); err != nil {
		t.Fatalf("archive destination missing: %v", err)
	}
	entries := loadJournalEntries(t, root)
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Command, "bn archive ") {
		t.Fatalf("journal entries = %+v", entries)
	}
	if !strings.Contains(out, "archived: Projects/Nested/Remove me.md -> Archive/Projects/Nested/Remove me.md") {
		t.Fatalf("output:\n%s", out)
	}
	// Archived notes are no longer resolvable.
	if out, err := runCLI(t, "", "archive", "Remove me"); err == nil {
		t.Fatalf("archived note still resolves:\n%s", out)
	}
}
