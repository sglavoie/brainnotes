package noteops

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sglavoie/brainnotes/internal/vault"
)

const splitInbox = "---\ntitle: Inbox\n---\nIntro line.\n\n## Captures\n- 2026-08-17 09:30 buy milk\n- 2026-08-17 09:45 Read about graph theory\n  with a continuation\n- no timestamp here\n\n## Later\nkeep\n"

func writeSplitFile(t *testing.T, root, rel, body string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readSplitFile(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func splitEntries(t *testing.T, root string) InboxListing {
	t.Helper()
	listing, err := ListInboxEntries(root, "Inbox.md", captureHeading, time.UTC)
	if err != nil {
		t.Fatalf("ListInboxEntries: %v", err)
	}
	return listing
}

// requireContinuedEntry checks splitInbox's second entry: a timestamped bullet
// with one indented continuation line.
func requireContinuedEntry(t *testing.T, second InboxEntry) {
	t.Helper()
	if second.Text != "Read about graph theory\nwith a continuation" || len(second.Lines) != 2 || second.LineNumber != 5 {
		t.Fatalf("second = %+v", second)
	}
	if !second.At.Equal(time.Date(2026, 8, 17, 9, 45, 0, 0, time.UTC)) {
		t.Fatalf("at = %v", second.At)
	}
}

func TestListInboxEntries(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeSplitFile(t, root, "Inbox.md", splitInbox)
	listing := splitEntries(t, root)
	if len(listing.Entries) != 3 {
		t.Fatalf("entries = %+v", listing.Entries)
	}
	requireContinuedEntry(t, listing.Entries[1])
	if listing.Entries[2].Text != "no timestamp here" || !listing.Entries[2].At.IsZero() {
		t.Fatalf("third = %+v", listing.Entries[2])
	}
	missing, err := ListInboxEntries(t.TempDir(), "Inbox.md", captureHeading, time.UTC)
	if err != nil || missing.Exists || len(missing.Entries) != 0 {
		t.Fatalf("missing inbox = %+v, %v", missing, err)
	}
}

// requirePromotedNote checks the note promoted from splitInbox's second entry:
// title and capture time in frontmatter, the capture text verbatim as body.
func requirePromotedNote(t *testing.T, note string) {
	t.Helper()
	if !strings.Contains(note, "title: Read about graph theory") || !strings.Contains(note, "created: 2026-08-17 09:45") ||
		!strings.HasSuffix(note, "\nRead about graph theory\nwith a continuation\n") {
		t.Fatalf("new note:\n%s", note)
	}
}

func TestCapturePromote_CreatesNoteAndRemovesEntry(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeSplitFile(t, root, "Inbox.md", splitInbox)
	entry := splitEntries(t, root).Entries[1]

	plan, err := PlanCapturePromote(root, CaptureSplitRequest{
		InboxRel: "Inbox.md", Heading: captureHeading, Fingerprint: entry.Fingerprint,
		Title: SuggestCaptureTitle(entry.Text), Folder: "Ideas", Location: time.UTC,
	}, nil)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if plan.Target.Path.RelPath != "Ideas/Read about graph theory.md" {
		t.Fatalf("target = %q", plan.Target.Path.RelPath)
	}
	entryJournal, err := CommitCaptureSplit(root, plan)
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	if entryJournal == nil || len(entryJournal.Files) != 2 || entryJournal.Command != "bn "+CapturePromoteOperation {
		t.Fatalf("journal = %+v", entryJournal)
	}
	requirePromotedNote(t, readSplitFile(t, root, "Ideas/Read about graph theory.md"))
	inbox := readSplitFile(t, root, "Inbox.md")
	want := strings.Replace(splitInbox, "- 2026-08-17 09:45 Read about graph theory\n  with a continuation\n", "", 1)
	if inbox != want {
		t.Fatalf("inbox:\n got %q\nwant %q", inbox, want)
	}
}

func TestCapturePromote_NeverOverwritesAnExistingNote(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeSplitFile(t, root, "Inbox.md", splitInbox)
	writeSplitFile(t, root, "buy milk.md", "mine\n")
	entry := splitEntries(t, root).Entries[0]
	_, err := PlanCapturePromote(root, CaptureSplitRequest{
		InboxRel: "Inbox.md", Heading: captureHeading, Fingerprint: entry.Fingerprint, Title: "buy milk",
	}, nil)
	if CodeOf(err) != CodeConflict {
		t.Fatalf("err = %v, want conflict", err)
	}

	// A note created after the plan is refused by the exclusive create.
	plan, err := PlanCapturePromote(root, CaptureSplitRequest{
		InboxRel: "Inbox.md", Heading: captureHeading, Fingerprint: entry.Fingerprint, Title: "milk",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	writeSplitFile(t, root, "milk.md", "raced\n")
	if _, err := CommitCaptureSplit(root, plan); err == nil {
		t.Fatal("commit over a raced note succeeded")
	}
	if got := readSplitFile(t, root, "milk.md"); got != "raced\n" {
		t.Fatalf("raced note overwritten: %q", got)
	}
	if got := readSplitFile(t, root, "Inbox.md"); got != splitInbox {
		t.Fatal("inbox changed although the commit failed")
	}
}

func TestCaptureAppend_UnderHeadingAndAtEnd(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeSplitFile(t, root, "Inbox.md", splitInbox)
	writeSplitFile(t, root, "Shopping.md", "---\ntitle: Shopping\n---\n## List\n- eggs\n\n## Notes\ntext\n")
	entry := splitEntries(t, root).Entries[0]
	plan, err := PlanCaptureAppend(root, CaptureSplitRequest{
		InboxRel: "Inbox.md", Heading: captureHeading, Fingerprint: entry.Fingerprint,
		TargetRel: "Shopping.md", TargetHeading: "## List",
	}, nil)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if _, err := CommitCaptureSplit(root, plan); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if got := readSplitFile(t, root, "Shopping.md"); got != "---\ntitle: Shopping\n---\n## List\n- eggs\n- 2026-08-17 09:30 buy milk\n\n## Notes\ntext\n" {
		t.Fatalf("shopping:\n%q", got)
	}

	entry = splitEntries(t, root).Entries[1]
	plan, err = PlanCaptureAppend(root, CaptureSplitRequest{
		InboxRel: "Inbox.md", Heading: captureHeading, Fingerprint: entry.Fingerprint, TargetRel: "Shopping.md",
	}, nil)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if _, err := CommitCaptureSplit(root, plan); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if got := readSplitFile(t, root, "Shopping.md"); !strings.HasSuffix(got, "text\n\n- no timestamp here\n") {
		t.Fatalf("append at end:\n%q", got)
	}
}

func TestCaptureSplit_StaleFingerprintIsRefused(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeSplitFile(t, root, "Inbox.md", splitInbox)
	entry := splitEntries(t, root).Entries[0]
	writeSplitFile(t, root, "Inbox.md", splitInbox+"- another\n")
	_, err := PlanCapturePromote(root, CaptureSplitRequest{
		InboxRel: "Inbox.md", Heading: captureHeading, Fingerprint: entry.Fingerprint, Title: "x",
	}, nil)
	var opErr *Error
	if !errors.As(err, &opErr) || opErr.Code != CodePreviewStale {
		t.Fatalf("err = %v, want preview_stale", err)
	}
}

func TestSuggestCaptureTitle(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"Read about [[graph]] theory: why?": "Read about graph theory why",
		".hidden thought\nsecond line":      "hidden thought",
		strings.Repeat("word ", 30):         "word word word word word word word word word word word word",
	} {
		if got := SuggestCaptureTitle(in); got != want {
			t.Errorf("SuggestCaptureTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

// A required file that changes between planning and commit refuses the split
// and writes neither file.
func TestCommitCaptureSplitRequire(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeSplitFile(t, root, "Inbox.md", splitInbox)
	writeSplitFile(t, root, "brainnotes.toml", "# before\n")
	entry := splitEntries(t, root).Entries[0]
	plan, err := PlanCapturePromote(root, CaptureSplitRequest{
		InboxRel: "Inbox.md", Heading: captureHeading, Fingerprint: entry.Fingerprint, Title: "milk",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	pinned := WithCaptureRequire(filepath.Join(root, "brainnotes.toml"), vault.ExpectHash(vault.HashBytes([]byte("# before\n"))))
	writeSplitFile(t, root, "brainnotes.toml", "# replaced\n")
	if _, err := CommitCaptureSplit(root, plan, pinned); err == nil {
		t.Fatal("commit under a replaced configuration succeeded")
	}
	if _, err := os.Stat(filepath.Join(root, "milk.md")); !os.IsNotExist(err) {
		t.Fatalf("new note written: %v", err)
	}
	if got := readSplitFile(t, root, "Inbox.md"); got != splitInbox {
		t.Fatal("inbox changed although the commit failed")
	}
}
