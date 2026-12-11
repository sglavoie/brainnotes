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
	"github.com/sglavoie/brainnotes/internal/cockpit"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/vault"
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
	return append([]mutation{
		saveViewMutation(),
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
	}, propertyApplyMutation(), schemaApplyMutation(), bulkApplyMutation(), scopedReplaceMutation())
}

// lspAdviceMutations are the writes behind the unlinked-mention, cockpit
// hygiene and undo features.
func lspAdviceMutations() []mutation {
	return []mutation{
		{
			name: "lsp/link-mention",
			prepare: func(t *testing.T, h *harness) any {
				commitFiles(h, map[string]string{"Linker.md": "We discuss gamma here.\n"})
				return nil
			},
			apply: func(t *testing.T, h *harness, _ any) error {
				return runLSP(t, h, "Linker.md", "workspace/executeCommand", map[string]any{
					"command": "bn.linkMention", "arguments": []any{map[string]any{
						"uri":   lspURI(h, "Linker.md"),
						"range": map[string]any{"start": map[string]any{"line": 0, "character": 11}, "end": map[string]any{"line": 0, "character": 16}},
						"text":  "gamma", "link": "[[Gamma|gamma]]",
					}},
				})
			},
			touches: []string{"Linker.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/cockpit-exempt-dead-end",
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCockpit(t, h, cockpit.RuleDeadEndNote, "Notes/Gamma.md", "exempt_dead_end")
			},
			touches: []string{"Notes/Gamma.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/cockpit-clean-long-tail",
			prepare: func(t *testing.T, h *harness) any {
				commitFiles(h, map[string]string{
					"T1.md": "---\ntopic: common\n---\nT\n", "T2.md": "---\ntopic: common\n---\nT\n",
					"T3.md": "---\ntopic: common\n---\nT\n", "T4.md": "---\ntopic: rare\n---\nT\n",
				})
				return nil
			},
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCockpit(t, h, cockpit.RuleLongTailValue, "T4.md", "clean_long_tail")
			},
			touches: []string{"T4.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/cockpit-mark-done",
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCockpit(t, h, cockpit.RuleDeadEndNote, "Notes/Gamma.md", "mark_done")
			},
			touches: []string{".bnotes/cockpit.json"}, overHTTP: true,
		},
		{
			name: "lsp/undo",
			prepare: func(t *testing.T, h *harness) any {
				result, err := noteops.SetFrontmatter(h.root, "Alpha.md", statusMutations(t, h, "done"),
					&h.cfg.Frontmatter, noteops.WithFrontmatterCommand("bn set Alpha.md status=done"))
				if err != nil || result.Journal == nil {
					t.Fatalf("prepare an entry to undo: %v", err)
				}
				return result.Journal.ID
			},
			apply: func(t *testing.T, h *harness, state any) error {
				return lspCommand(t, h, "bn.undo", map[string]any{"entryId": state.(string)})
			},
			touches: []string{"Alpha.md"}, journaled: true, overHTTP: true,
		},
	}
}

// lspCLIMutations are the writes the language server delegates to the CLI
// (property renames, capture, move) or makes through noteops (threads).
func lspCLIMutations() []mutation {
	areaAlpha := func(t *testing.T, h *harness) any {
		commitFiles(h, map[string]string{"Alpha.md": "---\nstatus: draft\ntitle: Alpha\narea: work\n---\n\nAlpha body.\n"})
		return nil
	}
	renameAt := func(character int, newName string) func(t *testing.T, h *harness, _ any) error {
		return func(t *testing.T, h *harness, _ any) error {
			params := lspPosition(h, "Alpha.md", 3, character)
			params["newName"] = newName
			return runLSP(t, h, "Alpha.md", "textDocument/rename", params)
		}
	}
	return []mutation{
		{name: "lsp/rename-key", prepare: areaAlpha, apply: renameAt(1, "areas"), touches: []string{"Alpha.md"}, journaled: true, overHTTP: true},
		{name: "lsp/replace-value", prepare: areaAlpha, apply: renameAt(8, "home"), touches: []string{"Alpha.md"}, journaled: true, overHTTP: true},
		{
			name: "lsp/capture",
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.capture", map[string]any{"text": "an editor thought"})
			},
			touches: []string{"Inbox.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/move",
			apply: func(t *testing.T, h *harness, _ any) error {
				return runLSP(t, h, "Notes/Gamma.md", "workspace/executeCommand", map[string]any{
					"command": "bn.moveNote", "arguments": []any{map[string]any{"uri": lspURI(h, "Notes/Gamma.md"), "folder": "Archive"}},
				})
			},
			touches: []string{"Notes/Gamma.md", "Archive/Gamma.md"}, journaled: true, overHTTP: true,
		},
		{
			name: "lsp/add-to-thread",
			prepare: func(t *testing.T, h *harness) any {
				commitFiles(h, map[string]string{"Question.md": "# Question\n\n<!-- bn:thread:v1 -->\n\n<!-- bn:thread:end -->\n"})
				return nil
			},
			apply: func(t *testing.T, h *harness, _ any) error {
				return lspCommand(t, h, "bn.addToThread", map[string]any{
					"uri":    lspURI(h, "Alpha.md"),
					"range":  map[string]any{"start": map[string]any{"line": 5, "character": 0}, "end": map[string]any{"line": 5, "character": 10}},
					"thread": lspURI(h, "Question.md"), "group": "Evidence",
				})
			},
			touches: []string{"Question.md"}, journaled: true, overHTTP: true,
		},
	}
}

