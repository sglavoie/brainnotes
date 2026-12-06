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

Query-value candidates are drawn from `properties.Index` rather than the web
facet counters, which are tied to `web.Server`; facet fields map to the same
frontmatter keys the counters read (`tags`, `categories`, `status`,
`type`/`kind`).

## Writes

The server writes nothing itself and never returns a text edit for the editor
to apply on bn's behalf: an edit the editor saves is not journaled, locked or
snapshotted. Its three writes each have a mutation-matrix row
(`internal/mutationmatrix/matrix_lsp_test.go`) driven through `bn lsp` from
argv:

| Write | Calls | Refuses when |
| --- | --- | --- |
| `textDocument/rename` | `noteops.RenameNote` | an open note that is the target, or mentions its title, has unsaved changes |
| `bn.createNote` | `noteops.CreateStubFromBrokenTarget` (the browser's broken-link create) | the destination exists |
| `bn.repairNote` | `bn repair <note>` through `Options.Repair`, which `internal/cli` supplies to avoid an import cycle | the note has unsaved changes |

The code action's title is the preview: "create note" names the file it will
create, and "repair" lists each `property: old -> new` change. Rename answers
an empty `WorkspaceEdit` and sends `bn/noteRenamed {oldUri, newUri}`; create
sends `bn/noteCreated {uri}`. A failed write's JSON-RPC error carries the
stable `noteops` code in `data.code`, the same code the browser's JSON errors
carry. A write that landed but failed its snapshot still invalidates the
snapshot, because the change is on disk.
