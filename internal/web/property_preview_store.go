package web

import (
	"time"

	"github.com/sglavoie/brainnotes/internal/propworkbench"
)

const propertyPreviewTTL = propworkbench.DefaultTTL

// propertyPreviewKind separates the receipt families so a note receipt can
// never be redeemed at the schema endpoint, or a saved-view receipt at either of
// them. Every preview-gated config or template write mints its own kind rather
// than sharing one: the receipt names which endpoint may redeem it, so the
// families cannot be crossed even by a caller holding a valid identifier.
type propertyPreviewKind = string

const (
	propertyPreviewNotes    propertyPreviewKind = "notes"
	propertyPreviewSchema   propertyPreviewKind = "schema"
	propertyPreviewView     propertyPreviewKind = "view"
	propertyPreviewSetting  propertyPreviewKind = "setting"
	propertyPreviewTemplate propertyPreviewKind = "template"
	// propertyPreviewResolution is a synchronization conflict resolution. It is the
	// one kind whose record carries a plan rather than a request, because the
	// engine re-checks that plan against the vault more strictly than a replan
	// here could — see the write class in sync_resolve.go.
	propertyPreviewResolution propertyPreviewKind = "resolution"
	// propertyPreviewRestore is a restoration from the undo history. Its record
	// carries the plan's paths and the conflicting paths rather than a request,
	// because what it authorizes is not "restore this entry" but "restore this
	// entry over exactly these pieces of newer work" — see historyRestoreRecord.
	propertyPreviewRestore propertyPreviewKind = "restore"
	// propertyPreviewFiling is a file-to-hub triage write (filing_api.go).
	propertyPreviewFiling propertyPreviewKind = "filing"
	// propertyPreviewInboxSplit promotes or appends one capture entry
	// (inbox_split_api.go).
	propertyPreviewInboxSplit propertyPreviewKind = "inbox-split"
)

type propertyPreviewRecord struct {
	Kind       propertyPreviewKind
	Generation int64
	Mutation   propertyMutationRequest
	Schema     propertySchemaRequest
	View       viewMutationRequest
	Setting    settingMutationRequest
	Template   templateMutationRequest
	Resolution syncResolutionRecord
	Restore    historyRestoreRecord
	Filing     filingRequest
	InboxSplit inboxSplitRequest
	Files      []propertyPreviewFileState
}

func (r propertyPreviewRecord) revision() propworkbench.Revision {
	return propworkbench.Revision{Generation: r.Generation, Files: r.Files}
}

type propertyPreviewReceipt = propworkbench.Receipt
type propertyPreviewFileState = propworkbench.FileState

type propertyPreviewStore struct {
	receipts *propworkbench.Store[propertyPreviewRecord]
	now      func() time.Time
}

func newPropertyPreviewStore(ttl time.Duration) *propertyPreviewStore {
	s := &propertyPreviewStore{now: time.Now}
	s.receipts = propworkbench.NewStore[propertyPreviewRecord](ttl, func() time.Time { return s.now() })
	return s
}

// backend preserves the preview-store refusal for a server with no store.
func (s *propertyPreviewStore) backend() *propworkbench.Store[propertyPreviewRecord] {
	if s == nil {
		return nil
	}
	return s.receipts
}

func (s *propertyPreviewStore) store(record propertyPreviewRecord) (propertyPreviewReceipt, error) {
	return s.backend().Issue(record.Kind, record)
}

func (s *propertyPreviewStore) consume(id string, kind propertyPreviewKind) (propertyPreviewRecord, error) {
	return s.backend().Consume(id, kind)
}
