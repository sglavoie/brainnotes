# Brain Notes for VS Code

A thin client for `bn lsp`, the Brain Notes language server. It activates in a
workspace whose root holds `brainnotes.toml` and gives Markdown notes:

- **Go to definition**, clickable links and **find all references** for `[[Note]]`
  and `[[Note#Heading]]`, in the body and in frontmatter, with matching links highlighted;
  the same for footnotes (`[^1]` and its `[^1]:` definition).
- **Outline** of frontmatter keys and headings, **Go to Symbol in Workspace** over every
  note title and heading, and **folding** of frontmatter, sections and fenced blocks.
- **Completion** of note titles (and titles broken links already name) after `[[`, headings
  after `[[Note#`, frontmatter property names and values (most used first), and fields and
  values inside ```` ```bn-query ```` blocks; template names under `[new.routes]` in `brainnotes.toml`.
- **Links as you type** in prose. Type `Machine Lea` and accept **Machine Learning** to
  replace the whole phrase with `[[Machine Learning]]`. Suggestions start at three
  characters and omit shared titles and the current note. If Markdown quick suggestions
  are off, the extension offers **Enable in this workspace** once for Markdown prose. Dismiss the
  prompt to keep your settings and use the editor’s manual completion command.
- **Hover** previews of a linked note, of what a `![[embed]]` shows, and of a query block's matches (each one a link);
  the same note preview beside the selected completion.
- **Code lenses** with the backlink count, the closest related notes, and filing status.
- **Inlay hints** for links spelled in another case, ambiguous links and query block counts.
- **Call hierarchy** as a hub tree: who links here and where this links, Home and hubs first.
- **Problems** for broken links, missing headings, schema violations, failing query blocks,
  embeds the browser would show as a link, duplicate and near-duplicate titles, unfiled (or orphan) notes,
  footnotes with no definition, and the Daily Fixes rules (dead ends, long-tail values, review
  dates, WIP limit, …); hints on unlinked mentions.
- **Semantic highlighting** of links by what they name, broken ones struck through, and
  **expand selection** from a link to its section and note.
- **Media**: embedded files are completed by vault path, previewed on hover, clickable, and
  reported (with a fix) when no file is at that path.
- **Rename** (F2) a note, or a heading, and every link to it; F2 on a frontmatter key or value
  renames it across the vault; renames in the file explorer
  update links too. All journaled for `bn undo`.
- **Quick fixes**: create a missing note, retarget a broken link to a close title, spell a
  title exactly, file an unfiled note under a suggested hub, add a missing required property,
  repair frontmatter, extract a selection into a new note, set an allowed value, pin the note,
  link an unlinked mention, act on a Daily Fixes finding (exempt a dead end, clean a long-tail
  value, mark done, snooze), relink a note's safe broken links as `bn relink` would, tick a task,
  convert a `[text](Note.md)` link to a wikilink, write a query block's matches below it as links,
  remove a property, unpin the note, move it to Trash, or archive it. While the vault takes no writes (File
  Provider storage), every action is shown disabled with the reason.
- **Contexts** (the first sidebar view) keep the notes for one project or mode together, with the
  one thing to do next. Each context is a small note under `Contexts/` and lists its next step, that
  note, the notes you added, the editor tabs it reopens and its past steps. **Always** at the top
  holds your pinned notes: its **+** pins a note you pick (the open one is listed first), and
  right-clicking one (here or in Library → Pinned) offers **Unpin Note**. The status bar and the top
  of Today show the active context and its next step; select either to change the step.
  Contexts stay out of todo territory: a context has exactly one next step, and nothing in it has a
  due date, a checkbox or a someday list. Tasks belong in your notes.
  - **Starting one**. **New Context…** (title bar, or the last entry of any context picker) asks for a
    name and a first step and creates `Contexts/<name>.md`. It refuses a name an existing note already
    has, since a second note with that title would make its links ambiguous. **Start Context from This
    Note…** (right-click in a note, in the Explorer or on a note in any Brain Notes view, or the
    palette) makes that note the context: it asks for an optional first step (Enter alone skips it;
    only Escape cancels), moves the note into `Contexts/` (links follow it, as with Move Note to
    Folder…), and switches to it with the note in front. That is two journaled changes, so undoing it
    takes two `bn undo`s. **Add Note to Context…** (title bar, palette, Explorer, or right-click a note
    in any Brain Notes view) adds a note to a context; its New Context… entry starts one holding the
    note without switching.
  - **Switching**. **Switch Context…** (title bar or the status bar) saves your open editor tabs and
    their columns to the context you leave, asks for its next step (Escape keeps it), closes those tabs
    except Always notes, and reopens the tabs the other context had, or its note the first time.
    Unsaved notes are saved first if you agree. A context's inline switch button does the same in one
    click, without asking for the next step. Each context lists the tabs it will reopen and shows their
    count beside its name: the open editors for the active context, the saved tabs for the others (with
    their column when there are several). A tab's inline × closes that editor in the active context, or
    drops the tab from another context's saved tabs; the context's notes are unchanged. A note of the
    context that is also one of its tabs is listed once, in the context's order, with both its × and
    Remove from Context (−). Notes show their folder, if any. VS Code does not expose split sizes, so only
    columns are restored.
  - **Where was I**. A collapsed **Trail** group lists the context's earlier next steps with their
    dates, newest first; it is history only. When the next step has not changed for more than
    `brainnotes.contexts.staleDays` days (14 by default, 0 turns this off), the context's age appears
    after its tab count, as in `2 tabs · 16d`, and its tooltip gives the date. Setting the step again
    clears the marker, even with the same text.
  - **Captures**. While a context is active, **Capture to Inbox** tags what you capture with it: the
    inbox entry starts with a link to the context, as in `[[Tax return 2026]] call the bank`, and the
    input box names it. If the context's title has repeated or special (such as non-breaking) spaces,
    `[`, `]`, `|` or `#`, the link could name another note, so nothing is captured and a message asks you to
    rename the context's note or switch context. Nothing is captured either, and a message says so,
    when the active context's name cannot be read. The context's tooltip counts its captures, and right-clicking it offers **Show
    Captures for Context**, which opens Vault → Triage with the inbox showing only those.
  - **Reviewing and finishing**. **Review Contexts…** (title bar or palette) walks through the contexts
    one at a time, those with a stale step first (oldest first), then the rest in the view's order. For
    each it shows the next step, when it was set and the trail (beside **Skip**; hover to read a long
    one in full), and offers **Update next step…**, **Show
    captures** (with a configured inbox; it ends the review), **Finish…** and **Skip**. Escape while entering a step returns
    to the same context; Escape on the actions ends the review. Each update or finish is its own
    journaled change, and a message sums up the review at the end. **Finish Context…** (inline check
    mark) archives the context note; the notes it listed stay where they are.
  - **Drag and drop** rearranges the view (select several notes to drag them together). A note dragged
    onto a context moves there from the context it was in; dropped on a note, it goes before it (after
    it, when dragged down within its own context). Dropped on **Always** it is pinned and leaves its
    context; dragged out of Always it is unpinned. Editor tabs, Explorer files and notes from the
    other Brain Notes views are added without leaving anything. Dropping notes on the empty space
    below the contexts asks for a name and starts a new context holding them. A note dropped into a
    context also becomes one of its tabs: it opens in the editor for the active context, and joins the
    saved tabs of any other (reordering within a context opens nothing). Dragging always moves:
    to keep a note in a second context too, use **Add Note to Context…**. Each drop is one journaled
    change, so one `bn undo` takes it back. Contexts themselves are dragged into any order (onto
    Always for the top, onto empty space for the end).
  - **What is stored**. The notes, next step and trail are the context note's `context_notes`
    (wikilinks), `context_next` and `context_trail` frontmatter, so they sync with the vault and
    `bn find 'context_next:*'` lists them; any note with `context_notes` or `context_next` counts as a
    context. The order is the `contexts` list of `Contexts/Contexts.md`, so it syncs too, and contexts
    it does not list follow by title. `Contexts/` is left out of triage by default
    (`[home] triage_exclude`). The active context and the saved tabs stay in this VS Code workspace.
