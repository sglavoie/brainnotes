package cli

import (
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/sglavoie/brainnotes/internal/noteops"
)

type todayOptions struct {
	template string
	print    bool
}

// NewTodayCmd returns the `today` subcommand. Exported for tests.
//
// It is `bn new <template> <today's date> --edit` that does not fail on the
// second run of the day: a daily note is opened far more often than it is
// created, so the note existing already is the ordinary case rather than an
// error. Creation goes through writeNewNote, so it is the same journalled
// operation `bn new` performs and not a second way to write a note.
func NewTodayCmd() *cobra.Command {
	var opts todayOptions

	cmd := &cobra.Command{
		Use:   "today",
		Short: "Open today's daily note, creating it from a template first if needed",
		Long: `Open the note named after today's date (YYYY-MM-DD) in [open].editor or $EDITOR.
If it does not exist yet, it is created first from the "daily" template, in the
folder [new.routes] gives that template (or the vault root). Prints the note's
path to stdout either way.

The note is found where it would be created, so moving daily notes elsewhere
means changing the route. --print reports the path without opening an editor.`,
		Example: `  bn today
  bn today --print
  bn today --template journal`,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runTodayCommand(cmd, opts)
		},
	}

	f := cmd.Flags()
	f.StringVar(&opts.template, "template", "daily", "template to create the note from")
	f.BoolVar(&opts.print, "print", false, "print the note's path without opening an editor")
	return cmd
}

func runTodayCommand(cmd *cobra.Command, opts todayOptions) error {
	cfg := ConfigFromContext(cmd.Context())
	if cfg == nil {
		return errors.New("today: no config in context")
	}
	now := clockForNew.Now()

	outPath, exists, err := noteops.TodayNotePath(cfg, opts.template, now)
	if err != nil {
		return relabelNewError(err)
	}
	if !exists {
		title := now.Format(time.DateOnly)
		plan, err := planNewNote(cfg, opts.template, title, newOptions{})
		if err != nil {
			return relabelNewError(err)
		}
		if err := writeNewNote(cmd, []string{opts.template, title}, cfg, plan); err != nil {
			return err
		}
		outPath = plan.outPath
	}
	if _, err := fmt.Fprintln(cmd.OutOrStdout(), outPath); err != nil {
		return err
	}
	if opts.print {
		return nil
	}
	editorSpec, err := resolveEditorSpec("today", cfg.Open.Editor)
	if err != nil {
		return err
	}
	if err := runEditor(editorSpec, outPath); err != nil {
		return fmt.Errorf("today: %w", err)
	}
	return nil
}

// relabelNewError renames the command in an error the shared `new` planning
// produced, so a refusal reads as coming from the command that was run.
func relabelNewError(err error) error {
	const prefix = "new: "
	if msg := err.Error(); len(msg) > len(prefix) && msg[:len(prefix)] == prefix {
		return fmt.Errorf("today: %s", msg[len(prefix):])
	}
	return err
}
