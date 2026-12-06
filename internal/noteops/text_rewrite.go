package noteops

import (
	"context"
	"path/filepath"
	"sort"

	"github.com/sglavoie/brainnotes/internal/journal"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// TextRewrite is one whole-file write planned against the exact bytes its
// caller read. A caller edits spans of that text (a link, a heading line) and
// leaves every other byte alone, so a body and its frontmatter stay verbatim
// apart from the span it meant to change.
type TextRewrite struct {
	// RelPath is the vault-relative note path.
	RelPath string
	// Content is the file's new text.
	Content []byte
	// Revision is the content hash the edit was planned against. Empty means
	// the file is created and must not exist yet.
	Revision string
}

type textRewriteOptions struct {
	command        string
	ctx            context.Context
	journalOptions []journal.RecorderOption
}

// TextRewriteOption customizes RewriteNoteTexts.
type TextRewriteOption func(*textRewriteOptions)

// WithTextRewriteCommand sets the command stored in the undo journal entry.
func WithTextRewriteCommand(command string) TextRewriteOption {
	return func(o *textRewriteOptions) { o.command = command }
}

// WithTextRewriteContext bounds the Git safety preflight.
func WithTextRewriteContext(ctx context.Context) TextRewriteOption {
	return func(o *textRewriteOptions) { o.ctx = ctx }
}

// WithTextRewriteJournalOptions forwards recorder options, for tests.
func WithTextRewriteJournalOptions(opts ...journal.RecorderOption) TextRewriteOption {
	return func(o *textRewriteOptions) { o.journalOptions = append(o.journalOptions, opts...) }
}

// RewriteNoteTexts writes every planned file in one transaction under one
// journal entry and one Git snapshot: all of them land or none do, and one
// `bn undo` takes all of them back. Each existing file must still hold the
// revision it was planned against and each created file must still be
// absent, so an edit made since planning is a conflict, never an overwrite.
func RewriteNoteTexts(vaultRoot, operation string, writes []TextRewrite, opts ...TextRewriteOption) (*journal.Entry, error) {
	o := newTextRewriteOptions(operation, opts)
	if len(writes) == 0 {
		return nil, Errorf(CodeInvalidRequest, "%s: nothing to write", operation)
	}
	resolved, err := resolveTextRewrites(vaultRoot, operation, writes)
	if err != nil {
		return nil, err
	}
	targets := make([]string, 0, len(resolved))
	for _, r := range resolved {
		targets = append(targets, r.path.AbsPath)
	}
	j, err := BeginOperationContext(contextOrBackground(o.ctx), vaultRoot, operation, o.command, targets, o.journalOptions...)
	if err != nil {
		return nil, err
	}
	defer j.Release()
	if err := commitTextRewrites(j, vaultRoot, operation, resolved); err != nil {
		return nil, err
	}
	return j.Finalize()
}

func newTextRewriteOptions(operation string, opts []TextRewriteOption) textRewriteOptions {
	o := textRewriteOptions{command: "bn " + operation}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o
}

// commitTextRewrites stages every write, each under its expectation, and
// commits them as one transaction.
func commitTextRewrites(j *Journal, vaultRoot, operation string, resolved []resolvedTextRewrite) error {
	txn, err := vault.NewFileTxn(vaultRoot)
	if err != nil {
		return WrapError(CodeInternal, operation+": open transaction", err)
	}
	for _, r := range resolved {
		if err := txn.Write(r.path.AbsPath, r.write.Content, 0, r.expect); err != nil {
			return ClassifyTxnError(operation+": plan "+r.write.RelPath, err)
		}
	}
	if err := txn.Commit(j); err != nil {
		return ClassifyTxnError(operation, err)
	}
	return nil
}

type resolvedTextRewrite struct {
	write  TextRewrite
	path   PathResolution
	expect vault.FileExpectation
}

// resolveTextRewrites checks every path against the vault root, refuses a
// duplicate or a content that does not parse, and orders the writes by path
// so two operations over the same files take them in the same order.
func resolveTextRewrites(vaultRoot, operation string, writes []TextRewrite) ([]resolvedTextRewrite, error) {
	out := make([]resolvedTextRewrite, 0, len(writes))
	seen := make(map[string]bool, len(writes))
	for _, w := range writes {
		path, err := PathForRel(vaultRoot, w.RelPath)
		if err != nil {
			return nil, err
		}
		if seen[path.AbsPath] {
			return nil, Errorf(CodeInvalidRequest, "%s: %s is written twice", operation, w.RelPath)
		}
		seen[path.AbsPath] = true
		if !isMarkdownPath(path.AbsPath) {
			return nil, Errorf(CodeInvalidRequest, "%s: %s is not a Markdown note", operation, w.RelPath)
		}
		if err := ValidateSource(string(w.Content)); err != nil {
			return nil, WrapError(CodeInvalidRequest, operation+": "+w.RelPath, err)
		}
		expect := vault.ExpectMissing()
		if w.Revision != "" {
			expect = vault.ExpectHash(w.Revision)
		}
		out = append(out, resolvedTextRewrite{write: w, path: path, expect: expect})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path.AbsPath < out[j].path.AbsPath })
	return out, nil
}

func isMarkdownPath(path string) bool {
	ext := filepath.Ext(path)
	return ext == ".md" || ext == ".markdown"
}
