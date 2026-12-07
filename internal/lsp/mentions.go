package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sglavoie/brainnotes/internal/mentions"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/wikilink"
)

const (
	codeUnlinkedMention = "unlinked-mention"
	commandLinkMention  = "bn.linkMention"
	// maxMentionDiagnostics bounds the mentions one note reports, so a long
	// note naming many titles does not bury the problems that matter.
	maxMentionDiagnostics = 20
	// maxIncomingMentions bounds the bn/mentions answer.
	maxIncomingMentions = 200
)

// mentionData travels with an unlinked-mention diagnostic: the text as
// written and the link that replaces it.
type mentionData struct {
	Text string `json:"text"`
	Link string `json:"link"`
}

// mentionMatcher indexes every note whose title names it alone, once per
// snapshot. A title other notes share is left out: prose naming it could mean
// any of them.
func (s *snapshot) mentionMatcher() *mentions.Matcher {
	s.mentionOnce.Do(func() {
		titles := make([]mentions.Title, 0, len(s.notes))
		for _, n := range s.notes {
			if len(s.graph.ResolveTarget(n.Title())) == 1 {
				titles = append(titles, mentions.Title{Key: n.Path, Title: n.Title()})
			}
		}
		s.mentions = mentions.NewMatcher(titles)
	})
	return s.mentions
}

// mentionLink is the link that replaces a mention: the bare title when the
// text spells it exactly, otherwise the title with the text kept as alias, so
// the sentence reads as it did.
func mentionLink(title, text string) string {
	if text == title {
		return wikilink.FormatLink(title, "", "")
	}
	return wikilink.FormatLink(title, "", text)
}

// mentionDiagnostics reports the first plain-text mention of each other note
// this note does not already link to, as hints.
func (c *docContext) mentionDiagnostics() []Diagnostic {
	linked := map[string]bool{c.path: true}
	for _, dl := range c.links() {
		for _, p := range c.snap.resolve(dl.link) {
			linked[p] = true
		}
	}
	body := c.text[c.layout.bodyStart:]
	var out []Diagnostic
	for _, m := range c.snap.mentionMatcher().Find(body) {
		if linked[m.Key] || len(out) == maxMentionDiagnostics {
			continue
		}
		linked[m.Key] = true
		start, end := c.layout.bodyStart+m.Start, c.layout.bodyStart+m.End
		out = append(out, Diagnostic{
			Range: c.li.rangeOf(start, end), Severity: severityHint, Code: codeUnlinkedMention, Source: diagnosticSource,
			Message: fmt.Sprintf("Mentions %q without linking to it", m.Title),
			Data:    mustJSON(mentionData{Text: m.Text, Link: mentionLink(m.Title, m.Text)}),
		})
	}
	return out
}

type linkMentionArgs struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
	Text  string `json:"text"`
	Link  string `json:"link"`
}

// linkMentionAction turns a mention into the link the diagnostic names.
func (c *docContext) linkMentionAction(d Diagnostic) []codeAction {
	var data mentionData
	if err := json.Unmarshal(d.Data, &data); err != nil || data.Link == "" {
		return nil
	}
	title := fmt.Sprintf("Link mention: %s -> %s", data.Text, data.Link)
	return []codeAction{{
		Title: title, Kind: "quickfix", Diagnostics: []Diagnostic{d},
		Command: &command{Title: title, Command: commandLinkMention, Arguments: []any{linkMentionArgs{
			URI: c.doc.uri, Range: d.Range, Text: data.Text, Link: data.Link,
		}}},
	}}
}

// runLinkMention replaces one mention with a link, after checking the saved
// note still holds the text there and the link names one note.
func (s *Server) runLinkMention(ctx context.Context, args []json.RawMessage) error {
	a, err := objectArg[linkMentionArgs](args)
	if err != nil {
		return err
	}
	note, err := s.savedNote(a.URI)
	if err != nil {
		return err
	}
	if err := s.checkMentionLink(a.Link); err != nil {
		return err
	}
	start, end, ok := mentionSpan(note.text, a.Range, a.Text)
	if !ok {
		return errorf(codeRequestFailed, "%s no longer holds %q there; refresh and retry", note.rel, a.Text)
	}
	w, err := rewriteFile(note, []span{{start, end, a.Link}})
	if err != nil {
		return err
	}
	return s.commitTexts(ctx, "link-mention", s.command("link mention %q in %q", a.Link, note.rel), []noteops.TextRewrite{w})
}

// checkMentionLink refuses a replacement that is not a single link naming
// exactly one note.
func (s *Server) checkMentionLink(link string) error {
	links := wikilink.Parse(link)
	if len(links) != 1 || links[0].Raw != link {
		return errorf(codeInvalidParams, "%q is not one link", link)
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return err
	}
	if len(snap.resolve(links[0])) != 1 {
		return errorf(codeRequestFailed, "%s does not name exactly one note", link)
	}
	return nil
}

// mentionSpan is the byte span r covers in text, when it lies in the body
// and still holds want.
func mentionSpan(text string, r Range, want string) (int, int, bool) {
	li := newLineIndex(text)
	start, end := li.offset(r.Start), li.offset(r.End)
	if start < noteLayout(text).bodyStart || start > end || end > len(text) {
		return 0, 0, false
	}
	return start, end, text[start:end] == want
}

// incomingMention is one place another note names this one without a link.
type incomingMention struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
	Title string `json:"title"`
	Text  string `json:"text"`
	// Line is the whole line the mention sits on, for a list to show.
	Line string `json:"line"`
}

// handleMentions answers bn/mentions: the notes that name the given note in
// prose without linking to it, at most one entry per mention, read only.
func (s *Server) handleMentions(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[uriArg](params)
	if err != nil {
		return nil, err
	}
	path, ok := uriToPath(p.URI)
	if !ok {
		return nil, errorf(codeInvalidParams, "not a file URI: %s", p.URI)
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	return snap.incomingMentions(s.ws.canonical(path)), nil
}

func (s *snapshot) incomingMentions(path string) []incomingMention {
	out := []incomingMention{}
	target := s.note(path)
	if target == nil || len(s.graph.ResolveTarget(target.Title())) != 1 {
		return out
	}
	matcher := mentions.NewMatcher([]mentions.Title{{Key: path, Title: target.Title()}})
	linkers := map[string]bool{path: true}
	for _, from := range s.graph.Backward[s.graph.KeyForNote(target)] {
		linkers[from] = true
	}
	for _, n := range s.notes {
		if linkers[n.Path] {
			continue
		}
		text, ok := s.source(n.Path)
		if !ok {
			continue
		}
		bodyStart := noteLayout(text).bodyStart
		li := newLineIndex(text)
		for _, m := range matcher.Find(text[bodyStart:]) {
			if len(out) == maxIncomingMentions {
				return out
			}
			r := li.rangeOf(bodyStart+m.Start, bodyStart+m.End)
			out = append(out, incomingMention{URI: pathToURI(n.Path), Range: r, Title: n.Title(), Text: m.Text, Line: lineText(text, bodyStart+m.Start)})
		}
	}
	return out
}

// lineText is the line of text holding offset, without its newline.
func lineText(text string, offset int) string {
	start := strings.LastIndexByte(text[:offset], '\n') + 1
	end := strings.IndexByte(text[offset:], '\n')
	if end < 0 {
		return strings.TrimSuffix(text[start:], "\r")
	}
	return strings.TrimSuffix(text[start:offset+end], "\r")
}
