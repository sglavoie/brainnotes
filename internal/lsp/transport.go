package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
)

// codeRequestCancelled answers a request the client cancelled.
const codeRequestCancelled = -32800

// inbox is the queue between the goroutine reading the connection and the
// loop answering requests. Requests are still answered one at a time in
// arrival order; the reader exists so a $/cancelRequest is seen while an
// earlier request is running, not only once it is done. The queue is
// unbounded so the reader never stops reading while a long request runs.
type inbox struct {
	mu     sync.Mutex
	queue  []readResult
	notify chan struct{}

	// cancelled holds IDs cancelled before their request started.
	cancelled map[string]bool
	// running is the ID of the request being answered and how to stop it.
	running       string
	cancelRunning context.CancelFunc
}

type readResult struct {
	msg *rpcMessage
	err error
}

func newInbox() *inbox {
	return &inbox{notify: make(chan struct{}, 1), cancelled: map[string]bool{}}
}

// readLoop reads messages until the stream ends, queueing each one; a
// cancellation is acted on here instead of being queued.
func (b *inbox) readLoop(in io.Reader) {
	r := bufio.NewReader(in)
	for {
		msg, err := readMessage(r)
		if err == nil && msg.Method == "$/cancelRequest" {
			b.cancel(msg.Params)
			continue
		}
		b.push(readResult{msg: msg, err: err})
		if err != nil || msg.Method == "exit" {
			return
		}
	}
}

func (b *inbox) push(r readResult) {
	b.mu.Lock()
	b.queue = append(b.queue, r)
	b.mu.Unlock()
	select {
	case b.notify <- struct{}{}:
	default:
	}
}

// next blocks until a message is queued.
func (b *inbox) next() readResult {
	for {
		b.mu.Lock()
		if len(b.queue) > 0 {
			r := b.queue[0]
			b.queue[0] = readResult{}
			b.queue = b.queue[1:]
			b.mu.Unlock()
			return r
		}
		b.mu.Unlock()
		<-b.notify
	}
}

// cancel stops the running request with that ID, or marks a queued one so it
// is answered as cancelled without running.
func (b *inbox) cancel(params json.RawMessage) {
	var p struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(params, &p) != nil || len(p.ID) == 0 {
		return
	}
	id := idKey(p.ID)
	b.mu.Lock()
	defer b.mu.Unlock()
	if id == b.running && b.cancelRunning != nil {
		b.cancelRunning()
		return
	}
	b.cancelled[id] = true
}

// start registers the request about to run. It reports false when the
// client already cancelled it.
func (b *inbox) start(id json.RawMessage, cancel context.CancelFunc) bool {
	key := idKey(id)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cancelled[key] {
		delete(b.cancelled, key)
		return false
	}
	b.running, b.cancelRunning = key, cancel
	return true
}

func (b *inbox) finish() {
	b.mu.Lock()
	b.running, b.cancelRunning = "", nil
	b.mu.Unlock()
}

// idKey spells a request ID the same way however the client spaced it.
func idKey(id json.RawMessage) string {
	var buf bytes.Buffer
	if json.Compact(&buf, id) != nil {
		return string(id)
	}
	return buf.String()
}

// uncancellable lists the methods whose handler writes the vault. A write
// that has started runs to its end even if the client cancels: noteops
// already makes it all-or-nothing, and stopping it would only lose the answer.
// One cancelled before it started is still dropped.
var uncancellable = map[string]bool{
	"workspace/executeCommand": true,
	"textDocument/rename":      true,
	"workspace/didRenameFiles": true,
}

// requestContext is the context a request runs under, and whether it may
// run at all.
func (s *Server) requestContext(ctx context.Context, msg *rpcMessage) (context.Context, context.CancelFunc, bool) {
	if msg.ID == nil || s.inbox == nil {
		return ctx, func() {}, true
	}
	if uncancellable[msg.Method] {
		ctx = context.WithoutCancel(ctx)
	}
	ctx, cancel := context.WithCancel(ctx)
	if !s.inbox.start(msg.ID, cancel) {
		cancel()
		return ctx, cancel, false
	}
	return ctx, func() { s.inbox.finish(); cancel() }, true
}

// cancelledError is the answer to a request the client cancelled.
func cancelledError() *rpcError {
	return errorf(codeRequestCancelled, "request cancelled")
}

func isCancellation(ctx context.Context, err error) bool {
	return ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, ctx.Err()))
}
