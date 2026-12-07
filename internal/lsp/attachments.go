package lsp

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/sglavoie/brainnotes/internal/attachments"
	"github.com/sglavoie/brainnotes/internal/noteops"
)

// commandAddAttachment files a file into the vault beside a note and puts a
// reference to it at the caret, the browser's attachment upload. The bytes
// are staged in .bnotes/uploads (internal/attachments) and committed in the
// note's own save (noteops.SaveSource): one transaction and one journal
// entry hold the note and the file, so `bn undo` takes back both.
const commandAddAttachment = "bn.addAttachment"

type addAttachmentArgs struct {
	URI      string   `json:"uri"`
	Position Position `json:"position"`
	Filename string   `json:"filename"`
	// Data is the file's bytes, base64 encoded.
	Data string `json:"data"`
}

// attachmentResult tells the client where the file went and what was
// written into the note.
type attachmentResult struct {
	RelPath   string `json:"relPath"`
	Reference string `json:"reference"`
}

func (s *Server) runAddAttachment(_ context.Context, args []json.RawMessage) (any, error) {
	a, err := objectArg[addAttachmentArgs](args)
	if err != nil {
		return nil, err
	}
	data, err := base64.StdEncoding.DecodeString(a.Data)
	if err != nil {
		return nil, errorf(codeInvalidParams, "data: want base64: %v", err)
	}
	note, err := s.savedNote(a.URI)
	if err != nil {
		return nil, err
	}
	offset := newLineIndex(note.text).offset(a.Position)
	if offset < noteLayout(note.text).bodyStart {
		return nil, errorf(codeRequestFailed, "put the caret in the body, not the frontmatter")
	}
	up, err := s.stageAttachment(a.Filename, data)
	if err != nil {
		return nil, err
	}
	return s.saveWithAttachment(note, offset, up)
}

// stagedUpload is one attachment staged in .bnotes/uploads, with the store
// and draft owner that can release it.
type stagedUpload struct {
	store  *attachments.Store
	owner  string
	staged attachments.Staged
}

func (s *Server) stageAttachment(filename string, data []byte) (stagedUpload, error) {
	cfg := s.ws.cfg
	store, err := attachments.NewStore(s.ws.root(), cfg.Attachments.Dir, cfg.Attachments.MaxFileBytes)
	if err != nil {
		return stagedUpload{}, writeFailure(err)
	}
	owner, err := draftOwner()
	if err != nil {
		return stagedUpload{}, err
	}
	staged, err := store.Stage(attachments.StageRequest{Owner: owner, Filename: filename}, bytes.NewReader(data), time.Time{})
	if err != nil {
		return stagedUpload{}, attachmentFailure(err)
	}
	return stagedUpload{store: store, owner: owner, staged: staged}, nil
}

// saveWithAttachment saves the note with the reference inserted at offset
// and the staged file committed in the same transaction.
func (s *Server) saveWithAttachment(note savedNote, offset int, up stagedUpload) (any, error) {
	staged := up.staged
	reference := attachmentLinkText(staged.RelPath)
	result, err := noteops.SaveSource(s.ws.root(), s.ws.cfg, noteops.SaveSourceRequest{
		RelPath:      note.rel,
		Content:      note.text[:offset] + reference + note.text[offset:],
		BaseRevision: note.revision,
		Attachments: []noteops.AttachmentCommit{{
			UploadID: staged.ID, RelPath: staged.RelPath, SourcePath: staged.BlobPath,
			Size: staged.Size, Digest: staged.SHA256,
		}},
	}, noteops.WithSourceCommand(s.command("attach %q to %q", staged.RelPath, note.rel)))
	s.afterWrite()
	if err != nil && result == nil {
		_ = up.store.Discard(up.owner, staged.ID)
		return nil, writeFailure(err)
	}
	// A save whose snapshot failed still committed the file: forget the
	// staged copy, then report the error.
	up.store.Forget([]attachments.Staged{staged})
	if err != nil {
		return nil, writeFailure(err)
	}
	return attachmentResult{RelPath: staged.RelPath, Reference: reference}, nil
}

// draftOwner is a fresh staging owner: each attachment is its own draft.
func draftOwner() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", errorf(codeInternalError, "draft owner: %v", err)
	}
	return "lsp-" + hex.EncodeToString(b[:]), nil
}

func attachmentFailure(err error) error {
	code := noteops.CodeInvalidRequest
	switch {
	case errors.Is(err, attachments.ErrTooLarge):
		return writeFailure(noteops.WrapError(code, "attachment: the file is larger than [attachments].max_file_bytes allows", err))
	case errors.Is(err, attachments.ErrInvalidFilename):
		return writeFailure(noteops.WrapError(code, "attachment: unusable file name", err))
	}
	return writeFailure(err)
}

// imageExtensions are rendered inline rather than linked, as in the browser
// (source-attachment-link.ts).
var imageExtensions = map[string]bool{
	"png": true, "jpg": true, "jpeg": true, "gif": true, "webp": true, "avif": true, "svg": true, "bmp": true, "ico": true,
}

// attachmentLinkText is the reference the browser inserts for a committed
// attachment: an image embed or a link, labelled with the committed file
// name, its destination percent-encoded one path component at a time.
func attachmentLinkText(relPath string) string {
	filename := path.Base(relPath)
	parts := strings.Split(relPath, "/")
	for i, p := range parts {
		parts[i] = encodeComponent(p)
	}
	label := strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`).Replace(filename)
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(filename), "."))
	if imageExtensions[ext] {
		return fmt.Sprintf("![%s](%s)", label, strings.Join(parts, "/"))
	}
	return fmt.Sprintf("[%s](%s)", label, strings.Join(parts, "/"))
}

// encodeComponent matches JavaScript's encodeURIComponent followed by the
// browser's escape of ! ' ( ) *, which Markdown destinations need.
func encodeComponent(s string) string {
	// QueryEscape keeps the same unreserved set (letters, digits, - _ . ~)
	// and escapes ! ' ( ) * too; only its + for a space differs.
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}
