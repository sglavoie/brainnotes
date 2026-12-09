package propworkbench

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"time"

	"github.com/sglavoie/brainnotes/internal/noteops"
)

const DefaultTTL = 5 * time.Minute

// Store holds bounded, one-use receipts for all kinds issued by its owner.
type Store[T any] struct {
	ttl        time.Duration
	maxRecords int
	now        func() time.Time
	mu         sync.Mutex
	records    map[string]stored[T]
}

type Receipt struct {
	ID        string
	ExpiresAt time.Time
}

type stored[T any] struct {
	ExpiresAt time.Time
	kind      string
	value     T
}

func NewStore[T any](ttl time.Duration, now func() time.Time) *Store[T] {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if now == nil {
		now = time.Now
	}
	return &Store[T]{ttl: ttl, maxRecords: DefaultCapacity, now: now, records: make(map[string]stored[T])}
}

func (s *Store[T]) Issue(kind string, value T) (Receipt, error) {
	if s == nil {
		return Receipt{}, noteops.Errorf(noteops.CodeInternal, "properties: preview store is unavailable")
	}
	id, err := generatePropertyPreviewID()
	if err != nil {
		return Receipt{}, err
	}
	now := s.now().UTC()
	receipt := Receipt{ID: id, ExpiresAt: now.Add(s.ttl)}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneExpiredLocked(now)
	EvictOldest(s.records, s.maxRecords, func(r stored[T]) time.Time { return r.ExpiresAt })
	s.records[id] = stored[T]{ExpiresAt: receipt.ExpiresAt, kind: kind, value: value}
	return receipt, nil
}

// Consume removes the receipt before returning it, so a replay of the same
// identifier can never reach apply twice even when the first apply fails.
func (s *Store[T]) Consume(id string, kind string) (T, error) {
	return s.ConsumeWhen(id, kind, nil)
}

// ConsumeWhen preserves a matching receipt when the caller needs the editor to save before retrying.
func (s *Store[T]) ConsumeWhen(id, kind string, ready func(T) error) (T, error) {
	var zero T
	if s == nil {
		return zero, noteops.Errorf(noteops.CodePreviewRequired, "properties: preview required")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return zero, noteops.Errorf(noteops.CodePreviewRequired, "properties: preview required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now().UTC()
	s.pruneExpiredLocked(now)
	record, ok := s.records[id]
	if !ok {
		return zero, noteops.Errorf(noteops.CodePreviewRequired, "properties: preview is missing or expired")
	}

	if record.kind != kind {
		delete(s.records, id)
		return zero, noteops.Errorf(noteops.CodePreviewRequired, "properties: preview does not match this action")
	}
	if ready != nil {
		if err := ready(record.value); err != nil {
			return zero, err
		}
	}
	delete(s.records, id)
	return record.value, nil
}

func (s *Store[T]) pruneExpiredLocked(now time.Time) {
	for id, record := range s.records {
		if !now.Before(record.ExpiresAt) {
			delete(s.records, id)
		}
	}
}

func generatePropertyPreviewID() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", noteops.WrapError(noteops.CodeInternal, "properties: generate preview id", err)
	}
	return hex.EncodeToString(buf[:]), nil
}
