package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/lsp"
)

func runLspCommand(cmd *cobra.Command, _ lspOptions) error {
	cfg := ConfigFromContext(cmd.Context())
	if cfg == nil {
		return errors.New("lsp: no config in context")
	}
	root := filepath.Dir(cfg.SourcePath)
	stderr := cmd.ErrOrStderr()
	server, err := lsp.NewServer(lsp.Options{
		Config: cfg,
		ReloadConfig: func() (*config.Config, error) {
			return config.Load(config.LoadOptions{VaultFlag: root})
		},
		Repair:  func(ctx context.Context, rel string) (string, error) { return runRepairForLsp(ctx, root, rel) },
		Bn:      func(ctx context.Context, args ...string) (string, error) { return runBnForLsp(ctx, root, args...) },
		Command: cmd.CommandPath(),
		Logf: func(format string, args ...any) {
			_, _ = fmt.Fprintf(stderr, format+"\n", args...)
		},
	})
	if err != nil {
		return err
	}
	return server.Serve(commandContext(cmd), cmd.InOrStdin(), cmd.OutOrStdout())
}

// runRepairForLsp runs `bn repair <note>` through a fresh command tree, so the
// language server's repair is the CLI's repair, flag parsing and journal
// included, rather than a second implementation of it.
func runRepairForLsp(ctx context.Context, root, rel string) (string, error) {
	return runBnForLsp(ctx, root, "repair", rel)
}

// runBnForLsp runs one bn subcommand in a fresh command tree against root,
// so a write the language server delegates (repair, pin, new) is the CLI's
// own, flag parsing and journal included.
func runBnForLsp(ctx context.Context, root string, args ...string) (string, error) {
	var out, errOut strings.Builder
	repair := NewRootCmd()
	repair.SetArgs(append([]string{"--vault", root}, args...))
	repair.SetOut(&out)
	repair.SetErr(&errOut)
	if err := repair.ExecuteContext(ctx); err != nil {
		return out.String(), fmt.Errorf("%w%s", err, indentedOutput(errOut.String()))
	}
	return strings.TrimSpace(out.String() + "\n" + errOut.String()), nil
}

func indentedOutput(s string) string {
	if s = strings.TrimSpace(s); s == "" {
		return ""
	}
	return ": " + s
}
