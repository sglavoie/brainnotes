package lsp

import (
	"encoding/json"
	"fmt"
)

// clientSupport is what the client announced at initialize beyond pull
// diagnostics.
type clientSupport struct {
	// showDocument: the client opens a document the server names
	// (window/showDocument), so any LSP editor follows a rename or a create.
	showDocument bool
	// noteEvents: the client follows bn/noteRenamed and bn/noteCreated
	// itself (the VS Code extension), so window/showDocument would open the
	// note twice.
	noteEvents bool
	// completionResolve: the client asks for a completion item's
	// documentation when it is selected (completionItem/resolve).
	completionResolve bool
	// actionResolve: the client resolves a code action's command lazily
	// (codeAction/resolve).
	actionResolve bool
	// folders are the workspace folders the client opened.
	folders []workspaceFolder
}

type workspaceFolder struct {
	URI  string `json:"uri"`
	Name string `json:"name"`
}

type clientCapabilities struct {
	Window struct {
		ShowDocument struct {
			Support bool `json:"support"`
		} `json:"showDocument"`
	} `json:"window"`
	TextDocument struct {
		Completion struct {
			CompletionItem struct {
				ResolveSupport struct {
					Properties []string `json:"properties"`
				} `json:"resolveSupport"`
			} `json:"completionItem"`
		} `json:"completion"`
		CodeAction struct {
			DataSupport    bool `json:"dataSupport"`
			ResolveSupport struct {
				Properties []string `json:"properties"`
			} `json:"resolveSupport"`
		} `json:"codeAction"`
	} `json:"textDocument"`
	Experimental struct {
		BnNoteEvents bool `json:"bnNoteEvents"`
	} `json:"experimental"`
}

func (p initializeParams) clientSupport() clientSupport {
	var caps clientCapabilities
	_ = json.Unmarshal(p.RawCapabilities, &caps)
	c := clientSupport{
		showDocument:      caps.Window.ShowDocument.Support,
		noteEvents:        caps.Experimental.BnNoteEvents,
		completionResolve: containsString(caps.TextDocument.Completion.CompletionItem.ResolveSupport.Properties, "documentation"),
		actionResolve: caps.TextDocument.CodeAction.DataSupport &&
			containsString(caps.TextDocument.CodeAction.ResolveSupport.Properties, "command"),
		folders: p.WorkspaceFolders,
	}
	if len(c.folders) == 0 && p.RootURI != "" {
		c.folders = []workspaceFolder{{URI: p.RootURI}}
	}
	return c
}

// sendRequest sends a request to the client. Nothing waits on the answer:
// dispatch drops responses, and every request the server sends is advice
// the client may decline.
func (s *Server) sendRequest(method string, params any) {
	s.requestSeq++
	id, _ := json.Marshal(fmt.Sprintf("bn-%d", s.requestSeq))
	var raw json.RawMessage
	if params != nil {
		var err error
		if raw, err = json.Marshal(params); err != nil {
			s.logf("lsp: encode %s: %v", method, err)
			return
		}
	}
	if err := s.out.write(&rpcMessage{ID: id, Method: method, Params: raw}); err != nil {
		s.logf("lsp: %s: %v", method, err)
	}
}

type showDocumentParams struct {
	URI       string `json:"uri"`
	TakeFocus bool   `json:"takeFocus"`
}

// noteCreated tells the client a write created a note, so it can open it:
// bn/noteCreated for the VS Code extension, window/showDocument for any
// other editor that supports it.
func (s *Server) noteCreated(uri string) {
	if err := s.out.notify("bn/noteCreated", noteCreatedParams{URI: uri}); err != nil {
		s.logf("lsp: notify create: %v", err)
	}
	s.showDocument(uri)
}

// noteRenamed tells the client a write moved a note. An editor following
// window/showDocument opens the new path; only the extension also closes
// the stale tab, which LSP has no request for.
func (s *Server) noteRenamed(oldURI, newURI string) {
	if err := s.out.notify("bn/noteRenamed", noteRenamedParams{OldURI: oldURI, NewURI: newURI}); err != nil {
		s.logf("lsp: notify rename: %v", err)
	}
	s.showDocument(newURI)
}

func (s *Server) showDocument(uri string) {
	if s.client.showDocument && !s.client.noteEvents {
		s.sendRequest("window/showDocument", showDocumentParams{URI: uri, TakeFocus: true})
	}
}

// workDone reports progress on a request the client gave a workDoneToken.
// Without a token every method is a no-op, so handlers call it
// unconditionally.
type workDone struct {
	s     *Server
	token json.RawMessage
	last  int
}

type workDoneParams struct {
	WorkDoneToken json.RawMessage `json:"workDoneToken"`
}

// beginWork starts progress for a request whose params carry a token.
func (s *Server) beginWork(params json.RawMessage, title string) *workDone {
	var p workDoneParams
	if json.Unmarshal(params, &p) != nil || len(p.WorkDoneToken) == 0 || string(p.WorkDoneToken) == "null" {
		return &workDone{}
	}
	w := &workDone{s: s, token: p.WorkDoneToken, last: -1}
	w.send(map[string]any{"kind": "begin", "title": title, "cancellable": true, "percentage": 0})
	return w
}

// report sends done out of total, at most once per percent.
func (w *workDone) report(done, total int, message string) {
	if w.s == nil || total <= 0 {
		return
	}
	pct := done * 100 / total
	if pct == w.last {
		return
	}
	w.last = pct
	w.send(map[string]any{"kind": "report", "percentage": pct, "message": message})
}

func (w *workDone) end(message string) {
	if w.s == nil {
		return
	}
	w.send(map[string]any{"kind": "end", "message": message})
	w.s = nil
}

func (w *workDone) send(value map[string]any) {
	if err := w.s.out.notify("$/progress", map[string]any{"token": w.token, "value": value}); err != nil {
		w.s.logf("lsp: progress: %v", err)
	}
}
