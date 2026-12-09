package noteops

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/frontmatter"
	"github.com/sglavoie/brainnotes/internal/journal"
	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/sglavoie/brainnotes/internal/wikilink"
)

// Splitting the capture inbox: one capture entry leaves Inbox.md and becomes
// a new note (promote) or is added to an existing note (append). Both files
// change in one in-vault transaction and one journal entry, so `bn undo`
// restores both. An entry is addressed by a fingerprint that includes the
// inbox revision, so a plan made against an older inbox can never remove a
// different entry. See docs/internals/home-triage.md.

// Journal operation names for the two split writes.
const (
	CapturePromoteOperation = "capture-promote"
	CaptureAppendOperation  = "capture-append"
)

// captureEntryBullet splits a capture bullet into its optional timestamp and
// its text.
var captureEntryBullet = regexp.MustCompile(`^ {0,3}[-*+][ \t]+(?:(\d{4}-\d{2}-\d{2} \d{2}:\d{2})[ \t]+)?(.*?)\s*$`)

// InboxEntry is one capture in the inbox's capture section.
type InboxEntry struct {
	// Index is the entry's position among the section's entries, from 0.
	Index int `json:"index"`
	// LineNumber is the 1-based body line of the bullet.
	LineNumber int `json:"line_number"`
	// Lines are the entry's raw body lines: the bullet and any indented
	// continuation lines under it.
	Lines []string `json:"lines"`
	// Text is the capture text without the bullet and timestamp, continuation
	// lines dedented and joined with newlines.
	Text string `json:"text"`
	// At is the capture timestamp, zero when the bullet has none.
	At time.Time `json:"at"`
	// Fingerprint identifies the entry in exactly this inbox revision.
	Fingerprint string `json:"fingerprint"`
}

// InboxListing is the inbox's capture entries and the revision they belong to.
type InboxListing struct {
	RelPath  string       `json:"rel_path"`
	Revision string       `json:"revision"`
	Exists   bool         `json:"exists"`
	Entries  []InboxEntry `json:"entries"`
}

// ListInboxEntries reads the capture section of the inbox. A missing inbox is
// an empty listing, not an error.
func ListInboxEntries(vaultRoot, inboxRel, heading string, loc *time.Location) (InboxListing, error) {
	dest, err := resolveCaptureDestination(vaultRoot, inboxRel)
	if err != nil {
		return InboxListing{}, err
	}
	listing := InboxListing{RelPath: dest.RelPath, Entries: []InboxEntry{}}
	data, err := os.ReadFile(dest.AbsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return listing, nil
		}
		return InboxListing{}, WrapError(CodeConflict, "capture: read inbox", err)
	}
	_, body, err := splitCaptureContent(data)
	if err != nil {
		return InboxListing{}, err
	}
	listing.Exists = true
	listing.Revision = vault.HashBytes(data)
	entries, err := inboxEntries(body, heading, listing.Revision, loc)
	if err != nil {
		return InboxListing{}, err
	}
	listing.Entries = entries
	return listing, nil
}

// inboxEntries scans body for the entries of the section heading anchors.
func inboxEntries(body, heading, revision string, loc *time.Location) ([]InboxEntry, error) {
	level, titleKey, err := parseCaptureHeading(heading)
	if err != nil {
		return nil, err
	}
	if loc == nil {
		loc = time.Local
	}
	b := splitCaptureBody(body)
	anchor := findCaptureAnchor(b.lines, level, titleKey)
	if anchor < 0 {
		return []InboxEntry{}, nil
	}
	end := captureSectionEnd(b.lines, anchor, level)
	entries := []InboxEntry{}
	var fence wikilink.FenceScanner
	for i := anchor + 1; i < end; i++ {
		line := b.lines[i]
		if fence.Line(line) || !captureTopLevelBullet.MatchString(line) {
			continue
		}
		block := []string{line}
		for j := i + 1; j < end && isCaptureContinuation(b.lines[j]); j++ {
			block = append(block, b.lines[j])
		}
		entry := InboxEntry{Index: len(entries), LineNumber: i + 1, Lines: block}
		entry.Text, entry.At = captureEntryText(block, loc)
		entry.Fingerprint = captureEntryFingerprint(revision, entry.Index, block)
		entries = append(entries, entry)
		i += len(block) - 1
	}
	return entries, nil
}

// isCaptureContinuation reports whether line continues the entry above it:
// indented, non-blank, and not itself a top-level bullet.
func isCaptureContinuation(line string) bool {
	trimmed := strings.TrimRight(line, "\r")
	if strings.TrimSpace(trimmed) == "" || captureTopLevelBullet.MatchString(trimmed) {
		return false
	}
	return strings.HasPrefix(trimmed, "  ") || strings.HasPrefix(trimmed, "\t")
}

