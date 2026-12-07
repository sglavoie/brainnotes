package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/sglavoie/brainnotes/internal/mdsection"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/queryblock"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// Markdown editing that still writes through bn: toggling a task, turning a
// Markdown link to a note into a wikilink, writing a query block's matches
// as links, and footnote navigation. Each write is a span edit of the saved
// note committed through noteops.RewriteNoteTexts, so it is journaled and
// undoable like every other write; the command recomputes its change from
// the saved text rather than trusting text the client sends.
const (
	commandToggleTask      = "bn.toggleTask"
	commandConvertMarkdown = "bn.convertMarkdownLink"
	commandQueryLinks      = "bn.writeQueryLinks"
)

// --- Tasks -------------------------------------------------------------------

var taskLine = regexp.MustCompile(`^(\s*(?:[-*+]|\d+[.)])\s+\[)([ xX])(\])`)

// taskMarker finds the checkbox on a line: the offset of its state
// character within the line, and whether it is checked.
func taskMarker(line string) (int, bool, bool) {
	m := taskLine.FindStringSubmatchIndex(line)
	if m == nil {
		return 0, false, false
	}
	return m[4], line[m[4]] != ' ', true
}

type toggleTaskArgs struct {
	URI  string `json:"uri"`
	Line int    `json:"line"`
	// Done is the state the task is set to.
	Done bool `json:"done"`
}

// taskAction offers to tick or untick the task on the caret's line.
func (c *docContext) taskAction(pos Position) []codeAction {
	start, line, ok := c.lineAt(pos.Line)
	if !ok || start < c.layout.bodyStart || c.inCodeFence(start) {
		return nil
	}
	_, done, ok := taskMarker(line)
	if !ok {
		return nil
	}
	title := "Mark task done ([ ] -> [x])"
	if done {
		title = "Mark task not done ([x] -> [ ])"
	}
	return []codeAction{{Title: title, Kind: "refactor.rewrite", Command: &command{
		Title: title, Command: commandToggleTask, Arguments: []any{toggleTaskArgs{URI: c.doc.uri, Line: pos.Line, Done: !done}},
	}}}
}

// runToggleTask sets one task's checkbox, refusing when the line no longer
// holds a task in the other state.
func (s *Server) runToggleTask(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[toggleTaskArgs](args)
	if err != nil {
		return err
	}
	note, err := s.savedNote(a.URI)
	if err != nil {
		return err
	}
	start, line, ok := lineOf(note.text, a.Line)
	at, done, isTask := taskMarker(line)
	if !ok || !isTask || start < noteLayout(note.text).bodyStart {
		return errorf(codeRequestFailed, "line %d of %s is no longer a task; refresh and retry", a.Line+1, note.rel)
	}
	if done == a.Done {
		return errorf(codeRequestFailed, "that task is already %s", map[bool]string{true: "done", false: "not done"}[done])
	}
	mark := " "
	if a.Done {
		mark = "x"
	}
	w, err := rewriteFile(note, []span{{start + at, start + at + 1, mark}})
	if err != nil {
		return err
	}
	verb := map[bool]string{true: "done", false: "not done"}[a.Done]
	return s.commitTexts(ctx, "toggle-task", s.command("mark task on line %d of %q %s", a.Line+1, note.rel, verb), []noteops.TextRewrite{w})
}

// lineAt returns the start offset and text of a document line.
func (c *docContext) lineAt(line int) (int, string, bool) { return lineOf(c.text, line) }

func lineOf(text string, line int) (int, string, bool) {
	start := 0
	for i := 0; i < line; i++ {
		nl := strings.IndexByte(text[start:], '\n')
		if nl < 0 {
			return 0, "", false
		}
		start += nl + 1
	}
	end := strings.IndexByte(text[start:], '\n')
	if end < 0 {
		end = len(text) - start
	}
	return start, strings.TrimSuffix(text[start:start+end], "\r"), true
}

func (c *docContext) inCodeFence(offset int) bool {
	for _, f := range codeFences(c.text, c.layout.bodyStart) {
		if offset >= f.start && offset <= f.end {
			return true
		}
	}
	return false
}

// --- Markdown links ------------------------------------------------------------

// markdownLink matches an inline link [text](target); markdownLinkAt drops
// images and escaped brackets by looking at the character before it.
var markdownLink = regexp.MustCompile(`\[([^\]\n]*)\]\(([^)\s]+)\)`)

// mdLink is one inline Markdown link in a note.
type mdLink struct {
	start, end int // the whole [text](target)
	text       string
	target     string
}

