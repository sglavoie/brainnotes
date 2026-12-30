# internal/lsp

[Back to the architecture map](../architecture.md).

`internal/lsp` is the language server `bn lsp` runs: JSON-RPC 2.0 with
Content-Length framing over stdio, hand-written rather than a dependency,
answering one request at a time in arrival order so no handler races the
document store. A reader goroutine queues messages ahead of the loop that
answers them (`transport.go`), only so that a `$/cancelRequest` reaches the
request it names while that request runs. The user-facing description is in
[docs/integrations.md](../../integrations.md#language-server-bn-lsp).

## Snapshot

Navigation, completion, ad-hoc queries and the property catalog read a
`snapshot`. It holds the notes `internal/index` loads from disk, overlays open
documents with the editor's unsaved text (`vault.NewNoteFromSource`), and
builds a `query.Graph` over that set. It is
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
- Prose completion binary-searches a sorted index of unique folded titles built lazily per snapshot. It uses the mention matcher’s Markdown exclusions and converts the original typed span to a UTF-16 edit range. The client sends `linkSuggestions` at initialization and synchronizes the Brain Notes section on configuration changes.
- Broken link targets for completion (`pendingTitles`) come from the bodies
  the index already holds in memory, once per snapshot.
- The cockpit queue (`hygiene`) is built at most once per disk load, from the
  notes as saved, and shared by every snapshot built from that load: the
  cockpit judges files and its task signatures hash them, so unsaved text has
  no say. Done and snoozed tasks are dropped through
  `cockpit.StateStore.Visible`, which reads `.bnotes/cockpit.json` without
  pruning it, so the read path still writes nothing.
- The unlinked-mention matcher (`mentionMatcher`) indexes every title that
  names one note, once per snapshot.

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
| What is an unlinked mention? | `internal/mentions`: a title (at least four runes, holding a letter, starting and ending on a letter or digit) matched ignoring case and Unicode form at word boundaries (a one-word title only in its own case, only when it holds an uppercase letter, and, when that is just its first letter, not at a sentence start, since most one-word titles are also ordinary words), outside code, wikilinks, embeds, Markdown links, bare URLs, HTML comments and ATX headings; the longest title wins an overlap. The server reports the first mention of each note the document does not already link to, at most twenty, and leaves out titles several notes share |
| Which hygiene rules apply beyond the server's own? | `cockpit.BuildQueueFromSnapshot`, the Daily Fixes queue, with its `disabled_rules` and thresholds; rules the server already words itself (broken links, schema, duplicate titles, orphans, unfiled) and the AI review prompt are left out |
| What does the dead-end exemption set, which property does a long-tail cleanup remove? | `cockpit.DeadEndProperty` and `cockpit.LongTailProperty`, which the browser's cockpit item actions also use |
| Which file does a media embed name? | `internal/vaultmedia`: the target as a vault-relative path, contained in the vault and never a private path, the resolution the browser's media route serves; the file list completion and fixes read is walked once per disk load |
| Is a frontmatter token a key or a value, and what renames it? | `bn rename-key <key> <new>` for a key, `bn replace <key> <value> <new>` for a scalar or list element, through `Options.Bn`, vault-wide like the CLI |
| What would an undo restore? | `noteops.Undo` with `DryRun`, the plan `bn undo --dry-run` prints |
| Which note does a Markdown link `[text](path)` name? | `snapshot.noteAtLinkPath`: the path relative to the linking note's folder (or the vault root for `/path`), with or without `.md`; a `#fragment` must be a heading `mdsection.Find` resolves, and the wikilink is spelled by `linkTarget` |
| What is a task, a footnote? | a list item opening `[ ]` or `[x]`; `[^label]` outside code, a definition when `[^label]:` starts its line. Both are judged in the body only, outside fenced blocks |
| Which notes does a saved view select? | `bn find --view <name> --json` through `Options.Bn`, the CLI's own view execution; the list is `bn views --json` |
| What does a synthesis write? | `noteops.PlanSynthesisNote`, the browser's planner; the receipt is a hash of the destination, the planned bytes and every requirement (source revisions, `brainnotes.toml` and `brainnotes.local.toml` pinned to their bytes or absence) |
| What does an attachment reference look like? | `attachmentLinkText`, a port of the browser's `source-attachment-link.ts`: `![name](path)` for an image, `[name](path)` otherwise, the path percent-encoded one segment at a time |
| May the vault be written at all? | `vault.GuardMutation(root)`, the storage-location guard every write runs, asked with no target; `checkpoint.Status` and `vaultsyncd.Read` for the status bar, both lock-free and writing nothing |
| What may `bn new` take? | `template.List`, the names `template.Find` resolves; completed as `[new.routes]` keys in `brainnotes.toml`, the only non-Markdown document the server answers (and only for completion) |

| What does a note look like in a Markdown preview? | `bn/preview`: links resolve as go to definition, media through `internal/vaultmedia`, block embeds through the hover's `embedWalk` (the browser's depth, page budget, size and cycle limits, one walk per page in document order), nested embeds expanded as `<div class="bn-embed">` blocks with blank lines around their text so CommonMark reads it, an embed the browser shows as a link left as `[[link]]` with its reason; query blocks through `runQueryBlock`. Embeds are keyed by `[[...]]` and listed per occurrence, since the budget can show the first and not a later one |
| Which notes are near a note? | `bn/neighbourhood`: `query.Graph` Forward and Backward, breadth first to depth two, roles from `filingRole` (the hub hierarchy's labels), at most 150 notes |

Query-value candidates are drawn from `properties.Index` rather than the web
facet counters, which are tied to `web.Server`; facet fields map to the same
frontmatter keys the counters read (`tags`, `categories`, `status`,
`type`/`kind`).

## Writes

The server delegates writes to bn's writers. The matrix drives them through
`bn lsp` from argv. The last column gives the registered case names under
`lsp/` in [the editor and CLI cases](../../../internal/mutationmatrix/matrix_lsp_test.go)
and [the vault and text cases](../../../internal/mutationmatrix/matrix_lsp_more_test.go).
A case can exercise one representative operation of a command with several variants.

| Write | Calls | Refuses when | Matrix case |
| --- | --- | --- | --- |
| `textDocument/rename` on a note or link | `noteops.RenameNote` | an open note that is the target, or mentions its title, has unsaved changes | `rename` |
| `textDocument/rename` on a heading line | `noteops.RewriteNoteTexts` (`rename-heading`): the heading line and every link whose fragment `mdsection.Find` resolves to that heading | a note it touches has unsaved changes; the note already has a heading with the new text | `rename-heading` |
| `bn.createNote` | `noteops.CreateStubFromBrokenTarget` (the browser's broken-link create) | the destination exists | `create-note` |
| `bn.repairNote` | `bn repair <note>` through `Options.Repair`, which `internal/cli` supplies to avoid an import cycle | the note has unsaved changes | `repair` |
| `bn.fileUnderHub` | `noteops.SetFrontmatter`, adding `[[Hub]]` the way `/api/filing/apply` does (a scalar becomes a two-item list) | the note has unsaved changes; the property is not a hub property or is declared non-list; the hub is the note | `file-under-hub` |
| `bn.setProperty` | `noteops.SetFrontmatter` with `NewFrontmatterMutation(key, "=", value)`, coerced by the declared type as `bn set` coerces | the note has unsaved changes | `set-property` |
| `bn.pinNote` / `bn.newNote` | `bn pin <note>` / `bn new <template> <title>` through `Options.Bn` | the note has unsaved changes (pin); what the CLI refuses | `pin`, `new-note` |
| `bn.retargetLink` | `noteops.RewriteNoteTexts` (`retarget-link`): one link's target, its heading and alias kept | the note has unsaved changes; the link is no longer where the fix saw it | `retarget-link` |
| `bn.extractNote` | `noteops.RewriteNoteTexts` (`extract-note`): the new note (exclusive create, same folder) and the source with a link or embed in place of the selection, in one transaction | the note has unsaved changes; the selection is in the frontmatter or empty; the destination exists | `extract-note` |
| `workspace/didRenameFiles`, `bn.relinkRenamed` | `noteops.RewriteNoteTexts` (`relink-renamed`): links that no longer resolve and named the moved note by its old title or path | (skips and names) notes with unsaved changes; (skips) a move into a folder the vault does not index | `relink-renamed` |
| `bn.relatedFeedback` | `recall.StateStore.SetFeedback`, as `bn related feedback`; sidecar state, not journaled | the pair is not in the vault | `related-feedback` |
| `bn.linkMention` | `noteops.RewriteNoteTexts` (`link-mention`): one mention becomes `[[Title]]`, or `[[Title\|as written]]` when the text spells it otherwise | the note has unsaved changes; the text is no longer there; the link does not name exactly one note | `link-mention` |
| `bn.cockpitTask` (`exempt_dead_end`) | `noteops.SetFrontmatter`, `dead_end: false` on the task's note, as the browser's cockpit item action | the task is gone from a queue rebuilt from disk; an affected note has unsaved changes or no longer holds the hashed revision | `cockpit-exempt-dead-end` |
| `bn.cockpitTask` (`clean_long_tail`) | `noteops.BulkUnsetFrontmatter`, the flagged property off every affected note, one journal entry | as above | `cockpit-clean-long-tail` |
| `bn.cockpitTask` (`mark_done`, `snooze`) | `cockpit.StateStore.MarkDone` / `Snooze` (tomorrow); sidecar state, not journaled | the task is gone from a queue rebuilt from disk | `cockpit-mark-done` |
| `textDocument/rename` on a frontmatter key or value | `bn rename-key` / `bn replace` through `Options.Bn`, across the vault | any open note has unsaved changes; what the CLI refuses | `rename-key`, `replace-value` |
| `bn.capture` | `bn capture <text>` through `Options.Bn` (offered on a body selection) | the inbox note is open with unsaved changes; what the CLI refuses | `capture` |
| `bn.moveNote` | `bn move <note> <folder>` through `Options.Bn`, then `bn/noteRenamed` | any open note has unsaved changes; what the CLI refuses | `move` |
| `bn.addToThread` | `noteops.RewriteNoteTexts` (`thread-add`): the thread note rewritten through `threads.Document.Add`, the browser's passage format, with the source's saved revision as provenance | the source or thread has unsaved changes; the thread does not parse; the thread is full | `add-to-thread` |
| `bn.undo` | `noteops.Undo`, unforced, for the entry `bn/undoPreview` showed; journaled itself | no entry ID; a path it restores is open with unsaved changes; a path moved on since the entry (the restore's own conflict check) | `undo` |
| `bn.today` | `bn today --print [--template]` through `Options.Bn`, then `noteCreated` | what the CLI refuses | `today` |
| `bn.unpinNote` | `bn unpin <note>` through `Options.Bn` | the note has unsaved changes | `unpin` |
| `bn.unsetProperty` | `noteops.UnsetFrontmatter`, as `bn unset` | the note has unsaved changes | `unset-property` |
| `bn.contextCreate {name, next, uri?, uris?, from?, unpin?}` | `noteops.RewriteNoteTexts` (`context-create`): creates `Contexts/<name>.md` (exclusive create) with `context_next`, its first `context_trail` entry when the step is not empty (see `bn.contextNext`), and a `context_notes` list that is empty or links the notes `uri` and `uris` name; in the same transaction removes them from the context `from` names and, with `unpin`, removes their `pinned` key (a drop on empty space moves them); answers `{uri}` | the title is not a valid note name or already names a note (a second one would make its links ambiguous); the note exists; a named note is not a vault note; a note to change has unsaved changes | `context-create` |
| `bn.contextPlace {uris, hub?, before?, pin?, from?, unpin?}` | `noteops.RewriteNoteTexts` (`context-place`), one transaction and one journal entry over every note it changes: inserts `[[Note]]` links into `hub`'s `context_notes` before the item resolving to `before` (at the end without one), dropping items already linking to them; or, with `pin`, ranks each unpinned note after the last pin as `bn pin` would (renumbering when the ranks run out); and takes the notes out of the context `from` names, and with `unpin` removes their `pinned` key. Frontmatter is edited through the note's map and bodies are kept verbatim; a note left byte-identical is not written, and a drop that changes nothing writes nothing | neither or both of `hub` and `pin`; a named note is not in the vault; placing a context note in itself; a note to change has unsaved changes or changed since planning (`conflict`) | `context-place` |
| `bn.contextOrder {hubs}` | `noteops.RewriteNoteTexts` (`context-order`): sets the `contexts` list of `Contexts/Contexts.md` to links to `hubs` in order, creating that note the first time. `bn/contexts` lists the contexts it names in that order, then the rest by title | a hub is not a vault note; the order note has unsaved changes | `context-order` |
| `bn.contextAdd` / `bn.contextRemove` / `bn.contextNext` | `noteops.SetFrontmatter` on the context note: `contextAdd` list-adds `[[Note]]` to `context_notes` (a scalar becomes a list; a note already linked is a no-op), `contextRemove` sets the list without every item that resolves to the note, `contextNext` sets `context_next` as a string, empty included (a note can be a context through that key alone, so clearing the step keeps it) and records the step in `context_trail` in the same write, so one undo restores both. `bn/contexts` lists every note carrying `context_notes` or `context_next` (archiving one ends it: `Archive` is ignored) | the context note has unsaved changes or changed since it was read (`conflict`); it or the note is not in the vault; adding a context note to itself | `context-add`, `context-remove`, `context-next` |
| `bn.nextStep {uri, text}` / `bn.completeNote {uri}` | `noteops.RewriteNoteTexts` (`next-step`, `complete-note`): sets `next`, or sets `status` to the allowed value spelled Completed or Done and removes `next` and `pinned`; either also sets a declared `[cockpit] review_date_property` to today. One write, so one undo restores it | the note has unsaved changes or changed since it was read; it is not in the vault; the step is blank; the vault allows neither finished status | `next-step`, `complete-note` |
| `bn.removeNote` | `bn remove --yes <note>` through `Options.Bn` (the code action title, and the VS Code confirmation, are the preview), then `bn/noteRemoved {uri, trashUri}` with the destination the CLI printed | the note has unsaved changes; what the CLI refuses | `remove` |
| `bn.archiveNote` | `bn archive <note>` through `Options.Bn` (the code action title, and the VS Code confirmation, are the preview), then `bn/noteRemoved {uri, trashUri}` with the `Archive/` destination the CLI printed | the note has unsaved changes; what the CLI refuses | `archive` |
| `bn.relinkNote` / `bn.relinkVault` | `bn relink [note]` through `Options.Bn`, after rerunning `bn relink --dry-run` and comparing it with the preview the action (or `bn/relinkPreview`) carried | the dry run changed (`conflict`); nothing to relink; the note (or, vault-wide, any open note) has unsaved changes | `relink-note`, `relink-vault` |
| `bn.toggleTask` | `noteops.RewriteNoteTexts` (`toggle-task`): the one state character of the task on that line | the note has unsaved changes; the line is no longer a task or is already in that state | `toggle-task` |
| `bn.convertMarkdownLink` | `noteops.RewriteNoteTexts` (`convert-markdown-link`): the `[text](path)` becomes `[[Target#Heading\|text]]` (alias dropped when it is the title) | the note has unsaved changes; the link is no longer there; it no longer names exactly one note | `convert-markdown-link` |
| `bn.writeQueryLinks` | `noteops.RewriteNoteTexts` (`query-links`): a `<!-- bn:query-links -->` … `<!-- bn:query-links:end -->` list of `[[links]]` right after the block's closing fence, replacing the list a previous run left there | the note has unsaved changes; the line no longer opens a query block; the block fails; it now matches a different number of notes than previewed (`conflict`) | `query-links` |
| `bn.addAttachment` | `attachments.Store.Stage` into `.bnotes/uploads`, then `noteops.SaveSource` with the reference inserted at the caret and the upload as an `AttachmentCommit`: one transaction, one journal entry for note and file; the staged copy is forgotten after, or discarded on failure. Answers `{relPath, reference}` | the note has unsaved changes; the caret is in the frontmatter; the file is too large or its name unusable; the note moved on since it was read (stale revision) | `add-attachment` |
| `bn.bulkApply {receipt}` | `noteops.BulkSetFrontmatter` or `BulkUnsetFrontmatter` with an LSP journal command | unsaved selected notes or configuration, expired receipt, changed note revisions or either configuration layer | `bulk-apply` |
| `bn.replaceValues {receipt}` | Reruns the scoped `bn replace --dry-run` through `Options.Bn`, compares the confirmed output, then runs the same replacement as one CLI journal entry | dirty notes in scope, invalid or expired receipt, invalidated scope or changed dry run | `replace-values` |
| `bn.propertyApply {receipt}` | `propworkbench.Apply` journals all changed notes and any renamed definition together | unsaved affected file, expired or stale receipt, changed configuration or selection, blocked plan | `property-apply` |
| `bn.schemaApply {receipt}` | `propworkbench.Apply` journals the previewed portable configuration patch | unsaved configuration, expired or stale receipt, changed configuration layers | `schema-apply` |
| `bn.saveView {name, expr, replace?, receipt?}` | `savedviews.Prepare` and `Plan.Commit`, shared with web views, journal the portable configuration | empty name or expression, invalid query, unsaved `brainnotes.toml` or stale configuration layers. A duplicate returns `duplicateView` with the diff and receipt. Confirm the diff and retry with `replace: true` and that receipt. | `save-view` |
| `bn.createSynthesis` | `noteops.ApplySynthesisNote` with the plan rebuilt from the same input, journaled under the server's command (`noteops.WithSynthesisCommand`) | no receipt; a source has unsaved changes; the receipt differs from the rebuilt plan's (`conflict`); the destination exists or a pinned file moved on at commit | `create-synthesis` |
| `bn.inboxApply {receipt}` (`promote`) | `noteops.CommitCaptureSplit` as `bn lsp capture-promote`: the entry leaves the inbox and becomes a new note (exclusive create), both files in one transaction and one journal entry, the configuration layers required unchanged at commit; answers `{uri}` and sends `bn/noteCreated` | the inbox has unsaved changes (receipt kept for the retry); reused or expired receipt; the inbox, the destination or the configuration changed since the preview (`preview_stale`, checked before replanning, so a configuration that no longer parses is stale too, and again at commit, where a revision mismatch the transaction finds is also `preview_stale`) | `inbox-promote` |
| `bn.inboxApply {receipt}` (`append`) | `noteops.CommitCaptureSplit` as `bn lsp capture-append`: the entry's lines move verbatim to the end of the target, or of its `targetHeading` section (created when absent), one transaction and one journal entry; answers `{uri}` | the inbox or target has unsaved changes (receipt kept); reused or expired receipt; the inbox, the target or the configuration changed since the preview (`preview_stale`, also when the transaction finds the mismatch at commit) | `inbox-append` |

`context_trail` is the history of a context's step: a list of
`"YYYY-MM-DD: <step>"` strings (local date), newest first, at most 10. A new
step is prepended and the oldest dropped; setting the newest entry's step
again only refreshes its date; clearing the step records nothing. Items in
any other form are kept in place (until the cap drops them) but not read.
`bn/contexts` answers, for each context, `trail` (the entries as stored, `[]`
without any) and `stepSince` (`YYYY-MM-DD`): the newest entry's date, or the
note's modification date when it has no entry.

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
A refusal over unsaved editor text carries `data.code` `unsaved` instead, with
`data.uris` naming the open documents in the client's own URI spelling
(`unsavedError`); a client saves exactly those and retries once. Every
refusal site builds it the same way, so a new write that checks
`savedNote` or `unsavedNotes` gets it for free.
A write that landed but failed its snapshot still invalidates the snapshot,
because the change is on disk.

## Protocol plumbing

- **Cancellation.** `$/cancelRequest` is handled by the reader goroutine: a
  queued request is answered `RequestCancelled` (-32800) without running, and
  the running one has its context cancelled. `workspace/diagnostic` checks the
  context between notes; query blocks already run under it. Writes
  (`workspace/executeCommand`, `textDocument/rename`, `didRenameFiles`) run
  under `context.WithoutCancel` once started: noteops makes them
  all-or-nothing, and stopping one would only lose its answer.
- **Progress.** A request whose params carry a `workDoneToken`
  (`workspace/diagnostic`, `workspace/executeCommand`) gets `$/progress`
  begin, report (at most once per percent) and end. The server creates no
  tokens of its own.
- **Following writes.** `noteCreated` and `noteRenamed` send the
  `bn/noteCreated` / `bn/noteRenamed` notification, and also
  `window/showDocument` (take focus) when the client supports it and has not
  announced `experimental.bnNoteEvents`, the flag the VS Code extension sets
  because it follows the notifications itself. Server-to-client requests
  are never awaited: `dispatch` drops their responses.
- **Lazy resolve.** Completion items for notes, headings and media carry
  `data` naming what to preview; `completionItem/resolve` adds the hover's
  preview as documentation, so a list over the whole vault builds no
  previews. For a client with `codeAction` `dataSupport` and `command` in
  `resolveSupport`, actions are listed with their command moved into `data`
  and `codeAction/resolve` restores it. Titles are still computed up front:
  they are the preview.
- **Workspace folders.** Declared with change notifications. `contextFor`
  answers nothing for a document outside the vault root, and a folder that
  neither holds nor sits inside the vault is named in a warning.
- **Disabled actions.** While `vault.GuardMutation(root)` refuses, every
  code action carries `disabled.reason` (LSP 3.16) instead of being offered
  as runnable.

## Pull diagnostics, tokens and selection

A client that announces `textDocument.diagnostic` at initialize pulls instead
of being pushed to, so no problem shows twice. `textDocument/diagnostic`
answers for an open note; `workspace/diagnostic` answers for every note, from
disk for the ones not open, which makes a vault-wide problems list. Each
report's result ID is the fingerprint of every note's content (open text
included) plus a generation that advances on every server write and
configuration reload, so a repeat pull with nothing changed is answered
`unchanged` without recomputing a note. After a write, a reload or a file
event the server sends `workspace/diagnostic/refresh` when the client
supports it; a keystroke does not, since the server declares inter-file
dependencies and the client pulls again itself.

Semantic tokens mark each link with a standard token type, so themes colour
them without configuration: `class` for a note, `namespace` for a hub or
Home, `enumMember` for a media file, with the `deprecated` modifier (struck
through) when it names nothing and `abstract` when it names several notes.

Selection ranges grow from the link under the caret to its line, each
enclosing heading section, the frontmatter or body, and the whole note.

Formatting, linked editing and `willRenameFiles` are deliberately not offered:
each works by handing the editor text edits to apply, which would bypass the
journal and locks every write here goes through.

## Client-side commands and side views

Code lenses name `brainnotes.showBacklinks`, `brainnotes.showRelated` and
`brainnotes.fileNote`, which are not in `executeCommandProvider`: each opens
an editor view, so the client implements it (`editors/vscode/extension.js`).
The `bn/related`, `bn/unfiled`, `bn/filingSuggestions`,
`bn/templates`, `bn/threads` (the idea threads), `bn/context` (the Markdown
packet `bn context` exports), `bn/search` (`bn search --json` matches),
`bn/mentions` (the notes naming one note in prose without a link), `bn/history` (recent journal entries), `bn/undoPreview` (the dry
run of `bn undo` for an entry, or why it would refuse), `bn/views`,
`bn/viewNotes`, `bn/status`, `bn/relinkPreview` and `bn/synthesisPreview`
requests read only.

`bn/todayPanel` also reads only. Its `today` is the routed URI and
existence flag, or null when the daily template is missing. A missing note on
a write-refused vault also carries the guard reason in `today.refused`. `touched` merges journal
times and file mtimes since local midnight, newest first, capped at 30 distinct notes.
`openLoops` carries the WIP notes, configured flag and limit. The optional `inbox`
contains the URI and count, including zero, when both capture settings are explicit.

`bn/tasks` also reads only. It lists every note with unchecked tasks, each task's
file line and the text after its checkbox, the note with the latest file mtime first.
A task is a body line outside fenced code that `bn.toggleTask` would tick: `-`, `*`,
`+` or numbered list items with `[ ]`. Open documents count with their unsaved text.

`bn/properties` lists configured and observed keys with note counts, observed kinds and optional definitions.
`bn/propertyDetail {key}` returns typed value buckets, their note counts and the notes in each bucket.
`bn/propertyPreview {action, key, from?, to}` previews a typed value rename, a merge of two or more
typed sources into one scalar target, or a key rename. Actions are `rename-value`, `merge-values`
and `rename-key`. The response contains per-note changes, any config diff and blockers, and a
one-use receipt for an applicable change. A merge coalesces matching list elements in place.
`bn/schemaPreview {key, definition | delete: true}` returns the portable configuration diff
and a receipt for an applicable change. Definitions use type, optional list items, required
and allowed values. Property and schema previews plan against saved files. Blockers and
no-ops carry no receipt.

`bn/bulkPreview {uris, op, key, value?}` returns the changed notes and issues a receipt only for a batch with changes.
Use `set`, `add` or `remove` with a string value, coerced as for `bn set`, or `unset` with just the key.
`bn/folderNotes {uri}` lists every indexed note URI under a vault folder, including descendants.

`bn/inbox` reads only, from saved files. It answers `{configured, uri?, heading, exists, entries}`,
each entry `{fingerprint, text, capturedAt?, line, suggestedTitle}` with `line` the zero-based
document line of its bullet. The inbox counts as configured when the trimmed path and heading are
both non-empty, defaults included (the web's rule, not Today's explicit-keys rule).
`bn/inboxPreview {mode, fingerprint, title?, folder?, target?, targetHeading?}` plans a `promote`
(new note from `title` in `folder`) or an `append` (onto the note URI `target`) with
`noteops.PlanCapturePromote` / `PlanCaptureAppend`. It returns `{notes, receipt}`: the inbox and
destination previews and a one-use receipt pinning both files and the configuration layers. When an
append creates its missing `targetHeading`, the destination preview lists that heading line before
the capture lines; the web preview omits it. A planning refusal (stale fingerprint, existing
destination, missing target) carries the noteops code in `data.code`. Apply checks the pinned files before replanning, so a destination created or a target
removed after the preview is `preview_stale`.
`bn/replacePreview {key, from, to, uris? | expr?}` returns the CLI preview text, a
`changed` flag and a one-use receipt binding the values and scope. Only omitting both scope
fields selects the whole vault. An empty URI list selects zero notes. Apply re-evaluates a query
with the same 500-match limit and skips a confirmed empty change.

Property, schema, bulk and replace receipts are one-use and belong to the issuing connection.
An unsaved-file refusal preserves the receipt for the save retry. If the retry detects a stale
plan, request a new preview.

`bn/query {expr, limit?, all?}` reads the snapshot, including unsaved edits, through the
same evaluator as `bn find -q`. It returns `{valid, error?, matches, facets}`.
Matches are `{uri, title, relPath}` in path order (`relPath` is vault-relative), with `linkTarget` when a wikilink needs a path to disambiguate the title. The default and maximum limit is 500.
Zero selects the default. `all: true` lifts that cap (a positive `limit` still applies),
so the inbox append picker can offer every note. Each facet is `{field, values: [{value, count}]}` and
counts only the returned matches. The field names are query terms such as `tag`,
`has` and `broken-links`. Link issue counts use the full graph. An invalid
expression returns `valid: false`, empty arrays and an error with the parser's
`message`, one-based rune `column` and half-open UTF-16 offsets `start` and `end`.

`bn/queryCompletions {expr, offset}` takes the full expression and the caret's
zero-based UTF-16 offset. It returns `{replace: {start, end}, items: [{label, insert}]}`.
Splice the chosen `insert` over the half-open UTF-16 range in `replace`.
The query-block completion code supplies the field names, snapshot values and
insertion text. For example, in `tag:"🌱" or tag:al and status:draft`, a caret at
18 replaces `[16, 18)`, leaving the following status term intact.

An undo client previews first and sends `bn.undo` with the previewed entry ID,
so what runs is what was shown; the restore is unforced, so a path that moved
on since the preview stops it.

`bn/brief` is the one side-view request that writes, and only Brief state:
it builds the Brief with `brief.NewRuntime` over the notes as saved on disk
(the corpus the browser ranks), chooses today's selection when none is saved,
and records the day's visit. The first selection of a day wins
(`ChooseDailySelection`): a client that composed one while another process
saved its own shows the saved one, so the browser and the editor never show
different cards. Every `.bnotes/brief.json` write holds the vault path lock
for that file from its fresh read to its replacement, and a cached read is
dropped when the file's modification time or size changes, so two processes
lose neither selections nor opens. Where the state cannot be written (File
Provider storage, a checkpoint) the cards still show with the reason in
`message`. `bn.briefOpen` and `bn.briefAnother` take a card `id` from that
answer and refuse one that is no longer in today's Brief.