func captureEntryText(block []string, loc *time.Location) (string, time.Time) {
	first := strings.TrimRight(block[0], "\r")
	var at time.Time
	text := first
	if m := captureEntryBullet.FindStringSubmatch(first); m != nil {
		text = m[2]
		if m[1] != "" {
			if parsed, err := time.ParseInLocation(captureTimestampLayout, m[1], loc); err == nil {
				at = parsed
			}
		}
	}
	lines := []string{text}
	for _, cont := range block[1:] {
		lines = append(lines, strings.TrimSpace(strings.TrimRight(cont, "\r")))
	}
	return strings.Join(lines, "\n"), at
}

func captureEntryFingerprint(revision string, index int, block []string) string {
	sum := sha256.Sum256([]byte(revision + "\x00" + strconv.Itoa(index) + "\x00" + strings.Join(block, "\n")))
	return hex.EncodeToString(sum[:8])
}

// CaptureSplitRequest names one inbox entry and where it goes. Promote uses
// Title and Folder; append uses TargetRel and TargetHeading.
type CaptureSplitRequest struct {
	InboxRel    string
	Heading     string
	Fingerprint string

	Title  string
	Folder string

	TargetRel     string
	TargetHeading string

	Location *time.Location
}

// CaptureSplitPlan is a planned split: the exact bytes for both files, each
// pinned to the revision it was planned against, and the previews that
// describe them. Preview and apply share it.
type CaptureSplitPlan struct {
	Operation string
	Entry     InboxEntry
	Inbox     CaptureSplitFile
	Target    CaptureSplitFile
}

// CaptureSplitFile is one file a split writes.
type CaptureSplitFile struct {
	Path    PathResolution
	Content []byte
	Expect  vault.FileExpectation
	// Revision is the hash the plan was made against, empty for a new file.
	Revision string
	Preview  NotePreview
	// NewHeading is the heading line an append creates, nil when none. It is
	// kept out of Preview so the web response stays unchanged.
	NewHeading *PreviewChange
}

// Previews returns the inbox preview then the target preview.
func (p *CaptureSplitPlan) Previews() []NotePreview {
	return []NotePreview{p.Inbox.Preview, p.Target.Preview}
}

// PlanCapturePromote plans moving an entry into a new note. The new note's
// body is the capture text verbatim; its frontmatter carries the title and,
// when the bullet had one, the capture time as created.
func PlanCapturePromote(vaultRoot string, req CaptureSplitRequest, fmCfg *config.FrontmatterConfig) (*CaptureSplitPlan, error) {
	plan, err := planInboxRemoval(vaultRoot, req, fmCfg)
	if err != nil {
		return nil, err
	}
	src, err := NewNoteSource(req.Title, req.Folder)
	if err != nil {
		return nil, err
	}
	target, err := resolveCaptureDestination(vaultRoot, src.RelPath)
	if err != nil {
		return nil, err
	}
	if target.RelPath == plan.Inbox.Path.RelPath {
		return nil, Errorf(CodeInvalidRequest, "capture: the new note cannot be the inbox")
	}
	if _, err := os.Lstat(target.AbsPath); err == nil {
		return nil, Errorf(CodeConflict, "capture: %s already exists; choose another title", target.RelPath)
	} else if !os.IsNotExist(err) {
		return nil, WrapError(CodeConflict, "capture: check new note", err)
	}
	content, err := promotedNoteContent(strings.TrimSuffix(path.Base(target.RelPath), ".md"), plan.Entry, fmCfg)
	if err != nil {
		return nil, err
	}
	plan.Operation = CapturePromoteOperation
	plan.Target = CaptureSplitFile{
		Path:    target,
		Content: content,
		Expect:  vault.ExpectMissing(),
		Preview: NotePreview{RelPath: target.RelPath, Changes: []PreviewChange{
			{Kind: PreviewPath, Old: AbsentText(), New: PresentText(target.RelPath)},
			{Kind: PreviewBody, Line: 1, Old: AbsentText(), New: PresentText(plan.Entry.Text)},
		}},
	}
	return plan, nil
}

func promotedNoteContent(title string, entry InboxEntry, fmCfg *config.FrontmatterConfig) ([]byte, error) {
	doc := frontmatter.Document{Front: frontmatter.NewMap(), Body: entry.Text + "\n"}
	doc.Front.Set("title", title)
	if !entry.At.IsZero() {
		doc.Front.Set("created", entry.At.Format(captureTimestampLayout))
	}
	out, err := frontmatter.Marshal(doc, fmCfg)
	if err != nil {
		return nil, WrapError(CodeInternal, "capture: render new note", err)
	}
	return out, nil
}

