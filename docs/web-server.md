# Browser workspace

Start with `bn serve`, then choose a task below. Brief, Library, Pinned, and Graph
are in the main navigation. On wide screens, these destinations and **Search**
are available in the header. On narrower screens, the **Search notes** magnifying
glass opens Library directly; **Workspace** opens the full navigation,
search, and theme controls on Brief, note reading, and other workspaces.
On Library and Graph, the page's own search stays in the main content.
**New note** is a separate action, shown as **+** beside Search on compact headers. **Manage** contains
Properties, Health, Settings, Sync, and History, subject to the server's capabilities.
Saved views have their own row. In the source editor, **Workspace** opens this
navigation, search, and theme controls without leaving your draft.

**New note** uses the default button colour while reading, editing, creating a
note, or working with Threads. On other workspaces it keeps primary emphasis.

Every workspace has **Skip to content**; note pages have **Skip to note**.
These links and the navigation disclosures work without JavaScript.

Pinned with no pins, Library with no matches, and Threads before its first thread
use a short invitation and one primary next step. **Find a note to pin** opens
Library; **Start a thread** reveals its creation form. Library groups **Reset
search**, links to remove individual constraints, and title-based note creation
together, preserving unrelated filters when removing one constraint. Replicas
keep recovery links without offering note creation.

## Install as an app

Open the workspace in Chromium or another browser that supports installing web
apps, then choose its **Install Brain Notes** action in the address bar or browser
menu. The installed app opens on Brief in its own window, without the browser's
tabs and address bar.

Keep `bn serve` running: installation does not bundle the server or make notes
available offline. Start the server at the same address and port each time so
the installed app can reconnect. Local loopback addresses work over HTTP;
a hosted workspace needs HTTPS for browser installation. Installation preserves
the server's local, hosted, or read-only capabilities.

The window color follows the system's light or dark preference. The workspace's
own theme control still sets its page theme. There is no service worker,
offline cache, or browser background sync.

## Find a note

Use Library to combine text search, filters, and an optional **Query expression**.
Before searching, recently modified notes appear first in Recent activity, with
short prose excerpts and relative dates. Hover a date for its exact timestamp.
**Compact list** hides excerpts for faster scanning and remembers the choice in
this browser.
Sorting and result actions appear once a search or filter is active.
Library shows one results list as you type; Enter moves focus to its heading.
The matching count and result actions sit together above the list.
An active search uses a compact phone layout with two-line excerpts to leave more
room for results.
When a text search finds nothing, Library asks **Did you mean** with the closest
note titles as links; search itself stays exact, so results, selections and
saved views contain only notes that really match.
An address that leads to no note answers with a page offering the closest
titles, a Library search for the name, and creating it.
**Filters** opens the filter picker and the optional **Query expression** disclosure;
active constraints remain visible when it is closed. Expressions from a saved view
or URL open both disclosures so the active query stays visible. **Search actions**
contains Copy search link and Save as view.
While a search updates, previous results remain visible with an updating treatment;
a loading announcement appears only if the request takes longer than 350 ms.
Superseded requests are cancelled. Text composition finishes before a search runs.
Search on other pages still offers a quick-open popup. **Search help** explains
how constraints combine when you need it.
A note must match every active constraint. Expressions from a URL or saved view
open their editor automatically. Removing one constraint keeps the other
constraints, result limit, and sort order.

**Save as view** stores text search, facets, and the expression together.
**Copy search link** copies those constraints, sort order, and limit, without a
result-position anchor. Clipboard controls offer a selected text field if direct
copying is unavailable. Sort choices include default order, title in either
direction, newest or oldest modified first, and **Vault path**. A custom saved
ordering appears as **Current order**.

Recent activity is open on the initial Library screen and collapses when a
search starts. You can open it during a search; typing keeps that choice.

Results emphasize titles, excerpts, and locations. Excerpts show readable link
labels, highlight matching text, and finish boundary words where possible.
Narrow screens show up to three excerpt lines; open the note to read the rest.
Matching still uses the original note text. **Match details** expands the
matching fields and structural information such as orphan or dead-end status;
these are neutral facts. Broken links remain visible as warnings.

Use **Next results** and **Previous results** to browse up to 50 matches per page.
A saved view's explicit limit still bounds the whole result set. Note links keep
the page position for **Back to results**; Copy search link and Save as view
omit that navigation position.

