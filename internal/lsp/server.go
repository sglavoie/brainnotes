package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/propworkbench"
)

// Options configure a Server.
type Options struct {
	// Config is the vault configuration `bn` resolved at startup.
	Config *config.Config
	// ReloadConfig re-reads the configuration after the editor reports that
	// brainnotes.toml changed. Nil keeps the startup configuration.
	ReloadConfig func() (*config.Config, error)
	// Repair runs `bn repair` on one vault-relative note path and returns its
	// output. Nil hides the repair code action.
	Repair func(ctx context.Context, relPath string) (string, error)
	// Bn runs a bn subcommand against the vault (`bn pin <note>`, `bn new
	// <template> <title>`) and returns its output, so the server's pin and
	// new-note writes are the CLI's. Nil hides those commands.
	Bn func(ctx context.Context, args ...string) (string, error)
	// Command is the invocation recorded in the journal for writes this server
	// makes, such as "bn lsp".
	Command string
	// Logf receives diagnostics about the server itself. Nil discards them.
	Logf func(format string, args ...any)
}

// handler answers one method. A notification's result is discarded.
type handler func(ctx context.Context, params json.RawMessage) (any, error)

// Server is one language-server session over one connection.
type Server struct {
	opts     Options
	out      *connWriter
	docs     *documents
	ws       *workspace
	handlers map[string]handler

	initialized     bool
	linkSuggestions bool
	// pull is the client's pull-diagnostics support (see pulldiag.go).
	pull pullMode
	// client is what else the client said it can do at initialize.
	client     clientSupport
	requestSeq int
	shutdown   bool
	// inbox queues incoming messages and tracks cancellation (transport.go).
	inbox *inbox
	// relinks caches relink dry runs for code actions (vaultcmds.go).
	relinks          relinkCache
	bulkReceipts     *propworkbench.Store[bulkPlan]
	replaceReceipts  *propworkbench.Store[replaceReceipt]
	propertyReceipts *propworkbench.Store[propertyReceipt]
	inboxReceipts    *propworkbench.Store[inboxReceipt]
}

// NewServer opens the vault and prepares a session. Nothing is read from the
// vault until the first request needs a snapshot.
func NewServer(opts Options) (*Server, error) {
	if opts.Config == nil {
		return nil, errors.New("lsp: no vault configuration")
	}
	if opts.Command == "" {
		opts.Command = "bn lsp"
	}
	ws, err := newWorkspace(opts.Config, opts.ReloadConfig)
	if err != nil {
		return nil, err
	}
	s := &Server{opts: opts, docs: newDocuments(), ws: ws, linkSuggestions: true}
	s.bulkReceipts = propworkbench.NewStore[bulkPlan](0, nil)
	s.replaceReceipts = propworkbench.NewStore[replaceReceipt](0, nil)
	s.propertyReceipts = propworkbench.NewStore[propertyReceipt](0, nil)
	s.inboxReceipts = propworkbench.NewStore[inboxReceipt](0, nil)
	ws.logf = s.logf
	s.handlers = s.routes()
	return s, nil
}

