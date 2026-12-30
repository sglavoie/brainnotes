# Shell and editor integration

## Shell completion

Cobra ships completion scripts for free:

```sh
bn completion bash   > /etc/bash_completion.d/bn
bn completion zsh    > "${fpath[1]}/_bn"
bn completion fish   > ~/.config/fish/completions/bn.fish
```

For a one-shot zsh session:

```sh
source <(bn completion zsh) && compdef _bn bn
```

Beyond command and flag names, completion reads the vault the command would
act on (`--vault`, `$BNOTES_VAULT`, or the upward search): note titles for the
commands that take one note (`open`, `links`, `backlinks`, `related`,
`context`, `pin`, `unpin`, `remove`, `move`, `rename`), both notes of
`related feedback`, `find --relative-to`, and the values of `--view`, `--tag`,
`--folder` and `--property`. It also completes:

| Argument | Candidates |
| --- | --- |
| `views show <name>` | saved view names |
| `new <template>` | template names, shortest form (`Book Template.md` completes as `Book`) |
| `undo [id]` | journal entry IDs, most recent first, described by their command |
| `restore <archive>` | archives under `backups/`, most recent first |
| `move <note> <folder>` | a note title, then a folder |
| `capture --note` | vault-relative note paths |
| `rename-key <key>`, `replace <key>` | frontmatter keys used in the vault |
| `values <key>` | frontmatter keys used in the vault |
| `config explain KEY` | every configuration key |
| `config get/set/unset KEY` | the scriptable keys |

Enumerated flags such as `related --mode`, `context --format`, `graph --format`,
`find --sort` and `set --value-type` complete their fixed values. A vault that
does not load completes nothing.

## Scripting: exit status and JSON

Output is drawn for a person only when stdout is a terminal. `find`, `search`,
`links`, `backlinks`, `capture`, `history` and `doctor` each have a shorter,
decorated terminal form; piped or redirected, they print the records described
here and in each command's reference, unchanged. A script therefore never needs
a flag to get stable output, and `NO_COLOR` removes colour from the terminal
form.

`bn` follows grep's exit-status convention:

| Status | Meaning |
| --- | --- |
| `0` | Success. |
| `1` | The command ran and the answer was negative: `bn lint` found violations, `bn views check` found a saved view that no longer compiles, `bn search` found no match, a picker came back empty (an empty vault, no related notes or properties to offer, or an fzf query that matched nothing), `bn undo` found an empty journal, or a confirmation was declined. |
| `2` | An error: an unknown flag, a vault that does not load, a refused write, a confirmation refused for want of a terminal. |
| `126`/`127` | A program you asked bn to run (editor, fzf, the `checkpoint run` command) could not be run or was not found. |
| `130` | Interrupted: Ctrl-C, or a dismissed fzf picker. |

An empty result is not the same answer everywhere. `bn search` follows grep and
exits 1 when nothing matches, but the listing commands `bn find`, `bn links`
and `bn backlinks` exit 0 with empty output (or `[]` under `--json`): an empty
selection is a successful query, not a failed one. Under `set -o pipefail`,
`bn search ... | ...` therefore fails on no match while `bn find ... | ...`
does not; test for empty output rather than the status when you need the same
check for both.

`bn checkpoint run` exits with its child's status. Only those user-visible
children pass their status through: when a Git command bn runs for its own
safety checks fails, bn exits 2, never with Git's code. Messages for statuses 1
and 2 go to stderr, prefixed with the command (`bn: search: no matches`,
`bn: open: nothing selected`), so `p=$(bn open --print)` fails rather than
succeeding with an empty value. A usage error — the wrong number of arguments,
an unknown or malformed flag, an unknown subcommand — exits 2 and also points
at the command's help:
`bn: new: accepts 2 arg(s), received 1; see 'bn new --help'`.

A command that asks before destroying something (`bn remove`,
`bn restore --wipe`) asks only on a terminal. Without one it refuses with
exit 2 and names the flag to pass (`--yes`, or `-y`); it never reads an answer
from a pipe.

Ctrl-C asks a running command to stop rather than killing it, so a journaled
write or `bn serve`'s shutdown can finish cleanly; press it a second time to
stop at once.

