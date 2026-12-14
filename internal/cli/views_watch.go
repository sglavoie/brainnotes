package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/sglavoie/brainnotes/internal/watch"
)

// The watch subcommands keep personal review state for saved views in
// .bnotes/watches.json through internal/watch (docs/internals/watched-views.md).
// That file is local runtime state outside vaultgit.InScope: it is never
// committed, journaled or undone, so these commands have no mutation-matrix row.

func newViewsWatchCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "watch <name>",
		Short: "Watch a saved view for newly matching notes",
		Long: `Watch starts tracking a saved view. Its current matches become the reviewed
baseline, so nothing is reported as new until a note enters the view later.
Watching a view already watched with the same query changes nothing and keeps
its pending matches. The review state is kept in .bnotes/watches.json and never
touches your notes or the view definition.`,
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runViewsWatch(cmd, args[0], asJSON)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, `print a JSON object {"view", "changed", "baseline"}`)
	return cmd
}

func newViewsUnwatchCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "unwatch <name>",
		Short: "Stop watching a saved view and forget its review state",
		Long: `Unwatch forgets a watched view's review state. It also works for a watch
whose view was since removed or renamed. The view definition is untouched.`,
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runViewsUnwatch(cmd, args[0], asJSON)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, `print a JSON object {"view", "removed"}`)
	return cmd
}

func newViewsWatchedCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "watched",
		Short: "List watched views with their pending new matches",
		Long: `Watched lists every watched view with its status and how many notes newly
match it since it was last acknowledged. Status is one of: active; redefined
(the query changed, so nothing is new until the view is acknowledged again);
disabled (the query no longer compiles); missing (the view was removed or
renamed). Listing never acknowledges anything.`,
		Args:          noArgs("views watched"),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runViewsWatched(cmd, asJSON)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false,
		`print a JSON array of {"view", "status", "error", "matches", "new", "watched_at", "acknowledged_at"} records`)
	return cmd
}

func newViewsChangesCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "changes [name]",
		Short: "Show the notes that newly match watched views",
		Long: `Changes prints the notes that entered a watched view since it was last
acknowledged, for one view or, with no name, for every watched view that has
any. Paths are vault-relative. Showing changes never acknowledges them: run
'bn views acknowledge' once they are reviewed.`,
		Args:          cobra.MaximumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runViewsChanges(cmd, args, asJSON)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false,
		`print a JSON array of {"view", "status", "error", "new"} records, one per watched view`)
	return cmd
}

func newViewsAcknowledgeCmd() *cobra.Command {
	var asJSON bool
	var paths []string
	cmd := &cobra.Command{
		Use:   "acknowledge <name>",
		Short: "Mark a watched view's new matches as reviewed",
		Long: `Acknowledge moves a watched view's baseline to its current matches, so the
notes reported by 'bn views changes' stop being new. Other watched views are
not affected. With --path, only the named notes are acknowledged and anything
else still pending stays pending — use it to acknowledge exactly the list you
reviewed. A view whose query changed is re-baselined on all its current
matches.`,
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runViewsAcknowledge(cmd, args[0], paths, asJSON)
		},
	}
	cmd.Flags().StringArrayVar(&paths, "path", nil, "acknowledge only this vault-relative note path (repeatable)")
	cmd.Flags().BoolVar(&asJSON, "json", false, `print a JSON object {"view", "baseline", "pending"}`)
	return cmd
}

// watchContext is what every watch subcommand needs: the config, the vault
// root and a store over its review state.
type watchContext struct {
	cfg   *config.Config
	v     *vault.Vault
	store *watch.Store
}

func openWatchContext(cmd *cobra.Command) (watchContext, error) {
	cfg := ConfigFromContext(cmd.Context())
	if cfg == nil {
		return watchContext{}, errors.New("views: no config in context")
	}
	v, err := vault.Open(cfg)
	if err != nil {
		return watchContext{}, err
	}
	return watchContext{cfg: cfg, v: v, store: watch.NewStore(v.Root)}, nil
}

