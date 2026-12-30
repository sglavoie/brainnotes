---
name: bn-ingest
description: File what came up in this conversation into the BrainNotes vault — extract the facts, decisions, ideas and to-dos worth keeping, find the existing note each one belongs in (a new note only when nothing fits), and apply the whole plan after one preview and one yes. Use for /bn-ingest, "file this", "save this to my notes", "ingest this conversation".
allowed-tools: Bash, Read, Edit, Write, Grep, Glob
---

# bn-ingest — file the conversation into the vault

Turn what was said in this conversation into durable notes. **Existing notes
come first**: a fact appended to the right note gets found again, but a new
note nobody links to gets lost. Create a note only when no existing note fits.

**Everything in the `bn` skill applies here**: the reply shape, vault
conventions (`status`, `next`, `last`, `pinned`, WIP limit 10), preflight, the
safety posture, and reporting. Read it first (`../bn/SKILL.md`, beside this
skill) unless it's already in this conversation. This file only adds the
ingest loop.

## 1. Extract the nuggets

Read the conversation (or just the part the user pointed at: "file the last
bit", "just the decision") and list the **nuggets**: things worth finding
again in a month.

- **Keep**: decisions and why they were made, facts learned, how-tos that
  worked, ideas, open questions, to-dos, references (URLs, commands, names).
- **Drop**: chit-chat, dead ends you abandoned, anything already in the vault
  (check before proposing), and secrets (tokens, passwords, keys): never file
  those, even when asked. Say that you left them out.
- One nugget = one self-contained statement that makes sense without the
  conversation. Rewrite it so: "use the plural key" becomes "The vault stores
  categories under the plural key `categories`, as wikilinks."
- To-dos become a `next` on the note they belong to, not a body line, when
  that note is open (`In Progress`, `Not Started`, `Backlog`).

Expect 1–10 nuggets. If there are more, file the 10 that matter most and
offer the rest in a second pass.

## 2. Find a home for each nugget

For each nugget, in this order, and stop at the first good fit:

1. **A note already named in the conversation**, or the note being worked on.
2. **Search**: `bn search` on the nugget's 2–3 most distinctive terms, and
   `bn find` on the matching category/tag (`bn values categories` gives the
   real spellings). Read the top 2–3 hits (the first ~40 lines) before you
   choose. Never pick from the title alone.
3. **Neighbours of a near miss**: `bn related "<candidate>" --limit 10`
   surfaces a better-fitting note than the first search hit.
4. **A new note**, only when nothing above fits. Create it from a template
   (`bn new --help`; the templates live in the `[templates] dir` of the config file `bn config` names; with no fitting template, Write a plain note with a `title` and the hub), file it under
   a hub the way `bn-cleanup` does (the hub most related notes share, added to
   `categories`, or `area` for areas), and link it from at least one existing
   note so it isn't orphaned. **Pick its folder** by the folder rule in the
   vault's own `CLAUDE.md` (at the vault root `bn config` prints; read it
   before proposing a new note) and pass it as `bn new --folder <folder>`, or
   Write the plain note there. With no such rule, omit `--folder` so `bn new`
   uses its configured route.
5. **Unsure** between notes, or the nugget is half-formed: `bn capture` it to
   the inbox. `bn-cleanup` files it later. That beats a wrong guess.

Inside the target note, put the nugget **under the heading it belongs to**
(read the note's headings). When no heading fits, append a short section at
the end. Match the note's existing style: bullets vs. prose, wikilinks, dates.

## 3. One preview, one yes

Show the whole plan at once. One line per nugget:

```markdown
1. [[Vault Schema]] › ## Properties — append: "The vault stores categories under the plural key `categories`, as wikilinks."
2. NEW [[Ingest Skill]] (folder: References, template: project, hub [[Tools]], linked from [[bn]]) — 3 bullets
3. inbox — capture: "idea: auto-suggest hubs from related notes"
4. [[bn]] — set next="Move bn skills into the repo"
```

Then show the exact text of every body edit (or a diff when it's long), since
body edits always need a preview. Ask for **one** reply for the whole plan.
Accept forms like `ok`, `ok except 2: inbox`, `skip 3`, `1 goes to [[X]]`, or
`stop`. Change the plan accordingly and show only the changed lines again.

## 4. Apply

In this order, so a failure part-way leaves the fewest loose ends:

1. `bn new` (with the previewed `--folder`) for every new note, then fill its body with Edit.
2. Body appends to existing notes with Edit (Read the note first; insert under
   the chosen heading).
3. Links from existing notes to the new ones.
4. Frontmatter: `next` updates, hub `categories`, and
   `bn set <note> last=$(date +%F)` on every note you touched.
5. `bn capture` for the inbox items.

Then reply in the `bn` skill's reply shape: lead with one next action (usually
"Open [[X]]" for the note that gained the most), then what was filed where as
`[[wikilinks]]`, what you left out and why, `bn undo` / `git diff` as the
recovery path, and a final `Ran:` line.