Select notes with their checkboxes or **Select displayed**. The selected count,
**Clear selection**, and **Copy wikilinks** appear once there is a selection.
**Selection help** appears alongside the actions once notes are selected.
Shift-click a checkbox to select or clear the range from the previous checkbox.
Selections and copied wikilinks
include other result pages; copied links use exact-case vault targets in result
order, one `[[target]]` per line. Copying also works on read-only replicas. The
count identifies selections outside the current page. Changing the query, filters, or ordering
clears the selection. Bulk actions apply only to the selected notes and still
require a preview before applying changes.

With browser session storage available, selections also survive opening a note,
**Back to results**, and reloads in the same tab. They are scoped to the vault and
search. On return, the server rechecks the saved keys against the current search,
including its total limit; missing or nonmatching notes leave the selection.
A failed check offers **Retry search** and keeps the saved keys for another try.
Preview receipts are never restored. Changing the search or clearing selection
removes its stored selection. **Select displayed** affects the current page only;
**Clear selection** clears all pages. A selection change invalidates any pending
bulk preview. Shift-click ranges stay within the displayed page.

When there are no matches, remove just the search text, filters, or expression,
or use **Reset search** to clear the entire search. **Create a note titled…**
opens New note with the text query filled in; it does not create anything until
you confirm the title and folder. The originating search travels through
creation and editing. **Back to results** on the form and reading page returns to
that exact search, even if the new note does not match it.
Creation is unavailable on read-only replicas.

**Retry search** repeats a failed search with the current query and filters.
Dismissing header search dismisses its retry action. **Retry filters** reloads
filter choices without changing the search, selected filters, sort, or limit;
selected filters can still be removed while the choices are unavailable.

See [query expressions and saved views](web-server-query-bar.md) for syntax.

## Read and follow connections

A note shows its rendered body, properties, references, outgoing links, and
Contents. **Referenced in…** lists the notes that link here. Each **Read passages**
disclosure reveals readable excerpts; **Source details** reveals line or property
locations only when needed. Properties initially show a compact summary of the first two values.
**All properties** reveals the complete values and editing controls; the expanded
or compact preference is remembered in this browser. Choose **Edit** beside a
property to reveal **Update property**, **Remove property**, and list controls.
**Add property** opens the new-property form. Read-only replicas show values without edit controls.

Contents highlights the current section as you scroll without moving focus or
changing the URL. At widths up to 960 pixels, **Metadata** and **Contents** start
collapsed and open independently. Opening mobile metadata does not change your
desktop sidebar preference.

Prose stays within a 70-character measure on wide screens, including when
metadata is hidden. Tables, code, and media can use the wider content column.
**Edit** opens at the passage currently being read. On narrow screens,
switching Edit/Preview keeps the corresponding passage in view; returning to the
note retains the reading position.

**Back to results** preserves Library text, filters, and sort through reloads,
new tabs, and following links between notes. Returning restores the opened
result's position and keyboard focus after results load. If it no longer matches,
the search loads normally; interacting while loading cancels the automatic jump.
Pinned, Brief, and Graph links also carry a named return destination.

The reading toolbar keeps **Edit**, **Pin**, and **Actions** visible. On phones,
Search, Workspace and note actions share a compact row where space permits;
Capture and New note are available in Workspace.
**Actions** groups copying, note history, external-editor access, synthesis, and Trash.

Use **Copy code** in a code block’s header, the **#** button beside a heading
(**Copy section link**), and
**Copy note URL** for a clean note address without search context or a section
anchor. Each offers manual copying when the browser refuses clipboard access.
Ask AI and Daily Brief insights offer the same fallback for their Markdown.
The body appears before Ask AI, and **Skip to note** bypasses navigation and
metadata controls. Skip links are omitted from print output.

