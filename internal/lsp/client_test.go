package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/vaultfixture"
)

const testConfig = `[frontmatter.properties.status]
type = "string"
allowed = ["draft", "done"]

[frontmatter.properties.tags]
type  = "list"
items = "string"

[frontmatter.properties.parent]
type = "wikilink"
`

func testFiles() map[string]string {
	return map[string]string{
		"Alpha.md": "---\nstatus: draft\nparent: \"[[Hub]]\"\n---\n\n# Alpha\n\n" +
			"See [[Beta#Second part]] and [[Missing Note]] and [[Beta#Nope]].\n",
		"Beta.md":          "---\nstatus: Done\ntags: [x, y]\n---\n\n# Beta\n\nIntro.\n\n## Second part\n\nMore.\n",
		"Hub.md":           "# Hub\n\n```bn-query\nstatus:draft\n```\n\n```bn-query\nnosuchfield:x\n```\n",
		"Folder/Café ☕.md": "Body with [[Alpha]].\n",
	}
}

// testClient drives a Server over in-memory pipes, the way an editor would.
type testClient struct {
	t     *testing.T
	vault *vaultfixture.Vault
	w     io.WriteCloser
	// incoming carries every message the server writes. A goroutine drains
	// the pipe into it, because io.Pipe is unbuffered: a server writing a
	// notification would otherwise block until the client next reads, while
	// the client blocks sending its next message.
	incoming chan *rpcMessage
	nextID   int
	notes    []rpcMessage
	done     chan error
}

func newTestClient(t *testing.T, repair func(context.Context, string) (string, error)) *testClient {
	t.Helper()
	return newTestClientWith(t, clientOptions{config: testConfig, files: testFiles(), repair: repair})
}

// clientOptions describe the vault and callbacks a test server runs with.
type clientOptions struct {
	now    func() time.Time
	config string
	files  map[string]string
	repair func(context.Context, string) (string, error)
	bn     func(context.Context, ...string) (string, error)
	// capabilities are the client capabilities initialize announces.
	capabilities          map[string]any
	initializationOptions map[string]any
}

func newTestClientWith(t *testing.T, o clientOptions) *testClient {
	t.Helper()
	v := vaultfixture.New(t, vaultfixture.Options{Config: o.config, Files: o.files})
	cfg, err := config.Load(config.LoadOptions{VaultFlag: v.Root})
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	srv, err := NewServer(Options{Config: cfg, Repair: o.repair, Bn: o.bn, Command: "bn lsp",
		ReloadConfig: func() (*config.Config, error) { return config.Load(config.LoadOptions{VaultFlag: v.Root}) }})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	if o.now != nil {
		srv.ws.now = o.now
	}
	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	c := &testClient{t: t, vault: v, w: clientW, incoming: make(chan *rpcMessage, 1024), done: make(chan error, 1)}
	go func() {
		r := bufio.NewReader(clientR)
		for {
			msg, err := readMessage(r)
			if err != nil {
				close(c.incoming)
				return
			}
			c.incoming <- msg
		}
	}()
	go func() {
		c.done <- srv.Serve(context.Background(), serverR, serverW)
		_ = serverW.Close()
	}()
	t.Cleanup(c.close)
	c.request("initialize", map[string]any{"rootUri": pathToURI(v.Root), "capabilities": o.capabilities, "initializationOptions": o.initializationOptions}, nil)
	c.notify("initialized", map[string]any{})
	return c
}

