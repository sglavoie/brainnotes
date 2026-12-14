package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// NewArchiveCmd returns the `archive` subcommand. Exported for tests.
func NewArchiveCmd() *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "archive [note]",
		Short: "Move a selected note to the Archive folder, out of every bn view",
		Long: `Archive accepts a note title (case-insensitive) or path, or opens an fzf
picker when no note is supplied, then moves the selected note to Archive/ without
rewriting backlinks. The original vault-relative folder is preserved below
Archive/. Archive/ is always ignored, so the note leaves search, the graph,
related notes, links and completion. Restore it by moving the file back out of
Archive/ by hand; 'bn undo <id>' also reverts the move.

--dry-run prints the path change the move would make and writes nothing.`,
		Example: `  bn archive "Old project"
  bn archive --dry-run Projects/Old.md`,
		Args:          cobra.MaximumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runArchive(cmd, args, dryRun)
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "preview the move to Archive/ without writing")
	return cmd
}

func runArchive(cmd *cobra.Command, args []string, dryRun bool) error {
	cfg := ConfigFromContext(cmd.Context())
	if cfg == nil {
		return errors.New("archive: no config in context")
	}
	v, err := vault.Open(cfg)
	if err != nil {
		return err
	}
	var selected []string
	if len(args) == 0 {
		selected, err = pickNotes("archive", v, cfg, false)
	} else if note, resolveErr := resolveNoteTarget("archive", v, args[0]); resolveErr != nil {
		err = resolveErr
	} else {
		selected = []string{note.Path}
	}
	if err != nil {
		return err
	}
	sourceRel, err := selectedNoteRel(v.Root, selected[0])
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if dryRun {
		preview, err := noteops.PreviewArchive(v.Root, sourceRel)
		if err != nil {
			return fmt.Errorf("archive: %w", err)
		}
		return noteops.RenderNotePreview(out, preview)
	}
	result, err := noteops.ArchiveNote(v.Root, sourceRel,
		noteops.WithTrashCommand(commandInvocation(cmd, args)),
		noteops.WithTrashContext(commandContext(cmd)))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "archived: %s -> %s\njournal_id: %s\nundo with: bn undo %s\n",
		result.Source.RelPath, result.Destination.RelPath, result.Journal.ID, result.Journal.ID)
	return err
}