// markdownLinkAt finds the inline link the offset is on, outside code.
func markdownLinkAt(text string, bodyStart, offset int) (mdLink, bool) {
	lineStart := strings.LastIndexByte(text[:offset], '\n') + 1
	lineEnd := len(text)
	if nl := strings.IndexByte(text[offset:], '\n'); nl >= 0 {
		lineEnd = offset + nl
	}
	if lineStart < bodyStart {
		return mdLink{}, false
	}
	line := text[lineStart:lineEnd]
	for _, m := range markdownLink.FindAllStringSubmatchIndex(line, -1) {
		start, end := lineStart+m[0], lineStart+m[1]
		if offset < start || offset > end || strings.Count(line[:m[0]], "`")%2 == 1 {
			continue
		}
		if m[0] > 0 && (line[m[0]-1] == '!' || line[m[0]-1] == '\\') {
			continue // an image, or an escaped bracket
		}
		return mdLink{start: start, end: end, text: line[m[2]:m[3]], target: line[m[4]:m[5]]}, true
	}
	return mdLink{}, false
}

// wikilinkFor spells the wikilink that names the same note (and heading) as
// a Markdown link, or reports that it names no single note in the vault.
func (s *snapshot) wikilinkFor(notePath string, l mdLink) (string, bool) {
	target, fragment, _ := strings.Cut(l.target, "#")
	if target == "" || strings.Contains(target, ":") {
		return "", false // a URL, a mail link or a same-note anchor
	}
	decoded, err := url.PathUnescape(target)
	if err != nil {
		return "", false
	}
	n := s.noteAtLinkPath(notePath, decoded)
	if n == nil {
		return "", false
	}
	linkTarget, ok := s.withFragment(n, s.linkTarget(n), fragment)
	if !ok {
		return "", false
	}
	return spellWikilink(linkTarget, l.text, n.Title())
}

// withFragment adds the heading a Markdown fragment names to a link target.
// A fragment that names no heading in the note makes no wikilink.
func (s *snapshot) withFragment(n *vault.Note, linkTarget, fragment string) (string, bool) {
	if fragment == "" {
		return linkTarget, true
	}
	frag, _ := url.PathUnescape(fragment)
	text, ok := s.source(n.Path)
	if !ok {
		return "", false
	}
	h, ok := mdsection.Find(text[noteLayout(text).bodyStart:], frag)
	if !ok {
		return "", false
	}
	return linkTarget + "#" + h.Text, true
}

// spellWikilink keeps the link text as the alias unless it repeats the
// target or the title.
func spellWikilink(target, text, title string) (string, bool) {
	if text == "" || text == target || text == title {
		return "[[" + target + "]]", true
	}
	if strings.ContainsAny(text, "|[]") {
		return "", false
	}
	return "[[" + target + "|" + text + "]]", true
}

// noteAtLinkPath resolves a Markdown link path the way a renderer does:
// relative to the linking note's folder, or to the vault root when it starts
// with a slash, with or without the .md extension.
func (s *snapshot) noteAtLinkPath(notePath, target string) *vault.Note {
	var rel string
	if strings.HasPrefix(target, "/") {
		rel = path.Clean(strings.TrimPrefix(target, "/"))
	} else {
		rel = path.Join(path.Dir(s.relPath(notePath)), target)
	}
	if strings.HasPrefix(rel, "../") || rel == ".." {
		return nil
	}
	for _, candidate := range []string{rel, rel + ".md"} {
		if n := s.note(s.absPath(candidate)); n != nil {
			return n
		}
	}
	return nil
}

type convertMarkdownArgs struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
	// Raw is the Markdown link the action saw, checked before the write.
	Raw string `json:"raw"`
}

// markdownLinkAction offers to turn the Markdown link under the caret into
// the wikilink that names the same note, titled with both spellings.
func (c *docContext) markdownLinkAction(pos Position) []codeAction {
	l, ok := markdownLinkAt(c.text, c.layout.bodyStart, c.li.offset(pos))
	if !ok || c.inCodeFence(l.start) {
		return nil
	}
	wl, ok := c.snap.wikilinkFor(c.path, l)
	if !ok {
		return nil
	}
	raw := c.text[l.start:l.end]
	title := fmt.Sprintf("Convert to wikilink (%s -> %s)", raw, wl)
	return []codeAction{{Title: title, Kind: "refactor.rewrite", Command: &command{
		Title: title, Command: commandConvertMarkdown, Arguments: []any{convertMarkdownArgs{
			URI: c.doc.uri, Range: c.li.rangeOf(l.start, l.end), Raw: raw,
		}},
	}}}
}