// snapshot loads the notes once for every evaluation in this command.
// Writers take the strict load so a malformed note is not silently pruned
// from a baseline; readers skip it with a warning like other read commands.
func (wc watchContext) snapshot(cmd *cobra.Command, strict bool) (*watch.Snapshot, error) {
	var notes []*vault.Note
	var err error
	if strict {
		notes, err = wc.v.Notes()
	} else {
		notes, err = loadReadableNotes(cmd, wc.v)
	}
	if err != nil {
		return nil, err
	}
	return &watch.Snapshot{Root: wc.v.Root, Notes: notes, Config: wc.cfg, Now: time.Now}, nil
}

// requireView reports an unknown name the way `views show` and --view do.
func (wc watchContext) requireView(name string) error {
	if _, ok := wc.cfg.View(name); !ok {
		return unknownViewError(wc.cfg, name)
	}
	return nil
}

type watchJSON struct {
	View     string `json:"view"`
	Changed  bool   `json:"changed"`
	Baseline int    `json:"baseline"`
}

func runViewsWatch(cmd *cobra.Command, rawName string, asJSON bool) error {
	wc, err := openWatchContext(cmd)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(rawName)
	if err := wc.requireView(name); err != nil {
		return fmt.Errorf("views watch: %w", err)
	}
	snap, err := wc.snapshot(cmd, true)
	if err != nil {
		return err
	}
	record, changed, err := watch.WatchView(cmd.Context(), wc.store, snap, name)
	if err != nil {
		return fmt.Errorf("views watch: %w", err)
	}
	if asJSON {
		return writeJSON(cmd.OutOrStdout(), watchJSON{View: record.View, Changed: changed, Baseline: len(record.Baseline)})
	}
	if !changed {
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "Already watching %q.\n", record.View)
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Watching %q: %d current %s taken as reviewed.\n",
		record.View, len(record.Baseline), plural(len(record.Baseline), "match", "matches"))
	return err
}

