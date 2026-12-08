package lsp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
)

// maxMessageBytes bounds one incoming message, so a broken client cannot make
// the server allocate without limit.
const maxMessageBytes = 64 << 20

// JSON-RPC error codes the server answers with.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
	codeRequestFailed  = -32803
)

// rpcMessage is one JSON-RPC 2.0 message in either direction. A request has an
// ID and a Method, a notification only a Method, a response only an ID.
type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// rpcError is a JSON-RPC error object. It is also the error a handler returns
// to choose its own code.
type rpcError struct {
	Code    int           `json:"code"`
	Message string        `json:"message"`
	Data    *rpcErrorData `json:"data,omitempty"`
}

// rpcErrorData carries a failed write's stable noteops code, the same code the
// browser's JSON errors carry, so a client can tell a refused location from a
// conflict from a write that landed but could not be snapshotted.
type rpcErrorData struct {
	Code string `json:"code"`
	// URIs names, for codeUnsaved, the open documents to save before a retry.
	URIs    []string `json:"uris,omitempty"`
	Receipt string   `json:"receipt,omitempty"`
	Diff    string   `json:"diff,omitempty"`
}

func (e *rpcError) Error() string { return e.Message }

func errorf(code int, format string, args ...any) *rpcError {
	return &rpcError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// readMessage reads one Content-Length framed message.
func readMessage(r *bufio.Reader) (*rpcMessage, error) {
	headers, err := textproto.NewReader(r).ReadMIMEHeader()
	if err != nil {
		if errors.Is(err, io.EOF) && len(headers) == 0 {
			return nil, io.EOF
		}
		return nil, fmt.Errorf("lsp: read headers: %w", err)
	}
	length, err := strconv.Atoi(strings.TrimSpace(headers.Get("Content-Length")))
	if err != nil || length < 0 || length > maxMessageBytes {
		return nil, fmt.Errorf("lsp: bad Content-Length %q", headers.Get("Content-Length"))
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, fmt.Errorf("lsp: read body: %w", err)
	}
	var msg rpcMessage
	if err := json.Unmarshal(body, &msg); err != nil {
		return &rpcMessage{Error: errorf(codeParseError, "parse error: %v", err)}, nil
	}
	return &msg, nil
}

// connWriter frames outgoing messages. It is safe for concurrent use, so a
// notification sent from a background refresh never interleaves with a
// response.
type connWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (c *connWriter) write(msg *rpcMessage) error {
	msg.JSONRPC = "2.0"
	body, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("lsp: encode message: %w", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := fmt.Fprintf(c.w, "Content-Length: %d\r\n\r\n", len(body)); err != nil {
		return err
	}
	_, err = c.w.Write(body)
	return err
}

func (c *connWriter) notify(method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("lsp: encode %s: %w", method, err)
	}
	return c.write(&rpcMessage{Method: method, Params: raw})
}

func (c *connWriter) respond(id json.RawMessage, result any, rerr *rpcError) error {
	if rerr != nil {
		return c.write(&rpcMessage{ID: id, Error: rerr})
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return c.write(&rpcMessage{ID: id, Error: errorf(codeInternalError, "encode result: %v", err)})
	}
	return c.write(&rpcMessage{ID: id, Result: raw})
}