func (c *testClient) close() {
	c.notify("exit", nil)
	_ = c.w.Close()
	select {
	case err := <-c.done:
		if err != nil {
			c.t.Errorf("serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		c.t.Error("server did not exit")
	}
}

func (c *testClient) send(msg rpcMessage) {
	c.t.Helper()
	msg.JSONRPC = "2.0"
	body, err := json.Marshal(msg)
	if err != nil {
		c.t.Fatalf("encode: %v", err)
	}
	if _, err := fmt.Fprintf(c.w, "Content-Length: %d\r\n\r\n%s", len(body), body); err != nil {
		c.t.Fatalf("send: %v", err)
	}
}

func (c *testClient) notify(method string, params any) {
	c.t.Helper()
	raw, _ := json.Marshal(params)
	c.send(rpcMessage{Method: method, Params: raw})
}

// request sends a request and decodes its result into out, collecting any
// notification that arrives first. It returns the error the server answered.
func (c *testClient) request(method string, params, out any) *rpcError {
	c.t.Helper()
	c.nextID++
	id := json.RawMessage(fmt.Sprint(c.nextID))
	raw, _ := json.Marshal(params)
	c.send(rpcMessage{ID: id, Method: method, Params: raw})
	for {
		msg := c.next(method)
		if msg.Method != "" {
			c.notes = append(c.notes, *msg)
			continue
		}
		if string(msg.ID) != string(id) {
			continue
		}
		if msg.Error != nil {
			return msg.Error
		}
		if out != nil && len(msg.Result) > 0 {
			if err := json.Unmarshal(msg.Result, out); err != nil {
				c.t.Fatalf("decode %s result %s: %v", method, msg.Result, err)
			}
		}
		return nil
	}
}

// next returns the next message from the server, failing the test if the
// connection closes or nothing arrives.
func (c *testClient) next(method string) *rpcMessage {
	c.t.Helper()
	select {
	case msg, ok := <-c.incoming:
		if !ok {
			c.t.Fatalf("connection closed before the %s response", method)
		}
		return msg
	case <-time.After(30 * time.Second):
		c.t.Fatalf("no %s response", method)
	}
	return nil
}

// sync waits until the server has handled everything sent so far, so the
// notifications those messages caused have all arrived.
func (c *testClient) sync() {
	c.t.Helper()
	c.request("bn/sync", nil, nil)
}

func (c *testClient) uri(rel string) string {
	return pathToURI(filepath.Join(c.vault.Root, filepath.FromSlash(rel)))
}

func (c *testClient) open(rel, text string) {
	c.t.Helper()
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{
		"uri": c.uri(rel), "languageId": "markdown", "version": 1, "text": text,
	}})
}

func (c *testClient) openFromDisk(rel string) string {
	c.t.Helper()
	text := c.vault.Read(c.t, rel)
	c.open(rel, text)
	return text
}

func (c *testClient) change(rel, text string, version int) {
	c.t.Helper()
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": c.uri(rel), "version": version},
		"contentChanges": []map[string]any{{"text": text}},
	})
}

// diagnostics returns the last diagnostics published for a note.
func (c *testClient) diagnostics(rel string) []Diagnostic {
	c.t.Helper()
	c.sync()
	uri := c.uri(rel)
	for i := len(c.notes) - 1; i >= 0; i-- {
		n := c.notes[i]
		if n.Method != "textDocument/publishDiagnostics" {
			continue
		}
		var p publishDiagnosticsParams
		if err := json.Unmarshal(n.Params, &p); err != nil {
			c.t.Fatalf("decode diagnostics: %v", err)
		}
		if p.URI == uri {
			return p.Diagnostics
		}
	}
	return nil
}

func (c *testClient) notification(method string) (json.RawMessage, bool) {
	for i := len(c.notes) - 1; i >= 0; i-- {
		if c.notes[i].Method == method {
			return c.notes[i].Params, true
		}
	}
	return nil, false
}

func at(uri string, line, character int) map[string]any {
	return map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     map[string]any{"line": line, "character": character},
	}
}

// positionOf returns the position of the first occurrence of needle in text,
// plus delta bytes.
func positionOf(t *testing.T, text, needle string, delta int) (int, int) {
	t.Helper()
	i := strings.Index(text, needle)
	if i < 0 {
		t.Fatalf("%q not in %q", needle, text)
	}
	p := newLineIndex(text).position(i + delta)
	return p.Line, p.Character
}
