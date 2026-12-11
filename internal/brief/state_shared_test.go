package brief

import (
	"testing"
	"time"
)

// Two stores on one vault stand in for the browser and an editor's language
// server: each must see the other's writes and neither may overwrite the
// day's selection the other chose first.
func TestFileStateStoresShareOneVault(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"A.md", "B.md"} {
		writeBriefNote(t, root, rel)
	}
	now := time.Date(2026, time.December, 11, 9, 0, 0, 0, time.UTC)
	clock := WithClock(func() time.Time { return now })
	date := localDateAt(now)
	browser := NewFileStateStore(root, clock)
	editor := NewFileStateStore(root, clock)

	// The editor caches "no selection yet" before the browser chooses.
	if _, ok, err := editor.ReadDailySelection(date); err != nil || ok {
		t.Fatalf("editor ReadDailySelection = (%v, %v), want none", ok, err)
	}
	first := DailySelection{Date: date, Cards: []Card{makeCard(t, date, SlotContinue, "A.md", "")}}
	if _, err := browser.ChooseDailySelection(first); err != nil {
		t.Fatalf("browser ChooseDailySelection: %v", err)
	}
	wantContinue(t, "the editor's read", editor, date, "A.md")

	chosen, err := editor.ChooseDailySelection(DailySelection{Date: date, Cards: []Card{makeCard(t, date, SlotContinue, "B.md", "")}})
	if err != nil || chosen.Cards[0].Source.RelPath != "A.md" {
		t.Fatalf("editor ChooseDailySelection = %+v, %v; want the browser's A.md", chosen, err)
	}
	wantContinue(t, "after a second choice", browser, date, "A.md")

	if _, err := browser.RecordOpen(first.Cards[0].ID, now); err != nil {
		t.Fatalf("browser RecordOpen: %v", err)
	}
	if activity, err := editor.RecordOpen(first.Cards[0].ID, now); err != nil || activity.Last7Days.OpenCount != 2 {
		t.Fatalf("editor RecordOpen = %+v, %v; want both clients' opens", activity, err)
	}
}

func wantContinue(t *testing.T, when string, store *FileStateStore, date LocalDate, rel string) {
	t.Helper()
	got, ok, err := store.ReadDailySelection(date)
	if err != nil || !ok || got.Cards[0].Source.RelPath != rel {
		t.Fatalf("%s: selection %+v, %v, %v; want Continue on %s", when, got, ok, err, rel)
	}
}

// staleReader is a store that read "no Brief yet" just before another process
// chose one: the race ChooseDailySelection settles.
type staleReader struct{ *FileStateStore }

func (staleReader) ReadDailySelection(LocalDate) (DailySelection, bool, error) {
	return DailySelection{}, false, nil
}

func TestServiceDailyShowsTheBriefAnotherProcessChoseFirst(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, time.December, 11, 9, 0, 0, 0, time.UTC)
	writeSelectionNote(t, root, "Recent.md", "# Recent\nthe most recently edited note here\n", now.Add(-time.Hour))
	writeSelectionNote(t, root, "Older.md", "# Older\nan older note, edited last week\n", now.AddDate(0, 0, -7))
	clock := func() time.Time { return now }
	date := localDateAt(now)

	other := NewFileStateStore(root, WithClock(clock))
	theirs := DailySelection{Date: date, Cards: []Card{makeCard(t, date, SlotContinue, "Older.md", "")}}
	if _, err := other.ChooseDailySelection(theirs); err != nil {
		t.Fatalf("other ChooseDailySelection: %v", err)
	}

	corpus := loadBriefCorpus(t, root)
	store := staleReader{NewFileStateStore(root, WithClock(clock))}
	selector, err := NewDeterministicSelector(corpus, DeterministicSelectorOptions{State: store, Now: clock})
	if err != nil {
		t.Fatalf("NewDeterministicSelector: %v", err)
	}
	service, err := NewService(store, selector, WithServiceClock(clock))
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	daily, err := service.Daily(corpus.Snapshot)
	if err != nil {
		t.Fatalf("Daily: %v", err)
	}
	if got := cardForSlot(t, daily.Brief, SlotContinue).Source.RelPath; got != "Older.md" {
		t.Fatalf("Continue = %s, want the other process's Older.md", got)
	}
}
