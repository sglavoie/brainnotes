package mutationmatrix

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/sglavoie/brainnotes/internal/cli"
)

// Keep the CLI connection alive between preview and apply. Receipts belong to
// the server that issued them.
func receiptMutation(name, preview, apply string, params any, paths ...string) mutation {
	return plannedReceiptMutation(name, preview, apply, func(*harness) any { return params }, paths...)
}

func plannedReceiptMutation(name, preview, apply string, params func(*harness) any, paths ...string) mutation {
	return connectedReceiptMutation(name, preview, apply, func(_ *testing.T, h *harness, _ lspSend) any { return params(h) }, paths...)
}

type lspSend = func(method, id string, params any) lspReply

// connectedReceiptMutation lets params read over the same connection first;
// its requests must use ids other than 1 to 3.
func connectedReceiptMutation(name, preview, apply string, params func(*testing.T, *harness, lspSend) any, paths ...string) mutation {
	return mutation{name: "lsp/" + name, touches: paths, journaled: true, overHTTP: true,
		apply: func(t *testing.T, h *harness, _ any) error {
			send := lspConnection(t, h)
			if err := send("initialize", "1", map[string]any{}).failure(); err != nil {
				return err
			}
			send("initialized", "", map[string]any{})
			reply := send(preview, "2", params(t, h, send))
			if err := reply.failure(); err != nil {
				return err
			}
			var payload struct{ Receipt string }
			if err := json.Unmarshal(reply.Result, &payload); err != nil || strings.TrimSpace(payload.Receipt) == "" {
				t.Fatalf("missing receipt in %s: %v", reply.Result, err)
			}
			result := send("workspace/executeCommand", "3", map[string]any{"command": apply, "arguments": []any{map[string]string{"receipt": payload.Receipt}}})
			send("exit", "", nil)
			return result.failure()
		}}
}

func lspConnection(t *testing.T, h *harness) func(string, string, any) lspReply {
	t.Helper()
	client, server := net.Pipe()
	cmd := cli.NewRootCmd()
	cmd.SetArgs([]string{"--vault", h.root, "lsp"})
	cmd.SetIn(server)
	cmd.SetOut(server)
	cmd.SetErr(io.Discard)
	done := make(chan error, 1)
	go func() { err := cmd.Execute(); server.Close(); done <- err }()
	t.Cleanup(func() {
		client.Close()
		if err := <-done; err != nil {
			t.Errorf("bn lsp: %v", err)
		}
	})
	r := bufio.NewReader(client)
	return func(method, id string, params any) lspReply {
		msg := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
		if id != "" {
			msg["id"] = json.RawMessage(id)
		}
		body, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = fmt.Fprintf(client, "Content-Length: %d\r\n\r\n%s", len(body), body); err != nil {
			t.Fatal(err)
		}
		if id == "" {
			return lspReply{}
		}
		return readLSPReply(t, r, method, id)
	}
}
