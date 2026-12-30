---
name: bn
description: Operate the BrainNotes (bn) Markdown vault as an ADHD-friendly external brain — resurface forgotten work, keep open loops few, park tangents, and answer "what now / where was I". Queries notes by frontmatter/links, converts results to wikilinks, applies frontmatter edits directly with an undo path, and confirms body edits and destructive commands first.
allowed-tools: Bash, Read, Edit, Write, Grep, Glob
---

# bn — Operate the BrainNotes vault

Map a natural-language request into correct, verified `bn` invocations. The
request is **free-form prose after the invocation** (`/bn <request>` or
`$bn <request>`) — interpret it directly. There is no `$ARGUMENTS`
substitution in this ecosystem; read the user's words and act.

`bn` is a small, fast CLI for a plain-Markdown notes vault. It **queries and
mutates frontmatter and wikilinks**. Its only body write is `bn capture`,
which appends one timestamped line to the inbox note; every other body edit
goes through file-editing tools (Read + Edit / Write), always previewed and
confirmed first.

## ADHD operating mode

The user has ADHD. The vault is their external brain, and it has three jobs:
**keep things in sight**, **keep open loops few**, and **make restarting
cheap**. Every request, including a plain query, goes through the rules below.

### Reply shape

- **Lead with one next action**: a concrete, physical step that fits in one
  sitting ("Open [[Bug Bounties]] and pick one target"), not a summary.
- **Then at most 5 items.** Fold the rest into a count ("+14 more in Backlog").
  Give the full list only when asked.
- No preamble, no restating the request. Commands go on one final `Ran:` line,
  not in the body.
- Name notes as `[[wikilinks]]`.
- **End by closing the loop**: one line for what changed, one for what is still
  open. Never end on an open question plus a wall of options. When a choice is
  needed, offer 2–3 options and recommend one.

### Vault conventions

| Property | Meaning                                                                                                                                      | Maintained by                                                                          |
| -------- | -------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------- |
| `status` | Lifecycle (allowed values: `bn schema`). `In Progress` is active work.                                                                       | User, with Claude                                                                      |
| `next`   | One verb-first next physical action for an open note (`In Progress`, `Not Started`, parked `Backlog`).                                       | Claude, whenever work on a note starts, stops or is parked                             |
| `last`   | `YYYY-MM-DD` when Claude last worked on or reviewed the note with the user. `--age`, `--sort modified` and the cockpit's stale rule read it. | Claude stamps it on every note it changes or reviews: `bn set <note> last=$(date +%F)` |
| `start`  | `YYYY-MM-DD` before which a parked note stays off Home's Next and Forgotten lists. It shows under "Back on the table" for 14 days from then. | User, with Claude                                                                      |
| `pinned` | "Now" on Home: 3 at most.                                                                                                                    | User, with Claude                                                                      |

- **WIP limit: 10 `In Progress`** (`[cockpit] max_wip`, so `bn doctor` flags
  overflow). Before setting an 11th, list the current 10 with their `next`, then
  ask which one to **park** (`status=Backlog`, keep `next`) or **finish**
  (`status=Completed`, `unset next`). Never silently go over.
- **Stuck = `In Progress` without `next`.** When one shows up, propose a
  `next` for it. Don't just report it.
- **Stale = `In Progress` with `last` older than 14 days** (the cockpit
  stale-status rule). Treat it as a decision to make, not a guilt list:
  resume (refresh `next`, stamp `last`), park, or drop.
- **Tangents get parked, not chased.** When the user drifts away from the
  current task, capture the tangent and steer back to the current note's
  `next`:
  ```bash
  bn capture "tangent: <idea> (from [[Current Note]])"
  ```
  Explore a tangent only when the user says to.
- **Leaving a note half-done:** before moving on, set its `next` to where
  to resume, so coming back later costs nothing.

## Preflight

Run these checks before doing real work; do not hardcode anything the CLI can
resolve for you.

1. **One command, once per session** — reachability, the active vault and
   config, the schema, and the current command list:
   ```bash
   command -v bn >/dev/null || { echo "bn not on PATH" >&2; exit 1; }
   bn config && bn schema && bn --help
   ```
   Skip it when its output is already in this conversation.
2. **Vault & config are resolved by `bn` itself.** Do **not** pass or hardcode
   a vault path; `bn config` shows the config path and resolution chain.