- **Sidebar**. Choose a tab from each view's title bar. The filled dot and the name
  beside the view title identify the selected tab. A new workspace starts on Today,
  Backlinks and Triage, then remembers your selections. A tab removed in 0.7 (Pinned, Unfiled,
  Fixes, Views, History) falls back to Triage.
  - **Today** shows the routed daily note, the 30 most recently touched notes since local midnight,
    open loops matching `[cockpit] wip_statuses` against `max_wip`, and the capture count when both
    `[capture]` settings (`inbox_note` and `heading`) are explicit. Select today's note to open
    it or create it from the daily template. Select the capture count to open Vault → Triage.
    Home still lists the inbox note. The tab refreshes on
    save, after a server write and on window focus. Brief shows today's Daily Brief, the same cards as the browser's:
    whichever opens it first in a day chooses them. Select a card to open its note (Continue
    opens at the passage it quotes) and count the open; hover it for why it was chosen; choose
    **Another** (inline or right-click) for a different card in that slot. On a Connect card,
    **Explore Connection** opens both notes side by side, each at its passage mentioning the
    note that connects them, and **Write a Thought…** takes your thought, suggests a title from
    its first sentence, previews a note citing both, and opens it to keep writing. Home lists the Home
    note, the inbox, and the matches for each query block in Home, each with its next step: **Set Next
    Step…** replaces it, and **Complete** gives the note its finished status and drops its step and
    pin. Both stamp the review date, and Undo restores the note. The Home note's
    **Open Preview to the Side** button shows it rendered, its query blocks as clickable lists. Tasks lists every unchecked
    task (`- [ ]`, `* [ ]`, `+ [ ]`, `1. [ ]`) outside code, grouped by note, the most recently
    modified note first (only that note starts expanded). Select a task to open its line;
    **Mark Done** ticks it, journaled.
  - **Note** follows the active editor. Backlinks groups linking lines by note, Related
    offers Useful, Later and Dismiss, and Mentions opens unlinked mentions at their source.
    The backlink and related-note code lenses select their tabs. **Show Unlinked Mentions**
    selects Mentions.
  - **Vault** holds Triage, Library, Query, and Properties. Triage groups Inbox, Unfiled (File under
    hub…) and Fixes (Daily Fixes actions, collapsed), each with a count. Inbox lists the capture
    inbox's entries (first line, capture time, full text on hover); select one to open the inbox at
    its line. While it shows one context's captures (entries starting with `[[<context>]]` or
    `[[<context>|`), its first row says so, even when the inbox is empty: select that row to show all. Finishing the context or
    reloading the window also clears the filter. Right-click an entry for **New Note…** (a title prefilled from the capture, then a
    vault-relative folder, empty for the root) or **Append to Note…** (a note, then "End of note"
    or one of its headings). Both preview the inbox and destination changes, confirm, and write
    both files as one undoable change. After New Note… the note opens and, when Home is active,
    **File under a hub?** offers File Under Hub…. Append opens the note at the moved text. If the
    inbox changed since the preview, nothing is written, Triage refreshes and you pick the entry
    again. Both actions are disabled while the vault refuses writes (the status bar says why). Library groups Pinned and Saved
    views (expand a saved view to open its notes). These replace the former Pinned, Unfiled, Fixes
    and Views tabs. The former History tab is gone: the palette's **Undo a Change…** lists the
    same journal entries and previews a restore.
    In Query, select **Edit Query…** to open a small webview editor. Suggestions complete the term at
    the caret. Use Down then Enter to choose one, or click it. Enter in the text field runs the query
    and shows any error inline. Clear the field to pick from the last ten queries in this workspace.
    Click a facet value to add it to the entire expression or click it again to remove it.
    Select a result to open its note. Right-click the expression, **Results**, or any result to act
    on the whole query. **Copy as Links** copies up to 500 matches, using paths for shared titles.
    **Insert as Query Block** inserts the expression at the active Markdown caret for you to save.
    **Save as View…** journals the change to `brainnotes.toml` and asks before replacing a view.
    The same menu lets you set or unset a property, add or remove a list element, or replace a
    frontmatter value across the displayed results. Explorer offers these actions on selected Markdown
    files. **Replace Property Value…** in the Command Palette also offers the current results, a folder
    (including its subfolders), or the whole vault. Review the per-note changes before applying.
    One undo restores the batch.
    In **Properties**, expand a key to see its typed values and note counts. Expand a value to open
    its notes. Right-click a supported value to rename it. From a key or supported value, choose
    **Merge Values into…** to combine two or more values. Right-click a key to rename it, add or
    edit its definition, or remove an existing definition. Removing a definition keeps note values.
    Review the first changes in the confirmation or use **Show all** to read the full preview before
    applying. One `bn undo` restores the files from a property change.
