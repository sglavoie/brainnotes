package lsp

import (
	"encoding/json"
	"fmt"

	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/queryblock"
	"github.com/sglavoie/brainnotes/internal/schema"
)

const diagnosticSource = "bn"

// Diagnostic codes. Code actions key off them.
const (
	codeBrokenLink     = "broken-link"
	codeMissingHeading = "missing-heading"
	codeFrontmatter    = "frontmatter-parse"
	codeSchemaPrefix   = "schema-"
	codeQueryBlock     = "query-block"
)

// brokenLinkData travels with a broken-link diagnostic so the create-note
// action knows the exact target text.
type brokenLinkData struct {
	Target string `json:"target"`
}

// schemaData travels with a schema diagnostic; Repairable says `bn repair`
// has a mechanical fix for this property.
type schemaData struct {
	Property   string `json:"property"`
	Repairable bool   `json:"repairable"`
}

func (s *Server) publishAll() {
	if s.pull.enabled {
		s.refreshDiagnostics()
		return
	}
	for _, doc := range s.docs.all() {
		s.publishDiagnostics(doc)
	}
}

func (s *Server) publishDiagnostics(doc *document) {
	if s.pull.enabled || !isNotePath(doc.path) {
		return
	}
	c, err := s.contextFor(doc.uri)
	if err != nil || c == nil {
		if err != nil {
			s.logf("lsp: diagnostics for %s: %v", doc.uri, err)
		}
		return
	}
	version := doc.version
	params := publishDiagnosticsParams{URI: doc.uri, Version: &version, Diagnostics: c.diagnostics()}
	if err := s.out.notify("textDocument/publishDiagnostics", params); err != nil {
		s.logf("lsp: publish diagnostics: %v", err)
	}
}

func (c *docContext) diagnostics() []Diagnostic {
	out := []Diagnostic{}
	out = append(out, c.linkDiagnostics()...)
	out = append(out, c.mediaDiagnostics()...)
	out = append(out, c.schemaDiagnostics()...)
	out = append(out, c.queryBlockDiagnostics()...)
	out = append(out, c.embedDiagnostics()...)
	out = append(out, c.noteDiagnostics()...)
	out = append(out, c.hygieneDiagnostics()...)
	out = append(out, c.footnoteDiagnostics()...)
	return append(out, c.mentionDiagnostics()...)
}

// linkDiagnostics reports the links `bn find --broken-links` reports, with the
// same media exemption, and a resolved link whose heading the target lacks.
func (c *docContext) linkDiagnostics() []Diagnostic {
	var out []Diagnostic
	for _, dl := range c.links() {
		title := dl.link.Title()
		if title == "" || query.IsMediaTarget(title) {
			continue
		}
		r := c.li.rangeOf(dl.start, dl.end)
		paths := c.snap.resolve(dl.link)
		if len(paths) == 0 {
			out = append(out, Diagnostic{
				Range: r, Severity: severityWarning, Code: codeBrokenLink, Source: diagnosticSource,
				Message: fmt.Sprintf("No note named %q", dl.link.Target),
				Data:    mustJSON(brokenLinkData{Target: dl.link.Target}),
			})
			continue
		}
		if dl.link.Heading == "" || len(paths) != 1 {
			continue
		}
		if _, ok := c.snap.headingLine(paths[0], dl.link.Heading); !ok {
			out = append(out, Diagnostic{
				Range: r, Severity: severityWarning, Code: codeMissingHeading, Source: diagnosticSource,
				Message: fmt.Sprintf("%s has no heading %q", title, dl.link.Heading),
			})
		}
	}
	return out
}

// schemaDiagnostics reports what `bn lint` reports for this note, on the line
// of the offending key, or on the opening delimiter for a missing one.
func (c *docContext) schemaDiagnostics() []Diagnostic {
	if c.frontErr != nil {
		return []Diagnostic{{
			Range: c.li.lineRange(0), Severity: severityError, Code: codeFrontmatter, Source: diagnosticSource,
			Message: c.frontErr.Error(),
		}}
	}
	props := c.snap.cfg.Frontmatter.Properties
	if c.front == nil || len(props) == 0 {
		return nil
	}
	repairable := make(map[string]bool)
	for _, action := range schema.PlanRepairs(c.front, props).Actions {
		repairable[action.Property] = true
	}
	lines := frontKeyLines(c.text)
	var out []Diagnostic
	for _, v := range schema.ValidateNote(c.front, c.path, props) {
		line := lines[v.Property] // a missing key reports on line 0, the opening delimiter
		out = append(out, Diagnostic{
			Range: c.li.lineRange(line), Severity: severityWarning, Code: codeSchemaPrefix + v.Kind,
			Source: diagnosticSource, Message: schemaMessage(v),
			Data: mustJSON(schemaData{Property: v.Property, Repairable: repairable[v.Property]}),
		})
	}
	return out
}

func schemaMessage(v schema.Violation) string {
	switch v.Kind {
	case "missing":
		return fmt.Sprintf("Missing required property %s (%s)", v.Property, v.Detail)
	default:
		return fmt.Sprintf("%s: %s", v.Property, v.Detail)
	}
}

// queryBlockDiagnostics reports a block that would render an error in the
// browser. Blocks are compiled, not run: a keystroke should not evaluate
// every query in the note.
func (c *docContext) queryBlockDiagnostics() []Diagnostic {
	var out []Diagnostic
	for _, f := range queryFences(c.text, c.layout.bodyStart) {
		spec := queryblock.Parse(c.text[f.contentStart:f.contentEnd])
		if msg := c.snap.checkQueryBlock(spec); msg != "" {
			out = append(out, Diagnostic{
				Range: c.li.rangeOf(f.start, f.end), Severity: severityError, Code: codeQueryBlock,
				Source: diagnosticSource, Message: msg,
			})
		}
	}
	return out
}

func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return raw
}
