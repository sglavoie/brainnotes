package web

import (
	"bytes"
	"fmt"
	"html"
	"html/template"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/textnorm"
	"github.com/sglavoie/brainnotes/internal/vault"
	bnwikilink "github.com/sglavoie/brainnotes/internal/wikilink"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	"go.abhg.dev/goldmark/wikilink"
)

// Note embeds: `![[Note]]` or `![[Note#Heading]]` alone in a paragraph renders
// the target note's body (or one section of it) in place, through the same
// pipeline and resolver as the page around it. An embed that shares a line with
// other text stays a link, because a block cannot sit inside a sentence.
//
// Every limit below is a refusal that degrades to a link rather than an error:
// a page never fails to render because of what it embeds.
const (
	// noteEmbedMaxDepth bounds nesting: a page embeds a note that embeds a
	// note that embeds a note, and the fourth level shows as a link.
	noteEmbedMaxDepth = 3
	// noteEmbedMaxPerPage bounds the total number of embeds expanded for one
	// page, across every level, so fan-out cannot multiply into the thousands.
	noteEmbedMaxPerPage = 64
	// noteEmbedMaxSourceBytes refuses to inline a body or section larger than
	// this; such a note is better read on its own page.
	noteEmbedMaxSourceBytes = 256 * 1024
	// noteEmbedFoldLines is the body length past which an embed starts folded
	// behind "Show all", so one long note cannot bury the page around it.
	noteEmbedFoldLines = 40
)

var (
	kindNoteEmbed   = ast.NewNodeKind("NoteEmbed")
	noteEmbedCtxKey = parser.NewContextKey()
)

// noteEmbedNode replaces a paragraph made of one note embed. It carries the
// session that renders it, because goldmark gives a node renderer no other way
// to reach per-render state.
type noteEmbedNode struct {
	ast.BaseBlock
	target   string
	fragment string
	session  *noteEmbedSession
}

func (n *noteEmbedNode) Kind() ast.NodeKind { return kindNoteEmbed }

func (n *noteEmbedNode) Dump(src []byte, level int) {
	ast.DumpHelper(n, src, level, map[string]string{"Target": n.target, "Fragment": n.fragment}, nil)
}

// noteEmbedSession is the state of one top-level render: the shared resolver,
// the remaining page budget, and the chain of notes currently being expanded.
// A child session shares the budget and resolver and extends the chain.
type noteEmbedSession struct {
	resolver wikilinkResolver
	nested   *goldmark.Markdown
	budget   *int
	serial   *int
	depth    int
	chain    []string
}

func newNoteEmbedSession(resolver wikilinkResolver, hostKey string) *noteEmbedSession {
	budget, serial := noteEmbedMaxPerPage, 0
	session := &noteEmbedSession{
		resolver: resolver,
		nested:   new(goldmark.Markdown),
		budget:   &budget,
		serial:   &serial,
	}
	if hostKey != "" {
		session.chain = []string{hostKey}
	}
	return session
}

func (s *noteEmbedSession) child(key string) *noteEmbedSession {
	chain := make([]string, 0, len(s.chain)+1)
	chain = append(append(chain, s.chain...), key)
	return &noteEmbedSession{
		resolver: s.resolver,
		nested:   s.nested,
		budget:   s.budget,
		serial:   s.serial,
		depth:    s.depth + 1,
		chain:    chain,
	}
}

func (s *noteEmbedSession) inChain(key string) bool {
	for _, k := range s.chain {
		if k == key {
			return true
		}
	}
	return false
}

// nestedMarkdown builds, once per page, the pipeline embedded bodies render
// with. It differs from the page's own in what would collide with the page:
// no heading ids or anchors (the page's outline and fragment links stay the
// page's), no source-line attributes (they would name another file's lines),
// and footnote ids prefixed per embed.
func (s *noteEmbedSession) nestedMarkdown() goldmark.Markdown {
	if *s.nested == nil {
		*s.nested = newMarkdownPipeline(s.resolver, true)
	}
	return *s.nested
}

// noteEmbedTransformer swaps each paragraph that holds only note embeds for one
// noteEmbedNode per embed. It runs only when the render registered a session,
// so a pipeline without one keeps rendering embeds as links.
type noteEmbedTransformer struct{}

