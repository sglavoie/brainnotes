package propworkbench

import (
	"testing"
	"time"

	"github.com/sglavoie/brainnotes/internal/noteops"
)

func TestStoreEvictsOldestReceiptAtCap(t *testing.T) {
	now := time.Date(2026, 7, 4, 12, 0, 0, 0, time.UTC)
	s := NewStore[int](0, func() time.Time { return now })
	if s.maxRecords != DefaultCapacity {
		t.Fatalf("default capacity = %d, want %d", s.maxRecords, DefaultCapacity)
	}
	s.maxRecords = 3
	var ids []string
	for i := range 5 {
		receipt, err := s.Issue("notes", i)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, receipt.ID)
		now = now.Add(time.Second)
	}
	if got := len(s.records); got != 3 {
		t.Fatalf("resident receipts = %d, want 3", got)
	}
	for _, id := range ids[:2] {
		if _, err := s.Consume(id, "notes"); noteops.CodeOf(err) != noteops.CodePreviewRequired {
			t.Fatalf("evicted receipt: %v", err)
		}
	}
	for i, id := range ids[2:] {
		if got, err := s.Consume(id, "notes"); err != nil || got != i+2 {
			t.Fatalf("retained receipt = %d, %v", got, err)
		}
	}
}

func TestWrongKindConsumesReceipt(t *testing.T) {
	store := NewStore[string](0, nil)
	receipt, err := store.Issue("schema", "original request")
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"notes", "schema"} {
		if _, err := store.Consume(receipt.ID, kind); noteops.CodeOf(err) != noteops.CodePreviewRequired {
			t.Fatalf("consume as %s: %v", kind, err)
		}
	}
}
