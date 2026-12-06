package mutationmatrix

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"testing"

	"github.com/sglavoie/brainnotes/internal/cli"
	"github.com/sglavoie/brainnotes/internal/noteops"
)

// lspMutations are the language server's three writes, driven through
// `bn lsp` from argv with the editor's messages on stdin. Like the web rows,
// only the wire contract survives the trip: the JSON-RPC error carries the
// stable noteops code in its data, and that code is what the runner asserts.
func lspMutations() []mutation {
	return []mutation{
		{
			name: "lsp/rename",
			apply: func(t *testing.T, h *harness, _ any) error {
				params := lspPosition(h, "Alpha.md", 5, 0) // the body line, outside any link
				params["newName"] = "Alpha Renamed"
				return runLSP(t, h, "Alpha.md", "textDocument/rename", params)
			},
			touches:   []string{"Alpha Renamed.md", "Alpha.md"},
			journaled: true,
			overHTTP:  true,
		},
		{
			name: "lsp/create-note",
			apply: func(t *testing.T, h *harness, _ any) error {
				return runLSP(t, h, "Alpha.md", "workspace/executeCommand", map[string]any{
					"command":   "bn.createNote",
					"arguments": []string{lspURI(h, "Alpha.md"), "Missing Note"},
				})
			},
			touches:   []string{"Missing Note.md"},
			journaled: true,
			overHTTP:  true,
		},
		{
			name: "lsp/repair",
			prepare: func(t *testing.T, h *harness) any {
				h.writeFile("Alpha.md", "---\nstatus: draft\ntitle: Alpha\ntags: [a, a]\n---\n\nAlpha body.\n")
				h.rawGit("add", "Alpha.md")
				h.rawGit("commit", "-q", "-m", "prepare a repairable note")
				return nil
			},
			apply: func(t *testing.T, h *harness, _ any) error {
				return runLSP(t, h, "Alpha.md", "workspace/executeCommand", map[string]any{
					"command":   "bn.repairNote",
					"arguments": []string{lspURI(h, "Alpha.md")},
				})
			},
			touches:   []string{"Alpha.md"},
			journaled: true,
			overHTTP:  true,
		},
	}
}

// lspCommand runs one workspace/executeCommand with a single object argument
// against an open Alpha.md.
func lspCommand(t *testing.T, h *harness, command string, arg map[string]any) error {
	t.Helper()
	return runLSP(t, h, "Alpha.md", "workspace/executeCommand", map[string]any{
		"command": command, "arguments": []any{arg},
	})
}

// commitFiles writes and commits fixture files as setup.
func commitFiles(h *harness, files map[string]string) {
	for rel, body := range files {
		h.writeFile(rel, body)
		h.rawGit("add", rel)
	}
	h.rawGit("commit", "-q", "-m", "prepare")
}

// lspEditorMutations are the writes the language server added beside
// rename, create and repair.
func lspEditorMutations() []mutation {
	alphaLink := map[string]any{"start": map[string]any{"line": 5, "character": 16}, "end": map[string]any{"line": 5, "character": 32}}
	return []mutation{
		{
			name: "lsp/file-under-hub",
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.fileUnderHub", map[string]any{
					"uri": lspURI(h, "Alpha.md"), "hub": "Notes/Gamma.md", "property": "categories",
				})
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/set-property",
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.setProperty", map[string]any{"uri": lspURI(h, "Alpha.md"), "key": "status", "value": "done"})
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/pin",
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.pinNote", map[string]any{"uri": lspURI(h, "Alpha.md")})
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/new-note",
			prepare: func(t *testing.T, h *harness) any {
				commitFiles(h, map[string]string{"Templates/idea.md": "# {{.Title}}\n"})
				return nil
			},
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.newNote", map[string]any{"template": "idea", "title": "Fresh"})
			},
			touches: []string{"Fresh.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/retarget-link",
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.retargetLink", map[string]any{
					"uri": lspURI(h, "Alpha.md"), "range": alphaLink, "raw": "[[Missing Note]]", "target": "Gamma",
				})
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/extract-note",
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.extractNote", map[string]any{
					"uri":   lspURI(h, "Alpha.md"),
					"range": map[string]any{"start": map[string]any{"line": 5, "character": 0}, "end": map[string]any{"line": 5, "character": 10}},
					"title": "Extracted",
				})
			},
			touches: []string{"Alpha.md", "Extracted.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/rename-heading",
			prepare: func(t *testing.T, h *harness) any {
				commitFiles(h, map[string]string{
					"Alpha.md":  "---\nstatus: draft\ntitle: Alpha\n---\n\n## Part\n\nAlpha body.\n",
					"Linker.md": "See [[Alpha#Part]].\n",
				})
				return nil
			},
			apply: func(t *testing.T, h *harness, _ any) error {
				params := lspPosition(h, "Alpha.md", 5, 4)
				params["newName"] = "Section"
				return runLSP(t, h, "Alpha.md", "textDocument/rename", params)
			},
			touches: []string{"Alpha.md", "Linker.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/relink-renamed",
			prepare: func(t *testing.T, h *harness) any {
				commitFiles(h, map[string]string{"Linker.md": "See [[Gamma]].\n"})
				h.rawGit("mv", "Notes/Gamma.md", "Notes/Delta.md")
				h.rawGit("commit", "-q", "-m", "the editor renamed Gamma")
				return nil
			},
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.relinkRenamed", map[string]any{"files": []any{
					map[string]any{"oldUri": lspURI(h, "Notes/Gamma.md"), "newUri": lspURI(h, "Notes/Delta.md")},
				}})
			},
			touches: []string{"Linker.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/related-feedback",
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.relatedFeedback", map[string]any{
					"source": lspURI(h, "Alpha.md"), "candidate": lspURI(h, "Notes/Gamma.md"), "state": "useful",
				})
			},
			touches:  []string{".bnotes/recall.json"},
			overHTTP: true,
		},
	}
}

