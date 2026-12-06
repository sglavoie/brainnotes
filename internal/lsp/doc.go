// Package lsp is the language server behind `bn lsp`: it answers an editor's
// Language Server Protocol requests over stdio from the same packages the CLI
// and the browser use, so a link that resolves, a heading that matches, a
// frontmatter value that violates the schema and a query block that fails all
// mean the same thing in the editor as they do at the terminal and on the page.
//
// # Reads
//
// Every read feature works from a snapshot: the vault's notes as
// internal/index loads them from disk, with each note the editor has open
// replaced by the editor's unsaved text. The snapshot is rebuilt when an open
// document changes, when the editor reports a watched file changed, and at
// most every snapshotTTL otherwise, so a write made by another process
// (the CLI, Syncthing, the browser) shows up without a restart.
//
// # Writes
//
// The server writes nothing itself. Its three mutations call the writers the
// CLI calls, and so inherit their guard, journal, lock and Git snapshot:
//
//   - rename runs noteops.RenameNote, and refuses while any note the rename
//     would rewrite has unsaved changes in the editor, since those changes
//     would conflict with the rewritten file on disk;
//   - "create note" on a broken link runs noteops.CreateStubFromBrokenTarget;
//   - "repair frontmatter" runs `bn repair <note>` through Options.Repair,
//     which the CLI supplies so this package does not import it.
//
// A text edit is never returned for the editor to apply on bn's behalf: an
// edit the editor saves is not journaled, not locked and not snapshotted.
// See docs/integrations.md for the editor-facing description.
package lsp
