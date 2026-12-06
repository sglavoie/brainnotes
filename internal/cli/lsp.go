package cli

import "github.com/spf13/cobra"

// lspOptions is empty: `bn lsp` takes no flags of its own. Its vault comes from
// the root --vault flag, BNOTES_VAULT or the working directory, as every
// command's does, and the transport is always stdio.
type lspOptions struct{}

// NewLspCmd returns the `lsp` subcommand. Exported for tests.
func NewLspCmd() *cobra.Command {
	var opts lspOptions
	return &cobra.Command{
		Use:   "lsp",
		Short: "Run a language server for editors, over stdio",
		Long: `Lsp speaks the Language Server Protocol on stdin and stdout, so an editor
such as VS Code or Neovim can follow wikilinks, list backlinks, complete note
titles, headings, frontmatter values and bn-query fields, preview notes and
query results on hover, and report broken links, missing headings, schema
violations and query errors as you type.

Its writes are bn's own: rename runs the same operation as 'bn rename', the
"create note" fix runs the browser's broken-link create, and the "repair
frontmatter" fix runs 'bn repair' on the note. Each is journaled for
'bn undo'. A rename or repair is refused while a note it would rewrite has
unsaved changes in the editor.

The editor starts this command; there is nothing to type at it. See
docs/integrations.md for editor setup.`,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runLspCommand(cmd, opts)
		},
	}
}
