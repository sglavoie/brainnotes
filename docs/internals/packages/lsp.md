# internal/lsp

[Back to the architecture map](../architecture.md).

`internal/lsp` is the language server `bn lsp` runs: JSON-RPC 2.0 with
Content-Length framing over stdio, hand-written rather than a dependency,
answering one request at a time in arrival order so no handler races the
document store. The user-facing description is in
[docs/integrations.md](../../integrations.md#language-server-bn-lsp).

## Snapshot

Every read works from a `snapshot`: the notes `internal/index` loads from disk,
with each open document replaced by the editor's unsaved text
(`vault.NewNoteFromSource`), and the `query.Graph` built over that set. It is
rebuilt when an open document changes, after `didSave` or
`didChangeWatchedFiles`, after any write the server makes, and at most every
`snapshotTTL` (2 s) otherwise, so a write the editor cannot see still shows up.
An open document whose YAML does not parse keeps its disk revision in the
graph; its own diagnostics still come from the editor's text.

- The index is opened `WithMemoryOnly`. The server is long-running, so a warm
  start buys little, and the read path then writes nothing under `.bnotes/`,
  which is what lets the mutation matrix's refused-location check pass for the
  `lsp/*` rows.
- Paths are canonicalized onto the vault walk's spelling (`workspace.canonical`):
  the vault root is symlink-resolved when opened, and an editor that opened the
  folder through the link names its files differently.
- A `brainnotes.toml` (or `.bnotes/*.toml`) change reloads the configuration
  through `Options.ReloadConfig`. A configuration that fails to load keeps the
  last good one and warns.
- The related-notes ranker (`recall.ExtractCorpus` + `recall.BuildRanker`) is
  built from the notes as saved, not the snapshot: building it reads every
  note, and a snapshot is rebuilt on each keystroke. The workspace keeps it
  (`workspace.recall`) until the disk fingerprint (every note's path and
  content hash) changes, the configuration reloads, or the server records
  related feedback. It reads the recall sidecar read-only for dismissed and
  snoozed pairs, and ranks without it when the sidecar does not validate.
  The related lens, `bn/related` and the filing suggestions all read it.
- Broken link targets for completion (`pendingTitles`) come from the bodies
  the index already holds in memory, once per snapshot.

## Positions

LSP positions count UTF-16 code units. Every range goes through `lineIndex`;
`TestLineIndexCountsUTF16` pins the conversion with accented, BMP-symbol and
astral characters. A note's layout (`noteLayout`) is found from the delimiter
lines alone, mirroring `frontmatter.Parse`, so a note with broken YAML still
has a body to find links in. Frontmatter links are parsed line by line with
leading indentation stripped, so a nested YAML list item is never read as an
indented code block; body links come from `wikilink.Parse` over the whole body,
so fences mask exactly as they do for the graph.

## Shared meaning

Nothing here re-decides what something means:

| Question | Answered by |
| --- | --- |
| Which note does a link name? | `query.Graph.ResolveLink`, the graph's own resolution |
| Which heading does `#fragment` name? | `internal/mdsection`, also used by `![[Note#Heading]]` embeds |
| Is a link broken? | the same media exemption as `bn find --broken-links` |
| Does the frontmatter violate the schema? | `schema.ValidateNote`, as `bn lint`; repairability from `schema.PlanRepairs` |
| Does a query block fail, and what does it match? | `internal/queryblock`, as the note page |
| What follows `field:` in a query? | `queryexpr.CompletionAt` and `queryexpr.Atom` spelling, as the query bar |
| Which hubs suit an unfiled note? | `filing.Suggest`, the ranking `/triage` shows (moved out of `internal/web` so both read it) |
| Is a note Home, a hub, filed or unfiled? | `filing.Index`, as query blocks and `/triage` |
| Is a note an orphan (vault without Home)? | `query.Orphan`, as `bn find --orphan` |
| When does an embed show as a link? | the `mdsection.Embed*` limits the browser renders with; a block embed is a non-media `![[...]]` on a line holding only embeds, cycles are found along the chain of notes being expanded |
| Which notes are related? | `recall.Ranker.Rank` in balanced mode, as `bn related` |
| Do two titles collide? | `query.Graph.ResolveTarget` for a shared title; `textnorm.EditDistance` over folded titles for a near one |
| What may `bn new` take? | `template.List`, the names `template.Find` resolves; completed as `[new.routes]` keys in `brainnotes.toml`, the only non-Markdown document the server answers (and only for completion) |

Query-value candidates are drawn from `properties.Index` rather than the web
facet counters, which are tied to `web.Server`; facet fields map to the same
frontmatter keys the counters read (`tags`, `categories`, `status`,
`type`/`kind`).

## Writes

The server writes nothing itself and never returns a text edit for the editor
to apply on bn's behalf: an edit the editor saves is not journaled, locked or
snapshotted. Every write has a mutation-matrix row
(`internal/mutationmatrix/matrix_lsp_test.go`) driven through `bn lsp` from
argv:

| Write | Calls | Refuses when |
| --- | --- | --- |
| `textDocument/rename` on a note or link | `noteops.RenameNote` | an open note that is the target, or mentions its title, has unsaved changes |
| `textDocument/rename` on a heading line | `noteops.RewriteNoteTexts` (`rename-heading`): the heading line and every link whose fragment `mdsection.Find` resolves to that heading | a note it touches has unsaved changes; the note already has a heading with the new text |
| `bn.createNote` | `noteops.CreateStubFromBrokenTarget` (the browser's broken-link create) | the destination exists |
| `bn.repairNote` | `bn repair <note>` through `Options.Repair`, which `internal/cli` supplies to avoid an import cycle | the note has unsaved changes |
| `bn.fileUnderHub` | `noteops.SetFrontmatter`, adding `[[Hub]]` the way `/api/filing/apply` does (a scalar becomes a two-item list) | the note has unsaved changes; the property is not a hub property or is declared non-list; the hub is the note |
| `bn.setProperty` | `noteops.SetFrontmatter` with `NewFrontmatterMutation(key, "=", value)`, coerced by the declared type as `bn set` coerces | the note has unsaved changes |
| `bn.pinNote` / `bn.newNote` | `bn pin <note>` / `bn new <template> <title>` through `Options.Bn` | the note has unsaved changes (pin); what the CLI refuses |
| `bn.retargetLink` | `noteops.RewriteNoteTexts` (`retarget-link`): one link's target, its heading and alias kept | the note has unsaved changes; the link is no longer where the fix saw it |
| `bn.extractNote` | `noteops.RewriteNoteTexts` (`extract-note`): the new note (exclusive create, same folder) and the source with a link or embed in place of the selection, in one transaction | the note has unsaved changes; the selection is in the frontmatter or empty; the destination exists |
| `workspace/didRenameFiles`, `bn.relinkRenamed` | `noteops.RewriteNoteTexts` (`relink-renamed`): links that no longer resolve and named the moved note by its old title or path | (skips and names) notes with unsaved changes; (skips) a move into a folder the vault does not index |
| `bn.relatedFeedback` | `recall.StateStore.SetFeedback`, as `bn related feedback`; sidecar state, not journaled | the pair is not in the vault |

`noteops.RewriteNoteTexts` is the shared writer for span edits: callers
replace spans of a note's saved text (so every other byte, frontmatter
included, stays verbatim) and pass whole files, each pinned to the content
hash it was planned against or required absent; one `BeginOperation`, one
`FileTxn`, one journal entry. A planned file whose frontmatter would no longer
parse is refused before the transaction.

An explorer rename arrives after the editor moved the file, so the move is
not bn's: the relink is journaled and `bn undo` restores the links, not the
name. Renamed folders arrive as one entry and are expanded to their notes.

The code action's title is the preview: "create note" names the file it will
create, "repair" lists each `property: old -> new` change, and every other
action names the link, value, rank or destination it writes. `context.only`
filters actions by kind. Rename answers an empty `WorkspaceEdit` and sends
`bn/noteRenamed {oldUri, newUri}`; create, extract and new send
`bn/noteCreated {uri}`. A failed write's JSON-RPC error carries the stable
`noteops` code in `data.code`, the same code the browser's JSON errors carry.
A write that landed but failed its snapshot still invalidates the snapshot,
because the change is on disk.

## Client-side commands and side views

Code lenses name `brainnotes.showBacklinks`, `brainnotes.showRelated` and
`brainnotes.fileNote`, which are not in `executeCommandProvider`: each opens
an editor view, so the client implements it (`editors/vscode/extension.js`).
The `bn/related`, `bn/unfiled`, `bn/brief`, `bn/filingSuggestions` and
`bn/templates` requests read only. `bn/brief` reads today's saved selection
from `.bnotes/brief.json` and never chooses one, because choosing records
state.
