# Watched views

Read before changing `internal/watch` or anything that watches, evaluates or
acknowledges a watched view.

A watched view is a saved view (`[[views]]` in config) whose newly matching
notes are surfaced for review. The two halves live apart on purpose:

- **Definition** — the saved view itself: portable config, shared by every
  device and client. Watching never writes it.
- **Review state** — which views this user watches and what they have already
  reviewed: personal, local runtime state in `<vault>/.bnotes/watches.json`
  (or under the hosted replica's state root, `watch.WithStateRoot`, as for the
  brief). It never touches Markdown and is not part of `bn undo`.

## State file

```json
{
  "version": 1,
  "watches": {
    "machine learning": {
      "view": "Machine Learning",
      "fingerprint": "3f2a…",
      "watched_at": "…",
      "acknowledged_at": "…",
      "baseline": ["Notes/A.md", "Notes/B.md"]
    }
  }
}
```

Records are keyed by the lowercased view name, with a `#2`-style suffix when
that key is taken. Lookups match each record's recorded `view` name (its key
when the name is empty) with `strings.EqualFold`, the rule `--view` and
`Config.View` resolve names by, never the key itself: names that lowercase
differently (final sigma) still reach the existing record, names that lowercase
alike but EqualFold keeps apart (I and İ) keep separate records, and unwatch
removes every case-equivalent record. `baseline` is the sorted set of vault-relative paths already reviewed.
The file is created lazily on the first watch, so a vault with no watches never
gains one. Writes go through `Store.mutate`, which mirrors the brief state's
write boundary: checkpoint barrier, then a vault path lock held through a fresh
read, the mutation and the `vaultstate.SaveContext` replacement. A corrupt,
unsupported-version or non-regular state file is reported and never
overwritten.

## Evaluation

Every caller loads the vault once into a `watch.Snapshot` and evaluates all
watches against it (`watch.Pending`). The link graph and Home filing index are
built at most once per snapshot, and only when a watched query needs them; a
caller that already holds a graph passes it in. With no watches nothing is
evaluated: `GET /api/views/watches` answers `[]` from the state file without
loading a snapshot, and the Brief maps notes to titles only when some watch
has new matches. Evaluation never writes: rendering the Daily Brief or listing
changes must not acknowledge anything.

Membership is the view's **filter**: query plus search, through the same
`queryexpr.ResolveView` and memory evaluator as `bn find --view`. Sort and
limit are presentation and are ignored, so a `-modified, limit 10` view does
not report a note as new just because an edit reordered it into the top ten.
Relative date literals (`due<=today`) resolve against `Snapshot.Now`, so a
time-dependent view gains matches with no file edits. (`age:` still reads the
wall clock itself; see `queryexpr.Env.Now`.)

`New = current matches − baseline`, computed fresh each time, so:

| Situation | Behaviour |
| --- | --- |
| First watch | Baseline = current matches; nothing is new. Re-watching with an unchanged definition is a no-op and keeps pending matches. |
| Note enters | New until acknowledged. Edits to an existing match never make it new. |
| Pending note stops matching | Drops out of the pending list; it is new again only if it re-enters. |
| Baseline note leaves and returns before an acknowledgement | Not new: it is still in the baseline. |
| Note leaves, view acknowledged, note returns | New: acknowledgement prunes the baseline to current matches. |
| Note deleted | Leaves the result; pruned from the baseline on the next acknowledgement. |
| Note renamed | Path is the identity: the new path is new, the old one leaves. |
| Definition changed (query or search) | `redefined`: matches are reported but nothing is new, so a broadened query does not flood the brief. The next acknowledgement (or a fresh watch) re-baselines on the new definition. |
| View fails to compile | `disabled` with its error; the baseline is kept and resumes when the view is fixed. |
| View removed or renamed | `missing`; the record stays until unwatched, and resumes if a view with that name and definition returns. Acknowledging a missing view is refused. |

The fingerprint is a hash of query and search only, for the same reason sort
and limit are not part of membership.

## Acknowledgement