// lspCockpit runs one cockpit action through bn lsp on the task of kind that
// names rel, as the server's queue (the cockpit's own) identifies it.
func lspCockpit(t *testing.T, h *harness, kind cockpit.RuleKind, rel, action string) error {
	t.Helper()
	v, err := vault.Open(h.cfg)
	if err != nil {
		t.Fatalf("open vault: %v", err)
	}
	queue, err := cockpit.BuildQueue(v, h.cfg)
	if err != nil {
		t.Fatalf("build cockpit queue: %v", err)
	}
	for _, task := range queue.Tasks {
		for _, a := range task.Affected {
			if task.Kind == kind && a.RelPath == rel {
				return runLSP(t, h, rel, "workspace/executeCommand", map[string]any{
					"command": "bn.cockpitTask", "arguments": []any{map[string]any{
						"uri": lspURI(h, rel), "taskId": task.ID, "action": action,
					}},
				})
			}
		}
	}
	t.Fatalf("no %s task names %s", kind, rel)
	return nil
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

func saveViewMutation() mutation {
	return mutation{
		name: "lsp/save-view",
		apply: func(t *testing.T, h *harness, _ any) error {
			return lspCommand(t, h, "bn.saveView", map[string]any{"name": "Review", "expr": "tag:alpha or tag:beta"})
		},
		touches: []string{"brainnotes.toml"}, journaled: true, overHTTP: true,
	}
}

func propertyApplyMutation() mutation {
	return receiptMutation("property-apply", "bn/propertyPreview", "bn.propertyApply", map[string]any{
		"key": "title", "action": "rename-value", "from": map[string]string{"kind": "string", "text": "Alpha"},
		"to": map[string]string{"kind": "string", "text": "First"},
	}, "Alpha.md")
}

func schemaApplyMutation() mutation {
	return receiptMutation("schema-apply", "bn/schemaPreview", "bn.schemaApply", map[string]any{
		"key": "area", "definition": map[string]any{"type": "string"},
	}, "brainnotes.toml")
}

// A literal bracketed filename must never expand to the unselected A1.md.
func scopedReplaceMutation() mutation {
	m := plannedReceiptMutation("replace-values", "bn/replacePreview", "bn.replaceValues", func(h *harness) any {
		return map[string]any{"uris": []string{lspURI(h, "A[1].md"), lspURI(h, "Alpha.md")}, "key": "status", "from": "draft", "to": "done"}
	}, "A[1].md", "Alpha.md")
	m.prepare = func(_ *testing.T, h *harness) any {
		commitFiles(h, map[string]string{"A[1].md": baseFiles["Alpha.md"], "A1.md": baseFiles["Alpha.md"]})
		return nil
	}
	return m
}

func bulkApplyMutation() mutation {
	return plannedReceiptMutation("bulk-apply", "bn/bulkPreview", "bn.bulkApply", func(h *harness) any {
		return map[string]any{"uris": []string{lspURI(h, "Alpha.md"), lspURI(h, "Notes/Gamma.md")}, "key": "status", "op": "set", "value": "done"}
	}, "Alpha.md", "Notes/Gamma.md")
}

// lspBriefMutations are the Daily Brief card actions.
func lspBriefMutations() []mutation {
	return []mutation{
		briefCardMutation("lsp/brief-open", "bn.briefOpen"),
		briefCardMutation("lsp/brief-another", "bn.briefAnother"),
	}
}

// briefCardMutation acts on a card of today's Brief, which prepare has the
// language server choose (Brief state is setup there, as a visit would be).
func briefCardMutation(name, command string) mutation {
	return mutation{
		name: name,
		prepare: func(t *testing.T, h *harness) any {
			commitFiles(h, map[string]string{
				"Delta.md":   "---\ntitle: Delta\n---\n\nDelta is a longer passage of prose about [[Gamma]] and how it grows.\n",
				"Epsilon.md": "---\ntitle: Epsilon\n---\n\nEpsilon is another passage of prose that links [[Gamma]] and [[Delta]].\n",
			})
			if err := runLSP(t, h, "Alpha.md", "bn/brief", map[string]any{}); err != nil {
				t.Fatalf("bn/brief: %v", err)
			}
			var state struct {
				DailySelections map[string]struct{ Cards []struct{ ID string } } `json:"daily_selections"`
			}
			if err := json.Unmarshal([]byte(h.readFile(".bnotes/brief.json")), &state); err != nil {
				t.Fatalf("brief state: %v", err)
			}
			for _, day := range state.DailySelections {
				for _, card := range day.Cards {
					return card.ID
				}
			}
			t.Fatal("the Brief chose no card")
			return nil
		},
		apply: func(t *testing.T, h *harness, id any) error {
			return lspCommand(t, h, command, map[string]any{"id": id})
		},
		touches:  []string{".bnotes/brief.json"},
		overHTTP: true,
	}
}
