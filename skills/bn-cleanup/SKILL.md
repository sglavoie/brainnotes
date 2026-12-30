---
name: bn-cleanup
description: Run one short, resumable cleanup pass over the BrainNotes vault so Home.md's sections stay short and true — stuck In Progress notes, inbox captures, unfiled notes, forgotten backlog — proposing fixes in batches of 5 and logging each run in "Home Log.md". Use for /bn-cleanup or "clean up Home".
allowed-tools: Bash, Read, Edit, Write, Grep, Glob
---

# bn-cleanup — one short pass over Home

Home.md is mostly live `bn-query` blocks: its lists show what the vault holds.
So this skill mostly fixes the **notes** those queries surface, and only now and
then suggests an edit to Home.md itself. Each run is a **short pass** of about
10–15 decisions. It picks up where the last run stopped and logs where it ended.

**Everything in the `bn` skill applies here**: the reply shape, vault
conventions (`status`, `next`, `last`, `pinned`, WIP limit 10), preflight, the
safety posture, and reporting. Read it first
(`../bn/SKILL.md`, beside this skill) unless it's already in this
conversation. This file only adds the cleanup loop.

## 1. Start: read the state

1. Run the `bn` preflight (once per session).
2. Read `Home.md` (from `bn config`: `[home] note`) and the newest entry in
   `Home Log.md` at the vault root. Its `Resume:` line says which section the
   last run stopped in and what it deferred. If the log doesn't exist, this is
   the first run.
3. Take the **before counts**: one `bn find -q '<expr>' | wc -l` per section
   query in the table below, plus the number of capture bullets in the inbox.
   Run every bn command from a directory outside any repo; the vault comes from
   `BNOTES_VAULT`.

## 2. Work the sections in order

Start in the section named by `Resume:`, or with Stuck. Move to the next one
when a section is empty or done. Stop at about 15 decisions in total, even
mid-section.

| # | Section | Query | Per-note options (recommend one) |
| --- | --- | --- | --- |
| 1 | Stuck | `status:"In Progress" and missing:next` | set a `next` (propose a concrete verb-first one) · park (`status=Backlog` + `next`) · done (`status=Completed`, `unset next`) |
| 2 | Inbox | bullets under `[capture] heading` in the inbox note | promote to a new note (name its folder) · append to an existing note (name it) · drop |
| 3 | Unfiled | `filed:false` | file under a hub (add `[[Hub]]` to `categories`, or to `area` for areas) · link it from an existing note · archive (`bn move` to `Archive/`) · remove |
| 4 | Forgotten | `(status:Backlog or status:"Not Started") and (age>30d or missing:last) and (missing:start or start<=today)` | resume (`status="In Progress"` + `next`, which triggers the WIP check) · keep parked (refresh `next`) · defer (`start=<date>`) · drop (`status=Completed` or remove) |

Also watch for these while you work:

- **Stale In Progress** (`last` older than 14 days, or missing): handle it
  together with Stuck, with the same options.
- **Pins**: when more than 3 notes are `pinned:true`, or a pin is `Completed`,
  propose unpinning in the same batch.
- **Misplaced notes**: when the vault has a folder rule (see below), list the
  notes at its root (`find <vault> -maxdepth 1 -name '*.md'`) and propose
  `bn move "<note>" <folder>` for those the rule doesn't keep there.

### How to work out a recommendation

- Read the note (first ~40 lines) before recommending anything. Never guess
  from the title alone.
- **Hub for filing**: start with the hubs linked in Home's Browse section. Run
  `bn related "<note>" --limit 10` and look at which hubs those related notes
  sit under (`bn values categories` gives the real spellings). Recommend the
  hub most of them share. Offer a second choice when it's close.
- **Folder** (promoted captures, misplaced notes): follow the folder rule in
  the vault's own `CLAUDE.md`, at the vault root `bn config` prints. Create
  the note with `bn new --folder <folder>`, or Write it there when no template
  fits. With no such rule, omit `--folder` and leave root notes where they are.
- **`next`**: one physical step that fits in one sitting, taken from the note's
  content ("Read chapter 4 and note 3 takeaways"), not "continue".

### Batches

Show **5 items per batch**. Give each item one line with the note as a
`[[wikilink]]`, a 3–8 word reason, and the recommended action, plus one
alternative when it's close. Then ask for **one** reply for the whole batch.
Accept forms like `ok`, `ok except 3: park`, `skip 2`, or `stop`.

Applying the batch follows the `bn` skill's rules:

- Frontmatter writes (`set`, `unset`, `pin`, `unpin`, `replace`) apply right
  after the yes. Stamp `last=$(date +%F)` on every note you change or decide
  to keep.
- `move`, `rename`, `remove`, and body edits (inbox promote/append/drop,
  Home.md edits) need `--dry-run` or an exact diff in the batch preview. The
  batch's single yes covers them only if that preview showed them.
- Skipped items count as deferred: write them in the log so the next run sees
  them again first.

### Home.md suggestions (rarely)

Suggest an edit to Home.md itself only when the run turned up a reason for it:

- A hub you filed 3 or more notes under this run is missing from Browse.
- A Browse link is broken.
- A section's query keeps surfacing noise.
- Home has no link to `[[Home Log]]`.

Put it in the last batch as an exact diff. Never reorder Home.md
unprompted.

## 3. End: log and close the loop

1. Take the **after counts** with the same queries.
2. Write the log entry at the **top** of `Home Log.md`, just under the H1.
   This is the tracking the user asked for, so it needs no separate yes. On
   the first run, create the note with frontmatter `title: Home Log` and an H1
   `# Home Log`, and propose adding `[[Home Log]]` beside the Triage/Health
   links in Home's Process section (as a diff in the last batch), so the log is
   filed and not orphaned.

   ```markdown
   ## 2026-12-08

   - Counts: stuck 3→0 · inbox 6→2 · unfiled 24→19 · forgotten 22→22 · pins 1
   - Done: set next on [[A]], [[B]]; filed [[C]] under [[Tech]]; promoted 2 captures
   - Deferred: [[D]] (needs the user to decide whether it's still wanted)
   - Resume: Unfiled, from [[E]]
   ```

   `Resume:` names the section the next run starts in, and the note if the run
   stopped partway through one. Once all four sections are empty, write
   `Resume: Stuck (all clear)`.
3. Reply in the `bn` skill's reply shape:
   - Lead with the one next action (usually the first `next` you set, or the
     top deferred decision).
   - Then the before→after counts in one line.
   - Then what changed, with `bn undo` / `git diff` as the recovery path.
   - Then what is still open (the `Resume:` line).
   - End with `Ran:`.