`AcknowledgeView(name, seen)` is per view; it never touches another watch.
With `seen == nil` every current match is acknowledged. With a list, only those
paths join the baseline, so a note that entered after the client rendered its
list stays pending. In both cases the baseline is intersected with the current
matches. A redefined view (record fingerprint differs from the current one) is
re-baselined on all current matches only with `seen == nil`; a `seen` list was
rendered against another baseline, so it is refused with `ErrRedefined` and the
record is unchanged. This holds even when the client's fingerprint matches the
current query (a query restored after another definition was adopted).

## Surfaces

The CLI is `bn views watch|unwatch|watched|changes|acknowledge`
(`internal/cli/views_watch.go`, user contract in `docs/commands-views.md`).
Read commands load notes leniently and skip loading entirely with no watches;
`watch` and `acknowledge` load strictly, so a note with malformed frontmatter
is never silently pruned from a baseline. The state file is local runtime state
outside `vaultgit.InScope` (unlike `.bnotes/brief.json`, it is not on the
allowlist), so these writers have no mutation-matrix row: there is no commit,
journal entry or undo to assert.

The web routes are `GET /api/views/watches` and `POST /api/views/watch`
(`internal/web/views_watch_api.go`, user contract in `docs/web-server.md`). They
evaluate against the server's shared snapshot (its graph is reused), with the
brief clock as `Now`. The store honours `--state-dir` through `WithStateRoot`.
The POST is a runtime-state sidecar write in the sense of
`docs/internals/web-write-classes.md`: CSRF-protected, gated on
`s.caps.documentWrites`, and absent from the read-only replica's allowlist; the
GET is allowlisted. Because the web snapshot skips unreadable notes rather than
failing, `watch` and `acknowledge` refuse with a conflict while the snapshot has
parse errors or skipped notes — the web counterpart of the CLI's strict load.
The Daily Brief evaluates the same list into `rootPageData.SinceReview` after
the daily cards are selected (`configureSinceReview`), so it cannot perturb the
stable daily selection and never writes. `GET /api/views` reports only
`watched` per view, keeping that route free of a vault walk.

The browser surfaces are `saved-views-watch.ts` (the Library toggle, shown only
while `savedViewIsCurrent` matches a view; a nav link, and the Brief's Open
view link (`savedViewLibraryHref`), carries its view's name in `saved_view`, so views sharing one query shape stay distinct, and a typed
query without it falls back to the first matching shape; the nav strip marks
watched views)
and `daily-brief-since-review.ts` (the Brief section, server-rendered by the
`sinceReview` template from `rootPageData.SinceReviewItems`, which keeps only
views with new matches or a non-active status). Acknowledging from the Brief
sends the rendered paths, except for a redefined view, which has none and is
acknowledged whole so it re-baselines. A path list whose JSON would pass the
1 MiB request-body limit goes in sequential batches of at most 512 KiB of
paths; subset acknowledgements only add to the baseline, so the batches compose
and the row leaves the page only after the last one succeeds. Each row also sends the `fingerprint` it
was rendered with; the handler refuses an acknowledgement whose fingerprint no
longer matches the current definition (409, no write), because the store would
otherwise re-baseline on a query the reader never saw. Each review carries `href`, the full
view's Library URL built the same way as the nav strip's `savedViewParams`.
Which views are expanded is kept in `sessionStorage` so returning from a note
restores the list. Their styles live in the separate `watched-views.css` bundle,
linked by the Brief and Library templates, because `app.css` is at the
reading-page transfer budget (`reading-performance.spec.js`).
`internal/web/e2e/watched-views.spec.js` drives watch → edit
→ brief → visit → acknowledge against the browser fixture vault.

## Evaluation cost

`BenchmarkPending` (`internal/watch/evaluate_bench_test.go`) evaluates five
watched views (frontmatter, tag, `orphan:true`, `due<=today` and a
`near:` traversal) over a vault shaped like `internal/web/e2e/performance-seed.mjs`,
rebuilding the link graph on every run. Measured 2026-12-13 on an Apple M2
Ultra:

| Notes | Time per evaluation | Allocated |
| --- | --- | --- |
| 1,000 | ~11 ms | ~4.7 MB |
| 10,000 | ~110 ms | ~42 MB |

Cost grows roughly linearly with the note count. The web server reuses its snapshot's graph and the CLI
loads the vault once for all views, so these numbers are an upper bound for one
Brief render; no vault is ever re-read per view.

