package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sglavoie/brainnotes/internal/vaultfixture"
)

// TestLspAnswersInitializeOverStdio drives `bn lsp` from argv: the editor's
// initialize request on stdin, the capabilities on stdout, and nothing else on
// stdout, which a client would read as a malformed message.
func TestLspAnswersInitializeOverStdio(t *testing.T) {
	v := vaultfixture.New(t, vaultfixture.Options{})
	var in strings.Builder
	for _, msg := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"exit"}`,
	} {
		fmt.Fprintf(&in, "Content-Length: %d\r\n\r\n%s", len(msg), msg)
	}
	var out strings.Builder
	cmd := NewRootCmd()
	cmd.SetArgs([]string{"--vault", v.Root, "lsp"})
	cmd.SetIn(strings.NewReader(in.String()))
	cmd.SetOut(&out)
	cmd.SetErr(&strings.Builder{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("bn lsp: %v", err)
	}
	header, body, ok := strings.Cut(out.String(), "\r\n\r\n")
	if !ok || !strings.HasPrefix(header, "Content-Length: ") {
		t.Fatalf("stdout is not one framed message: %q", out.String())
	}
	var resp struct {
		Result struct {
			Capabilities map[string]any `json:"capabilities"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatalf("decode %q: %v", body, err)
	}
	for _, capability := range []string{"definitionProvider", "referencesProvider", "completionProvider",
		"hoverProvider", "renameProvider", "codeActionProvider", "executeCommandProvider"} {
		if resp.Result.Capabilities[capability] == nil {
			t.Errorf("missing capability %s in %s", capability, body)
		}
	}
}

// TestRunRepairForLspRunsTheRepairCommand checks the runner the language
// server's repair fix calls is `bn repair` itself.
func TestRunRepairForLspRunsTheRepairCommand(t *testing.T) {
	v := vaultfixture.New(t, vaultfixture.Options{Files: map[string]string{
		"Dup.md": "---\ntags: [a, a]\n---\n\nbody\n",
	}})
	out, err := runRepairForLsp(context.Background(), v.Root, "Dup.md")
	if err != nil {
		t.Fatalf("repair: %v (%s)", err, out)
	}
	if strings.Count(v.Read(t, "Dup.md"), " a") != 1 {
		t.Fatalf("duplicate tag not removed:\n%s", v.Read(t, "Dup.md"))
	}
}
