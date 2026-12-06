package web

import (
	"bytes"
	"fmt"
	"html/template"
	"net/url"
	"strings"
	"sync"

	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/sglavoie/brainnotes/internal/query"
	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/yuin/goldmark"
	highlighting "github.com/yuin/goldmark-highlighting/v2"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	"go.abhg.dev/goldmark/wikilink"
)

type markdownRenderer struct {
	state *vaultState
	// queries builds the runner live query blocks use for one snapshot. Nil
	// leaves `bn-query` fences as code.
	queries func(snapshot vaultSnapshot) queryBlockRunner
}

func newMarkdownRenderer(state *vaultState) (*markdownRenderer, error) {
	if state == nil {
		return nil, fmt.Errorf("web: nil vault state")
	}
	return &markdownRenderer{state: state}, nil
}

// focusablePre wraps a highlighted fence in a keyboard-focusable <pre>. A long
// line scrolls the block horizontally, and a scroll region a keyboard cannot
// reach is one only a mouse can read; Chroma used to emit this tabindex itself
// and stopped, so it is stated here rather than inherited.
type focusablePre struct{}

func (focusablePre) Start(code bool, styleAttr string) string {
	if code {
		return fmt.Sprintf(`<pre tabindex="0"%s><code>`, styleAttr)
	}
	return fmt.Sprintf(`<pre tabindex="0"%s>`, styleAttr)
}

func (focusablePre) End(code bool) string {
	if code {
		return `</code></pre>`
	}
	return `</pre>`
}

// newMarkdownPipeline builds the Goldmark pipeline for one render. A nested
// pipeline renders an embedded note's body inside a page: it leaves out heading
// ids, heading anchors and source-line attributes, which belong to the page,
// and prefixes footnote ids per embed. Both expand note embeds; the embed
// session in the parser context bounds how far.
func newMarkdownPipeline(resolver wikilinkResolver, nested bool) goldmark.Markdown {
	parserOptions := []parser.Option{
		parser.WithASTTransformers(util.Prioritized(noteEmbedTransformer{}, 90)),
	}
	footnote := extension.NewFootnote()
	if nested {
		footnote = extension.NewFootnote(extension.WithFootnoteIDPrefixFunction(noteEmbedFootnotePrefix))
	} else {
		// Query blocks are top-level only: inside an embed a `bn-query`
		// fence stays code, which keeps an embed's cost bounded.
		parserOptions = append(parserOptions,
			parser.WithAutoHeadingID(),
			parser.WithASTTransformers(
				util.Prioritized(queryBlockTransformer{}, 95),
				util.Prioritized(headingAnchorTransformer{}, 100),
				util.Prioritized(sourceLineTransformer{}, 110),
			),
		)
	}
	md := goldmark.New(
		goldmark.WithParserOptions(parserOptions...),
		goldmark.WithExtensions(
			highlighting.NewHighlighting(
				highlighting.WithStyle("nord"),
				highlighting.WithGuessLanguage(false),
				// Emit stable Chroma CSS classes instead of inline color
				// styles so light/dark syntax palettes can be themed from
				// app.css (scoped .chroma blocks) rather than baked into HTML.
				highlighting.WithFormatOptions(
					chromahtml.WithClasses(true),
					chromahtml.WithPreWrapper(focusablePre{}),
				),
			),
			// GFM bundles Linkify (bare URL support), Tables,
			// Strikethrough, and read-only task lists. Footnote,
			// DefinitionList, and Typographer round out the semantic
			// Markdown feature set shared by normal and graph-aware
			// rendering.
			extension.GFM,
			footnote,
			extension.DefinitionList,
			extension.Typographer,
			&wikilink.Extender{
				Resolver: resolver,
			},
		),
	)
	md.Renderer().AddOptions(renderer.WithNodeRenderers(
		util.Prioritized(noteEmbedRenderer{}, 199),
		util.Prioritized(queryBlockRenderer{}, 199),
	))
	return md
}

// render renders Markdown that belongs to no note (agent output, a synthesis
// draft) against the vault's current snapshot, loaded only if a link or embed
// needs it.
func (r *markdownRenderer) render(source string) (template.HTML, error) {
	return r.renderWith(newStateRenderNotes(r.state), source, "", nil)
}

// renderNote renders the body of the note hostKey (empty for an unsaved or
// keyless body) against snapshot. hostKey seeds the embed chain, so a note
// that embeds itself shows a link instead of a second copy.
func (r *markdownRenderer) renderNote(source string, snapshot vaultSnapshot, hostKey string) (template.HTML, error) {
	if snapshot.graph == nil {
		return "", errorsf("nil graph for markdown render")
	}
	var queries *queryBlockSession
	if r.queries != nil {
		queries = newQueryBlockSession(r.queries(snapshot))
		defer queries.close()
	}
	return r.renderWith(newSnapshotRenderNotes(snapshot), source, hostKey, queries)
}

