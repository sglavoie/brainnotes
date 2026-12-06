# Brain Notes for VS Code

A thin client for `bn lsp`, the Brain Notes language server. It activates in a
workspace whose root holds `brainnotes.toml` and gives Markdown notes:

- **Go to definition**, clickable links and **find all references** for `[[Note]]`
  and `[[Note#Heading]]`, in the body and in frontmatter, with matching links highlighted.
- **Outline** of frontmatter keys and headings, **Go to Symbol in Workspace** over every
  note title and heading, and **folding** of frontmatter, sections and fenced blocks.
- **Completion** of note titles (and titles broken links already name) after `[[`, headings
  after `[[Note#`, frontmatter property names and values (most used first), and fields and
  values inside ```` ```bn-query ```` blocks; template names under `[new.routes]` in `brainnotes.toml`.
- **Hover** previews of a linked note, of what a `![[embed]]` shows, and of a query block's matches.
- **Code lenses** with the backlink count, the closest related notes, and filing status.
- **Inlay hints** for links spelled in another case, ambiguous links and query block counts.
- **Call hierarchy** as a hub tree: who links here and where this links, Home and hubs first.
- **Problems** for broken links, missing headings, schema violations, failing query blocks,
  embeds the browser would show as a link, duplicate and near-duplicate titles, and unfiled (or orphan) notes.
- **Rename** (F2) a note, or a heading, and every link to it; renames in the file explorer
  update links too. All journaled for `bn undo`.
- **Quick fixes**: create a missing note, retarget a broken link to a close title, spell a
  title exactly, file an unfiled note under a suggested hub, add a missing required property,
  repair frontmatter, extract a selection into a new note, set an allowed value, pin the note.
- **Sidebar views**: Related (mark Useful, Later or Dismiss), Unfiled (File under hub…) and
  today's Brief.
- **Commands**: New Note from Template…, Set Property…, Extract Selection to Note…, Pin Note,
  File Under Hub….

See [docs/integrations.md](../../docs/integrations.md) for what each feature reads and writes.

## Install

`bn` must be on your `PATH` (or set `brainnotes.path`). Then, from this directory:

```sh
npm install
npx @vscode/vsce package
code --install-extension brainnotes-0.2.0.vsix
```

## Settings

| Setting | Default | Meaning |
| --- | --- | --- |
| `brainnotes.path` | `bn` | The `bn` executable. |
| `brainnotes.vault` | first workspace folder | Vault root passed as `--vault`. |

Run **Brain Notes: Restart Language Server** after installing a new `bn`.
