# Architecture

Commands and HTTP handlers compose shared domain packages. Mutation planning
belongs in `noteops`; transactions, content history and sidecar persistence own
their respective durability guarantees. Browser controllers consume server
contracts rather than reproducing ranking, capability or configuration rules.

Start with the package you are changing. Each link contains its invariants,
important entry points and the reasons behind its boundaries. For cross-cutting
rules, read [locking](locking.md), [serving modes](serving-modes.md),
[web write classes](web-write-classes.md), [CLI shape](cli-command-shape.md) and [Home and triage](home-triage.md).

| Package | Responsibility |
| --- | --- |
| [cmd/bn/main.go](packages/cmd-bn-main-go.md) | CLI entry point |
| [cmd/bn-vault-guard](../../cmd/bn-vault-guard) | Private companion that keeps content history current while `bn` is idle; installed and versioned with `bn` |
| [cmd/bn-vault-sync](../../cmd/bn-vault-sync) | Private companion that exchanges packages with the peer while `bn` is idle; installed and versioned with `bn` |
| [internal/buildinfo](../../internal/buildinfo) | Build identifier (release tag, or Git revision with `-dirty` when uncommitted) each binary reports so mismatched `bn` and companion builds are detected |
| [internal/cli](packages/cli.md) | Command composition and output |
| [internal/config](packages/config.md) | Layered configuration, ownership and migration |
| [internal/vault](packages/vault.md) | Paths, walking, locks and file transactions |
| [internal/textnorm](../../internal/textnorm) | Unicode normalization shared by paths, titles and wikilinks |
| [internal/checkpoint](../../internal/checkpoint) | Vault-wide quiet window for consistent external copies (`bn checkpoint`) |
| [internal/frontmatter](packages/frontmatter.md) | Ordered YAML frontmatter parsing and rewriting |
| [internal/schema](../../internal/schema) | Property schema checks and repair planning (`bn lint`, `bn repair`) |
| [internal/wikilink](packages/wikilink.md) | Wikilink parsing and rewriting |
| [internal/vaultmedia](../../internal/vaultmedia) | Which vault file a media embed names (vault-relative, contained, never private), shared by the browser's media route and `bn lsp` |
| [internal/mentions](../../internal/mentions) | Unlinked mentions: plain-text occurrences of a note title outside code, links and URLs, as `bn lsp` reports them |
| [internal/mdsection](../../internal/mdsection) | ATX headings, the section a `[[Note#Heading]]` fragment names, and the embed limits, shared by embeds and `bn lsp` |
| [internal/query](packages/query.md) | Composable note predicates |
| [internal/queryexpr](packages/queryexpr.md) | Shared query expression language |
| [internal/queryblock](home-triage.md#query-blocks) | `bn-query` block parsing, planning and selection, shared by the note page and `bn lsp` |
| [internal/recall](packages/recall.md) | Explainable ranking and context packets |
| [internal/agent](packages/agent.md) | Configured argv process execution |
| [internal/template](packages/template.md) | Note template discovery, listing and rendering |
| [internal/editor](../../internal/editor) | Editor command resolution and line targeting |
| [internal/lsp](packages/lsp.md) | Language server behind `bn lsp`: editor reads over a snapshot, writes through `noteops`, `bn repair` and the cockpit state store |
| [internal/web](packages/web.md) | HTTP handlers and write boundaries |
| [internal/web/static_src](packages/web-static_src.md) | Browser controllers and entry bundles |
| [internal/web/static_src/css](packages/web-static_src-css.md) | Stylesheet source and generation |
| [internal/web/server.go](packages/web-server-go.md) | Embedded and local static serving |
| [internal/attachments](../../internal/attachments) | Private staging for uploads that precede their note |
| [internal/cockpit](packages/cockpit.md) | Daily Fixes queue and review context |
| [internal/filing](home-triage.md) | Home reachability: hubs, filed and unfiled notes, disconnected hubs, and the hub suggestions `/triage` and `bn lsp` offer |
| [internal/brief](../../internal/brief) | Daily Brief selection, state and service contracts |
| [internal/watch](watched-views.md) | Watched view review state and evaluation |
| [internal/noteops](packages/noteops.md) | Shared note mutation plans and operations |
| [internal/journal](../../internal/journal) | Undo journal entries, listing, pruning and restore (`bn history`, `bn undo`) |
| [internal/backup](../../internal/backup) | Snapshot archives and validated restore (`bn backup`, `bn restore`) |
| [internal/restorestate](../../internal/restorestate) | Durable outer intent for an in-progress restore |
| [internal/properties](packages/properties.md) | Property statistics and schema intelligence |
| [internal/propworkbench](packages/propworkbench.md) | Property mutation plans, preview receipts and journaled writes |
| [internal/pins](packages/pins.md) | Pinned-note assignment planning |
| [internal/index](packages/index.md) | Regenerable note cache |
| [internal/vaultgit](packages/vaultgit.md) | Git content history and mutation safety |
| [internal/vaultstate](packages/vaultstate.md) | Durable sidecar persistence |
| [internal/vaultsync](packages/vaultsync.md) | Synchronization protocol and enrollment |
| [internal/vaultexport](packages/vaultexport.md) | Committed-history package production |
| [internal/vaultimport](packages/vaultimport.md) | Package validation, conflict planning and application |
| [internal/vaultsyncd](packages/vaultsyncd.md) | Background synchronization and status |
| [internal/vaultrecovery](../../internal/vaultrecovery) | Human-reviewed decision after a checkpoint restore of a synchronized vault |
| [internal/audit](packages/audit.md) | Direct-write invariant checks |
| [internal/vaultfixture](packages/vaultfixture.md) | Isolated vaults, clocks and listeners for tests |
| [internal/syncthingbin](packages/syncthingbin.md) | Pinned transport binary and real transport harness |
| [internal/synctransport](../../internal/synctransport) | Real two-process transport harness between fixture vaults |
| [internal/mutationmatrix](packages/mutationmatrix.md) | End-to-end mutation safety coverage |

Contributor setup and validation live in [Development](../development.md).

`internal/threads` parses the versioned Markdown collection within a thread note
and prepares collection edits without filesystem access. The web thread controls
use the existing new-note/source-save write classes; see [Threads](../web-threads.md)
and [web write classes](web-write-classes.md#threads).
