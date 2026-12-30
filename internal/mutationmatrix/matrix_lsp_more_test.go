package mutationmatrix

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/sglavoie/brainnotes/internal/cli"
	"github.com/sglavoie/brainnotes/internal/noteops"
)

// lspMoreMutations are the writes the language server added for today's
// note, unpin, unset and Trash, then the text writes.
func lspMoreMutations() []mutation {
	return append([]mutation{
		{
			name: "lsp/today",
			prepare: func(t *testing.T, h *harness) any {
				commitFiles(h, map[string]string{"Templates/daily.md": "# {{.Title}}\n"})
				return nil
			},
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.today", map[string]any{})
			},
			touches: []string{time.Now().Format("2006-01-02") + ".md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/unpin",
			prepare: func(t *testing.T, h *harness) any {
				commitFiles(h, map[string]string{"Alpha.md": "---\nstatus: draft\npinned: 1\n---\n\nAlpha body.\n"})
				return nil
			},
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.unpinNote", map[string]any{"uri": lspURI(h, "Alpha.md")})
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/unset-property",
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.unsetProperty", map[string]any{"uri": lspURI(h, "Alpha.md"), "key": "status"})
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/context-create",
			apply: func(t *testing.T, h *harness, _ any) error {
				err := lspCommand(t, h, "bn.contextCreate", map[string]any{"name": "Taxes", "next": "find the forms"})
				return wantTrail(h, "Contexts/Taxes.md", err)
			},
			touches: []string{"Contexts/Taxes.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/context-add",
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.contextAdd", map[string]any{"hub": lspURI(h, "Alpha.md"), "uri": lspURI(h, "Notes/Gamma.md")})
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/context-remove",
			prepare: func(t *testing.T, h *harness) any {
				commitFiles(h, map[string]string{"Alpha.md": "---\nstatus: draft\ncontext_notes:\n  - \"[[Gamma]]\"\n---\n\nAlpha body.\n"})
				return nil
			},
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.contextRemove", map[string]any{"hub": lspURI(h, "Alpha.md"), "uri": lspURI(h, "Notes/Gamma.md")})
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/context-next",
			apply: func(t *testing.T, h *harness, _ any) error {
				err := lspCommand(t, h, "bn.contextNext", map[string]any{"hub": lspURI(h, "Alpha.md"), "text": "outline the plan"})
				return wantTrail(h, "Alpha.md", err)
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/remove",
			apply: func(t *testing.T, h *harness, _ any) error {
				return runLSP(t, h, "Notes/Gamma.md", "workspace/executeCommand", map[string]any{
					"command": "bn.removeNote", "arguments": []any{map[string]any{"uri": lspURI(h, "Notes/Gamma.md")}},
				})
			},
			touches: []string{"Notes/Gamma.md", "Trash/Notes/Gamma.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/archive",
			apply: func(t *testing.T, h *harness, _ any) error {
				return runLSP(t, h, "Notes/Gamma.md", "workspace/executeCommand", map[string]any{
					"command": "bn.archiveNote", "arguments": []any{map[string]any{"uri": lspURI(h, "Notes/Gamma.md")}},
				})
			},
			touches: []string{"Notes/Gamma.md", "Archive/Notes/Gamma.md"}, journaled: true, overHTTP: true,
		},
	}, lspTextMutations()...)
}

// wantTrail fails a step write that succeeded without recording the step in
// the context note's trail.
func wantTrail(h *harness, rel string, err error) error {
	if err == nil && !strings.Contains(h.readFile(rel), "context_trail:") {
		return fmt.Errorf("%s has no context_trail", rel)
	}
	return err
}

// lspTextMutations are the language server's relinks, span edits,
// attachments and synthesis.
func lspTextMutations() []mutation {
	alphaBody := func(body string) func(t *testing.T, h *harness) any {
		return func(t *testing.T, h *harness) any {
			commitFiles(h, map[string]string{"Alpha.md": "---\nstatus: draft\ntitle: Alpha\n---\n\n" + body})
			return nil
		}
	}
	relinkable := alphaBody("Alpha body, see [[Notes\\Gamma]].\n")
	return []mutation{
		{
			name:    "lsp/relink-note",
			prepare: relinkable,
			apply: func(t *testing.T, h *harness, _ any) error {
				var preview struct {
					Text string `json:"text"`
				}
				// The note's own dry run is the vault's here: Alpha is the only
				// note with a broken link.
				if err := lspResult(t, h, "bn/relinkPreview", map[string]any{}, &preview); err != nil {
					return err
				}
				return lspCommand(t, h, "bn.relinkNote", map[string]any{"uri": lspURI(h, "Alpha.md"), "preview": preview.Text})
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
		{
			name:    "lsp/relink-vault",
			prepare: relinkable,
			apply: func(t *testing.T, h *harness, _ any) error {
				var preview struct {
					Text string `json:"text"`
				}
				if err := lspResult(t, h, "bn/relinkPreview", map[string]any{}, &preview); err != nil {
					return err
				}
				return lspCommand(t, h, "bn.relinkVault", map[string]any{"preview": preview.Text})
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
		{
			name:    "lsp/toggle-task",
			prepare: alphaBody("- [ ] a task\n"),
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.toggleTask", map[string]any{"uri": lspURI(h, "Alpha.md"), "line": 5, "done": true})
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
		{
			name:    "lsp/convert-markdown-link",
			prepare: alphaBody("See [Gamma](Notes/Gamma.md).\n"),
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.convertMarkdownLink", map[string]any{
					"uri":   lspURI(h, "Alpha.md"),
					"range": map[string]any{"start": map[string]any{"line": 5, "character": 4}, "end": map[string]any{"line": 5, "character": 27}},
					"raw":   "[Gamma](Notes/Gamma.md)",
				})
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
		{
			name:    "lsp/query-links",
			prepare: alphaBody("```bn-query\nstatus:draft\n```\n"),
			apply: func(t *testing.T, h *harness, _ any) error {
				// Alpha, Beta and Gamma are drafts.
				return lspCommand(t, h, "bn.writeQueryLinks", map[string]any{"uri": lspURI(h, "Alpha.md"), "line": 5, "count": 3})
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/add-attachment",
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.addAttachment", map[string]any{
					"uri": lspURI(h, "Alpha.md"), "position": map[string]any{"line": 5, "character": 0},
					"filename": "pic.png", "data": base64.StdEncoding.EncodeToString([]byte("PNG")),
				})
			},
			touches: []string{"Alpha.md", "attachments/pic.png"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/create-synthesis",
			apply: func(t *testing.T, h *harness, _ any) error {
				args := map[string]any{"title": "Synth", "draft": "Both agree.", "sources": []string{lspURI(h, "Alpha.md"), lspURI(h, "Notes/Gamma.md")}}
				var preview struct {
					Receipt string `json:"receipt"`
				}
				if err := lspResult(t, h, "bn/synthesisPreview", args, &preview); err != nil {
					return err
				}
				args["receipt"] = preview.Receipt
				return lspCommand(t, h, "bn.createSynthesis", args)
			},
			touches: []string{"Synth.md"}, journaled: true, overHTTP: true,
		},
	}
}

// lspResult runs one read-only request through `bn lsp` and decodes its
// result, returning the request's error as the matrix's operation error.
func lspResult(t *testing.T, h *harness, method string, params, out any) error {
	t.Helper()
	msg := lspAnswer(t, lspSession(t, h, method, params), method)
	if err := msg.failure(); err != nil {
		return err
	}
	if err := json.Unmarshal(msg.Result, out); err != nil {
		t.Fatalf("decode %s result: %v", method, err)
	}
	return nil
}

// lspSession runs `bn lsp` over one request (ID 2) with no note open and
// returns everything it wrote.
func lspSession(t *testing.T, h *harness, method string, params any) string {
	t.Helper()
	var in strings.Builder
	for _, msg := range []map[string]any{
		{"id": 1, "method": "initialize", "params": map[string]any{}},
		{"method": "initialized", "params": map[string]any{}},
		{"id": 2, "method": method, "params": params},
		{"method": "exit"},
	} {
		msg["jsonrpc"] = "2.0"
		body, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("encode %v: %v", msg["method"], err)
		}
		fmt.Fprintf(&in, "Content-Length: %d\r\n\r\n%s", len(body), body)
	}
	var stdout strings.Builder
	cmd := cli.NewRootCmd()
	cmd.SetArgs([]string{"--vault", h.root, "lsp"})
	cmd.SetIn(strings.NewReader(in.String()))
	cmd.SetOut(&stdout)
	cmd.SetErr(&strings.Builder{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("bn lsp: %v", err)
	}
	return stdout.String()
}

type lspReply struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
		Data    *struct {
			Code string `json:"code"`
		} `json:"data"`
	} `json:"error"`
}

func (msg lspReply) failure() error {
	if msg.Error != nil {
		code := noteops.ErrorCode("")
		if msg.Error.Data != nil {
			code = noteops.ErrorCode(msg.Error.Data.Code)
		}
		return &noteops.Error{Code: code, Message: msg.Error.Message}
	}
	return nil
}

// lspAnswer finds the response to request 2 in a session's output.
func lspAnswer(t *testing.T, stream, method string) lspReply {
	t.Helper()
	return readLSPReply(t, bufio.NewReader(strings.NewReader(stream)), method, "2")
}

func readLSPReply(t *testing.T, r *bufio.Reader, method, id string) lspReply {
	t.Helper()
	for {
		var length int
		if _, err := fmt.Fscanf(r, "Content-Length: %d\r\n\r\n", &length); err != nil {
			if errors.Is(err, io.EOF) {
				t.Fatalf("bn lsp never answered %s", method)
			}
			t.Fatalf("read bn lsp output: %v", err)
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(r, body); err != nil {
			t.Fatalf("read bn lsp message: %v", err)
		}
		var msg lspReply
		if err := json.Unmarshal(body, &msg); err != nil {
			t.Fatalf("decode bn lsp message: %v", err)
		}
		if string(msg.ID) == id {
			return msg
		}
	}
}

// lspContextDropMutations are the language server's drag-and-drop writes in
// the Contexts view.
func lspContextDropMutations() []mutation {
	return []mutation{
		{
			name: "lsp/context-place",
			prepare: func(t *testing.T, h *harness) any {
				commitFiles(h, map[string]string{"Alpha.md": "---\nstatus: draft\ncontext_notes:\n  - \"[[Gamma]]\"\n---\n\nAlpha body.\n"})
				return nil
			},
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.contextPlace", map[string]any{
					"uris": []string{lspURI(h, "Notes/Gamma.md")}, "pin": true, "from": lspURI(h, "Alpha.md"),
				})
			},
			touches: []string{"Alpha.md", "Notes/Gamma.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/context-order",
			prepare: func(t *testing.T, h *harness) any {
				commitFiles(h, map[string]string{"Alpha.md": "---\nstatus: draft\ncontext_next: plan\n---\n\nAlpha body.\n"})
				return nil
			},
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.contextOrder", map[string]any{"hubs": []string{lspURI(h, "Alpha.md")}})
			},
			touches: []string{"Contexts/Contexts.md"}, journaled: true, overHTTP: true,
		},
	}
}

// lspStepMutations are the writes the Home list offers on a row.
func lspStepMutations() []mutation {
	return []mutation{
		{
			name: "lsp/next-step",
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.nextStep", map[string]any{"uri": lspURI(h, "Alpha.md"), "text": "call the bank"})
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/complete-note",
			prepare: func(t *testing.T, h *harness) any {
				commitFiles(h, map[string]string{"brainnotes.toml": "[frontmatter.properties.status]\ntype = \"string\"\nallowed = [\"draft\", \"done\"]\n"})
				return nil
			},
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.completeNote", map[string]any{"uri": lspURI(h, "Alpha.md")})
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
	}
}