func lspURI(h *harness, rel string) string {
	return (&url.URL{Scheme: "file", Path: h.abs(rel)}).String()
}

func lspPosition(h *harness, rel string, line, character int) map[string]any {
	return map[string]any{
		"textDocument": map[string]any{"uri": lspURI(h, rel)},
		"position":     map[string]any{"line": line, "character": character},
	}
}

// runLSP opens one note the way an editor would, sends one request, and
// translates its JSON-RPC error back into the operation error the matrix
// reasons about.
func runLSP(t *testing.T, h *harness, openRel, method string, params any) error {
	t.Helper()
	var in strings.Builder
	frame := func(msg map[string]any) {
		msg["jsonrpc"] = "2.0"
		body, err := json.Marshal(msg)
		if err != nil {
			t.Fatalf("encode %v: %v", msg["method"], err)
		}
		fmt.Fprintf(&in, "Content-Length: %d\r\n\r\n%s", len(body), body)
	}
	frame(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{}})
	frame(map[string]any{"method": "initialized", "params": map[string]any{}})
	frame(map[string]any{"method": "textDocument/didOpen", "params": map[string]any{"textDocument": map[string]any{
		"uri": lspURI(h, openRel), "languageId": "markdown", "version": 1, "text": h.readFile(openRel),
	}}})
	frame(map[string]any{"id": 2, "method": method, "params": params})
	frame(map[string]any{"method": "exit"})

	var out strings.Builder
	cmd := cli.NewRootCmd()
	cmd.SetArgs([]string{"--vault", h.root, "lsp"})
	cmd.SetIn(strings.NewReader(in.String()))
	cmd.SetOut(&out)
	cmd.SetErr(&strings.Builder{})
	if err := cmd.Execute(); err != nil {
		return err
	}
	return lspResponseError(t, out.String(), method)
}

func lspResponseError(t *testing.T, stream, method string) error {
	t.Helper()
	r := bufio.NewReader(strings.NewReader(stream))
	for {
		var length int
		if _, err := fmt.Fscanf(r, "Content-Length: %d\r\n\r\n", &length); err != nil {
			if errors.Is(err, io.EOF) {
				t.Fatalf("bn lsp never answered %s:\n%s", method, stream)
			}
			t.Fatalf("read bn lsp output: %v\n%s", err, stream)
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(r, body); err != nil {
			t.Fatalf("read bn lsp message: %v", err)
		}
		var msg struct {
			ID    json.RawMessage `json:"id"`
			Error *struct {
				Message string `json:"message"`
				Data    *struct {
					Code string `json:"code"`
				} `json:"data"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &msg); err != nil {
			t.Fatalf("decode bn lsp message %s: %v", body, err)
		}
		if string(msg.ID) != "2" {
			continue
		}
		if msg.Error == nil {
			return nil
		}
		code := noteops.ErrorCode("")
		if msg.Error.Data != nil {
			code = noteops.ErrorCode(msg.Error.Data.Code)
		}
		return &noteops.Error{Code: code, Message: msg.Error.Message}
	}
}
