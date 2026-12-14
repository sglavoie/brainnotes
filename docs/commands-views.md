# Saved views

A saved view is a named query stored in `brainnotes.toml` and run from any
find-scoped command with `--view`. The query language itself is documented in
[Finding notes](commands-query.md#query-expressions--q).

## Command reference

### `bn views` — inspect saved views

```sh
bn views [--json]
bn views show <name> [--json]
bn views check [--json]
```

A saved view is a named query stored as a `[[views]]` block in
`brainnotes.toml`, run from any find-scoped command with `--view <name>`. Names
are matched case-insensitively, and views are listed in file order. `bn views`
is read-only: it reads the config alone and never walks the vault or builds the
link graph.

| Subcommand | Output |
| --- | --- |
| `bn views` | A `NAME`/`DESCRIPTION`/`QUERY`/`STATUS` table, where `STATUS` is `ok` or `error`. `--json` prints the same columns as `{"name", "description", "query", "status", "error"}` records, `error` set only for a disabled view. |
| `bn views show <name>` | One view's name, description, query, ordering, anchor, and cap. The query is re-rendered canonically — the spelling `--view` actually runs — with a `Stored as:` line added when the stored text differs. `--json` prints `{"name", "description", "query", "stored_query", "sort", "relative_to", "limit"}`, every key always present (`query` canonical, `stored_query` as saved). |
| `bn views check` | One report per view that no longer compiles, then exit 1 (like `bn lint` finding violations; 2 means the check could not run). `--json` prints `{"config", "total", "failed": [{"name", "error"}]}` and exits the same way. |

`internal/config` cannot validate a saved expression without closing an import
cycle, so its validation is shape-only and a view whose query rotted — a
property it names was renamed, say — still loads. Every surface is required to
render such a view as a **disabled entry carrying its error**, never to drop it
and never to fail the whole config load, since one stale view must not lock you
out of the vault. `bn views check` is how you find out why:

```
$ bn views check
/path/to/vault/brainnotes.toml: view "Stale query"
query: unknown field "statuz"
  statuz:wip
  ^^^^^^
  did you mean: status

/path/to/vault/brainnotes.toml: view "Bad ordering"
view "Bad ordering": sort "relevance" requires relative_to

bn: views check: 2 of 3 saved views failed to compile
```

Not every disabled view renders carets: a query failure does, while an unusable
ordering (`sort = "relevance"` with no `relative_to`, or a `relative_to` with a
non-`relevance` sort) is reported as a one-line message, because there is no
span in the saved query to point at. A view that names a graph field compiles
here without a graph, so `check` cannot catch a wikilink target that no longer
resolves; that error surfaces when the view is actually run.

#### Running a saved view

A view is a complete query shape — query, `sort`, `relative_to`, `limit` — and
`--view` runs all four. Two rules follow.

**A disabled view is refused, never degraded.** If `bn views` reports a view as
`error`, `--view` fails with the same detail rather than falling back to the
query alone; a view that reports as enabled and a view that runs are the same
view.

**Only `bn find` orders and caps its output.** `bn search`, `bn lint`,
`bn graph`, `bn replace`, `bn repair`, `bn relink`, and `bn rename-key` accept
`--view` for its query, but they have nowhere to put an ordering or a cap, so a
view carrying either is **refused** with a message naming the field and pointing
at `bn find --view`:

```
$ bn replace status wip done --view "Recent WIP"
bn: view "Recent WIP" stores limit 2, which replace cannot apply; run it with 'bn find --view "Recent WIP"'
```

Refusing rather than ignoring matters most on the mutators: silently dropping
the cap on `bn replace --view "Top 10"` would have rewritten every match.

On `bn find`, an explicit `--sort` (or `--relative-to`) replaces the view's
ordering wholesale — including an explicit `--sort path`, which is a request for
path order and not an absent flag. The cap survives an ordering override:
choosing how results are ordered is not a request for more of them. To change the
cap, pass `--limit N` (N of 1 or more), which replaces the view's stored `limit`
the way `--sort` replaces its ordering — `bn find --view "Top 10" --limit 3`
keeps the first three. A view storing no `sort` leaves `bn find --pinned`'s implicit pinned
ordering intact.

Examples:

```sh
bn views
bn views show "Active work"
bn views check                            # usable as a config health gate
bn find --view "Active work"
bn find --view "Active work" --tag urgent # a view ANDs with every other filter
bn find --view "Recent WIP" --sort title  # explicit ordering wins; the cap stays
```

### `bn views watch` — review what newly matches a view

```
bn views watch <name> [--json]
bn views unwatch <name> [--json]
bn views watched [--json]
bn views changes [name] [--json]
bn views acknowledge <name> [--path <note>]... [--json]
```

Watching a saved view reports the notes that **enter** it from now on, until you
acknowledge them. `bn views watch` takes the view's current matches as already
reviewed, so watching never floods you with what was there before. Membership is
the view's query (and search); its `sort` and `limit` are ignored, so a note
reordered into a "top 10" is not new, and editing a note that already matched
never makes it new. Relative dates (`due<=today`) are evaluated when you look,
so a time-dependent view gains matches without any file changing.

The review state is personal and local: it lives in `.bnotes/watches.json`, never
in your notes or in `brainnotes.toml`, is not committed, and is not part of
`bn undo`. Nothing runs in the background; every command evaluates the watches
when it runs.

The browser workspace shares this state: watch a view from the Library and
review new matches in the Daily Brief under **Since your last review** (see
[the web server guide](web-server.md#since-your-last-review-watched-views)).

| Command | Output |
| --- | --- |
| `bn views watch <name>` | Starts watching. Watching a view already watched with the same query is a no-op that keeps its pending notes. `--json` prints `{"view", "changed", "baseline"}`. |
| `bn views unwatch <name>` | Forgets the view's review state (also for a watch whose view was removed or renamed). `--json` prints `{"view", "removed"}`. |
| `bn views watched` | A `NAME`/`STATUS`/`NEW`/`MATCHES` table. `--json` prints `{"view", "status", "error", "matches", "new", "watched_at", "acknowledged_at"}` records. |
| `bn views changes [name]` | The vault-relative paths new in each watched view (all views with something to report, or the named one). `--json` prints one `{"view", "status", "error", "new"}` record per watched view. Never acknowledges anything. |
| `bn views acknowledge <name>` | Marks the view's current matches as reviewed; other watched views are untouched. `--path` (repeatable) acknowledges only the listed notes, so one that entered after you looked stays new; it is refused for a `redefined` watch, which only a whole-view acknowledgement re-baselines. `--json` prints `{"view", "baseline", "pending"}`. |

A watch's status is `active`, `redefined` (the view's query changed: matches are
reported but nothing counts as new until the next acknowledgement re-baselines
it), `disabled` (the query no longer compiles; the baseline is kept until it is
fixed), or `missing` (the view was removed or renamed; unwatch it, or restore a
view of that name). A note that stops matching drops out of the pending list,
and a renamed note is new under its new path.

```sh
bn views watch "Machine Learning"
bn views changes                          # what entered any watched view
bn views changes "Machine Learning" --json
bn views acknowledge "Machine Learning"
```
