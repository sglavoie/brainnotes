# Brain Notes for VS Code

A thin client for `bn lsp`, the Brain Notes language server. It activates in a
workspace whose root holds `brainnotes.toml` and gives Markdown notes:

- **Go to definition** on `[[Note]]` and `[[Note#Heading]]`, in the body and in frontmatter.
- **Find all references**: every note linking to the note (or link) under the caret.
- **Completion** of note titles after `[[`, headings after `[[Note#`, frontmatter
  property names and values, and fields and values inside ```` ```bn-query ```` blocks.
- **Hover** previews of a linked note (properties, backlink count, opening lines or the
  named section) and of a query block's matches.
- **Problems** for broken links, links to a missing heading, schema violations from
  `brainnotes.toml`, and query blocks that would show an error.
- **Rename** (F2) a note from inside it or from a link to it: the same operation as
  `bn rename`, journaled for `bn undo`.
- **Quick fixes**: create the note a broken link names, and repair frontmatter with
  `bn repair`.

See [docs/integrations.md](../../docs/integrations.md) for what each feature reads and writes.

## Install

`bn` must be on your `PATH` (or set `brainnotes.path`). Then, from this directory:

```sh
npm install
npx @vscode/vsce package
code --install-extension brainnotes-0.1.0.vsix
```

## Settings

| Setting | Default | Meaning |
| --- | --- | --- |
| `brainnotes.path` | `bn` | The `bn` executable. |
| `brainnotes.vault` | first workspace folder | Vault root passed as `--vault`. |

Run **Brain Notes: Restart Language Server** after installing a new `bn`.