- **Markdown preview**: VS Code's preview shows `[[links]]` as links (broken ones struck
  through), `![[embeds]]` with the embedded note's full text (nested embeds too, under the
  browser's limits), embedded images, and each `bn-query` block's matches, each with its `next` property. The Home note shows without its frontmatter. A link or embed the
  server has not answered yet shows as plain text for a moment, then the preview refreshes.
- **Local graph**: Show Local Graph (the editor title bar button) draws the active note and the
  notes within two links of it, Home and hubs highlighted; it follows the note you are editing,
  and clicking a note opens it.
- **Paste and drop attachments**: paste a screenshot, or drag a file in from outside the vault,
  and it is filed under `[attachments].dir` with its reference at the caret, saved with the note
  in one journaled change (`bn undo` takes back both). The extension makes this the default paste
  and drop for Markdown files; the paste widget still offers VS Code's own behaviour. A file
  already in the vault keeps VS Code's link. Pasting a URL over selected text is VS Code's own
  Markdown behaviour (`markdown.editor.pasteUrlAsFormattedLink.enabled`): it makes `[text](url)`.
- **Status bar**: whether the vault takes writes, a checkpoint holding it, and sync state.
- **Commands**: New Note from Template…, Set Property…, Extract Selection to Note…, Pin Note,
  File Under Hub…, Undo a Change… (pick an entry, review what it restores, confirm), Show
  Unlinked Mentions, Capture to Inbox, Link Selection to Note… (pick a note; the selection
  becomes `[[Note|text]]`, journaled), Move Note to Folder…, Collect Selection into Thread…,
  Show Context Packet, Search Note Text…, Open Today's Note, Unpin Note, Remove Property…,
  Move Note to Trash…, Archive Note…, Relink Broken Links… (review the dry run, confirm), Insert Attachment…
  (filed under `[attachments].dir` and saved with the note), Synthesize a Note… (pick related
  sources, review the exact note, confirm) and Show Local Graph.