func (noteEmbedTransformer) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	session, _ := pc.Get(noteEmbedCtxKey).(*noteEmbedSession)
	if session == nil {
		return
	}
	if session.depth > 0 {
		doc.SetAttributeString("data-embed-serial", []byte(strconv.Itoa(*session.serial)))
	}
	var paragraphs []*ast.Paragraph
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if p, ok := node.(*ast.Paragraph); ok && entering {
			paragraphs = append(paragraphs, p)
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	for _, p := range paragraphs {
		replaceEmbedParagraph(p, reader.Source(), session)
	}
}

func replaceEmbedParagraph(p *ast.Paragraph, source []byte, session *noteEmbedSession) {
	links, ok := paragraphNoteEmbeds(p, source)
	if !ok {
		return
	}
	parent := p.Parent()
	for _, link := range links {
		node := &noteEmbedNode{
			target:   string(link.Target),
			fragment: string(link.Fragment),
			session:  session,
		}
		node.SetLines(p.Lines())
		parent.InsertBefore(parent, p, node)
	}
	parent.RemoveChild(parent, p)
}

// paragraphNoteEmbeds returns the embeds of a paragraph that holds nothing but
// note embeds and whitespace, in order. Media embeds and ordinary links make it
// an ordinary paragraph.
func paragraphNoteEmbeds(p *ast.Paragraph, source []byte) ([]*wikilink.Node, bool) {
	var links []*wikilink.Node
	for c := p.FirstChild(); c != nil; c = c.NextSibling() {
		if link, ok := c.(*wikilink.Node); ok {
			if !isNoteEmbed(link) {
				return nil, false
			}
			links = append(links, link)
			continue
		}
		t, ok := c.(*ast.Text)
		if !ok || len(bytes.TrimSpace(t.Segment.Value(source))) > 0 {
			return nil, false
		}
	}
	return links, len(links) > 0
}

func isNoteEmbed(link *wikilink.Node) bool {
	target := strings.TrimSpace(string(link.Target))
	return link.Embed && target != "" && !query.IsMediaTarget(target)
}

// noteEmbedRenderer writes a noteEmbedNode. Children never exist; the body is
// rendered from the target note at write time.
type noteEmbedRenderer struct{}

func (noteEmbedRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(kindNoteEmbed, func(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		n, ok := node.(*noteEmbedNode)
		if !ok {
			return ast.WalkStop, fmt.Errorf("unexpected node %T, expected *noteEmbedNode", node)
		}
		return ast.WalkSkipChildren, n.session.write(w, n)
	})
}

// noteEmbedTarget is a resolved embed, ready to render.
type noteEmbedTarget struct {
	key      string
	revision string
	title    string
	heading  string
	path     string
	body     string
}

func (s *noteEmbedSession) write(w util.BufWriter, n *noteEmbedNode) error {
	target, reason, err := s.resolve(n)
	if err != nil {
		return err
	}
	if reason != "" {
		return s.writeUnavailable(w, n, reason)
	}
	*s.budget--
	*s.serial++
	inner, err := s.renderBody(target)
	if err != nil {
		return err
	}
	writeNoteEmbed(w, n, target, inner)
	return nil
}

// resolve finds what n embeds, or returns the reason it shows as a link.
func (s *noteEmbedSession) resolve(n *noteEmbedNode) (noteEmbedTarget, string, error) {
	graph, err := s.resolver.currentGraph()
	if err != nil || graph == nil {
		return noteEmbedTarget{}, "", err
	}
	keys := graph.ResolveTarget(n.target)
	switch {
	case len(keys) == 0:
		return noteEmbedTarget{}, "No note by this name to show here.", nil
	case len(keys) > 1:
		return noteEmbedTarget{}, "Several notes share this name, so none is shown here.", nil
	case s.inChain(keys[0]):
		return noteEmbedTarget{}, "Already shown on this page, so it is not repeated here.", nil
	case s.depth >= noteEmbedMaxDepth:
		return noteEmbedTarget{}, "Embedded too deeply to show here.", nil
	case *s.budget <= 0:
		return noteEmbedTarget{}, "This page already shows as many embeds as it can.", nil
	}
	return s.load(graph, keys[0], n.fragment)
}

