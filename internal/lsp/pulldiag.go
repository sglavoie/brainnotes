package lsp

import (
	"context"
	"encoding/json"
	"fmt"
)

// Pull diagnostics. A client that can pull (LSP 3.17) asks for one document's
// diagnostics, or for every note's, instead of waiting for pushes; the
// workspace form is a vault-wide problems list, `bn lint` and more, without
// opening a note. A client that pulls is not also pushed to, so it never
// shows a problem twice.

// pullMode records what the client said it can do at initialize.
type pullMode struct {
	enabled bool
	refresh bool
	// generation advances on every write and configuration reload, which
	// change diagnostics without changing any note's text.
	generation int
}

type initializeParams struct {
	InitializationOptions json.RawMessage   `json:"initializationOptions"`
	RawCapabilities       json.RawMessage   `json:"capabilities"`
	RootURI               string            `json:"rootUri"`
	WorkspaceFolders      []workspaceFolder `json:"workspaceFolders"`
}

type pullCapabilities struct {
	TextDocument struct {
		Diagnostic json.RawMessage `json:"diagnostic"`
	} `json:"textDocument"`
	Workspace struct {
		Diagnostics struct {
			RefreshSupport bool `json:"refreshSupport"`
		} `json:"diagnostics"`
	} `json:"workspace"`
}

func (p initializeParams) pullMode() pullMode {
	var caps pullCapabilities
	_ = json.Unmarshal(p.RawCapabilities, &caps)
	raw := caps.TextDocument.Diagnostic
	return pullMode{
		enabled: len(raw) > 0 && string(raw) != "null",
		refresh: caps.Workspace.Diagnostics.RefreshSupport,
	}
}

type fullReport struct {
	Kind     string       `json:"kind"`
	ResultID string       `json:"resultId,omitempty"`
	Items    []Diagnostic `json:"items"`
}

// handleDocumentDiagnostic answers textDocument/diagnostic for an open note.
func (s *Server) handleDocumentDiagnostic(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[textDocumentParams](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return fullReport{Kind: "full", Items: []Diagnostic{}}, nil
	}
	return fullReport{Kind: "full", Items: c.diagnostics()}, nil
}

type workspaceDiagnosticParams struct {
	PreviousResultIDs []struct {
		URI   string `json:"uri"`
		Value string `json:"value"`
	} `json:"previousResultIds"`
}

type workspaceReportItem struct {
	Kind     string       `json:"kind"`
	URI      string       `json:"uri"`
	Version  *int         `json:"version"`
	ResultID string       `json:"resultId"`
	Items    []Diagnostic `json:"items,omitempty"`
}

// handleWorkspaceDiagnostic answers workspace/diagnostic with every note's
// diagnostics. Each report's result ID names the vault state it was computed
// from (every note's content, open text included, and the write generation),
// so a client that asks again with nothing changed gets "unchanged" back
// without the server recomputing a note.
//
// It is the one request that reads every note, so it checks for cancellation
// between notes and reports progress when the client passed a token.
func (s *Server) handleWorkspaceDiagnostic(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[workspaceDiagnosticParams](params)
	if err != nil {
		return nil, err
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	resultID := fmt.Sprintf("%s.%d", diskFingerprint(snap.notes), s.pull.generation)
	previous := make(map[string]string, len(p.PreviousResultIDs))
	for _, r := range p.PreviousResultIDs {
		previous[r.URI] = r.Value
	}
	items := make([]workspaceReportItem, 0, len(snap.notes))
	work := s.beginWork(params, "Checking the vault")
	defer work.end("")
	for i, n := range snap.notes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		work.report(i, len(snap.notes), relTo(s.ws.root(), n.Path))
		uri := pathToURI(n.Path)
		doc := s.docs.byFilePath(n.Path)
		var version *int
		if doc != nil {
			v := doc.version
			version = &v
			uri = doc.uri
		}
		if previous[uri] == resultID {
			items = append(items, workspaceReportItem{Kind: "unchanged", URI: uri, Version: version, ResultID: resultID})
			continue
		}
		if doc == nil {
			text, ok := snap.source(n.Path)
			if !ok {
				continue
			}
			doc = &document{uri: uri, path: n.Path, text: text}
		}
		diags := newDocContext(snap, doc, n.Path).diagnostics()
		items = append(items, workspaceReportItem{Kind: "full", URI: uri, Version: version, ResultID: resultID, Items: diags})
	}
	return map[string]any{"items": items}, nil
}

// refreshDiagnostics asks a pulling client to pull again after something
// changed that the editor did not type: a write, a reload, a file event.
func (s *Server) refreshDiagnostics() {
	s.pull.generation++
	if !s.pull.refresh {
		return
	}
	s.sendRequest("workspace/diagnostic/refresh", nil)
}