func (r *markdownRenderer) renderWith(notes *renderNotes, source, hostKey string, queries *queryBlockSession) (template.HTML, error) {
	resolver := wikilinkResolver{notes: notes, root: r.state.vault.Root}
	pc := parser.NewContext()
	pc.Set(noteEmbedCtxKey, newNoteEmbedSession(resolver, hostKey))
	if queries != nil {
		pc.Set(queryBlockCtxKey, queries)
	}
	var buf bytes.Buffer
	if err := newMarkdownPipeline(resolver, false).Convert([]byte(source), &buf, parser.WithContext(pc)); err != nil {
		return "", fmt.Errorf("web: render markdown: %w", err)
	}
	return template.HTML(buf.String()), nil
}

type headingAnchorTransformer struct{}

func (headingAnchorTransformer) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || node.Kind() != ast.KindHeading {
			return ast.WalkContinue, nil
		}

		id := nodeAttributeString(node, "id")
		if id == "" {
			return ast.WalkContinue, nil
		}

		link := ast.NewLink()
		link.Destination = []byte("#" + url.PathEscape(id))
		link.Title = []byte("Heading link")
		link.SetAttributeString("class", "heading-anchor")
		link.SetAttributeString("aria-label", "Heading link")
		link.AppendChild(link, ast.NewString([]byte("#")))

		node.AppendChild(node, ast.NewString([]byte(" ")))
		node.AppendChild(node, link)
		return ast.WalkContinue, nil
	})
}

type wikilinkResolver struct {
	notes *renderNotes
	root  string
}

func (r wikilinkResolver) ResolveWikilink(node *wikilink.Node) ([]byte, error) {
	if node == nil {
		return nil, nil
	}

	target := string(node.Target)
	if target == "" {
		return nil, nil
	}

	if node.Embed && query.IsMediaTarget(target) {
		mediaPath, ok, err := mediaPathForTarget(r.root, target)
		if err != nil {
			return nil, err
		}
		if ok {
			return []byte(mediaPath), nil
		}
		return nil, nil
	}

	graph, err := r.currentGraph()
	if err != nil {
		return nil, err
	}
	if graph == nil {
		return nil, nil
	}

	resolved := graph.ResolveTarget(target)
	if len(resolved) == 1 {
		path, err := notePathForKey(resolved[0])
		if err != nil {
			return nil, err
		}
		return []byte(path), nil
	}

	key := graph.UnresolvedTargetKey(target)
	if key == "" {
		key = strings.TrimSpace(target)
	}
	if key == "" {
		return nil, nil
	}
	return []byte("/broken?" + url.Values{"q": []string{key}}.Encode()), nil
}

func (r wikilinkResolver) currentGraph() (*query.Graph, error) {
	if r.notes == nil {
		return nil, nil
	}
	return r.notes.graph()
}

func (r wikilinkResolver) noteByKey(key string) (*vault.Note, error) {
	if r.notes == nil {
		return nil, nil
	}
	return r.notes.note(key)
}

// renderNotes is the snapshot one render reads links and embeds from, loaded at
// most once and only on first use: Markdown with no links never touches the
// vault state.
type renderNotes struct {
	load  func() (vaultSnapshot, error)
	once  sync.Once
	snap  vaultSnapshot
	err   error
	byKey map[string]*vault.Note
}

func newSnapshotRenderNotes(snapshot vaultSnapshot) *renderNotes {
	return &renderNotes{load: func() (vaultSnapshot, error) { return snapshot, nil }}
}

func newStateRenderNotes(state *vaultState) *renderNotes {
	if state == nil {
		return nil
	}
	return &renderNotes{load: state.currentSnapshot}
}

func (s *renderNotes) snapshot() (vaultSnapshot, error) {
	s.once.Do(func() { s.snap, s.err = s.load() })
	return s.snap, s.err
}

func (s *renderNotes) graph() (*query.Graph, error) {
	snap, err := s.snapshot()
	return snap.graph, err
}

// note returns the snapshot note with graph key key, or nil. The key index is
// built on the first embed, not per render.
func (s *renderNotes) note(key string) (*vault.Note, error) {
	snap, err := s.snapshot()
	if err != nil || snap.graph == nil {
		return nil, err
	}
	if s.byKey == nil {
		s.byKey = make(map[string]*vault.Note, len(snap.notes))
		for _, n := range snap.notes {
			if k := snap.graph.KeyForNote(n); k != "" {
				s.byKey[k] = n
			}
		}
	}
	return s.byKey[key], nil
}
