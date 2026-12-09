package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/vaultfixture"
)

func TestMalformedInitializationOptions(t *testing.T) {
	v := vaultfixture.New(t, vaultfixture.Options{})
	cfg := mustConfig(t, v.Root)
	for _, options := range []string{`[]`, `"unknown"`, `{"linkSuggestions":"false"}`} {
		t.Run(options, func(t *testing.T) {
			s, err := NewServer(Options{Config: cfg})
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			s.out = &connWriter{w: &out}
			params := fmt.Sprintf(`{
				"initializationOptions": %s,
				"capabilities": {"textDocument":{"diagnostic":{}}, "window":{"showDocument":{"support":true}}},
				"workspaceFolders": [{"uri":"file:///outside-vault","name":"other"}]
			}`, options)
			if _, err := s.initialize(context.Background(), json.RawMessage(params)); err != nil {
				t.Fatal(err)
			}
			if !s.pull.enabled || !s.client.showDocument || !s.linkSuggestions {
				t.Errorf("pull=%v, showDocument=%v, linkSuggestions=%v; want all enabled", s.pull.enabled, s.client.showDocument, s.linkSuggestions)
			}
			if !strings.Contains(out.String(), "outside it") {
				t.Errorf("missing foreign-folder warning in %q", out.String())
			}
		})
	}
}

func TestInboxCancelsQueuedAndRunningRequests(t *testing.T) {
	b := newInbox()
	b.cancel(json.RawMessage(`{"id": 7}`))
	if b.start(json.RawMessage(`7`), func() {}) {
		t.Fatal("a request cancelled before it started was run")
	}
	if !b.start(json.RawMessage(`7`), func() {}) {
		t.Fatal("a cancellation was applied twice")
	}
	b.finish()

	ctx, cancel := context.WithCancel(context.Background())
	if !b.start(json.RawMessage(`"abc"`), cancel) {
		t.Fatal("an uncancelled request did not start")
	}
	b.cancel(json.RawMessage(`{"id":"abc"}`))
	if ctx.Err() == nil {
		t.Fatal("cancelling the running request did not cancel its context")
	}
	b.finish()
}

func TestCancelledHandlerAnswersRequestCancelled(t *testing.T) {
	c := newTestClient(t, nil) // builds the vault; the server is driven directly
	srv, err := NewServer(Options{Config: mustConfig(t, c.vault.Root)})
	if err != nil {
		t.Fatal(err)
	}
	srv.out = &connWriter{w: discard{}}
	srv.initialized = true
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, rerr := srv.call(ctx, &rpcMessage{ID: json.RawMessage(`1`), Method: "workspace/diagnostic", Params: json.RawMessage(`{}`)})
	if rerr == nil || rerr.Code != codeRequestCancelled {
		t.Fatalf("a cancelled workspace diagnostic = %+v, want code %d", rerr, codeRequestCancelled)
	}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func TestWorkspaceDiagnosticReportsProgress(t *testing.T) {
	c := newTestClient(t, nil)
	if err := c.request("workspace/diagnostic", map[string]any{"previousResultIds": []any{}, "workDoneToken": "tok"}, nil); err != nil {
		t.Fatalf("workspace diagnostic: %v", err)
	}
	var kinds []string
	for _, n := range c.notes {
		if n.Method != "$/progress" {
			continue
		}
		var p struct {
			Token string `json:"token"`
			Value struct {
				Kind string `json:"kind"`
			} `json:"value"`
		}
		_ = json.Unmarshal(n.Params, &p)
		if p.Token == "tok" {
			kinds = append(kinds, p.Value.Kind)
		}
	}
	if len(kinds) < 2 || kinds[0] != "begin" || kinds[len(kinds)-1] != "end" {
		t.Fatalf("progress kinds = %v, want begin … end", kinds)
	}
}

func showDocumentCaps(noteEvents bool) map[string]any {
	return map[string]any{
		"window":       map[string]any{"showDocument": map[string]any{"support": true}},
		"experimental": map[string]any{"bnNoteEvents": noteEvents},
	}
}

func TestCreateNoteAsksAnyClientToShowIt(t *testing.T) {
	for _, tc := range []struct {
		name       string
		noteEvents bool
		wantShow   bool
	}{
		{"plain LSP client", false, true},
		{"client following bn notifications", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles(), capabilities: showDocumentCaps(tc.noteEvents)})
			c.openFromDisk("Alpha.md")
			if err := c.execute(&command{Command: commandCreateNote, Arguments: []any{c.uri("Alpha.md"), "Missing Note"}}); err != nil {
				t.Fatalf("create: %v", err)
			}
			c.sync()
			raw, shown := c.notification("window/showDocument")
			if shown != tc.wantShow {
				t.Fatalf("showDocument sent = %v, want %v", shown, tc.wantShow)
			}
			if shown {
				var p showDocumentParams
				_ = json.Unmarshal(raw, &p)
				if p.URI != c.uri("Missing Note.md") || !p.TakeFocus {
					t.Fatalf("showDocument = %+v", p)
				}
			}
			if _, ok := c.notification("bn/noteCreated"); !ok {
				t.Fatal("bn/noteCreated was not sent")
			}
		})
	}
}