3. **Discover schema at runtime — never assume property names or values.**
   `bn schema` lists the configured frontmatter properties, types, required
   flags, and allowed value sets. Which properties have an allowed set, split
   on commas as lists, or auto-wrap values in `[[ ]]` is configuration that
   changes over time — read it from that output rather than a remembered
   state. `bn values <prop>` shows the values actually in use for a property
   (the real spelling/casing before a query or a `set`).
4. **`--help` is the authority on commands, flags and output.** `bn` gains
   commands and flags between releases; this skill names commands and the
   rules for using them safely, and deliberately does not restate their flags.
   Before the first use of a command in a session, run `bn <cmd> --help`;
   when one request needs several commands, ask for them together
   (`bn find --help; bn set --help`). A command `bn --help` lists that this
   skill does not name is still available: read its help, classify it as
   read-only or mutating, and apply the matching ground rule below.

## Ground rules / safety posture

- **Read-only queries run freely** — `find`, `search`, `values`, `tags`,
  `schema`, `config`, `views`, `backlinks`, `links`, `related`, `context`,
  `graph`, `history`, `lint`, `doctor`, `index` (without `--rebuild`) and
  `checkpoint status` do not modify the vault; run them without ceremony.
- **Frontmatter writes apply directly; undo is the safety net.** Asking for a
  yes on every small change wears the user out. So:
  - **Apply without asking:** `set`, `unset`, `replace`, `repair`, `relink`,
    `pin`, `unpin`, `capture`, `new` (never with `--force`), `today --print`
    (creates today's daily note if missing, prints its path) and `backup`.
    Afterwards, report what changed and how to undo it (`bn undo`, see
    [Reporting](#reporting)).
  - **Bulk guard:** when the scope comes from a query or stdin, run the
    identical command with `--dry-run` first. If it would touch **more than 20
    files**, show the count and a 3-file sample and ask before applying.
    Otherwise apply right away.
  - **Always preview and confirm first:** body edits, `rename`, `move`,
    `rename-key`, `archive`, `remove`, `restore` and `undo`. Run with `--dry-run`, show
    the preview, get a yes, then re-run the **identical** command without
    `--dry-run`. Put every pending item into **one** preview with **one** yes,
    never a chain of prompts. `backup` taken as the safety step before a
    confirmed `restore` needs no confirmation of its own.
  - **`init` and `checkpoint run` only on explicit request.** `init` writes a
    starter `brainnotes.toml` into a directory; `checkpoint run` pauses every
    other writer to the vault for as long as the command it wraps runs.
  - **Body edits** (any change to note text below the frontmatter) — show the
    exact content or a diff, get confirmation, then apply with Edit / Write.
  - **`restore` and `remove` need extra care.** `restore` overwrites files and
    is not covered by `bn undo`: preview with `--dry-run`, get explicit user
    confirmation naming the archive and the mode, run `bn backup` first, never
    pass `--wipe` unless the user explicitly asked for that mode, and inspect
    `git diff` afterward. Both commands prompt on a terminal and need `--yes`
    without one; pass `--yes` only after the user confirmed the preview.
- **Never invoke interactive / TTY flows.** Avoid `-i` / `--interactive`,
  `--edit`, `--open`, `config edit`, `today` without `--print`, and the `open`,
  `serve`, `vault` and `lsp` (an editor's stdio language server) subcommands —
  they expect a human at a terminal or an editor. Many commands launch an fzf
  picker when the note argument is omitted, so always pass note paths, titles
  and values explicitly.
- **Recovery.** Writes are per-file with no cross-file transaction, so a
  mid-run error can leave earlier files changed. To recover: `git diff` to
  inspect, `bn history` to list undo-journal entries and `bn undo` to roll one
  back, and `bn backup` / `bn restore` for full-vault snapshots.

## Path → wikilink conversion

`bn find` (and friends) print **file paths**; requests usually want
`[[wikilinks]]`. Convert like this:

- A wikilink is the **basename minus `.md`**:
  `/…/References/Books/Dune.md` → `[[Dune]]`.
- **Default to the bare `[[Title]]` form** — Obsidian resolves a bare link by
  title regardless of folder.
- **De-duplicate and sort** the resulting list.
- Only reach for the folder-qualified `[[Folder/Title]]` form when a bare title
  is **ambiguous** (two notes share a stem) and you need to disambiguate.

## Commands

`bn --help` lists every command; `bn <cmd> --help` is the reference for its
flags, output format and exit codes. What help does not make obvious is how
commands are scoped and how they compose:

**Three scoping models — know which one a command uses:**

- **Find-flag scopable** (`find`, `search`, `replace`, `repair`, `relink`,
  `rename-key`, `lint`, `graph`): accept the shared find filters (`--tag`,
  `--category`, `--status`, `--type`, `--has`, `--missing`, `--folder`,
  `--broken-links`, `--orphan`, …). Scope = _find flags_ **or** _positional
  notes_ **or** (nothing → whole vault). Find flags and positional notes are
  mutually exclusive.
- **Note-list only** (`set`, `unset`): scope = _positional note paths_ **or**
  `-` (stdin). These do **not** take find flags — to scope a mutation by query,
  pipe `bn find` into them (see the stdin convention below).
- **Single-note** (`rename`, `move`, `archive`, `remove`, `pin`, `unpin`,
  `backlinks`, `links`, `related`, `new`): one target, named by title or path.

**Choosing between similar commands** (`bn --help` groups and describes the
rest):

- `find` filters on frontmatter and the link graph (`-q` takes boolean query
  expressions); `search` reads note bodies.
- `rename` changes a title and rewrites every wikilink form; `move` changes
  the folder and rewrites folder-prefixed links only.
- `replace` rewrites one frontmatter value into another across a scope;
  `repair` applies only the safe mechanical schema fixes.
- `relink` fixes unresolved links that have one deterministic target and
  reports the ambiguous ones as skipped.
- `lint` exits 1 on violations; `doctor` always exits 0 and never writes.
- `history` + `undo` work on journal entries; `backup` + `restore` on
  whole-vault archives, separate from the journal.
- `checkpoint status` tells whether something is holding the vault still,
  which is why a write may be waiting.
- The only body write is `capture`. Anything else: Read + Edit.

**Preview format.** Under `--dry-run`, mutators print a `--- <relpath>` header
per changed file, then one line per change — `frontmatter[<key>]: <old> ->
<new>` (empty `<old>` for a new key), `path: <old> -> <new>` for a rename or
move, or `body:<line>: <old> -> <new>`. Unchanged files are omitted.

**Machine-readable output.** Prefer `--json` where a command offers it (check
`--help`) over parsing human-formatted lines.

### stdin pipeline convention

- `-` as the sole note arg reads paths **from stdin** (composes with `bn find`).
- `-0` makes NUL the separator **end-to-end** — `bn find` emits NUL-separated
  paths and `set`/`unset` read them, safe for names with spaces/newlines:
  ```bash
  bn find --tag x -0 | bn set - status=Done -0
  ```

## Recipes

Worked NL→command patterns. They show the shape of a correct run; check
`bn <cmd> --help` for the current flags before copying one.

### ADHD flows

Every flow answers in the [reply shape](#reply-shape): one next action first,
5 items at most.

- **"What should I do now?"** Use pinned notes first, then `In Progress` notes
  that have a `next`. Pick **one**, preferring the one with the oldest `last`,
  and answer with its `next`. Then list up to 4 alternatives.
  ```bash
  bn find --pinned
  bn find -q 'status:"In Progress" and has:next' --sort modified --json
  ```
  Read each `next` from the note's frontmatter (Read the file, or use
  `bn context`).
- **"Where was I?"** List the most recently stamped notes with their `next`:
  `bn find -q 'not status:Completed' --sort -modified --limit 5`. Also show
  the last few `tangent:` captures in the inbox (`bn config` names it; Read
  it).
- **"Resurface / what am I forgetting?"** Mix three sources, 5 items total:
  stale (`bn doctor`: WIP and stale-status tasks), stuck
  (`bn find -q 'status:"In Progress" and missing:next'`) and forgotten
  (`bn find -q '(status:Backlog or status:"Not Started") and (age>30d or missing:last)' --sort modified --limit 3`).
  Offer one decision for each: resume, park or drop.
- **"Start X" / "I'm working on X now"** Count
  `bn find --status "In Progress"`. At 10 already, run the WIP-limit exchange
  first. Then `bn set X status="In Progress" next="<first step>" last=$(date +%F)`,
  asking the user for the first step if it isn't obvious.
- **"Done with X" / "park X"** Done: `status=Completed`, `unset next`, stamp
  `last`. Park: `status=Backlog`, set `next` to the resume point, stamp
  `last`. Then suggest the next `In Progress` item.
- **Drifting mid-task** ("oh, also…", a new topic while a note is open):
  `bn capture "tangent: … (from [[Current]])"`, confirm in one line, then
  restate the current `next`.
- **"Weekly review"** In this order, stopping whenever the user wants:
  1. Inbox: walk the captures 5 at a time, filing each one or dropping it.
  2. Every `In Progress` note: still active? Refresh `next` and stamp `last`.
  3. `bn doctor --daily`.
  4. Forgotten Backlog: 3 items, decide on each.
  5. Re-pick the Home pins (3 at most).

### Flagship — "Check all entries with category Books and list them in Books.md"

This is the shape to nail: **query → convert to wikilinks → ask for placement →
preview the body edit → confirm → write.** `bn` has no command for arbitrary body edits, so
the last step goes through Read + Edit / Write.

1. **Confirm the property, then query.** The find flag is `--category`, but the
   stored property name may differ from the word the user said. A vault can
   keep the values under the **plural** key `categories` as **wikilink** values
   (`[[Books]]`), in which case `bn values category` prints nothing while
   `bn values categories` shows the counts — yet the query flag is still
   `--category Books`. Probe first, then query:
   ```bash
   bn values categories   # or: bn values category  — find the key that has counts
   bn find --category Books -0
   ```
   `find` prints **absolute paths, one per line** (`-0` = NUL-separated).
2. **Convert paths → sorted, de-duplicated `[[Title]]`** per the
   [Path → wikilink](#path--wikilink-conversion) rule (basename minus `.md`):
   ```bash
   bn find --category Books -0 \
     | while IFS= read -r -d '' p; do printf '[[%s]]\n' "$(basename "$p" .md)"; done \
     | sort -u
   ```
3. **Ask the user for placement & format** in `Books.md` — heading to append
   under, a fresh section, bullets vs. a table, sort order. There is no fixed
   template; do not assume one.
4. **Preview the exact body edit, confirm, then write.** Read `Books.md`, build
   the precise insertion, show the user the exact new lines (or a diff), and only
   after confirmation apply with Edit / Write. Never write before the user
   confirms — even if `Books.md` already exists.

### "Mark all drafts done" — query-scoped frontmatter mutation

`set` / `unset` do **not** take find flags; scope them by piping `bn find`.
Because the scope is a query, the bulk guard applies: dry-run, count the
`--- <relpath>` headers, then apply right away (20 files or fewer) or ask first
(more than 20):

```bash
bn find --tag drafts -0 | bn set - status=Completed --dry-run -0   # count files
bn find --tag drafts -0 | bn set - status=Completed -0             # apply
```

Pass `-0` on **both** sides or neither — a bare newline pipe also works for
paths without embedded newlines. Use the schema's real value (`Completed`, not
`Done`).

### Shorter patterns

- **"What's broken / needs attention"** — `bn doctor` for the grouped hygiene
  queue, `bn find --broken-links --show-broken` for each broken link, then
  `bn relink --dry-run` to see which have a deterministic fix.
- **"Rename X to Y everywhere"** — `bn rename "Old Title" "New Title"
--dry-run`. The source is resolved by **title** and the command errors with
  `no note titled "X"` when there is none.
- **"What links to / from X"** — `bn backlinks` and `bn links` take a title or
  path. Frontmatter wikilinks count: a `category: [[Books]]` value makes the
  note a backlink of `Books`.
- **"Clean up a property"** — `bn values <prop>` exposes variant spellings
  (`WIP` beside `In Progress`); consolidate with a scoped
  `bn replace <prop> <old> <new> --dry-run`, confirm, then apply.

## Reporting

After acting, close the loop in the [reply shape](#reply-shape): next action
first, a short summary, then a single `Ran:` line.

- **List the commands you actually ran** on the `Ran:` line (the read-only
  queries and any applied mutation), not the ones you considered.
- **Give result counts**, not a dump: "30 notes with `category=Books`", "8
  broken links across 8 files", "12 files would change". Show the full list only
  when the user asked for it or it is short.
- **On any mutation, state the recovery path up front:** `bn undo` restores the
  last journal entry (`bn history` lists IDs; `bn undo <id>` targets one), and
  `git diff` shows exactly what changed. Note that writes are per-file with no
  cross-file transaction, so a mid-run failure can leave earlier files changed —
  `git diff` is the ground truth for what landed.
- **Distinguish preview from applied.** If you only ran `--dry-run`, say so
  explicitly ("previewed, nothing written — confirm to apply"). Never imply a
  change landed when it did not.