Explore further with the [Related Notes explorer](web-related-notes.md),
[Graph](#explore-graph), or [Synthesis workbench](web-synthesis.md).
**Explore nearby notes** beside Related Notes opens Graph around the current note
and selects it. **Show whole graph** returns to the full vault view.

## Create and edit

Choose **New note** and start in **Your thought**. The first sentence suggests an
editable title; once you edit that title, further writing leaves it alone. The
optional folder sits beneath it as an editable destination. A title supplied by
search or restored after an uncertain creation is preserved. Select **Create and write**
to create the note with this writing and continue in the editor. You can also start
with just a title. A blank folder uses the vault root; **Save** stores further edits.
**Capture** sends a quick
thought to the configured inbox instead.

Unfinished titles and folders are kept in this tab for this vault when browser
storage is available. If a creation response is lost, **Check creation** safely
reuses the original request, including after a reload; it never checks or retries
automatically. Confirmed creation clears those saved details. If browser storage
is unavailable, keep the form open until creation is confirmed.

On a note, choose **Edit**, or **Open in external editor** on local
servers. The source editor opens with the writing surface visible on a narrow
screen. Its toolbar keeps **Save** nearby while scrolling; **Format** reveals formatting
commands, Spellcheck, and frontmatter controls; Escape closes the menu.
Frontmatter starts collapsed; **Show frontmatter** expands it and **Hide
frontmatter** folds it again without changing
the source or marking the note as edited. Find still searches the full source.
On desktop, **View** chooses **Write**, **Split**, **Preview**, or **Source**; **Type** offers
Book, Sans, or Monospace, with code always in monospace. Book and Sans follow the
reading type preference in both directions; Monospace remains an editor choice.
These choices are remembered in this browser. A browser without saved preferences
starts with Write and Book. Inactive prose syntax and blank-line spacing are softened without changing the
Markdown. An inactive leading heading that repeats the page title is folded in
writing mode. Moving the cursor into it or finding it reveals the exact source;
**Source** shows the original heading and syntax. On phones the View choice lives
inside Format alongside Type. Write centers the same reading measure and keeps Save in the
toolbar. Narrow screens keep Edit/Preview tabs above the title, with the type choice inside Format.

**Focus**, in the View menu, shows the title, prose, save state and Save. Press
Escape or tap the title to restore the surrounding controls; the view is
remembered in this browser. Draft recovery, conflicts, upload problems, and actionable sync notices
remain available in Focus.

Beside Save, a quiet state shows **Unsaved changes**, **Saving…**, or **Saved**.
After a confirmed save, the relative time updates without repeated announcements.
Typing while a save finishes leaves **Unsaved changes** visible. An unanswered
request shows **Save unconfirmed** alongside the existing retry message; errors
and conflicts keep their detailed messages and recovery actions.

**Format** also offers numbered lists, task lists, quotes, and heading levels 2
and 3. List commands convert existing list markers and preserve indentation;
applying the same format to a fully formatted selection removes it. Enter
continues Markdown lists and quotes; Enter on an empty item ends the list.

Below the editor, a word count updates after you pause typing and shows a separate
count for selected text. It counts words in Markdown source, including links and
code, excluding frontmatter and standalone punctuation. **Spellcheck**, inside
Format, enables your browser's spelling support and remembers your choice here. Available
languages and spelling suggestions depend on your browser settings.

Below the writing surface, **This note and this vault** contains History and
**Rename note**, which reveals the title field and Rename button. Rename changes the
filename and incoming wikilinks; Save changes the source text. The folder fields
in New note, the editor's Move action, and Library's bulk Move suggest existing
folders while allowing a new path or manual entry if suggestions cannot load.

When a management action requires saved text, the editor offers **Save first**
or Cancel. Other management actions are disabled while it runs. Cancel during
Save first cancels the follow-up action, although the save can still finish.
The editor keeps inputs and avoids navigating to an unconfirmed rename or move
destination if the response is lost or unreadable.

**Find**, or Ctrl/⌘ + F while editing, searches and replaces across the whole
source, including text outside the viewport. Enter and Shift + Enter move
between matches; Escape closes Find and returns to editing. On narrow screens,
Find switches from Preview to Edit. Replacements remain in the draft until Save
and can be undone while editing.

Hidden preview panes defer rendering requests so they do not compete with typing
or saving. Switching to Split or Preview renders the latest draft; resizing to
show the pane does the same.

**Retry preview** renders the current draft without saving. If rendering failed,
the previous preview is labeled outdated. Retrying disables the button and
returns focus to the preview when it disappears, unless you moved focus elsewhere.

The note title link returns from editing to reading, preserving the originating
workspace and reading position. This survives reloads, renames, and moves.
If the section was removed, reading position uses a proportional fallback.

If a write reply is lost, **Check outcome** checks the journaled attempt. A
confirmed result links to History. A restored reminder disappears when its
attempt is confirmed; the confirmation and History link remain visible on the
current page.

## Adjust settings

Settings groups portable configuration by purpose and shows readable names and
current values. Group links jump directly to each section without discarding drafts.
**Find a setting** narrows the list by name, group, key, or description; rows
with unsaved edits and pending confirmations remain visible even when they do
not match. Clearing the search restores the full list.
Upload sizes display and edit in MiB; conversion preserves exact byte counts and
refuses values that would require rounding to a whole byte. Choose **Edit** beside a
setting to reveal its controls; size and
age fields name their units. **Configuration details** contains the exact key,
type, and source file. Machine-local overrides remain visible as explanations of
why a setting cannot be edited here.

Save previews the change beside that setting before confirmation. Saving one
setting or choosing Refresh preserves unsaved edits in other fields, along with
focus and text selection. **Unsaved changes** identifies values still being edited.
Changing a value after preview requires another preview before it can be saved.

## Recover and resolve uncertain changes

**Actions** on a note contains Synthesize and Trash. Destructive confirmations
use the same application dialog as Undo: affected content and consequences are
shown with an explicit action button, Cancel, Escape, and focus restoration.
Sync decisions retain their preview and one-use receipt requirements.

History opens on recent changes with path search visible. **More filters** reveals
path matching, origin, content type, and page size. Active constraints remain visible
when those controls are collapsed.

History leads with a readable action summary; **Details** keeps the exact command
and entry identifier available. Choose **Preview restore** to inspect the change.
Recorded dates show a named month, full year, and time-zone offset in the browser's
local time, including restore previews and Undo confirmations.
For notes and templates, the preview highlights removed and added text and collapses
long unchanged passages. It labels the current version and the version after
restoring. Binary files, private state, and files above the comparison limits retain
their path and restore effect with an explanation of why text is unavailable.

If the editor encounters a changed note, it compares **Current note** with **Your
draft**. The comparison follows edits to the draft; expanding unchanged context or
full current text does not save anything.

Undo previews the recorded action, time, and affected paths. Confirmation is
bound to that entry and preview, so a newer change cannot become the target.
A stale preview requires another review. Use **History** for recovery, and
[Health and Daily Fixes](web-health.md) for vault maintenance.

When a write loses its response, the outcome is **unconfirmed**: it may already
have happened. This includes Trash, which stays on the note until success can be
established. For Trash, Synthesize, Library bulk changes, Property workbench
changes, portable settings, and Templates, choose **Check outcome**. The browser
checks the exact attempt against
the journal and identifies a confirmed History entry. An unconfirmed result can
mean the write is still running or recovery needs attention; check again, then
refresh current values and make a new preview if needed. The browser never
resends an unanswered write. Pending checks remain available after navigation or
reload in the same tab. Settings and Templates also offer **Check History in a
new tab**, preserving typed inputs.
A failed preview is reported separately because it submitted no change.

If creating a missing note is unconfirmed, **Refresh to check** reloads the page
to see whether the link is still broken; it does not submit creation again.
Saves and captures retain their draft during delayed confirmation. A slow save
says **Still saving…**; an unanswered write says **Save not confirmed**.
Capture offers **Check / retry capture**: retrying checks its recorded receipt
before appending anything, so a lost response cannot duplicate the thought.
Unanswered capture IDs survive reloads in the same tab when browser storage is
available. The editor's capture control uses the same receipt protection.
**Draft kept in this browser** describes a local copy; **Saved** beside Save confirms the vault state.
The **Attach files…** hint appears on focus or hover; images can also be pasted
and files dropped onto the editor. Save adds the staged attachments to the note.
**Save not confirmed** keeps Save available for a safe retry. Other uncertain
changes point to the applicable outcome check or current values before retrying.

Synchronization shows one summary and when the server checked it. Healthy
transport details start collapsed; pending work or problems open them automatically.
Expand **Synchronization details** for the exact check time and the separate saved,
packaged, acknowledged, and applied facts.

The shared header badge shows an incoming count (for example, **5 incoming**)
beside navigation, with the full review sentence available to assistive technology
and on hover. It links to review only when the server supplies that destination.
An empty status takes no space; stale copies and other problems retain their
explanations and a distinct warning treatment. Routine status stays on the Sync page. The status
refreshes after confirmed writes and polls pending work for up to one minute. It
stops while the page is hidden and ignores superseded replies.

## Explore Graph

Graph uses the same **Workspace** menu as the other pages. Search and its
Filter/Focus mode stay visible. **Refine graph** groups the facet picker, query
expression, and layout controls; it opens for incoming filters or advanced layout
options and shows an active marker when collapsed. A note-centered view keeps it
closed so the neighborhood remains visible on entry. Within it, **Filters** opens the picker
while active constraints stay visible. **Query expression** opens automatically for a
query loaded from a URL or saved view. **Graph layout** contains spread, minimum
degree, folder collapsing, isolation, label mode, and viewport controls.
On phones, the canvas appears before the selected-note details.
When opened from a note, Graph starts with that note and its immediate
neighbors; the note is selected and **Show whole graph** remains visible above
the canvas.

Choose a note in **Notes and folders in this view**, or use arrow keys on the
graph canvas to move through displayed notes in title order. Home/End select the
first/last note; Escape clears selection. **Open note** follows the selected
note. Choosing a collapsed folder in the list expands it. Both the list and
keyboard navigation respect filtering, isolation, and folder collapsing.

When `[home] note` is set, the Home note is drawn as a labelled star and the
whole-graph view opens framed on Home and its neighbours; a search, filter or
isolation opens on the fitted graph as before. **Centre on Home** in the
viewport controls returns to that framing. See
[Home and triage](workflows.md#home-and-triage) for the `/triage` page and
live `bn-query` blocks.

## Reference

- [Server commands](web-server-commands.md)
- [Rendering, attachments, options, and security](web-server-security.md)
- [Serving modes and capabilities](internals/serving-modes.md)
- [Contributor setup and browser verification](development.md)

## Daily Brief

The Brief lives at `/brief`. It is also the landing page at `/` until
`[home] note` names a Home note; from then on `/` opens Home, the navigation
leads with a **Home** link (`g` then `h`), and **Brief** (`g` then `b`) goes to
`/brief`. Removing or renaming Home outside bn makes Brief the landing page
again.

On writable servers, **Quick capture** appears above the recommendations, with
the input and Capture button visible on entry on phones. Keyboard and wikilink
hints appear while composing. A confirmed capture returns the field to one line,
keeps focus ready for the next thought, and shows a compact receipt with an inbox
link. **Captured this session** reveals up to five earlier receipts. Failed or
unconfirmed captures keep the draft and recovery instructions visible.

Recommended notes follow capture; maintenance stays farther down the page.
Each card shows its title, a short reason, excerpt, and **Another** action.
**Why this note?** sits beside those actions and opens the path and full reasons
underneath them; on a phone it keeps a row of its own.
Continue also shows the note's edit date when available. **Continue** offers
**Resume writing** in the browser on writable servers, or **Read note** on a
replica. **Rediscover** offers **Revisit note**; **Connect** names both notes and
their relationship, with **Explore connection** comparing their passages. These
actions work without an external editor. A note title opens the browser reader.
The configured capture inbox is excluded from Brief recommendations. Excerpts
prefer substantive passages over short introductions such as “Every Sunday:”.
Connect cards prefer a passage mentioning the shared connecting note, or the
source note for a direct connection. Long passages are clipped around that
mention; when no matching prose exists, the ordinary excerpt remains available.
This changes the excerpt, not the selected notes or ranking. Existing daily
cards retain their saved excerpts until replaced with Another or a new day's selection.
**Why this note?**
reveals its location and recommendation reasons; **Ask AI** expands the prompt.
Both start closed again when Another loads a replacement. Activity counts and
optional tool setup follow the recommendations.

When this browser has a remembered passage, Continue names the last section,
shows its excerpt, and offers **Continue here**. Resuming returns to that source
line with a brief highlight. These bounded hints are scoped to the vault and
browser; they are separate from draft recovery and do not change the note or its
recommendation ranking. If browser storage is unavailable, the ordinary excerpt
and navigation still work. Connect also previews a passage from each displayed
source, preferring their shared connecting note. If those previews cannot load,
the original card remains usable.

### Since your last review (watched views)

Watching a saved view (`bn views watch`, or the routes below) records its current
matches as already reviewed. Each time the Brief renders, every watched view is
evaluated against the current vault, so time-dependent and link-dependent
queries update without any file changing. A view that gained notes since it was
last acknowledged appears under **Since your last review** with its new notes.
This section is separate from the day's recommendation cards: it never changes
which notes Continue, Rediscover, or Connect selected, and opening the Brief
acknowledges nothing. With no watched views, nothing is evaluated.

**Watch a view** from the Library: open a saved view (from the saved-views strip
or with exactly its query; when several views share that query, the strip link
selects which one), open **Search actions**, and press **Watch “name”**.
The button is a toggle (`aria-pressed`); press it again to stop watching. Watched
views carry a small dot in the saved-views strip.

**Review** in the Brief. The section appears only when a watched view has new
matches or needs attention, and lists each view as *name — N new matches*.
Expand a view to see its new notes and open one; when you come back, the views
you had expanded are still expanded. **Open view** shows the full saved view in
the Library. **Mark reviewed** acknowledges exactly the notes shown, removes the
view from the section, and keeps focus in the list; a note that arrived after the
page loaded stays new and is mentioned in the confirmation. A view whose query
changed asks to be marked reviewed once to adopt its current matches; a button
pressed on a page loaded before the query changed (even by a hand edit
to `brainnotes.toml`) is refused with a request to
reload, so it never clears notes the new query added. While `brainnotes.toml`
is invalid, watching and marking reviewed are refused until it is fixed; **Stop
watching** still works. One that
no longer compiles shows its error and offers **Stop watching**, since the
Library cannot show its toggle; one that was removed or renamed offers it too. A read-only replica shows the section without its buttons.

The browser uses two JSON routes, both beside `/api/views`:

- `GET /api/views/watches` lists every watched view as `{view, status, error,
  matches, fingerprint, new: [{rel_path, title, path}], watched_at,
  acknowledged_at}`. `fingerprint` identifies the current query and search.
  `status` is `active`, `redefined` (the query changed; nothing is new until
  acknowledged again), `disabled` (the query no longer compiles), or `missing`
  (the view was removed or renamed). Reading never acknowledges.
- `POST /api/views/watch` takes `{token, action, name, paths, fingerprint}` with `action` one
  of `watch`, `unwatch`, or `acknowledge`, and answers with the re-evaluated
  list. `acknowledge` with `paths` marks only those notes reviewed, so a note
  that arrived after the list was shown stays new; without `paths` it
  acknowledges every current match. An `acknowledge` whose `fingerprint` no
  longer matches the view's definition is refused with a conflict and changes
  nothing; reload to see the current matches. An `acknowledge` with `paths` is
  also refused with a conflict while the stored baseline belongs to another
  definition (for example a query restored after a different one was adopted);
  only a whole-view acknowledgement adopts it. Watch and acknowledge are refused while
  some notes fail to load, so an unreadable note never drops out of a baseline.

`GET /api/views` reports `watched` for each saved view. Review state lives in
`.bnotes/watches.json` (under `--state-dir` when given), never in notes or the
view definition, and is not committed or undoable. Hosted servers can watch and
acknowledge; a read-only replica can list watches but refuses every change.

## Reading and quick interactions

**Quiet reading** hides the metadata, contents, and secondary reading panels;
**Book type** uses a serif face for prose and is the default for a new browser.
Turning it off selects Sans in reading and writing. Both preferences persist in this browser.
**Quiet reading** and **Book type** live under **Actions**.
The compact property summary sits beneath the title, with **All properties**
expanding the full editor there. A frontmatter title matching the heading stays
in All properties and is omitted from the two-property summary. Empty backlink and outgoing-link sections stay hidden.
A leading heading that repeats the page title is visually suppressed without
editing the Markdown. Printing retains a single title and the note body.

Hover deliberately over a note link to preview an excerpt. The eye button also
opens the preview by touch or keyboard; **Alt + Down** works on a focused link.
**Escape** or the corner close icon (**Close preview**) closes it and returns
focus to the control that opened it. Hover previews close when the pointer leaves,
unless focus is inside the preview. **Open note** preserves the originating Library search.
Previews are available in note bodies, backlinks, related notes, and Library
results. They do not record an open or send content to an agent.

On writable servers, **Capture** or **Ctrl/⌘ + Shift + Space** opens a small
capture dialog over the current workspace, including unsaved writing. Escape
keeps the capture draft; **Ctrl/⌘ + Enter** submits it. A confirmed capture closes
the dialog, restores focus, and offers an inbox link. Failed or unconfirmed
captures retain the text and the existing safe retry behavior. On the Brief, the
dialog uses the same live form as the inline capture area.

Related notes lead with the connection and excerpt. **Why, and more actions**
contains the supporting details and the lesser actions; common filler words are omitted from textual
match explanations. Unconfigured AI appears as an optional setup disclosure.
Short confirmation and card transitions respect reduced-motion preferences.

Select up to 8,000 characters in a note and choose **Write a thought** in the
small floating toolbar (or press **Alt + Enter** with the selection focused).
With a mouse or trackpad, the bar follows the selection above it, or below when
there is no room above. Long selections use a free side gutter; when the
selection fills the viewport, scroll to its edge or use **Alt + Enter**. Touch
devices keep the bar docked at the bottom, clear of native selection handles.
The composer keeps your quotation and source visible while you write. **Save
thought…** suggests an editable title; **Save thought** creates a Markdown note
with the quotation, a source wikilink, and your writing. **Back to your passage**
restores the selection and reading position. Escape also returns to reading,
keeping unfinished writing in this tab. Selecting the same passage again restores
its draft; different passages have separate drafts. After an uncertain response,
**Check creation** checks the original request without duplicating the note,
including after a reload. This action is available on local and hosted writable
servers. Ordinary reading loads the composer only when you select a passage.

Confirmed captures briefly show **Captured ✓** on the button, and pinning marks
the control in place. The editor starts quietly and reserves its status line for changes, save feedback, and errors.
Brief cards show a remembered section or the note's actual modification date
when available; hover the date for the exact timestamp. Connection previews
highlight the connecting reference, and a saved thought displays links back to
its sources.

## Keyboard shortcuts

Open **Workspace → Keyboard shortcuts** or press **?** for the complete sheet.
**Single-key shortcuts** in Workspace is on by default. Turning it off disables
character shortcuts, including `/`, across pages and tabs in this browser
(`bn.shortcuts` in local storage). Modifier shortcuts and native control keys
remain available. If storage is unavailable, the toggle still applies to the
current page. The sheet remains available through its button, including in the editor and on
Broken links. Leave Focus view first to reach Workspace.

| Keys | Action |
| --- | --- |
| `g` then `b`, `l`, `t`, `p`, `g` | Brief, Library, Threads, Pinned, Graph; finish within one second |
| `j` / `k` | Focus the next / previous visible Library result, Pinned note, or thread |
| Enter / `o` | Open the focused row's link |
| `x` | Toggle that row's selection checkbox, when present |
| `e` | Activate Edit on a note |
| `/` | Focus the page's search; Escape returns to the previous control |
| `?` | Open the shortcut sheet |
| Ctrl/⌘ K | Search notes and actions |
| Ctrl/⌘ Shift Space | Capture; Ctrl/⌘ Enter submits inside capture |

Character shortcuts yield while typing, composing text, in open dialogs, in the
editor, or on the Graph canvas/list. They ignore held-key repeats and handled
keys. Navigation activates the existing links and buttons, so unavailable
controls remain inert in hosted and read-only modes. List highlights are actual
link focus; native buttons, checkboxes and disclosures retain their keyboard
behavior.

Ctrl/⌘ K remains available while a note preview is visible. Close any open modal
dialog before opening Search or the shortcut sheet.

Control Space requests suggestions in a query expression. With a selected reading
passage focused, Alt Enter opens **Write a thought**.

In the switcher, ↑ / ↓ select, Enter opens, Alt Enter keeps beside, and Escape
closes. Besides notes and saved views it lists every destination and the
actions the current page offers — on a note: edit, pin or unpin, quiet reading,
copy its wikilink or URL, open it externally, and its history. Start with `>`
to list actions only; nothing is searched and nothing is offered for creation.
When a search finds no note, the switcher shows the closest titles instead,
marked **Close match**, so a misspelled or half-remembered title still opens. On a previewable note link, Alt ↓ opens its preview; Escape closes it.
Escape also closes a side reference while focus is inside it. Graph's canvas uses
arrows to browse, Home / End for first / last, Enter / Space for neighbour labels,
and Escape to clear selection. The Graph list uses native selection keys and
expands a selected folder; use **Open note** to open the selected note. Pinned drag
handles use ↑ / ↓ to reorder and Escape to cancel dragging.

In the editor, Ctrl/⌘ S saves, F finds, B makes bold, I italic, E inline code,
Alt K a Markdown link, Shift K a wikilink, Shift 8 a bullet list, and Alt 1–6
headings. Ctrl/⌘ Z undoes; Ctrl/⌘ Shift Z redoes (Control Y also redoes on
Windows/Linux). Completion uses ↑ / ↓, Enter and Escape. Escape leaves Focus;
editor tabs use ← / → and Home / End. The sheet also describes native Tab,
Shift Tab, Enter and Space operation. Properties rows use ↑ / ↓ to move, Space
to select, and Enter to edit; Escape closes the editor or clears selection.
Reading sidebar resize handles use ← / → (Shift for larger steps); side-reference
resize handles also use Home / End for minimum / maximum width. Capture wikilinks
and filter suggestions use arrows, Enter and Escape; Ctrl/⌘ Enter submits Ask AI.

## Thinking workspace

Use **Search** in the header or **Ctrl/⌘ + K** from any workspace to find notes,
recently visited notes in this browser, saved views, and actions. Arrow keys choose a
result, Enter opens it, and Escape returns focus to your writing. Search covers
the vault independently of the current Library filters. With a query entered,
**Create “…”** and **Search in Library** are the last rows, reachable with the
same arrow keys as results. Create opens a reviewable creation form; Search in
Library carries the text into Library. Creation is absent on read-only replicas.
The footer shows Enter, Alt Enter (keep beside), and Escape on devices with a
fine pointer. On touch devices it offers **Keep beside** when a note is selected.
The header's close icon is named **Close search** for assistive technology. The editor uses
**Ctrl/⌘ + Alt + K** for Markdown links; **Ctrl/⌘ + Shift + K** still inserts a wikilink.

**Explore connection** in the Brief, Related Notes, or selected graph note opens
both notes together. Passages mentioning the other note or connecting note are
preferred; otherwise the opening prose is shown. The connecting note is a link,
and each source title opens the full note. Previewing a connection does not
record an open or change the notes. On writable servers, **Write a thought about
this connection** opens a writing area beneath the passages. Write first, then
choose **Save thought…** to review an editable title suggested from the first
sentence, then **Save thought** to save. Both source links are included automatically.
After confirmed creation, the saved thought appears beneath the source pair.
**Keep exploring** returns to the same place with focus on the connection you
opened; **Open note** opens the new note. An uncertain response keeps the form
and offers **Check creation** using the same request. Unfinished writing and an
unconfirmed creation receipt are kept in this tab; reopen the same connection after reloading to
recover them. Short link-list passages include nearby substantive prose, and the
matching reference is highlighted.

Search results include a matching passage with highlighted words. **Alt + Enter**,
or **Keep beside**, opens the selected note as a reference while preserving unsaved
writing.

A link preview's **Keep beside this note** action keeps a reference visible while
you read or write. It remains open across navigation and browser sessions for this
vault; close it with **Close reference** or Escape while focus is inside it. Desktop uses a
side panel with a draggable divider (also adjustable with arrow keys); its width is
remembered in this browser. Opening and resizing it preserves the visible reading
passage. Phones use a panel below the reading area that can collapse to a small
strip. References show bounded plain-text passages, with a full-note link for
longer notes. No attachments or
agents are loaded by a reference preview.

Reading and writing places are remembered for up to 32 recent notes in this
browser, scoped to the vault. Reopening a note resumes the last passage; an
explicit section link or editor return position takes precedence. The Brief's
Continue card uses the remembered passage too. **Workspace → Forget remembered
places** clears these positions, recent search notes, and the side reference for
this vault, without clearing drafts or pending creation receipts. If browser
storage is unavailable, normal reading and writing remain available.

The Brief's capture field starts as one line and expands on focus or when it
contains a draft. Capture and recommendations remain first. **Vault overview** expands
health, pinned notes and recently modified notes. Reading uses a distinct title
aligned with the prose, compact property presentation, and the existing Quiet
reading and Book type preferences. Interaction motion respects reduced motion.

Graph uses muted folder colors, named in the legend beside the canvas; different
folders may share a color. Quiet links and regular labels keep notes prominent
until you hover or select them. The selected list row uses theme colors where
the browser supports option styling; Safari keeps its system highlight.
Labels wrap at word boundaries. Selecting a
note in **Focus** mode gently centers it without changing zoom or rearranging
nodes; ordinary Filter mode preserves the viewport. Reduced motion makes these
viewport changes immediate. Titles also travel into notes from Library, Brief, Pinned, search, preview,
and the saved-thought composer. These title transitions are enabled
only in browsers supporting cross-document view transitions, and only when
reduced motion is off.

### Thoughts beside their source

A thought created from a selected passage leaves an expandable **Your thought**
marker beside that passage. Multiple thoughts at the same passage share a count.
**Read beside this passage** opens the saved note as a reference. Reload reconstructs
these associations from the ordinary `From [[source]]` line and literal quotation
in the saved note, including older thoughts created with that format. Source files
are never annotated or rewritten, and the normal wikilink rename/move behavior
keeps provenance connected.

Only a unique match in the current rendered prose receives a marker. Changed,
deleted or repeated quotations remain under **Thoughts from earlier passages**
with their quotation and saved-note link, without guessing a location. Discovery
is bounded to 50 matching notes per source; the references list still includes all
linked notes. An unrelated blockquote or an ambiguous source link is not attached.

A note preview kept beside the page retains its title and excerpt while the fuller
reference loads. Connection comparisons and new thought markers use short transitions
that respect reduced motion.

## Threads

[Threads](web-threads.md) keep a question, collected passages, source links, commentary,
and a draft in one portable Markdown note. Start one from the Threads navigation
link, collect from a note or selected passage, and resume it from Daily Brief.