When a write reports unsaved documents, the extension saves the named files and
retries once. If saving changes a previewed input and the server reports a stale
preview, review a fresh preview before applying. The status bar shows the reason
when the vault refuses writes.

See [docs/integrations.md](../../docs/integrations.md) for what each feature reads and writes.

## Install

`bn` must be on your `PATH` (or set `brainnotes.path`). Then, from this directory:

```sh
npm install
npx @vscode/vsce package
code --install-extension brainnotes-0.12.0.vsix
```

`node --test inbox.test.cjs brief.test.cjs contexts.test.cjs` runs the inbox, Brief and Contexts command tests
against a real `bn lsp` (it builds `bn` with Go unless `BN_BIN` names a binary).

## Settings

| Setting | Default | Meaning |
| --- | --- | --- |
| `brainnotes.contexts.staleDays` | `14` | Days a context's next step may stay unchanged before the Contexts view shows its age. `0` turns the marker off. |
| `brainnotes.linkSuggestions` | `true` | Suggest note links in prose. Changes take effect while the server is running. |
| `brainnotes.path` | `bn` | The `bn` executable. |
| `brainnotes.vault` | `""` | Vault root passed as `--vault`. Empty uses the first workspace folder. |

Run **Brain Notes: Restart Language Server** after installing a new `bn`.
