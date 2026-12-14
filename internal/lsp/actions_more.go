package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/pins"
)

const (
	// maxRetargetActions bounds the close titles a broken link is offered.
	maxRetargetActions = 3
	// maxFilingActions bounds the hubs an unfiled note is offered.
	maxFilingActions = 3
	// maxValueActions bounds the values a property fix offers.
	maxValueActions = 5
)

// moreActions are the fixes and commands beyond create and repair. Each is
// titled with the change it writes, which is its preview.
func (s *Server) moreActions(ctx context.Context, c *docContext, p codeActionParams) []codeAction {
	var out []codeAction
	for _, d := range p.Context.Diagnostics {
		out = append(out, s.fixesFor(c, d)...)
	}
	out = append(out, s.relinkNoteAction(ctx, c, p.Context.Diagnostics)...)
	out = append(out, c.taskAction(p.Range.Start)...)
	out = append(out, c.markdownLinkAction(p.Range.Start)...)
	out = append(out, c.queryLinkActions(ctx, p.Range.Start)...)
	out = append(out, c.unsetPropertyAction(p.Range.Start)...)
	out = append(out, c.extractActions(p.Range)...)
	out = append(out, c.threadActions(p.Range)...)
	if s.opts.Bn != nil {
		out = append(out, c.captureAction(p.Range)...)
	}
	out = append(out, c.propertyValueActions(p.Range.Start)...)
	if a, ok := c.pinAction(); ok {
		out = append(out, a)
	}
	if s.opts.Bn != nil {
		if a, ok := c.unpinAction(); ok {
			out = append(out, a)
		}
		if a, ok := c.removeAction(); ok {
			out = append(out, a)
		}
		if a, ok := c.archiveAction(); ok {
			out = append(out, a)
		}
	}
	return out
}

// fixesFor lists the quick fixes for one diagnostic, by its code.
func (s *Server) fixesFor(c *docContext, d Diagnostic) []codeAction {
	if strings.HasPrefix(d.Code, codeHygienePrefix) {
		return c.hygieneActions(d)
	}
	switch d.Code {
	case codeBrokenLink:
		return c.retargetActions(d)
	case codeLinkSpelling:
		return c.spellingAction(d)
	case codeUnfiled:
		return s.filingActions(c, d)
	case codeSchemaPrefix + "missing":
		return c.missingPropertyActions(d)
	case codeMissingMedia:
		return c.mediaActions(d)
	case codeUnlinkedMention:
		return c.linkMentionAction(d)
	}
	return nil
}

func diagnosticRange(c *docContext, d Diagnostic) (docLink, bool) {
	return linkAt(c.links(), c.li.offset(d.Range.Start))
}

// retargetActions point a broken link at an existing title within a few
// edits of it.
func (c *docContext) retargetActions(d Diagnostic) []codeAction {
	dl, ok := diagnosticRange(c, d)
	if !ok {
		return nil
	}
	var out []codeAction
	for _, title := range c.snap.closestTitles(dl.link.Title(), maxRetargetActions) {
		target := withTitle(dl.link.Target, title)
		if c.snap.titleAmbiguous(title) {
			continue // a bare title naming several notes would stay broken in another way
		}
		out = append(out, c.retargetAction(d, dl, target, fmt.Sprintf("Change link to %s", dl.link.WithTarget(target))))
	}
	return out
}

func (c *docContext) spellingAction(d Diagnostic) []codeAction {
	var data retargetData
	if err := json.Unmarshal(d.Data, &data); err != nil {
		return nil
	}
	dl, ok := diagnosticRange(c, d)
	if !ok || dl.link.Raw != data.Raw {
		return nil
	}
	return []codeAction{c.retargetAction(d, dl, data.Target, fmt.Sprintf("Spell the title exactly: %s", dl.link.WithTarget(data.Target)))}
}

func (c *docContext) retargetAction(d Diagnostic, dl docLink, target, title string) codeAction {
	return codeAction{
		Title: title, Kind: "quickfix", Diagnostics: []Diagnostic{d},
		Command: &command{Title: title, Command: commandRetargetLink, Arguments: []any{retargetLinkArgs{
			URI: c.doc.uri, Range: c.li.rangeOf(dl.start, dl.end), Raw: dl.link.Raw, Target: target,
		}}},
	}
}

