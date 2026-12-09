# Property workbench

`internal/propworkbench` plans edits to note frontmatter and property definitions.
Callers supply the vault root, effective configuration, portable config path and
a `NoteSet` keyed by vault-relative path. Include the load errors alongside
the loaded notes so the preview can distinguish malformed files from missing ones.

`PlanMutation` prepares set, unset, value replacement, key rename and repair.
`PlanVaultMutation` selects notes that store the key on each replan. For a merge,
`Mutation.Sources` identifies the typed values to coalesce into one target per
affected list.
Its `Previews()` returns the changes to show for each affected note. A key rename
can also change the portable definition. A fatal blocker refuses the entire
selection. Repair skips are advisory. `PlanSchema` patches the portable
configuration, decodes it with the local overlay and projects violations over
the loaded notes. `PlanValueEdit` prepares the immediate, hash-guarded
single-note replacement or list addition.

## Preview and apply

For an applicable preview, store its normalized request and a `Revision`
containing the config generation and the plan's `FileStates()`. A schema preview
with no config change has no receipt. A `Store[T]` holds payloads in memory for
five minutes by default and keeps up to 64 outstanding receipts across kinds.
Consuming an ID spends it even when the kind check or a subsequent apply fails.

The LSP uses `ConsumeWhen` to preserve the receipt while affected editor buffers need saving.
After consuming the receipt, call `Apply` with the stored revision and a callback
that replans the stored request against a fresh snapshot and returns its
`ConfigPin`. Apply checks the file digests before replanning and verifies the
generation, blockers and affected files before commit. The caller supplies the
operation and journal command labels. The transaction pins each note write and
both tracked config layers, including a missing local overlay, through commit.
An empty plan produces no journal entry.

The web server keeps one store for properties, schema, saved views, settings,
templates, sync resolution, history restore, filing and inbox split. It owns
request parsing, CSRF and capability checks, response redaction and publication
of the refreshed vault state. [Web write classes](../web-write-classes.md)
