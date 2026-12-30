package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/sglavoie/brainnotes/internal/mdsection"
	"github.com/sglavoie/brainnotes/internal/queryblock"
)

// bn/preview answers what a Markdown previewer needs to show a note as the
// browser does: where each wikilink goes, the full text each block embed
// shows (nested embeds expanded in place, under the browser's depth, page
// budget, size and cycle limits), and each query block's matches. Hrefs are
// relative to the note being previewed, so any previewer can follow them.

type previewLink struct {
	Href  string `json:"href,omitempty"`
	Title string `json:"title"`
	// Kind is note, media, broken or ambiguous.
	Kind string `json:"kind"`
	// Next is a query match's next step, as the browser shows it.
	Next string `json:"next,omitempty"`
}

type previewEmbed struct {
	Href  string `json:"href,omitempty"`
	Title string `json:"title"`
	// Markdown is the embedded text, nested block embeds already replaced by
	// `<div class="bn-embed">` blocks. Empty when Reason says why the
	// browser shows a link instead.
	Markdown string `json:"markdown,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

type previewQuery struct {
	Notes []previewLink `json:"notes"`
	Total int           `json:"total"`
	Error string        `json:"error,omitempty"`
}

type previewResult struct {
	// Home is whether the note is the Home note, which a previewer shows
	// without its frontmatter.
	Home bool `json:"home,omitempty"`
	// Links maps a wikilink as written (`[[...]]`) to where it goes. It
	// covers the note and every text embedded in it.
	Links map[string]previewLink `json:"links"`
	// Embeds maps a block embed's `[[...]]` to what each occurrence shows,
	// in document order: the page budget can show the first and not a later
	// one.
	Embeds map[string][]previewEmbed `json:"embeds"`
	// Queries are the note's top-level query blocks, in document order.
	Queries []previewQuery `json:"queries"`
}

type previewer struct {
	c   *docContext
	w   *embedWalk
	dir string
	out previewResult
}

func (s *Server) handlePreview(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[struct {
		URI string `json:"uri"`
	}](params)
	if err != nil {
		return nil, err
	}
	out := previewResult{Links: map[string]previewLink{}, Embeds: map[string][]previewEmbed{}, Queries: []previewQuery{}}
	c, err := s.previewContext(p.URI)
	if err != nil || c == nil {
		return out, err
	}
	pv := &previewer{c: c, w: &embedWalk{snap: c.snap, budget: mdsection.EmbedMaxPerPage}, dir: filepath.Dir(c.path), out: out}
	var chain []string
	if key := c.key(); key != "" {
		chain = []string{key}
		pv.out.Home = key == c.snap.filingIndex().HomeKey()
	}
	for _, dl := range c.links() {
		if dl.frontKey != "" {
			continue
		}
		pv.addLink(dl)
		if blockEmbed(c.text, dl) {
			pv.out.Embeds[dl.link.Raw] = append(pv.out.Embeds[dl.link.Raw], pv.embed(dl, chain, 0))
		}
	}
	for _, f := range queryFences(c.text, c.layout.bodyStart) {
		pv.out.Queries = append(pv.out.Queries, pv.query(ctx, c.text[f.contentStart:f.contentEnd]))
	}
	return pv.out, nil
}

// previewContext is the open document, or the note on disk when the
// previewer shows a note the editor has not opened.
func (s *Server) previewContext(uri string) (*docContext, error) {
	if s.docs.get(uri) != nil {
		return s.contextFor(uri)
	}
	path, ok := uriToPath(uri)
	if !ok || !isNotePath(path) || !s.inVault(path) {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	canonical := s.ws.canonical(path)
	return newDocContext(snap, &document{uri: uri, path: path, text: string(data)}, canonical), nil
}

// href is the link from the previewed note to path, at heading if any.
func (pv *previewer) href(path, heading string) string {
	rel, err := filepath.Rel(pv.dir, path)
	if err != nil {
		rel = path
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	h := strings.Join(parts, "/")
	if heading != "" {
		h += "#" + mdsection.Slug(heading)
	}
	return h
}

func (pv *previewer) addLink(dl docLink) {
	if _, ok := pv.out.Links[dl.link.Raw]; !ok {
		pv.out.Links[dl.link.Raw] = pv.link(dl)
	}
}

func (pv *previewer) link(dl docLink) previewLink {
	snap := pv.c.snap
	if isMediaLink(dl) {
		if abs, _, ok := snap.resolveMedia(dl); ok {
			return previewLink{Href: pv.href(abs, ""), Title: dl.link.Title(), Kind: "media"}
		}
		return previewLink{Title: dl.link.Title(), Kind: "broken"}
	}
	keys := snap.graph.ResolveLink(dl.link)
	switch len(keys) {
	case 0:
		return previewLink{Title: dl.link.Title(), Kind: "broken"}
	case 1:
		return previewLink{Href: pv.href(snap.graph.PathsByTitle[keys[0]], dl.link.Heading), Title: snap.title(keys[0]), Kind: "note"}
	default:
		return previewLink{Title: dl.link.Title(), Kind: "ambiguous"}
	}
}

// embed is what one block embed shows, its own embeds expanded.
func (pv *previewer) embed(dl docLink, chain []string, depth int) previewEmbed {
	l := pv.link(dl)
	e := previewEmbed{Href: l.Href, Title: l.Title}
	t, reason := pv.w.loadEmbed(dl, chain, depth)
	switch {
	case reason != "":
		e.Reason = reason
	case t.key == "":
		e.Reason = "no note or heading has this name"
	default:
		if dl.link.Heading != "" {
			e.Title += " › " + dl.link.Heading
		}
		e.Markdown = pv.expand(t, append(append([]string(nil), chain...), t.key), depth+1)
	}
	return e
}

// expand returns an embedded body with each block embed in it replaced by
// what it shows, or by a plain link when the browser would show one.
func (pv *previewer) expand(t embedTarget, chain []string, depth int) string {
	text := "\n" + t.body // never read as frontmatter
	var b strings.Builder
	last := 0
	for _, dl := range parseDocLinks(text) {
		pv.addLink(dl)
		if !blockEmbed(text, dl) {
			continue
		}
		b.WriteString(text[last : dl.start-1])
		inner := pv.embed(dl, chain, depth)
		if inner.Markdown == "" {
			b.WriteString(dl.link.Raw) // shown as a link
		} else {
			b.WriteString(embedBlock(inner))
		}
		last = dl.end
	}
	b.WriteString(text[last:])
	return strings.TrimPrefix(b.String(), "\n")
}

// embedBlock is the HTML wrapper a nested embed shows in. The blank lines
// let a CommonMark previewer read the text inside as Markdown.
func embedBlock(e previewEmbed) string {
	return fmt.Sprintf("<div class=\"bn-embed\">\n<div class=\"bn-embed-title\"><a href=\"%s\">%s</a></div>\n\n%s\n\n</div>",
		html.EscapeString(e.Href), html.EscapeString(e.Title), e.Markdown)
}

func (pv *previewer) query(ctx context.Context, body string) previewQuery {
	matched, limit, msg := pv.c.snap.runQueryBlock(ctx, queryblock.Parse(body))
	q := previewQuery{Notes: []previewLink{}, Total: len(matched), Error: msg}
	for _, n := range limitNotes(matched, limit) {
		q.Notes = append(q.Notes, previewLink{Href: pv.href(n.Path, ""), Title: n.Title(), Kind: "note", Next: queryblock.NextStep(n)})
	}
	return q
}