func (s *Server) routes() map[string]handler {
	return map[string]handler{
		"initialize":                          s.initialize,
		"initialized":                         ignore,
		"shutdown":                            s.handleShutdown,
		"$/cancelRequest":                     ignore,
		"$/setTrace":                          ignore,
		"textDocument/didOpen":                s.didOpen,
		"textDocument/didChange":              s.didChange,
		"textDocument/didClose":               s.didClose,
		"textDocument/didSave":                s.didSave,
		"workspace/didChangeWatchedFiles":     s.didChangeWatchedFiles,
		"workspace/didChangeConfiguration":    s.didChangeConfiguration,
		"workspace/didChangeWorkspaceFolders": s.didChangeWorkspaceFolders,
		"textDocument/definition":             s.definition,
		"textDocument/references":             s.references,
		"textDocument/completion":             s.completion,
		"completionItem/resolve":              s.resolveCompletion,
		"textDocument/hover":                  s.hover,
		"textDocument/prepareRename":          s.prepareRename,
		"textDocument/rename":                 s.rename,
		"textDocument/codeAction":             s.codeAction,
		"workspace/executeCommand":            s.executeCommand,
		"textDocument/documentLink":           s.documentLinks,
		"textDocument/documentSymbol":         s.documentSymbols,
		"workspace/symbol":                    s.workspaceSymbols,
		"textDocument/foldingRange":           s.foldingRanges,
		"textDocument/documentHighlight":      s.documentHighlights,
		"textDocument/codeLens":               s.codeLenses,
		"textDocument/inlayHint":              s.inlayHints,
		"textDocument/prepareCallHierarchy":   s.prepareCallHierarchy,
		"callHierarchy/incomingCalls":         s.incomingCalls,
		"callHierarchy/outgoingCalls":         s.outgoingCalls,
		"workspace/didRenameFiles":            s.didRenameFiles,
		"bn/related":                          s.handleRelated,
		"bn/unfiled":                          s.handleUnfiled,
		"bn/pinned":                           s.handlePinned,
		"bn/contexts":                         s.handleContexts,
		"bn/todayPanel":                       s.handleTodayPanel,
		"bn/tasks":                            s.handleTasks,
		"bn/inbox":                            s.handleInbox,
		"bn/inboxPreview":                     s.handleInboxPreview,
		"bn/properties":                       s.handleProperties,
		"bn/propertyDetail":                   s.handlePropertyDetail,
		"bn/propertyPreview":                  s.handlePropertyPreview,
		"bn/bulkPreview":                      s.handleBulkPreview,
		"bn/folderNotes":                      s.handleFolderNotes,
		"bn/replacePreview":                   s.handleReplacePreview,
		"bn/schemaPreview":                    s.handleSchemaPreview,
		"bn/query":                            s.handleQuery,
		"bn/queryCompletions":                 s.handleQueryCompletions,
		"bn/home":                             s.handleHome,
		"bn/fixes":                            s.handleFixes,
		"bn/backlinks":                        s.handleBacklinks,
		"bn/preview":                          s.handlePreview,
		"bn/neighbourhood":                    s.handleNeighbourhood,
		"bn/brief":                            s.handleBrief,
		"bn/filingSuggestions":                s.handleFilingSuggestions,
		"bn/templates":                        s.handleTemplates,
		"bn/mentions":                         s.handleMentions,
		"bn/history":                          s.handleHistory,
		"bn/undoPreview":                      s.handleUndoPreview,
		"textDocument/diagnostic":             s.handleDocumentDiagnostic,
		"workspace/diagnostic":                s.handleWorkspaceDiagnostic,
		"textDocument/semanticTokens/full":    s.handleSemanticTokens,
		"textDocument/selectionRange":         s.handleSelectionRange,
		"bn/threads":                          s.handleThreads,
		"bn/context":                          s.handleContext,
		"bn/search":                           s.handleSearch,
		"codeAction/resolve":                  s.resolveCodeAction,
		"bn/views":                            s.handleViews,
		"bn/viewNotes":                        s.handleViewNotes,
		"bn/status":                           s.handleStatus,
		"bn/relinkPreview":                    s.handleRelinkPreview,
		"bn/synthesisPreview":                 s.handleSynthesisPreview,
	}
}

func ignore(context.Context, json.RawMessage) (any, error) { return nil, nil }

// Serve reads requests from in and writes responses to out until the client
// sends exit or closes the stream. Requests are answered one at a time, in the
// order they arrive, so a handler never races the document store; a goroutine
// reads ahead so a $/cancelRequest reaches the request it names while it runs.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	s.out = &connWriter{w: out}
	s.inbox = newInbox()
	go s.inbox.readLoop(in)
	for {
		next := s.inbox.next()
		if errors.Is(next.err, io.EOF) {
			return nil
		}
		if next.err != nil {
			return next.err
		}
		if next.msg.Method == "exit" {
			return nil
		}
		if err := s.dispatch(ctx, next.msg); err != nil {
			return err
		}
	}
}

func (s *Server) dispatch(ctx context.Context, msg *rpcMessage) error {
	if msg.Error != nil {
		return s.out.respond(nil, nil, msg.Error)
	}
	if msg.Method == "" {
		return nil // a response to a request the server sent; nothing waits on it
	}
	reqCtx, done, ok := s.requestContext(ctx, msg)
	if !ok {
		return s.out.respond(msg.ID, nil, cancelledError())
	}
	result, rerr := s.call(reqCtx, msg)
	done()
	if msg.ID == nil {
		if rerr != nil {
			s.logf("lsp: %s: %v", msg.Method, rerr)
		}
		return nil
	}
	return s.out.respond(msg.ID, result, rerr)
}

func (s *Server) call(ctx context.Context, msg *rpcMessage) (any, *rpcError) {
	h, ok := s.handlers[msg.Method]
	if !ok {
		return nil, errorf(codeMethodNotFound, "method not supported: %s", msg.Method)
	}
	if s.shutdown && msg.ID != nil {
		return nil, errorf(codeInvalidRequest, "server is shutting down")
	}
	if !s.initialized && msg.Method != "initialize" && msg.ID != nil {
		return nil, errorf(-32002, "server not initialized")
	}
	result, err := h(ctx, msg.Params)
	if err == nil {
		return result, nil
	}
	if isCancellation(ctx, err) {
		return nil, cancelledError()
	}
	var rerr *rpcError
	if errors.As(err, &rerr) {
		return nil, rerr
	}
	return nil, errorf(codeRequestFailed, "%v", err)
}

func (s *Server) handleShutdown(context.Context, json.RawMessage) (any, error) {
	s.shutdown = true
	return nil, nil
}

func (s *Server) logf(format string, args ...any) {
	if s.opts.Logf != nil {
		s.opts.Logf(format, args...)
	}
}

func (s *Server) showMessage(kind int, message string) {
	if err := s.out.notify("window/showMessage", showMessageParams{Type: kind, Message: message}); err != nil {
		s.logf("lsp: show message: %v", err)
	}
}

func decode[T any](params json.RawMessage) (T, error) {
	var v T
	if err := json.Unmarshal(params, &v); err != nil {
		return v, errorf(codeInvalidParams, "invalid params: %v", err)
	}
	return v, nil
}