// PlanCaptureAppend plans moving an entry to the end of an existing note, or
// to the end of the section under TargetHeading (created when absent). The
// entry's lines are carried over verbatim, timestamp included.
func PlanCaptureAppend(vaultRoot string, req CaptureSplitRequest, fmCfg *config.FrontmatterConfig) (*CaptureSplitPlan, error) {
	plan, err := planInboxRemoval(vaultRoot, req, fmCfg)
	if err != nil {
		return nil, err
	}
	target, err := resolveCaptureDestination(vaultRoot, strings.TrimSpace(req.TargetRel))
	if err != nil {
		return nil, err
	}
	if target.RelPath == plan.Inbox.Path.RelPath {
		return nil, Errorf(CodeInvalidRequest, "capture: an entry cannot be appended to the inbox itself")
	}
	data, err := os.ReadFile(target.AbsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, Errorf(CodeNotFound, "capture: %s is not in the vault", target.RelPath)
		}
		return nil, WrapError(CodeConflict, "capture: read target note", err)
	}
	prefix, body, err := splitCaptureContent(data)
	if err != nil {
		return nil, err
	}
	heading := strings.TrimSpace(req.TargetHeading)
	next, line, created, err := appendCaptureBlock(body, heading, plan.Entry.Lines)
	if err != nil {
		return nil, err
	}
	revision := vault.HashBytes(data)
	plan.Operation = CaptureAppendOperation
	plan.Target = CaptureSplitFile{
		Path:     target,
		Content:  []byte(prefix + next),
		Expect:   vault.ExpectHash(revision),
		Revision: revision,
		Preview: NotePreview{RelPath: target.RelPath, Changes: []PreviewChange{
			{Kind: PreviewBody, Line: line, Old: AbsentText(), New: PresentText(strings.Join(plan.Entry.Lines, "\n"))},
		}},
	}
	if created {
		plan.Target.NewHeading = &PreviewChange{Kind: PreviewBody, Line: line - 1, Old: AbsentText(), New: PresentText(heading)}
	}
	return plan, nil
}

// appendCaptureBlock adds block to body: at the end, or at the end of the
// section heading anchors (appended with the heading when absent). It returns
// the new body, the 1-based line the block starts on and whether the heading
// was added on the line before it. Existing lines are never rewritten.
func appendCaptureBlock(body, heading string, block []string) (string, int, bool, error) {
	b := splitCaptureBody(body)
	terminated := make([]string, len(block))
	for i, line := range block {
		terminated[i] = b.terminate(strings.TrimRight(line, "\r"))
	}
	if heading != "" {
		insert, found, err := captureSectionInsertPoint(b.lines, heading)
		if err != nil {
			return "", 0, false, err
		}
		if found {
			next := make([]string, 0, len(b.lines)+len(block))
			next = append(next, b.lines[:insert]...)
			next = append(next, terminated...)
			next = append(next, b.lines[insert:]...)
			b.lines = next
			return b.render(), insert + 1, false, nil
		}
	}
	next, line := appendCaptureAtEnd(b, heading, terminated)
	return next, line, heading != "", nil
}

// captureSectionInsertPoint is the line index just past the last non-blank
// line of heading's section, and whether the section exists.
func captureSectionInsertPoint(lines []string, heading string) (int, bool, error) {
	level, titleKey, err := parseCaptureHeading(heading)
	if err != nil {
		return 0, false, err
	}
	anchor := findCaptureAnchor(lines, level, titleKey)
	if anchor < 0 {
		return 0, false, nil
	}
	insert := captureSectionEnd(lines, anchor, level)
	for insert > anchor+1 && captureLineIsBlank(lines[insert-1]) {
		insert--
	}
	return insert, true, nil
}

// appendCaptureAtEnd appends the block at the end of the body, under a new
// heading when one is named.
func appendCaptureAtEnd(b captureBody, heading string, terminated []string) (string, int) {
	next := append([]string(nil), b.lines...)
	if len(next) > 0 && !captureLineIsBlank(next[len(next)-1]) && !captureTopLevelBullet.MatchString(next[len(next)-1]) {
		next = append(next, b.terminate(""))
	}
	if heading != "" {
		if len(next) > 0 && !captureLineIsBlank(next[len(next)-1]) {
			next = append(next, b.terminate(""))
		}
		next = append(next, b.terminate(heading))
	}
	start := len(next) + 1
	next = append(next, terminated...)
	b.lines = next
	b.trailingNewline = true
	return b.render(), start
}

