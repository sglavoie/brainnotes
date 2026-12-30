# Home and triage

Contract for the configurable Home note, the filing index behind `filed:` and
`hub:`, live `bn-query` blocks, and the `/triage` writers. Read it before
changing `internal/filing`, `internal/queryexpr/filing_terms.go`,
`internal/queryblock`,
`internal/web/{filing_api,inbox_split_api,triage_page,query_blocks,markdown_query_blocks}.go`,
`internal/noteops/capture_split.go` or `internal/cockpit/unfiled.go`.

## Configuration

`[home]` is portable configuration (`internal/config`, `validateHome`):

| Key | Default | Meaning |
| --- | --- | --- |
| `note` | unset | Vault-relative path of the Home note. Normalized like `capture.inbox_note`: NFC, slashes, `.md` appended. Absolute, escaping, ignored and template paths are refused, as is a path inside a `triage_exclude` folder. |
| `hub_properties` | `["categories", "area"]` | Frontmatter properties whose wikilinks name hubs, and the properties a filing write may add to. |
| `triage_exclude` | `["Archive", "Trash", "Templates", "Threads", "Contexts"]` | Folders whose notes are never triage candidates. Matched by path component, case-insensitively. |

Hub types reuse `[cockpit] hub_type_values` (a note whose `type` or `kind`
names one is a hub). There is no separate hub list.

## The filing index (`internal/filing`)

`filing.Build(notes, graph, opts)` is the one implementation; the CLI
(`bn find -q`), the Library (`/api/search`), the graph (`/api/graph.json`),
query blocks, `/triage`, the note page and the cockpit rule all read it. The
web server caches it per `derivedCacheKey` (snapshot serial and configuration
generation), so it is rebuilt only when the vault or the configuration moves.

- **Hubs** are Home, notes whose `type`/`kind` is a hub type, and notes a
  hub property names through a resolved wikilink.
- **Connected hubs** are the hubs reachable from Home through hub-to-hub
  links, in either direction (the link graph is read undirected).
- **Filed** notes are the connected hubs plus every note one link away from a
  connected hub, in either direction. A note reachable only through an
  ordinary note stays unfiled: the two-hop rule is deliberate.
- **Unfiled** is in-scope and not filed. Scope excludes `triage_exclude`
  folders, Home and the capture inbox. `filed:false` selects Unfiled, not the
  negation of `filed:true`, so an excluded note matches neither value.
- **Disconnected hubs** are hubs Home does not reach. Each reports
  `WouldFile`: how many unfiled notes linking its whole hub component from
  Home would file.

When `home.note` is unset the index is inactive (`home_disabled`); when it
names no note it is inactive (`home_missing`). An inactive index matches
nothing for either field, the CLI prints a one-line note to stderr, and
`/triage` explains which case applies. Renaming Home follows the note through
`bn mv` because config stores the path; a rename outside bn leaves
`home_missing` until the setting is changed.

## Query blocks

A fenced block whose info string is `bn-query` renders as a live list in the
note page (`markdown_query_blocks.go`, transformer priority 95, top level
only). Parsing a block, compiling its query or view and selecting its notes
live in `internal/queryblock`, which `bn lsp` also calls for its query-block
diagnostics and hover, so a block that fails or matches on the page fails or
matches the same way in the editor. The page-level limits below stay in
`internal/web`. Option lines `sort:`, `limit:`, `title:` and `view:` are read first;
every other line is the expression. A block names a query or a saved view,
never both. Limits: 50 rows by default, 200 at most, 16 blocks per page and a
2 s budget per page; past the budget a block renders its error state. Relevance
and match sorts are refused (a block has no free-text ranking context). A row
is the note's title and, when its `next` property is text, that text with
wikilinks flattened (`queryblock.NextStep`, which `bn/preview` also sends). The
header links to the same query in the Library.

Blocks never write, so read-only replicas render them. Inside an
`![[embed]]` a block renders as plain code: an embed must not run another
note's queries. `query-blocks.css` loads only on pages with a block, and always
in the editor preview.

## Writers

