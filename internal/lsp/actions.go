package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/schema"
)

// codeAction offers the two fixes the server can make, each titled with the
// exact change it will write, which is the preview: "create note" names the
// file it will create, and "repair" lists the values it will change.
func (s *Server) codeAction(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[codeActionParams](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil || c == nil {
		return nil, err
	}
	actions := c.actionsFor(p.Context.Diagnostics, s.opts.Repair != nil)
	actions = onlyKinds(append(actions, s.moreActions(ctx, c, p)...), p.Context.Only)
	actions = s.disableWrites(actions)
	if s.client.actionResolve {
		actions = deferCommands(actions)
	}
	return actions, nil
}

// deferCommands moves each action's command into its data, for a client that
// resolves commands lazily (codeAction/resolve): the list it is sent carries
// titles, which are the previews, and the arguments follow only for the one
// action the user picks.
func deferCommands(actions []codeAction) []codeAction {
	for i := range actions {
		if actions[i].Command != nil {
			actions[i].Data = mustJSON(actions[i].Command)
			actions[i].Command = nil
		}
	}
	return actions
}

// resolveCodeAction answers codeAction/resolve: the command deferCommands
// put in the action's data.
func (s *Server) resolveCodeAction(_ context.Context, params json.RawMessage) (any, error) {
	var action map[string]json.RawMessage
	if err := json.Unmarshal(params, &action); err != nil {
		return nil, errorf(codeInvalidParams, "invalid params: %v", err)
	}
	if raw, ok := action["data"]; ok && len(raw) > 0 && string(raw) != "null" {
		var cmd command
		if err := json.Unmarshal(raw, &cmd); err != nil || cmd.Command == "" {
			return nil, errorf(codeInvalidParams, "code action data is not a command")
		}
		action["command"] = raw
	}
	return action, nil
}

// onlyKinds keeps the actions whose kind is one of only or a sub-kind of
// one ("refactor" admits "refactor.extract"). An empty only keeps all.
func onlyKinds(actions []codeAction, only []string) []codeAction {
	if len(only) == 0 {
		return actions
	}
	out := actions[:0]
	for _, a := range actions {
		for _, kind := range only {
			if a.Kind == kind || strings.HasPrefix(a.Kind, kind+".") {
				out = append(out, a)
				break
			}
		}
	}
	return out
}

// actionsFor lists the fixes for the diagnostics in range. One repair covers
// every repairable property, so it is offered once however many it fixes.
func (c *docContext) actionsFor(diags []Diagnostic, canRepair bool) []codeAction {
	actions := []codeAction{}
	repairOffered := !canRepair
	for _, d := range diags {
		var a codeAction
		var ok bool
		switch {
		case d.Code == codeBrokenLink:
			a, ok = c.createNoteAction(d)
		case strings.HasPrefix(d.Code, codeSchemaPrefix) && !repairOffered:
			a, ok = c.repairAction(d)
			repairOffered = ok
		}
		if ok {
			actions = append(actions, a)
		}
	}
	return actions
}

func (c *docContext) createNoteAction(d Diagnostic) (codeAction, bool) {
	var data brokenLinkData
	if err := json.Unmarshal(d.Data, &data); err != nil || data.Target == "" {
		return codeAction{}, false
	}
	preview, err := noteops.PreviewStubFromBrokenTarget(c.snap.root, c.snap.relPath(c.path), data.Target)
	if err != nil {
		return codeAction{}, false
	}
	return codeAction{
		Title:       fmt.Sprintf("Create note %s", preview.Destination.RelPath),
		Kind:        "quickfix",
		Diagnostics: []Diagnostic{d},
		Command: &command{
			Title: "Create note", Command: commandCreateNote,
			Arguments: []any{c.doc.uri, data.Target},
		},
	}, true
}

func (c *docContext) repairAction(d Diagnostic) (codeAction, bool) {
	if c.front == nil {
		return codeAction{}, false
	}
	result := schema.PlanRepairs(c.front, c.snap.cfg.Frontmatter.Properties)
	if len(result.Actions) == 0 {
		return codeAction{}, false
	}
	changes := make([]string, 0, len(result.Actions))
	for _, a := range result.Actions {
		changes = append(changes, fmt.Sprintf("%s: %s -> %s", a.Property,
			noteops.FormatPreviewValue(a.OldValue), noteops.FormatPreviewValue(a.NewValue)))
	}
	return codeAction{
		Title:       "Repair frontmatter (" + strings.Join(changes, "; ") + ")",
		Kind:        "quickfix",
		Diagnostics: []Diagnostic{d},
		Command: &command{
			Title: "Repair frontmatter", Command: commandRepair,
			Arguments: []any{c.doc.uri},
		},
	}, true
}

// commandHandlers maps each command the server executes to its writer.
func (s *Server) commandHandlers() map[string]func(context.Context, []json.RawMessage) error {
	return map[string]func(context.Context, []json.RawMessage) error{
		commandCreateNote:      func(_ context.Context, a []json.RawMessage) error { return s.runCreateNote(a) },
		commandRepair:          s.runRepair,
		commandFileUnderHub:    s.runFileUnderHub,
		commandSetProperty:     s.runSetProperty,
		commandPinNote:         s.runPinNote,
		commandRetargetLink:    s.runRetargetLink,
		commandExtractNote:     s.runExtractNote,
		commandRelatedFeedback: func(_ context.Context, a []json.RawMessage) error { return s.runRelatedFeedback(a) },
		commandBriefOpen:       func(_ context.Context, a []json.RawMessage) error { return s.runBriefOpen(a) },
		commandBriefAnother:    func(_ context.Context, a []json.RawMessage) error { return s.runBriefAnother(a) },
		commandNewNote:         s.runNewNote,
		commandRelinkRenamed:   s.runRelinkRenamed,
		commandLinkMention:     s.runLinkMention,
		commandCockpit:         s.runCockpitTask,
		commandUndo:            s.runUndo,
		commandSaveView:        s.runSaveView,
		commandPropertyApply:   s.applyProperty(commandPropertyApply),
		commandBulkApply:       s.runBulkApply,
		commandReplaceValues:   s.runReplaceValues,
		commandSchemaApply:     s.applyProperty(commandSchemaApply),
		commandCapture:         s.runCapture,
		commandMoveNote:        s.runMoveNote,
		commandAddToThread:     s.runAddToThread,
		commandToday:           s.runToday,
		commandUnpinNote:       s.runUnpinNote,
		commandUnsetProperty:   s.runUnsetProperty,
		commandContextAdd:      s.runContextAdd,
		commandContextRemove:   s.runContextRemove,
		commandContextNext:     s.runContextNext,
		commandNextStep:        s.runNextStep,
		commandCompleteNote:    s.runCompleteNote,
		commandContextPlace:    s.runContextPlace,
		commandContextOrder:    s.runContextOrder,
		commandRemoveNote:      s.runRemoveNote,
		commandArchiveNote:     s.runArchiveNote,
		commandRelinkNote:      s.runRelinkNote,
		commandRelinkVault:     s.runRelinkVault,
		commandToggleTask:      s.runToggleTask,
		commandConvertMarkdown: s.runConvertMarkdownLink,
		commandQueryLinks:      s.runWriteQueryLinks,
		commandCreateSynthesis: s.runCreateSynthesis,
	}
}

// resultCommands are the commands that answer with a result rather than
// nothing.
func (s *Server) resultCommands() map[string]func(context.Context, []json.RawMessage) (any, error) {
	return map[string]func(context.Context, []json.RawMessage) (any, error){
		commandAddAttachment: s.runAddAttachment,
		commandInboxApply:    s.runInboxApply,
		commandContextCreate: s.runContextCreate,
	}
}

func (s *Server) executeCommand(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[executeCommandParams](params)
	if err != nil {
		return nil, err
	}
	work := s.beginWork(params, "bn: "+strings.TrimPrefix(p.Command, "bn."))
	defer work.end("")
	if run, ok := s.resultCommands()[p.Command]; ok {
		return run(ctx, p.Arguments)
	}
	run, ok := s.commandHandlers()[p.Command]
	if !ok {
		return nil, errorf(codeInvalidParams, "unknown command %q", p.Command)
	}
	return nil, run(ctx, p.Arguments)
}

func stringArgs(args []json.RawMessage, n int) ([]string, error) {
	if len(args) != n {
		return nil, errorf(codeInvalidParams, "want %d arguments, got %d", n, len(args))
	}
	out := make([]string, n)
	for i, raw := range args {
		if err := json.Unmarshal(raw, &out[i]); err != nil {
			return nil, errorf(codeInvalidParams, "argument %d: %v", i+1, err)
		}
	}
	return out, nil
}

// runCreateNote creates the note a broken link names, through the writer the
// browser's broken-link "create" uses.
func (s *Server) runCreateNote(args []json.RawMessage) error {
	a, err := stringArgs(args, 2)
	if err != nil {
		return err
	}
	source, ok := uriToPath(a[0])
	if !ok {
		return errorf(codeInvalidParams, "not a file URI: %s", a[0])
	}
	rel := relTo(s.ws.root(), s.ws.canonical(source))
	command := fmt.Sprintf("%s create %q from %q", s.opts.Command, a[1], rel)
	result, err := noteops.CreateStubFromBrokenTarget(s.ws.root(), rel, a[1], noteops.WithCreateCommand(command))
	s.afterWrite()
	if err != nil {
		return writeFailure(err)
	}
	s.noteCreated(pathToURI(result.Destination.AbsPath))
	s.showMessage(messageInfo, "Created "+result.Destination.RelPath)
	return nil
}

// runRepair runs `bn repair` on one note. It refuses while the note has
// unsaved changes: repair rewrites the file on disk, and the editor's buffer
// would then disagree with it.
func (s *Server) runRepair(ctx context.Context, args []json.RawMessage) error {
	if s.opts.Repair == nil {
		return errorf(codeRequestFailed, "repair is not available")
	}
	a, err := stringArgs(args, 1)
	if err != nil {
		return err
	}
	path, ok := uriToPath(a[0])
	if !ok {
		return errorf(codeInvalidParams, "not a file URI: %s", a[0])
	}
	if doc := s.docs.byFilePath(path); doc != nil {
		if onDisk, err := os.ReadFile(path); err != nil || string(onDisk) != doc.text {
			return errorf(codeRequestFailed, "save %s before repairing it", noteTitle(path))
		}
	}
	output, err := s.opts.Repair(ctx, relTo(s.ws.root(), s.ws.canonical(path)))
	s.afterWrite()
	if err != nil {
		return writeFailure(err)
	}
	if summary := strings.TrimSpace(output); summary != "" {
		s.showMessage(messageInfo, summary)
	}
	return nil
}

func relTo(root, path string) string {
	return (&snapshot{root: root}).relPath(path)
}