// filingActions offer the hubs triage suggests for an unfiled note.
func (s *Server) filingActions(c *docContext, d Diagnostic) []codeAction {
	suggestions, err := s.filingSuggestions(c.snap, c.snap.relPath(c.path))
	if err != nil {
		return nil
	}
	var out []codeAction
	for _, sg := range suggestions[:min(len(suggestions), maxFilingActions)] {
		title := fmt.Sprintf("File under %s (adds [[%s]] to %s)", sg.Title, noteTitle(sg.RelPath), sg.Property)
		out = append(out, codeAction{
			Title: title, Kind: "quickfix", Diagnostics: []Diagnostic{d},
			Command: &command{Title: title, Command: commandFileUnderHub, Arguments: []any{fileUnderHubArgs{
				URI: c.doc.uri, Hub: sg.RelPath, Property: sg.Property,
			}}},
		})
	}
	return out
}

// missingPropertyActions add a missing required property with each value
// the schema makes obvious: an allowed value, a boolean, or today's date.
func (c *docContext) missingPropertyActions(d Diagnostic) []codeAction {
	var data schemaData
	if err := json.Unmarshal(d.Data, &data); err != nil || data.Property == "" {
		return nil
	}
	def, ok := c.snap.cfg.Frontmatter.Definition(data.Property)
	if !ok {
		return nil
	}
	var out []codeAction
	for _, value := range c.obviousValues(def) {
		out = append(out, c.setPropertyAction(data.Property, value, "quickfix", []Diagnostic{d},
			fmt.Sprintf("Add %s: %s", data.Property, value)))
	}
	return out
}

func (c *docContext) obviousValues(def config.PropertyDefinition) []string {
	now := c.snap.now()
	switch {
	case len(def.Allowed) > 0:
		return def.Allowed[:min(len(def.Allowed), maxValueActions)]
	case def.ScalarKind() == config.KindBool:
		return []string{"false", "true"}
	case def.ScalarKind() == config.KindDate:
		return []string{now.Format("2006-01-02")}
	case def.ScalarKind() == config.KindDatetime:
		return []string{now.Format("2006-01-02T15:04:05Z07:00")}
	}
	return nil
}

// propertyValueActions offer, on a frontmatter line whose property declares
// allowed values, to set each other allowed value.
func (c *docContext) propertyValueActions(pos Position) []codeAction {
	if c.front == nil || !c.inFrontmatter(c.li.offset(pos)) {
		return nil
	}
	key := ""
	for k, line := range frontKeyLines(c.text) {
		if line == pos.Line {
			key = k
		}
	}
	def, ok := c.snap.cfg.Frontmatter.Definition(key)
	if key == "" || !ok {
		return nil
	}
	current, _ := c.front.Get(key)
	var out []codeAction
	for _, value := range c.obviousValues(def) {
		if fmt.Sprint(current) == value {
			continue
		}
		title := fmt.Sprintf("Set %s: %s -> %s", key, noteops.FormatPreviewValue(current), value)
		out = append(out, c.setPropertyAction(key, value, "refactor.rewrite", nil, title))
	}
	return out
}

func (c *docContext) setPropertyAction(key, value, kind string, diags []Diagnostic, title string) codeAction {
	return codeAction{
		Title: title, Kind: kind, Diagnostics: diags,
		Command: &command{Title: title, Command: commandSetProperty, Arguments: []any{setPropertyArgs{
			URI: c.doc.uri, Key: key, Value: value,
		}}},
	}
}

// pinAction offers to pin an unpinned note, naming the rank it would get.
func (c *docContext) pinAction() (codeAction, bool) {
	if c.front == nil || c.snap.note(c.path) == nil {
		return codeAction{}, false
	}
	raw, present := c.front.Get(pins.PropertyName)
	if _, kind := pins.Classify(raw, present); kind != pins.NotPinned {
		return codeAction{}, false
	}
	rel := c.snap.relPath(c.path)
	plan, err := pins.PlanAppend(pins.List(c.snap.root, c.snap.notes), rel)
	if err != nil {
		return codeAction{}, false
	}
	rank := ""
	for _, a := range plan.Assignments {
		if a.RelPath == rel {
			rank = strings.TrimSuffix(fmt.Sprintf("%g", a.Rank), ".0")
		}
	}
	title := fmt.Sprintf("Pin this note (adds %s: %s)", pins.PropertyName, rank)
	if plan.Renormalized {
		title = fmt.Sprintf("Pin this note (adds %s: %s and renumbers the other pins)", pins.PropertyName, rank)
	}
	return codeAction{Title: title, Kind: "source", Command: &command{
		Title: title, Command: commandPinNote, Arguments: []any{uriArg{URI: c.doc.uri}},
	}}, true
}
