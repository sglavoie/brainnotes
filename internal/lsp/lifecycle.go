package lsp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/sglavoie/brainnotes/internal/buildinfo"
)

// Command identifiers the server executes through workspace/executeCommand.
const (
	commandCreateNote = "bn.createNote"
	commandRepair     = "bn.repairNote"
)

func (s *Server) initialize(_ context.Context, params json.RawMessage) (any, error) {
	s.initialized = true
	if p, err := decode[initializeParams](params); err == nil {
		var settings editorSettings
		if json.Unmarshal(p.InitializationOptions, &settings) == nil {
			s.applyEditorSettings(settings)
		}
		s.pull = p.pullMode()
		s.client = p.clientSupport()
		s.warnForeignFolders(s.client.folders)
	}
	commands := []string{commandCreateNote, commandFileUnderHub, commandSetProperty, commandRetargetLink,
		commandExtractNote, commandRelatedFeedback, commandBriefOpen, commandBriefAnother, commandRelinkRenamed, commandLinkMention, commandCockpit, commandUndo,
		commandAddToThread, commandUnsetProperty, commandToggleTask, commandConvertMarkdown, commandQueryLinks,
		commandAddAttachment, commandCreateSynthesis, commandSaveView, commandPropertyApply, commandSchemaApply, commandBulkApply, commandInboxApply,
		commandContextCreate, commandContextAdd, commandContextRemove, commandContextNext, commandContextPlace, commandContextOrder,
		commandNextStep, commandCompleteNote}
	if s.opts.Repair != nil {
		commands = append(commands, commandRepair)
	}
	if s.opts.Bn != nil {
		commands = append(commands, commandPinNote, commandNewNote, commandCapture, commandMoveNote,
			commandToday, commandUnpinNote, commandRemoveNote, commandArchiveNote, commandRelinkNote, commandRelinkVault, commandReplaceValues)
	}
	return map[string]any{
		"capabilities": map[string]any{
			"textDocumentSync": map[string]any{
				"openClose": true,
				"change":    1, // full text on every change
				"save":      map[string]any{"includeText": false},
			},
			"definitionProvider": true,
			"referencesProvider": true,
			"hoverProvider":      true,
			"completionProvider": map[string]any{
				"triggerCharacters": []string{"[", "#", ":"},
				"resolveProvider":   true,
			},
			"renameProvider": map[string]any{"prepareProvider": true},
			"codeActionProvider": map[string]any{"resolveProvider": true, "codeActionKinds": []string{
				"quickfix", "refactor.extract", "refactor.rewrite", "source"}},
			"executeCommandProvider":    map[string]any{"commands": commands, "workDoneProgress": true},
			"documentLinkProvider":      map[string]any{"resolveProvider": false},
			"documentSymbolProvider":    true,
			"workspaceSymbolProvider":   true,
			"foldingRangeProvider":      true,
			"documentHighlightProvider": true,
			"codeLensProvider":          map[string]any{"resolveProvider": false},
			"inlayHintProvider":         true,
			"callHierarchyProvider":     true,
			"semanticTokensProvider":    semanticLegend(),
			"selectionRangeProvider":    true,
			"diagnosticProvider": map[string]any{
				"identifier": "bn", "interFileDependencies": true, "workspaceDiagnostics": true, "workDoneProgress": true,
			},
			"workspace": map[string]any{
				"workspaceFolders": map[string]any{"supported": true, "changeNotifications": true},
				"fileOperations": map[string]any{
					"didRename": map[string]any{"filters": []any{
						map[string]any{"scheme": "file", "pattern": map[string]any{"glob": "**/*.md"}},
						map[string]any{"scheme": "file", "pattern": map[string]any{"glob": "**/*", "matches": "folder"}},
					}},
				}},
		},
		"serverInfo": map[string]any{"name": "bn", "version": buildinfo.ID()},
	}, nil
}

func (s *Server) didOpen(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[didOpenParams](params)
	if err != nil {
		return nil, err
	}
	if doc := s.docs.open(p.TextDocument.URI, p.TextDocument.Version, p.TextDocument.Text); doc != nil {
		s.publishDiagnostics(doc)
	}
	return nil, nil
}

func (s *Server) didChange(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[didChangeParams](params)
	if err != nil {
		return nil, err
	}
	// A pulling client asks again for what a keystroke changes (the server
	// declares inter-file dependencies), so only a pushed-to one is sent
	// fresh diagnostics here.
	if doc := s.docs.change(p.TextDocument.URI, p.TextDocument.Version, p.ContentChanges); doc != nil && !s.pull.enabled {
		s.publishAll()
	}
	return nil, nil
}

func (s *Server) didClose(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[didCloseParams](params)
	if err != nil {
		return nil, err
	}
	s.docs.close(p.TextDocument.URI)
	// A closed note's diagnostics belong to the editor's problem list only
	// while it is open.
	return nil, s.out.notify("textDocument/publishDiagnostics",
		publishDiagnosticsParams{URI: p.TextDocument.URI, Diagnostics: []Diagnostic{}})
}

func (s *Server) didSave(context.Context, json.RawMessage) (any, error) {
	s.ws.invalidate()
	s.publishAll()
	return nil, nil
}

// didChangeWatchedFiles reloads the vault, and the configuration when a
// configuration layer changed, then refreshes every open note's diagnostics:
// a note created or renamed elsewhere can fix or break a link in any of them.
func (s *Server) didChangeWatchedFiles(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[didChangeWatchedFilesParams](params)
	if err != nil {
		return nil, err
	}
	s.ws.invalidate()
	for _, change := range p.Changes {
		path, ok := uriToPath(change.URI)
		if ok && isConfigFile(s.ws.root(), path) {
			if err := s.ws.reloadConfig(); err != nil {
				s.showMessage(messageWarning, "bn: brainnotes.toml did not load, keeping the previous configuration: "+err.Error())
			}
			break
		}
	}
	s.publishAll()
	return nil, nil
}

// isConfigFile reports whether path is one of the vault's configuration
// layers: a .toml file at the vault root or directly in .bnotes/.
func isConfigFile(root, path string) bool {
	if !strings.EqualFold(filepath.Ext(path), ".toml") {
		return false
	}
	dir := filepath.Dir(path)
	return dir == root || dir == filepath.Join(root, ".bnotes")
}

type editorSettings struct {
	LinkSuggestions *bool `json:"linkSuggestions"`
}

func (s *Server) applyEditorSettings(settings editorSettings) {
	if settings.LinkSuggestions != nil {
		s.linkSuggestions = *settings.LinkSuggestions
	}
}

func (s *Server) didChangeConfiguration(_ context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Settings struct {
			BrainNotes editorSettings `json:"brainnotes"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, errorf(codeInvalidParams, "invalid settings: %v", err)
	}
	s.applyEditorSettings(p.Settings.BrainNotes)
	return nil, nil
}