// runConvertMarkdownLink rewrites one Markdown link as a wikilink.
func (s *Server) runConvertMarkdownLink(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[convertMarkdownArgs](args)
	if err != nil {
		return err
	}
	note, err := s.savedNote(a.URI)
	if err != nil {
		return err
	}
	li := newLineIndex(note.text)
	l, ok := markdownLinkAt(note.text, noteLayout(note.text).bodyStart, li.offset(a.Range.Start))
	if !ok || note.text[l.start:l.end] != a.Raw {
		return errorf(codeRequestFailed, "%s no longer holds %s there; refresh and retry", note.rel, a.Raw)
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return err
	}
	wl, ok := snap.wikilinkFor(note.path, l)
	if !ok {
		return errorf(codeRequestFailed, "%s does not name exactly one note", a.Raw)
	}
	w, err := rewriteFile(note, []span{{l.start, l.end, wl}})
	if err != nil {
		return err
	}
	return s.commitTexts(ctx, "convert-markdown-link", s.command("convert %q to %q in %q", a.Raw, wl, note.rel), []noteops.TextRewrite{w})
}

// --- Query block links -------------------------------------------------------

const (
	queryLinksOpen  = "<!-- bn:query-links -->"
	queryLinksClose = "<!-- bn:query-links:end -->"
)

// queryLinksRegion finds the marked list written below a fence: it must
// start on the line after the fence closes, with only blank lines between.
func queryLinksRegion(text string, fenceEnd int) (start, end int, ok bool) {
	after := fenceEnd
	if nl := strings.IndexByte(text[after:], '\n'); nl >= 0 {
		after += nl + 1
	} else {
		return 0, 0, false
	}
	rest := text[after:]
	trimmed := strings.TrimLeft(rest, "\n")
	if !strings.HasPrefix(trimmed, queryLinksOpen) {
		return 0, 0, false
	}
	start = after + len(rest) - len(trimmed)
	closeAt := strings.Index(text[start:], queryLinksClose)
	if closeAt < 0 {
		return 0, 0, false
	}
	return start, start + closeAt + len(queryLinksClose), true
}

// queryLinksText is the marked list of links to notes.
func (s *snapshot) queryLinksText(notes []*vault.Note) string {
	var b strings.Builder
	b.WriteString(queryLinksOpen + "\n")
	for _, n := range notes {
		fmt.Fprintf(&b, "- [[%s]]\n", s.linkTarget(n))
	}
	b.WriteString(queryLinksClose)
	return b.String()
}

type queryLinksArgs struct {
	URI string `json:"uri"`
	// Line is the line the block's opening fence is on.
	Line int `json:"line"`
	// Count is how many links the action previewed.
	Count int `json:"count"`
}

// queryLinkActions offer to write a block's current matches below it as a
// marked list of wikilinks, or to refresh the list a previous run wrote. The
// links are then ordinary links: the graph, backlinks and other tools see
// them, which a query block's live result is not.
func (c *docContext) queryLinkActions(ctx context.Context, pos Position) []codeAction {
	offset := c.li.offset(pos)
	for _, f := range queryFences(c.text, c.layout.bodyStart) {
		if !f.contains(offset) {
			continue
		}
		notes, msg := c.queryLinkNotes(ctx, f)
		if msg != "" {
			return nil
		}
		verb := "Write"
		if _, _, ok := queryLinksRegion(c.text, f.end); ok {
			verb = "Refresh"
		}
		title := fmt.Sprintf("%s %s below the block", verb, plural(len(notes), "match as a link", "matches as links"))
		line := c.li.position(f.start).Line
		return []codeAction{{Title: title, Kind: "refactor.rewrite", Command: &command{
			Title: title, Command: commandQueryLinks, Arguments: []any{queryLinksArgs{URI: c.doc.uri, Line: line, Count: len(notes)}},
		}}}
	}
	return nil
}

// queryLinkNotes are the notes a block lists, within its limit.
func (c *docContext) queryLinkNotes(ctx context.Context, f queryFence) ([]*vault.Note, string) {
	spec := queryblock.Parse(c.text[f.contentStart:f.contentEnd])
	matched, limit, msg := c.snap.runQueryBlock(ctx, spec)
	if msg != "" {
		return nil, msg
	}
	if limit > 0 && len(matched) > limit {
		matched = matched[:limit]
	}
	return matched, ""
}

// runWriteQueryLinks writes (or rewrites) the marked list below a block.
// It refuses when the result no longer has the size the action previewed.
func (s *Server) runWriteQueryLinks(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[queryLinksArgs](args)
	if err != nil {
		return err
	}
	note, err := s.savedNote(a.URI)
	if err != nil {
		return err
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return err
	}
	c := newDocContext(snap, &document{uri: a.URI, path: note.path, text: note.text}, note.path)
	fence, ok := c.fenceOnLine(a.Line)
	if !ok {
		return errorf(codeRequestFailed, "line %d of %s no longer opens a query block; refresh and retry", a.Line+1, note.rel)
	}
	notes, msg := c.queryLinkNotes(ctx, fence)
	if msg != "" {
		return errorf(codeRequestFailed, "the query block fails: %s", msg)
	}
	if len(notes) != a.Count {
		return writeFailure(noteops.Errorf(noteops.CodeConflict, "the block now matches %d notes, not %d; preview again", len(notes), a.Count))
	}
	w, err := rewriteFile(note, []span{queryLinksSpan(note.text, fence, snap.queryLinksText(notes))})
	if err != nil {
		return err
	}
	return s.commitTexts(ctx, "query-links", s.command("write %d query links in %q", len(notes), note.rel), []noteops.TextRewrite{w})
}