func (s *noteEmbedSession) load(graph *query.Graph, key, fragment string) (noteEmbedTarget, string, error) {
	note, err := s.resolver.noteByKey(key)
	if err != nil {
		return noteEmbedTarget{}, "", err
	}
	if note == nil {
		return noteEmbedTarget{}, "No note by this name to show here.", nil
	}
	body, err := note.Body()
	if err != nil {
		return noteEmbedTarget{}, "This note could not be read.", nil
	}
	target := noteEmbedTarget{key: key, revision: note.SourceHash(), title: noteEmbedTitle(graph, note, key), body: body}
	if strings.TrimSpace(fragment) != "" {
		section, heading, ok := markdownSection(body, fragment)
		if !ok {
			return noteEmbedTarget{}, "This note has no heading by that name.", nil
		}
		target.body, target.heading = section, heading
	}
	if len(target.body) > noteEmbedMaxSourceBytes {
		return noteEmbedTarget{}, "Too long to show here; open it to read.", nil
	}
	if target.path, err = notePathForKey(key); err != nil {
		return noteEmbedTarget{}, "", err
	}
	return target, "", nil
}

func noteEmbedTitle(graph *query.Graph, note *vault.Note, key string) string {
	if title := note.Title(); title != "" {
		return title
	}
	if title := graph.OriginalTitles[key]; title != "" {
		return title
	}
	return key
}

func (s *noteEmbedSession) renderBody(target noteEmbedTarget) ([]byte, error) {
	pc := parser.NewContext()
	pc.Set(noteEmbedCtxKey, s.child(target.key))
	var buf bytes.Buffer
	if err := s.nestedMarkdown().Convert([]byte(target.body), &buf, parser.WithContext(pc)); err != nil {
		return nil, fmt.Errorf("web: render embedded note %s: %w", target.key, err)
	}
	return buf.Bytes(), nil
}

func writeNoteEmbed(w util.BufWriter, n *noteEmbedNode, target noteEmbedTarget, inner []byte) {
	label := target.title
	href := target.path
	if target.heading != "" {
		label += " › " + target.heading
		href = notePathWithFragment(target.path, headingSlug(target.heading))
	}
	lines := strings.Count(strings.TrimRight(target.body, "\n"), "\n") + 1
	long := lines > noteEmbedFoldLines
	_, _ = w.WriteString(`<section class="note-embed`)
	if long {
		_, _ = w.WriteString(` note-embed--long`)
	}
	_, _ = w.WriteString(`"`)
	writeSourceLineAttr(w, n)
	_, _ = fmt.Fprintf(w, ` data-embed-key="%s" data-embed-revision="%s" aria-label="%s">`,
		html.EscapeString(target.key), html.EscapeString(target.revision), html.EscapeString("Embedded: "+label))
	_, _ = fmt.Fprintf(w, `<header class="note-embed-header"><a class="note-embed-title" href="%s">%s</a>`,
		html.EscapeString(href), html.EscapeString(target.title))
	if target.heading != "" {
		_, _ = fmt.Fprintf(w, `<span class="note-embed-heading">%s</span>`, html.EscapeString(target.heading))
	}
	_, _ = w.WriteString(`</header>`)
	if long {
		// A <details> with no content is the fold's toggle: CSS clips the body
		// that follows it while it is closed, so long embeds fold without any
		// script. Flex order shows it below the body.
		_, _ = fmt.Fprintf(w, `<details class="note-embed-more"><summary><span class="note-embed-more-show">Show all %d lines</span><span class="note-embed-more-hide">Show less</span></summary></details>`, lines)
	}
	_, _ = w.WriteString(`<div class="note-embed-body">`)
	_, _ = w.Write(inner)
	_, _ = w.WriteString("</div></section>\n")
}