// planInboxRemoval finds the entry by fingerprint in the current inbox and
// plans the inbox without it.
func planInboxRemoval(vaultRoot string, req CaptureSplitRequest, _ *config.FrontmatterConfig) (*CaptureSplitPlan, error) {
	inbox, err := resolveCaptureDestination(vaultRoot, req.InboxRel)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(inbox.AbsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, Errorf(CodePreviewStale, "capture: the inbox %s no longer exists", inbox.RelPath)
		}
		return nil, WrapError(CodeConflict, "capture: read inbox", err)
	}
	prefix, body, err := splitCaptureContent(data)
	if err != nil {
		return nil, err
	}
	revision := vault.HashBytes(data)
	entries, err := inboxEntries(body, req.Heading, revision, req.Location)
	if err != nil {
		return nil, err
	}
	var entry *InboxEntry
	for i := range entries {
		if entries[i].Fingerprint == strings.TrimSpace(req.Fingerprint) {
			entry = &entries[i]
			break
		}
	}
	if entry == nil {
		return nil, Errorf(CodePreviewStale, "capture: the inbox changed; reload it and choose the entry again")
	}
	b := splitCaptureBody(body)
	start := entry.LineNumber - 1
	next := make([]string, 0, len(b.lines))
	next = append(next, b.lines[:start]...)
	next = append(next, b.lines[start+len(entry.Lines):]...)
	b.lines = next
	return &CaptureSplitPlan{
		Entry: *entry,
		Inbox: CaptureSplitFile{
			Path:     inbox,
			Content:  []byte(prefix + b.render()),
			Expect:   vault.ExpectHash(revision),
			Revision: revision,
			Preview: NotePreview{RelPath: inbox.RelPath, Changes: []PreviewChange{
				{Kind: PreviewBody, Line: entry.LineNumber, Old: PresentText(strings.Join(entry.Lines, "\n")), New: AbsentText()},
			}},
		},
	}, nil
}

// CommitCaptureSplit writes both files in one transaction under one journal
// entry. Either file having moved since the plan is a conflict and nothing is
// written.
func CommitCaptureSplit(vaultRoot string, plan *CaptureSplitPlan, opts ...CaptureOption) (*journal.Entry, error) {
	if plan == nil {
		return nil, Errorf(CodeInternal, "capture: nil split plan")
	}
	cfg := captureOptions{command: "bn " + plan.Operation}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	// The operation begins before anything is staged, so the storage-location
	// and Git safety refusals come ahead of the first artifact.
	j, err := BeginOperationContext(contextOrBackground(cfg.ctx), vaultRoot, plan.Operation, cfg.command,
		[]string{plan.Inbox.Path.AbsPath, plan.Target.Path.AbsPath}, cfg.journalOptions...)
	if err != nil {
		return nil, err
	}
	defer j.Release()
	txn, err := vault.NewFileTxn(vaultRoot)
	if err != nil {
		return nil, WrapError(CodeInternal, "capture: open transaction", err)
	}
	if err := stageCaptureSplit(txn, plan, cfg.requires); err != nil {
		return nil, err
	}
	if err := txn.Commit(j); err != nil {
		return nil, ClassifyTxnError("capture: split inbox entry", err)
	}
	return j.Finalize()
}

// stageCaptureSplit stages both writes, each pinned to its planned revision,
// and the read-only requirements.
func stageCaptureSplit(txn *vault.FileTxn, plan *CaptureSplitPlan, requires []captureRequire) error {
	if err := txn.Write(plan.Inbox.Path.AbsPath, plan.Inbox.Content, 0, plan.Inbox.Expect); err != nil {
		return ClassifyTxnError("capture: plan inbox write", err)
	}
	if err := txn.Write(plan.Target.Path.AbsPath, plan.Target.Content, 0, plan.Target.Expect); err != nil {
		return ClassifyTxnError("capture: plan target write", err)
	}
	for _, req := range requires {
		if err := txn.Require(req.path, req.expect); err != nil {
			return ClassifyTxnError("capture: pin "+req.path, err)
		}
	}
	return nil
}

// SuggestCaptureTitle proposes a note title from capture text: its first line,
// without characters a title may not hold, cut at a word boundary.
func SuggestCaptureTitle(text string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	var b strings.Builder
	for _, r := range first {
		switch {
		case strings.ContainsRune(`[]#^|/\:*?"<>`, r):
			b.WriteRune(' ')
		case r < 0x20 || r == 0x7f:
		default:
			b.WriteRune(r)
		}
	}
	words := strings.Fields(b.String())
	title := ""
	for _, w := range words {
		candidate := strings.TrimSpace(title + " " + w)
		if len([]rune(candidate)) > 60 {
			break
		}
		title = candidate
	}
	if title == "" && len(words) > 0 {
		title = string([]rune(words[0])[:min(60, len([]rune(words[0])))])
	}
	title = strings.TrimLeft(title, ".")
	return strings.TrimSpace(title)
}