// fenceOnLine is the query block whose opening fence is on line.
func (c *docContext) fenceOnLine(line int) (queryFence, bool) {
	start, _, ok := c.lineAt(line)
	if !ok {
		return queryFence{}, false
	}
	for _, f := range queryFences(c.text, c.layout.bodyStart) {
		if f.start == start {
			return f, true
		}
	}
	return queryFence{}, false
}

// queryLinksSpan replaces the list a previous run left below the fence, or
// inserts one after the closing fence's line with a blank line between; a
// fence that ends the file without a newline gets one first.
func queryLinksSpan(text string, fence queryFence, list string) span {
	if rs, re, ok := queryLinksRegion(text, fence.end); ok {
		return span{rs, re, list}
	}
	at, prefix := fence.end, "\n\n"
	if nl := strings.IndexByte(text[at:], '\n'); nl >= 0 {
		at, prefix = at+nl+1, "\n"
	}
	return span{at, at, prefix + list + "\n"}
}

// --- Footnotes -----------------------------------------------------------------

var footnoteRef = regexp.MustCompile(`\[\^([^\]\s]+)\](:)?`)

// footnote is one footnote reference or definition in a note.
type footnote struct {
	start, end int
	label      string
	definition bool
}

// footnotes lists every footnote reference and definition in the body,
// outside code. A definition is `[^label]:` at the start of a line.
func footnotes(text string, bodyStart int, fences []codeFence) []footnote {
	var out []footnote
	forEachLine(text, bodyStart, len(text), func(lineStart int, line string) {
		for _, f := range fences {
			if lineStart >= f.start && lineStart <= f.end {
				return
			}
		}
		for _, m := range footnoteRef.FindAllStringSubmatchIndex(line, -1) {
			if strings.Count(line[:m[0]], "`")%2 == 1 {
				continue
			}
			def := m[4] >= 0 && strings.TrimSpace(line[:m[0]]) == ""
			end := m[1]
			if m[4] >= 0 && !def {
				end = m[5] - 1 // a reference followed by a colon mid-line
			}
			out = append(out, footnote{start: lineStart + m[0], end: lineStart + end, label: line[m[2]:m[3]], definition: def})
		}
	})
	return out
}

func (c *docContext) footnotes() []footnote {
	return footnotes(c.text, c.layout.bodyStart, codeFences(c.text, c.layout.bodyStart))
}

func (c *docContext) footnoteAt(offset int) (footnote, bool) {
	for _, f := range c.footnotes() {
		if offset >= f.start && offset <= f.end {
			return f, true
		}
	}
	return footnote{}, false
}

// footnoteDefinition answers go-to-definition on a footnote reference.
func (c *docContext) footnoteDefinition(offset int) ([]Location, bool) {
	at, ok := c.footnoteAt(offset)
	if !ok {
		return nil, false
	}
	var out []Location
	for _, f := range c.footnotes() {
		if f.definition && f.label == at.label {
			out = append(out, Location{URI: c.doc.uri, Range: c.li.rangeOf(f.start, f.end)})
		}
	}
	return out, true
}

// footnoteReferences answers find-references on a footnote: every reference
// to its label, and the definition when the client asks for declarations.
func (c *docContext) footnoteReferences(offset int, includeDeclaration bool) ([]Location, bool) {
	at, ok := c.footnoteAt(offset)
	if !ok {
		return nil, false
	}
	out := []Location{}
	for _, f := range c.footnotes() {
		if f.label == at.label && (!f.definition || includeDeclaration) {
			out = append(out, Location{URI: c.doc.uri, Range: c.li.rangeOf(f.start, f.end)})
		}
	}
	return out, true
}

// footnoteDiagnostics reports references to a footnote with no definition.
func (c *docContext) footnoteDiagnostics() []Diagnostic {
	all := c.footnotes()
	defined := map[string]bool{}
	for _, f := range all {
		if f.definition {
			defined[f.label] = true
		}
	}
	var out []Diagnostic
	for _, f := range all {
		if !f.definition && !defined[f.label] {
			out = append(out, Diagnostic{
				Range: c.li.rangeOf(f.start, f.end), Severity: severityWarning, Code: codeMissingFootnote, Source: diagnosticSource,
				Message: fmt.Sprintf("No definition for footnote [^%s] in this note", f.label),
			})
		}
	}
	return out
}

const codeMissingFootnote = "missing-footnote"