// writeUnavailable shows an embed that will not expand as a link to where it
// points, with the reason beside it, so the reader is never left with a
// silent gap.
func (s *noteEmbedSession) writeUnavailable(w util.BufWriter, n *noteEmbedNode, reason string) error {
	dest, err := s.resolver.ResolveWikilink(&wikilink.Node{Target: []byte(n.target), Fragment: []byte(n.fragment)})
	if err != nil {
		return err
	}
	label := n.target
	if n.fragment != "" {
		label += " › " + n.fragment
	}
	_, _ = w.WriteString(`<p class="note-embed-unavailable"`)
	writeSourceLineAttr(w, n)
	_, _ = w.WriteString(`>`)
	if len(dest) > 0 {
		_, _ = fmt.Fprintf(w, `<a href="%s">%s</a>`, html.EscapeString(string(dest)), html.EscapeString(label))
	} else {
		_, _ = w.WriteString(html.EscapeString(label))
	}
	_, _ = fmt.Fprintf(w, ` <span class="note-embed-reason">%s</span></p>`+"\n", html.EscapeString(reason))
	return nil
}

// hasNoteEmbeds reports whether rendered HTML holds a note embed, expanded or
// not, so a page loads the embed stylesheet only when it needs it.
func hasNoteEmbeds(rendered template.HTML) bool {
	return strings.Contains(string(rendered), `<section class="note-embed`) ||
		strings.Contains(string(rendered), `<p class="note-embed-unavailable"`)
}

func writeSourceLineAttr(w util.BufWriter, n ast.Node) {
	if line, ok := n.AttributeString("data-source-line"); ok {
		if b, ok := line.([]byte); ok {
			_, _ = fmt.Fprintf(w, ` data-source-line="%s"`, html.EscapeString(string(b)))
		}
	}
}

// noteEmbedFootnotePrefix keeps an embedded note's footnote ids apart from the
// page's and from every other embed's: `fn:1` would otherwise appear twice and
// a footnote link would jump into the wrong note.
func noteEmbedFootnotePrefix(node ast.Node) []byte {
	for n := node; n != nil; n = n.Parent() {
		if doc, ok := n.(*ast.Document); ok {
			if serial, ok := doc.AttributeString("data-embed-serial"); ok {
				if b, ok := serial.([]byte); ok {
					return []byte("embed-" + string(b) + "-")
				}
			}
			return nil
		}
	}
	return nil
}

var atxHeadingLine = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*?))??(?:[ \t]+#+)?[ \t]*\r?$`)

// markdownSection returns the body under the first ATX heading, outside fenced
// code, whose text matches fragment, up to the next heading of the same or a
// higher level. The heading line itself is left out: the embed's header names
// it. Matching ignores case and surrounding space, and also accepts the
// heading's slug, so `#Key ideas` and `#key-ideas` both find `## Key ideas`.
func markdownSection(body, fragment string) (section, heading string, ok bool) {
	want := sectionKey(fragment)
	lines := strings.SplitAfter(body, "\n")
	start, level := -1, 0
	var fence bnwikilink.FenceScanner
	for i, line := range lines {
		if fence.Line(line) {
			continue
		}
		m := atxHeadingLine.FindStringSubmatch(strings.TrimSuffix(line, "\n"))
		if m == nil {
			continue
		}
		if start >= 0 && len(m[1]) <= level {
			return strings.Join(lines[start:i], ""), heading, true
		}
		if start < 0 && headingMatches(m[2], want) {
			start, level, heading = i+1, len(m[1]), strings.TrimSpace(m[2])
		}
	}
	if start < 0 {
		return "", "", false
	}
	return strings.Join(lines[start:], ""), heading, true
}

func headingMatches(text, want string) bool {
	if want == "" {
		return false
	}
	return sectionKey(text) == want || headingSlug(text) == want
}

func sectionKey(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(textnorm.NFC(s)), " "))
}

// headingSlug approximates goldmark's auto heading id for a plain heading, so
// an embed header can link to the section on the target's page.
func headingSlug(heading string) string {
	md := goldmark.New(goldmark.WithParserOptions(parser.WithAutoHeadingID()))
	doc := md.Parser().Parse(text.NewReader([]byte("# " + strings.TrimSpace(heading))))
	if h := doc.FirstChild(); h != nil {
		if id, ok := h.AttributeString("id"); ok {
			if b, ok := id.([]byte); ok {
				return string(b)
			}
		}
	}
	return url.PathEscape(strings.ToLower(heading))
}