func TestCompletionResolveAddsTheNotePreview(t *testing.T) {
	files := testFiles()
	files["Note.md"] = "See [[Bet\n"
	c := newTestClientWith(t, clientOptions{config: testConfig, files: files})
	c.openFromDisk("Note.md")
	var list completionList
	c.request("textDocument/completion", at(c.uri("Note.md"), 0, 9), &list)
	item, ok := findItem(list.Items, "Beta")
	if !ok || len(item.Data) == 0 || item.Documentation != nil {
		t.Fatalf("Beta item = %+v, want data and no documentation yet", item)
	}
	var resolved CompletionItem
	if err := c.request("completionItem/resolve", item, &resolved); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.Documentation == nil || !strings.Contains(resolved.Documentation.Value, "**Beta**") ||
		!strings.Contains(resolved.Documentation.Value, "Intro.") || resolved.Label != "Beta" {
		t.Fatalf("resolved = %+v", resolved)
	}
}

func TestCodeActionResolveDefersTheCommand(t *testing.T) {
	caps := map[string]any{"textDocument": map[string]any{"codeAction": map[string]any{
		"dataSupport": true, "resolveSupport": map[string]any{"properties": []string{"command"}},
	}}}
	c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles(), capabilities: caps})
	c.openFromDisk("Alpha.md")
	d := findDiagnostic(t, c.diagnostics("Alpha.md"), codeBrokenLink)
	a := actionTitled(t, c.actions("Alpha.md", d.Range, []Diagnostic{d}, "quickfix"), "Create note Missing Note.md")
	if a.Command != nil || len(a.Data) == 0 {
		t.Fatalf("listed action = %+v, want its command deferred to data", a)
	}
	var resolved codeAction
	if err := c.request("codeAction/resolve", a, &resolved); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.Command == nil || resolved.Command.Command != commandCreateNote {
		t.Fatalf("resolved = %+v", resolved)
	}
	if err := c.execute(resolved.Command); err != nil {
		t.Fatalf("execute the resolved command: %v", err)
	}
	if _, err := os.Stat(filepath.Join(c.vault.Root, "Missing Note.md")); err != nil {
		t.Fatalf("the resolved command did not create the note: %v", err)
	}
}

func TestMarkdownOutsideTheVaultGetsNoFeatures(t *testing.T) {
	outside := t.TempDir()
	c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles(), capabilities: map[string]any{}})
	path := filepath.Join(outside, "Elsewhere.md")
	if err := os.WriteFile(path, []byte("See [[Nowhere]].\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{
		"uri": pathToURI(path), "languageId": "markdown", "version": 1, "text": "See [[Nowhere]].\n",
	}})
	c.sync()
	for _, n := range c.notes {
		var p publishDiagnosticsParams
		if n.Method == "textDocument/publishDiagnostics" && json.Unmarshal(n.Params, &p) == nil && p.URI == pathToURI(path) && len(p.Diagnostics) > 0 {
			t.Fatalf("a file outside the vault got diagnostics: %+v", p.Diagnostics)
		}
	}
	var h *hover
	c.request("textDocument/hover", at(pathToURI(path), 0, 8), &h)
	if h != nil {
		t.Fatalf("hover outside the vault = %+v", h)
	}

	c.notify("workspace/didChangeWorkspaceFolders", map[string]any{"event": map[string]any{
		"added": []any{map[string]any{"uri": pathToURI(outside), "name": "other"}}, "removed": []any{},
	}})
	c.sync()
	raw, ok := c.notification("window/showMessage")
	if !ok || !strings.Contains(string(raw), "outside it") {
		t.Fatalf("no warning for a folder outside the vault: %s", raw)
	}
}

func TestStatusReportsAWritableVault(t *testing.T) {
	c := newTestClient(t, nil)
	var st vaultStatus
	if err := c.request("bn/status", map[string]any{}, &st); err != nil {
		t.Fatalf("status: %v", err)
	}
	if !st.Writable || st.Checkpoint != nil || st.Sync.Enrolled || st.Summary != "Writable" {
		t.Fatalf("status = %+v", st)
	}
	if _, err := os.Stat(filepath.Join(c.vault.Root, ".bnotes", "sync")); err == nil {
		t.Fatal("reading the status created sync state")
	}
}

func mustConfig(t *testing.T, root string) *config.Config {
	t.Helper()
	cfg, err := config.Load(config.LoadOptions{VaultFlag: root})
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	return cfg
}