Both writers are previewed: preview plans the change and stores a one-use
receipt (`property_preview_store.go`, kinds `filing` and `inbox-split`)
pinned to the configuration generation and to every file's digest (a missing
file digests to ""). Apply consumes the receipt, refuses a moved file, replans,
and refuses a plan that no longer matches. Both are journaled, undoable from
History, carry `operation_id`, and have mutation-matrix rows
(`internal/mutationmatrix/matrix_triage_test.go`). Replicas refuse every route
below; hosted mode allows them, as it allows other document writes.

### File to hub

`GET /api/filing/suggestions?note=` ranks up to five connected hubs
(`filing.Suggest`, which `bn lsp`'s "file under" fix also reads): recall's
`RankSelected` score for the note against each hub, plus a vote from the hubs
around the note's ten closest related notes. Each suggestion carries its
preferred property: the hub property the vault uses most for that hub, else
`categories`.

`POST /api/filing/preview` / `POST /api/filing/apply` add `[[Hub]]` to one
hub property of one note. The link text is the hub's title when the title
resolves uniquely, otherwise its path. A scalar value becomes a two-item list,
a missing property becomes a one-item list, and a value that already resolves
to the hub is a no-op with no receipt. A property declared non-list is
refused, as are filing a note under itself and a property outside
`hub_properties`. The write reuses the property write class
(`commitPropertyPlan`, command `bn web filing-apply`) rather than
`noteops.ApplyFrontmatterMutations`, so receipts, stale checks and journaling
are shared with `/api/properties/apply`. The body is preserved verbatim.

### Inbox split

`GET /api/inbox/entries` lists top-level bullets under `[capture] heading` in
the inbox note, with indented continuation lines. Each entry has a
fingerprint: the first 8 bytes of sha256(inbox revision, index, lines), so a
fingerprint names one entry of one inbox revision.

`POST /api/inbox/preview` / `POST /api/inbox/apply` with `mode`:

- `promote` creates a note (`title`, optional `folder`; the vault root by
  default) whose frontmatter is `title` and `created` (the capture time) and
  whose body is the capture text verbatim. The create is exclusive: an
  existing destination is refused at preview, and one that appears afterwards
  is refused at commit.
- `append` carries the entry's lines verbatim to `target`, at the end or under
  `target_heading`, which is created when missing.

Both remove the entry from the inbox in the same transaction
(`noteops.CommitCaptureSplit`: `BeginOperation` over both paths, one
`FileTxn`, journal command `bn web capture-promote` or `bn web capture-append`).
Undo restores both files. A stale fingerprint is `preview_stale`.

`bn lsp` offers the same split as `bn/inbox`, `bn/inboxPreview` and
`bn.inboxApply` (journal command `bn lsp capture-promote` or
`bn lsp capture-append`); see [the lsp package](packages/lsp.md).

## Surfaces

- `/` redirects (302) to the Home note while the filing index is active, and
  renders the Brief otherwise; `/brief` always renders the Brief and is on the
  replica allowlist. The `homeHref` and `briefHref` template functions drive
  the navigation: a **Home** link (`data-nav-home`, `g h`, current on the Home
  note through `notePageData.IsHome`) appears only while Home is active, and
  the Brief link follows Brief to `/brief`. `g b` always goes to `/brief`;
  `g h` goes to `/`, which is Brief when there is no Home.
- `/triage` lists Unfiled notes (title, folder, excerpt, suggested hub chips,
  an "Other hub…" picker, the property choice, a preview diff, Apply) and the
  inbox captures ("New note", "Append to…"), plus disconnected hubs with
  their `WouldFile` counts. Linking a hub from Home is left to the user.
- A note page offers "File…" (to `/triage?note=`) only when the note is
  unfiled and `s.caps.documentWrites` holds.
- `/api/graph.json` sets `home: true` on the Home node (omitted elsewhere). The
  graph draws it as a labelled star and opens framed on Home and its
  neighbours when nothing narrows the graph; "Centre on Home" repeats that.
- The cockpit rule `unfiled_notes` (priority 55, triage-only) reports
  "N unfiled notes, M disconnected hubs" and lists each note once; a
  disconnected hub counts among the unfiled. It is off without an active Home.