Machine-readable output is spelled `--json` on `find`, `search`, `links`,
`backlinks`, `values`/`tags`, `views`, `views show`, `views check`, `schema`,
`lint`, `history`, `related`, `doctor`, `checkpoint status`, `config`,
`config explain` and `index`; `context --json` is shorthand for
`context --format json`. JSON output is indented and not HTML-escaped, and an
empty result is `[]` rather than nothing.

Paths in JSON are vault-relative with forward slashes, under the key `path`.
The commands that list notes — `find`, `search`, `links` and `backlinks` —
share one record, `{"path", "abs_path", "title"}`, where `abs_path` is the
absolute path their plain output prints; `search` adds `count` and `matches`.
`bn doctor --json` is the one exception: it predates the convention and keeps
`rel_path`.

## Editor integration

### Language server (`bn lsp`)

`bn lsp` speaks the Language Server Protocol over stdin and stdout. Point an
editor at it and Markdown notes in the vault get:

| Feature | What it does |
| --- | --- |
| Go to definition | Opens the note a `[[Note]]` names, in the body or in frontmatter. `[[Note#Heading]]` lands on the heading, matched the way `![[Note#Heading]]` embeds match it. An ambiguous title offers every candidate. On a footnote reference `[^1]`, jumps to its `[^1]:` definition. |
| Document links | Every link that names one note is clickable; a heading link opens the note at the heading; an embedded file opens the file. |
| Find references | Lists every link to the note under the caret's link, or to the current note: a backlinks panel. Unsaved edits count. On a footnote, lists its references in the note. |
| Highlights | The caret on a link marks every other link in the note to the same note (or, for a broken link, the same missing title). |
| Outline and symbols | The note's outline lists its frontmatter keys and its headings, nested by level. Workspace symbol search (Ctrl-T in VS Code) finds note titles and headings across the vault, ignoring case and accents, notes before headings. |
| Folding | The frontmatter, each heading's section and each fenced block (query blocks included) fold. |
| Prose links | After three characters of a title, accepting a suggestion turns the matching phrase into a wikilink. Up to 20 unique titles appear, excluding the current note. VS Code offers to enable automatic suggestions for Markdown in this workspace. Toggle `brainnotes.linkSuggestions` to change prose completion immediately. Links carry a late sort key. VS Code ranks suggestions by match score before using that key. |
| Completion | Note titles after `[[` (folder-qualified when a title is shared), then titles other notes already link to that no note has yet; headings after `[[Note#`; frontmatter property names on a new line; a property's allowed values (most used first), note titles for a `wikilink` property (most named first), or values other notes use, after its colon; and fields and values inside a ```` ```bn-query ```` block. Media files by vault path, after notes. In `brainnotes.toml`, under `[new.routes]`, the names of templates `bn new` accepts that have no route yet. Selecting a note, heading or media completion shows the preview its hover would (built only for the selected item). |
| Hover | A linked note's properties, backlink count and opening lines, or just the section a heading names. On a block `![[embed]]`, the text the browser shows in its place (up to the length it shows before folding), or why it shows a link. A query block's match count and first matches as links that open each note, run as the note page runs it. On an embedded image, the image; on another file, its path and size. |
| Code lenses | Above the note: its backlink count and its three closest related notes (select Backlinks and Related in the VS Code Note view), and, while the vault has a Home note, whether it is Home, a hub, filed (and through which hubs) or unfiled (offers to file it). |
| Inlay hints | After a link that resolves only by ignoring case or Unicode form, the note it resolves to; after a link naming several notes, how many; after a query block's opening fence, its match count. |
| Hub hierarchy | Call hierarchy, repurposed: a note's incoming calls are the notes linking to it, its outgoing calls the notes it links to. Home and hubs sort first and are labelled, so expanding incoming links walks up toward Home. |
| Diagnostics | Broken links (with `bn find --broken-links`'s media exemption), links to a heading the note lacks, what `bn lint` reports for the note's frontmatter, query blocks that would show an error, block embeds the browser would show as a link (a cycle, too deep, the page's embed budget, too large) or that lead to one, links that resolve only by ignoring case or Unicode form, a title other notes share, a title one edit from another (digits ignored, so dated series stay quiet), an unfiled note (or, in a vault without a Home note, an orphan no other note links to), and the Daily Fixes rules the server does not word itself (dead ends, long-tail values, missing review dates, stale statuses, the WIP limit, hubs needing synthesis, sensitive content when the scan is on), minus tasks marked done or snoozed, and footnote references with no definition. They follow unsaved edits, and notes created or renamed elsewhere. |
| Missing media | An embedded file with no file at that vault path (the browser shows nothing there), with a fix pointing it at a file of the same name elsewhere in the vault. |
| Semantic highlighting | Links are coloured by what they name: a note, a hub or Home, a media file; struck through when they name nothing. |
| Expand selection | Grows from a link to its line, its heading sections, the frontmatter or body, then the whole note. |
| Workspace diagnostics | A client that pulls diagnostics gets every note's problems, opened or not: a vault-wide problems list. It reports progress when the client asks, and stops when the client cancels it. |
| Unlinked mentions | A hint on the first plain-text mention of each other note this note does not link to yet: titles of four or more characters, outside code, links and URLs, ignoring case for titles of several words. A one-word title must be written in its own case and hold a capital ("GitHub", "Terraform"), and one capitalised only on its first letter ("Security") is not matched at the start of a sentence. |
| Rename | F2 inside a note, or on a link to it, renames the note and rewrites every link: the same operation as `bn rename`, journaled for `bn undo`. F2 on a heading renames it and rewrites every `[[Note#Heading]]` that names it, across the vault, in one journaled transaction. F2 on a frontmatter key renames it across the vault (`bn rename-key`), and on a value rewrites it across the vault (`bn replace`). |
| Explorer renames | Renaming or moving a note (or a folder of notes) in the editor's file explorer rewrites the links that named it, journaled. The move itself is the editor's, so `bn undo` restores the links, not the name. Notes with unsaved changes are skipped and named; a move into a folder the vault ignores leaves links alone. |
| Quick fixes | On a broken link, create the note it names (the browser's broken-link create), or point the link at an existing title a few edits away. On a link spelled in another case, spell the title exactly. On an unfiled note, file it under one of the hubs `/triage` would suggest. On a missing required property, add it with an allowed value, a boolean or today's date. On a schema problem `bn repair` can fix, run `bn repair` on the note. On an unlinked mention, link it (keeping the text as written as the alias when it differs). On a Daily Fixes finding, mark a dead end intentional (`dead_end: false`), remove a long-tail property from the notes using it, or mark the task done or snooze it until tomorrow, as the browser's cockpit does. On broken links `bn relink` can rewrite safely (a path spelled with backslashes, a title in another case), relink the note, titled with each rewrite the dry run reports; the apply refuses if the dry run has changed since. |
| Refactors and commands | Extract a body selection into a new note in the same folder, leaving a link or an embed. On a frontmatter line, set the property to another allowed value, or remove it (`bn unset`). Pin or unpin the note (`bn pin`, `bn unpin`), or move it to `Trash/` (`bn remove`) or `Archive/` (`bn archive`; hidden from bn until moved back); links to it stay as they are. Capture a selection to the inbox (`bn capture`), or collect it into an idea thread as a quoted passage. On a task line (`- [ ]`), tick or untick it. On a `[text](Note.md)` link to a note in the vault, convert it to the wikilink naming the same note and heading. Inside a query block, write its matches below it as a marked list of `[[links]]`, or refresh the list a previous run wrote, so the graph and backlinks see them. Each title names the exact change. |
| Disabled actions | When the vault takes no writes at all (Darwin File Provider storage), every action is listed disabled with the guard's reason instead of failing when picked. |
| Other folders | One server serves one vault. A Markdown file outside it gets no features (rather than diagnostics judged against a vault it is not in), and a workspace folder that neither holds the vault nor sits inside it is named once in a warning. |

The language server uses bn's writers. Note edits and portable configuration
changes are journaled for `bn undo`. Related feedback and Daily Fixes
done/snooze actions update their respective sidecars. The server refuses to
rewrite a note with unsaved changes in the editor. The refusal names those notes
(`data.code` is `unsaved`, `data.uris` lists them as the editor opened them),
so a client can save them and send the same request again. VS Code retries once.
A stale preview after the save requires a fresh review.

The server also answers requests an editor can build side views from:
`bn/related` (the notes `bn related` ranks for a note), `bn/unfiled` (the
`/triage` queue and the hubs Home does not reach), `bn/brief` (today's Daily
Brief: the cards the browser or an editor chose first today, choosing them
when neither has, with each card's reasons, unavailable slots, and where its
note opens, Continue at the passage it quotes, and for a Connect card
where each of its two notes mentions the note that connects them; it records the day's visit in
`.bnotes/brief.json` as the browser's Brief page does), `bn/filingSuggestions`, `bn/templates`, `bn/threads`,
`bn/context` (the `bn context` packet), `bn/search` (`bn search` matches), `bn/mentions` (the
notes naming a note in prose without linking to it), `bn/history` (recent
undo journal entries), `bn/undoPreview` (what `bn undo` would restore),
`bn/views` and `bn/viewNotes` (the saved `[[views]]` and the notes one
selects, as `bn views` and `bn find --view` give them), `bn/status` (whether
the vault takes writes, a checkpoint holding it, sync state) and
`bn/relinkPreview` (the `bn relink --dry-run` of the whole vault),
`bn/todayPanel` (the daily note, today's touched notes, WIP notes and configured inbox count),
`bn/tasks` (every unchecked `- [ ]`, `* [ ]`, `+ [ ]` or numbered task in the vault, grouped by note, most recently modified first),
`bn/query` (up to 500 matching notes with facet counts), `bn/queryCompletions`
(field and value suggestions at a UTF-16 caret offset),
`bn/pinned` (the pinned notes in the browser's order), `bn/home` (the Home
note, the capture inbox, and each query block in Home with its matches and
their next steps, titled by its `title:` option or the heading above it), `bn/fixes` (the
Daily Fixes tasks the server reports as diagnostics, highest priority first,
with the `bn.cockpitTask` actions each takes), `bn/backlinks` (every link to
a note with the line it sits on), `bn/preview` (what a Markdown previewer
needs to show a note as the browser does: where each `[[link]]` goes, the
full text of each block embed with nested embeds expanded under the
browser's limits, and each query block's matches with their `next` property, and whether the note is Home; hrefs are relative to the
note) and `bn/neighbourhood` (a note's local graph: the notes within two
links of it, either direction, the links among them, and each note's filing
role, capped at 150 notes, the outer ring cut first). The
`bn.undo` command restores the entry a preview named, as `bn undo <id>`
does, and is itself journaled; `bn.relinkVault` applies the relink preview it
is given, refusing when the dry run has changed since. `bn.briefOpen {id}`
records that a Brief card was opened and `bn.briefAnother {id}` replaces it
with another for its slot (a new Continue also chooses a new Connect), as the
browser's Brief does; both refuse a card no longer in today's Brief.

Commands with no code action of their own: `bn.nextStep {uri, text}` sets a
note's `next`, and `bn.completeNote {uri}` sets its `status` to the allowed
value spelled Completed or Done and removes its `next` and pin; both stamp
`[cockpit] review_date_property` when the vault declares it. `bn.today` opens today's daily
note (`bn today`, creating it from its template first);
`bn.addAttachment` files a file under `[attachments].dir` and inserts the
reference the browser inserts at the caret, the note and the file saved in
one journaled transaction (the VS Code extension also runs it for a pasted
image or a file dropped from outside the vault); `bn/synthesisPreview` answers the exact note a
synthesis of chosen sources and a draft would create, with a receipt, and
`bn.createSynthesis` creates it from that receipt, refusing when a source,
the configuration or the destination changed since.

Editors can also offer query and property tools through these protocol calls.

| Task | Requests and commands |
| --- | --- |
| Save a query | `bn.saveView` writes a named view to the portable configuration. An existing name returns a diff and a receipt to confirm replacement. |
| Browse properties | `bn/properties` lists observed and declared keys. `bn/propertyDetail` groups their notes by typed value. |
| Rename or merge | `bn/propertyPreview` previews a vault-wide key rename, value rename or merge. `bn.propertyApply` applies the reviewed note edits and any definition rename together. |
| Edit the schema | `bn/schemaPreview` previews adding, editing or removing a definition. `bn.schemaApply` writes the portable configuration. Note values stay in place. |
| Edit a batch | `bn/bulkPreview` previews assigning a value, adding or removing a list element, or unsetting a key on explicit note URIs. `bn.bulkApply` applies the batch. |
| Replace a frontmatter value | `bn/replacePreview` previews a replacement in query results, explicit notes or the whole vault. Use `bn/folderNotes` for all indexed descendants of a folder. `bn.replaceValues` reruns the dry run and requires the same output before writing. |

The four property apply commands take a one-use receipt from the same connection.
Review a new preview if the receipt expires or the server reports changed inputs.
See the [LSP write contract](internals/packages/lsp.md#writes) for refusal conditions.

The server tells the editor about the notes its writes create, rename or
remove: through `window/showDocument` for any client that supports it, so
the editor opens the new note, and through `bn/noteCreated`,
`bn/noteRenamed` and `bn/noteRemoved` for a client (such as the VS Code
extension) that announces `experimental.bnNoteEvents` and follows them
itself. It honours `$/cancelRequest` for reads (a write that has started
runs to its end) and reports progress on `workspace/diagnostic` and
commands when the client passes a work-done token. Completion items and
code actions resolve lazily for a client that supports
`completionItem/resolve` and `codeAction/resolve`.

The vault is the one `bn` would use from the editor's working directory, or
the one `--vault` names. The server rereads `brainnotes.toml` when the editor
reports it changed, and notices notes changed outside the editor within two
seconds, or at once when the editor watches files.

**VS Code.** The client lives in
[`editors/vscode`](../editors/vscode/README.md). Build it once with
`npm install && npx @vscode/vsce package`, then install the `.vsix`. It
activates in a workspace with `brainnotes.toml` at its root, and closes or
opens tabs when a rename, a created note or a move to Trash changes the files.
The Brain Notes sidebar remembers the selected tab in each view for this workspace.
Use the title-bar buttons to switch tabs. A filled dot and the view description identify
the active tab.

- **Today** shows the daily note, recent changes since local midnight, open loops and the configured inbox count. Selecting a missing daily note creates it from the daily template. Selecting the inbox count opens Vault → Triage. Brief shows today's Daily Brief, choosing it if neither the browser nor the editor has yet; select a card to open its note (Continue at the passage it quotes), hover it for why it was chosen, or choose **Another** to replace it. On a Connect card, **Explore Connection** opens both notes side by side at their passages about the connection (`pair` in the `bn/brief` answer) and **Write a Thought…** creates a note citing both through `bn/synthesisPreview` and `bn.createSynthesis`. Home lists the inbox and Home queries. Tasks lists every unchecked task in the vault by note, most recently modified note first (only that note starts expanded); select a task to open its line, or Mark Done to tick it (`bn.toggleTask`, journaled).
- **Note** follows the active note with Backlinks, Related (Useful, Later and Dismiss),
  and Mentions. The backlink and related-note code lenses and the Show Unlinked Mentions
  command open the corresponding tab.
- **Vault** has Triage, Library, Query, and Properties. Triage groups Inbox, Unfiled (File under hub…)
  and Fixes (Fix…). Inbox lists the capture inbox's entries (`bn/inbox`); selecting one opens the
  inbox at its line. An entry's context menu offers New Note… (promote: title and folder) and
  Append to Note… (a note, then the end or one of its headings), each previewed with
  `bn/inboxPreview`, confirmed, then applied with `bn.inboxApply` as one journaled change to both
  files, as the browser's `/triage` inbox split does. After a promote the new note opens and, when
  Home is active, File under a hub? runs File Under Hub… on it. A preview made stale by an inbox
  edit writes nothing and refreshes Triage. Both actions are disabled while the vault refuses writes; Library groups Pinned and Saved views (expand a saved view to open a matching
  note). They replace the former Pinned, Unfiled, Fixes and Views tabs. The former History tab
  left the sidebar: the palette's Undo a Change… lists the journal entries and previews a restore. Edit Query opens a small webview
  with caret-aware completion, inline errors and the workspace’s ten most recent expressions.
  Select a facet to narrow the whole query, and select it again to remove it. Open matches,
  copy their wikilinks, insert a query block at the Markdown caret, or save the query under Library's Saved views.
  Inserting a block leaves the editor dirty. Saving a view journals the configuration change and
  asks for confirmation before replacing an existing name.
  Right-click the query expression, Results group, or a result to act on all displayed matches
  (up to 500). In Explorer, the same operations act on the selected Markdown files.
  Assign a property, add or remove a list element, unset a key, or replace a frontmatter value.
  The palette's **Replace Property Value…** searches current results, a selected folder and its descendants, or the whole
  vault. Preview each affected path and value before confirming. One undo restores the batch.
  Expand a Properties key and value to find its notes. Context actions rename keys or values,
  merge selected values, and edit or remove schema definitions. Each action previews the changes,
  offers the full read-only diff, and records the confirmed write in the journal.

The extension renders wikilinks, full embeds and query blocks in VS Code's Markdown
preview from `bn/preview`, draws a Local Graph beside the editor from
`bn/neighbourhood`, files a pasted image or a file dropped from outside the
vault through `bn.addAttachment`, saves the notes a write names and retries
it when the server refuses over unsaved changes, and shows the vault's write and sync
state in the status bar. Palette commands include New Note from Template…, Set
Property…, Remove Property…, Extract Selection to Note…, Pin Note, Unpin
Note, File Under Hub…, Undo a Change… (pick a journal entry, review its
preview, confirm), Show Unlinked Mentions, Capture to Inbox, Move Note to
Folder…, Move Note to Trash…, Collect Selection into Thread…, Link Selection to
Note… (pick a note; the selection becomes `[[Note|text]]`, or a vault path for a
shared title, through `bn.linkMention`), Show Context
Packet, Search Note Text…, Open Today's Note, Relink Broken Links… (review
the dry run, confirm), Insert Attachment…, Synthesize a Note… (pick
related sources, review the exact note, confirm) and Show Local Graph.

Other editors get every protocol feature. The code lenses name client-side
commands (`brainnotes.showBacklinks`, `brainnotes.showRelated`,
`brainnotes.fileNote`), so elsewhere they display without acting unless the
client maps them; the side views need a client that sends the `bn/*` requests.
A note a write creates or renames opens through `window/showDocument`.

**Neovim** (0.11 or later):

```lua
vim.lsp.config("bn", {
  cmd = { "bn", "lsp" },
  filetypes = { "markdown" },
  root_markers = { "brainnotes.toml" },
})
vim.lsp.enable("bn")
```

Any other editor with an LSP client works the same way: run `bn lsp` for
Markdown files under a directory holding `brainnotes.toml`.

### Neovim

```lua
-- Pick a vault note and open it.
vim.keymap.set("n", "<leader>fb", function()
  local handle = io.popen("bn find -i")
  if handle == nil then return end
  local path = handle:read("*l"); handle:close()
  if path then vim.cmd.edit(vim.fn.fnameescape(path)) end
end)

-- Rename current buffer (also rewrites every wikilink).
vim.keymap.set("n", "<leader>nr", function()
  local current = vim.api.nvim_buf_get_name(0)
  local new = vim.fn.input("New title: ")
  if new == "" then return end
  vim.fn.system({ "bn", "rename", current, new })
  vim.cmd.edit()
end)
```

### VS Code tasks

The language server covers links, backlinks, renames and related notes. For
context packets, a `.vscode/tasks.json` snippet can pick a related note, inspect
a context packet or optional local research brief, and rename the current note:

```jsonc
{
  "version": "2.0.0",
  "tasks": [
    {
      "label": "bn: related current",
      "type": "process",
      "command": "bn",
      "args": ["related", "${file}", "-i", "--open"],
      "presentation": { "reveal": "always", "focus": true }
    },
    {
      "label": "bn: context current",
      "type": "process",
      "command": "bn",
      "args": ["context", "${file}", "--purpose", "questions"],
      "presentation": { "reveal": "always", "focus": false }
    },
    {
      "label": "bn: research brief current",
      "type": "process",
      "command": "bn",
      "args": ["context", "${file}", "--purpose", "questions", "--agent"],
      "presentation": { "reveal": "always", "focus": false }
    },
    {
      "label": "bn: rename current",
      "type": "process",
      "command": "bn",
      "args": ["rename", "${file}", "${input:newTitle}"]
    }
  ],
  "inputs": [{ "id": "newTitle", "type": "promptString", "description": "New title" }]
}
```


