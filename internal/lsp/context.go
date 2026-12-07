package lsp

import (
	"strings"

	"github.com/sglavoie/brainnotes/internal/frontmatter"
	"github.com/sglavoie/brainnotes/internal/mdsection"
	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/sglavoie/brainnotes/internal/wikilink"
)

// docContext is everything a request about one open document needs.
type docContext struct {
	snap *snapshot
	doc  *document
	// path is the document's path as the vault spells it.
	path   string
	text   string
	li     *lineIndex
	layout layout
	// front is the parsed frontmatter, or nil when it does not parse.
	front    *frontmatter.Map
	frontErr error
}

func (s *Server) contextFor(uri string) (*docContext, error) {
	doc := s.docs.get(uri)
	if doc == nil || !isNotePath(doc.path) {
		return nil, nil // brainnotes.toml is open only for its own completion
	}
	if !s.inVault(doc.path) {
		return nil, nil // a Markdown file in another folder of the window
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return nil, err
	}
	return newDocContext(snap, doc, s.ws.canonical(doc.path)), nil
}

// newDocContext builds the context for a document: an open one, or a note
// on disk wrapped as one (workspace diagnostics read every note).
func newDocContext(snap *snapshot, doc *document, path string) *docContext {
	c := &docContext{
		snap:   snap,
		doc:    doc,
		path:   path,
		text:   doc.text,
		li:     newLineIndex(doc.text),
		layout: noteLayout(doc.text),
	}
	parsed, err := frontmatter.Parse([]byte(doc.text))
	if err != nil {
		c.frontErr = err
	} else {
		c.front = &parsed.Front
	}
	return c
}

func (c *docContext) links() []docLink { return parseDocLinks(c.text) }

// inFrontmatter reports whether a byte offset lies inside the YAML block.
func (c *docContext) inFrontmatter(offset int) bool {
	return c.layout.frontEnd > 0 && offset >= c.layout.frontStart && offset <= c.layout.frontEnd
}

// key is the document's own graph key, empty when it is not a vault note.
func (c *docContext) key() string {
	if n := c.snap.byPath[c.path]; n != nil {
		return c.snap.graph.KeyForNote(n)
	}
	return ""
}

// resolve returns the paths of the notes a link points at, more than one
// when its title is ambiguous.
func (s *snapshot) resolve(link wikilink.Link) []string {
	var out []string
	for _, key := range s.graph.ResolveLink(link) {
		if path := s.graph.PathsByTitle[key]; path != "" {
			out = append(out, path)
		}
	}
	return out
}

// note returns the snapshot's note at path, open-document text included.
func (s *snapshot) note(path string) *vault.Note { return s.byPath[path] }

// headingLine returns the file line of the heading a fragment names in the
// note at path, matched by mdsection exactly as an embed matches it.
func (s *snapshot) headingLine(path, fragment string) (int, bool) {
	text, ok := s.source(path)
	if !ok {
		return 0, false
	}
	lay := noteLayout(text)
	h, ok := mdsection.Find(text[lay.bodyStart:], fragment)
	if !ok {
		return 0, false
	}
	return strings.Count(text[:lay.bodyStart], "\n") + h.Line, true
}

// headings lists the headings of the note at path.
func (s *snapshot) headings(path string) []mdsection.Heading {
	text, ok := s.source(path)
	if !ok {
		return nil
	}
	return mdsection.Headings(text[noteLayout(text).bodyStart:])
}

func pointRange(line int) Range {
	p := Position{Line: line}
	return Range{Start: p, End: p}
}

// linkFor parses a bare target as the link `[[target]]` would be.
func linkFor(target string) (wikilink.Link, bool) {
	links := wikilink.Parse("[[" + target + "]]")
	if len(links) != 1 {
		return wikilink.Link{}, false
	}
	return links[0], true
}

// noteTitle is a note's title: its file name without the extension.
func noteTitle(path string) string { return (&vault.Note{Path: path}).Title() }