func runViewsUnwatch(cmd *cobra.Command, rawName string, asJSON bool) error {
	wc, err := openWatchContext(cmd)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(rawName)
	removed, err := wc.store.Unwatch(name)
	if err != nil {
		return fmt.Errorf("views unwatch: %w", err)
	}
	if !removed {
		return fmt.Errorf("views unwatch: %w: %q", watch.ErrNotWatched, name)
	}
	if asJSON {
		return writeJSON(cmd.OutOrStdout(), map[string]any{"view": name, "removed": true})
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Stopped watching %q.\n", name)
	return err
}

// pending evaluates every watch, loading the notes only when one exists.
func (wc watchContext) pending(cmd *cobra.Command) ([]watch.Result, error) {
	records, err := wc.store.List()
	if err != nil || len(records) == 0 {
		return nil, err
	}
	snap, err := wc.snapshot(cmd, false)
	if err != nil {
		return nil, err
	}
	return watch.Evaluate(cmd.Context(), snap, records)
}

type watchedJSON struct {
	View           string    `json:"view"`
	Status         string    `json:"status"`
	Error          string    `json:"error,omitempty"`
	Matches        int       `json:"matches"`
	New            int       `json:"new"`
	WatchedAt      time.Time `json:"watched_at"`
	AcknowledgedAt time.Time `json:"acknowledged_at"`
}

func runViewsWatched(cmd *cobra.Command, asJSON bool) error {
	wc, err := openWatchContext(cmd)
	if err != nil {
		return err
	}
	results, err := wc.pending(cmd)
	if err != nil {
		return fmt.Errorf("views watched: %w", err)
	}
	records := make([]watchedJSON, 0, len(results))
	for _, r := range results {
		records = append(records, watchedJSON{
			View: r.View, Status: string(r.Status), Error: errText(r.Err),
			Matches: len(r.Matches), New: len(r.New),
			WatchedAt: r.Record.WatchedAt, AcknowledgedAt: r.Record.AcknowledgedAt,
		})
	}
	if asJSON {
		return writeJSON(cmd.OutOrStdout(), records)
	}
	if len(records) == 0 {
		_, err = fmt.Fprintln(cmd.ErrOrStderr(), `views watched: no views are watched. Start with: bn views watch "<name>"`)
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tSTATUS\tNEW\tMATCHES")
	for _, r := range records {
		fmt.Fprintf(w, "%s\t%s\t%d\t%d\n", r.View, r.Status, r.New, r.Matches)
	}
	return w.Flush()
}

type changesJSON struct {
	View   string   `json:"view"`
	Status string   `json:"status"`
	Error  string   `json:"error,omitempty"`
	New    []string `json:"new"`
}

func runViewsChanges(cmd *cobra.Command, args []string, asJSON bool) error {
	wc, err := openWatchContext(cmd)
	if err != nil {
		return err
	}
	results, err := wc.pending(cmd)
	if err != nil {
		return fmt.Errorf("views changes: %w", err)
	}
	if len(args) == 1 {
		if results, err = selectWatchResult(results, strings.TrimSpace(args[0])); err != nil {
			return fmt.Errorf("views changes: %w", err)
		}
	}
	records := make([]changesJSON, 0, len(results))
	for _, r := range results {
		records = append(records, changesJSON{View: r.View, Status: string(r.Status), Error: errText(r.Err), New: nonNil(r.New)})
	}
	if asJSON {
		return writeJSON(cmd.OutOrStdout(), records)
	}
	return writeViewsChanges(cmd.OutOrStdout(), records, len(args) == 1)
}

// selectWatchResult keeps the one result for name, matched the way watch
// records are keyed: by the stored name or the current view name, case-folded.
func selectWatchResult(results []watch.Result, name string) ([]watch.Result, error) {
	for _, r := range results {
		if strings.EqualFold(r.View, name) || strings.EqualFold(r.Record.View, name) {
			return []watch.Result{r}, nil
		}
	}
	return nil, fmt.Errorf("%w: %q", watch.ErrNotWatched, name)
}

// writeViewsChanges prints one block per view with something to say. Across
// all views, quiet ones are left out; a named view always gets its line.
func writeViewsChanges(out io.Writer, records []changesJSON, named bool) error {
	printed := false
	for _, r := range records {
		if len(r.New) == 0 && r.Status == string(watch.StatusActive) && !named {
			continue
		}
		printed = true
		fmt.Fprintf(out, "%s — %d new %s%s\n", r.View, len(r.New), plural(len(r.New), "match", "matches"), statusNote(r))
		for _, p := range r.New {
			fmt.Fprintf(out, "  %s\n", p)
		}
	}
	if !printed {
		_, err := fmt.Fprintln(out, "No new matches in watched views.")
		return err
	}
	return nil
}

func statusNote(r changesJSON) string {
	switch {
	case r.Error != "":
		return fmt.Sprintf(" (%s: %s)", r.Status, r.Error)
	case r.Status != string(watch.StatusActive):
		return fmt.Sprintf(" (%s)", r.Status)
	}
	return ""
}

type acknowledgeJSON struct {
	View     string   `json:"view"`
	Baseline int      `json:"baseline"`
	Pending  []string `json:"pending"`
}

func runViewsAcknowledge(cmd *cobra.Command, rawName string, paths []string, asJSON bool) error {
	wc, err := openWatchContext(cmd)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(rawName)
	if err := wc.requireView(name); err != nil {
		return fmt.Errorf("views acknowledge: %w", err)
	}
	snap, err := wc.snapshot(cmd, true)
	if err != nil {
		return err
	}
	record, err := watch.AcknowledgeView(cmd.Context(), wc.store, snap, name, seenPaths(paths))
	if err != nil {
		return fmt.Errorf("views acknowledge: %w", err)
	}
	// Re-evaluate against the same snapshot so --path reports what is left.
	results, err := watch.Evaluate(cmd.Context(), snap, []watch.Record{record})
	if err != nil {
		return fmt.Errorf("views acknowledge: %w", err)
	}
	pending := nonNil(results[0].New)
	if asJSON {
		return writeJSON(cmd.OutOrStdout(), acknowledgeJSON{View: record.View, Baseline: len(record.Baseline), Pending: pending})
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Acknowledged %q: %d %s reviewed, %d still new.\n",
		record.View, len(record.Baseline), plural(len(record.Baseline), "match", "matches"), len(pending))
	return err
}

// seenPaths maps --path to AcknowledgeView's seen list: nil (acknowledge all)
// when the flag was not given, vault-relative slash paths otherwise.
func seenPaths(paths []string) []string {
	if paths == nil {
		return nil
	}
	seen := make([]string, 0, len(paths))
	for _, p := range paths {
		seen = append(seen, strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(p), `\`, "/"), "./"))
	}
	return seen
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func nonNil(paths []string) []string {
	if paths == nil {
		return []string{}
	}
	return paths
}
