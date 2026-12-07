package lsp

import (
	"context"
	"encoding/json"
	"sort"
)

// definition jumps from a wikilink to its note, or to the heading a
// `[[Note#Heading]]` names. An ambiguous title answers every candidate.
func (s *Server) definition(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[textDocumentPositionParams](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil || c == nil {
		return nil, err
	}
	offset := c.li.offset(p.Position)
	dl, ok := linkAt(c.links(), offset)
	if !ok {
		if locs, ok := c.footnoteDefinition(offset); ok {
			return locs, nil
		}
		return nil, nil
	}
	var out []Location
	for _, path := range c.snap.resolve(dl.link) {
		line := 0
		if dl.link.Heading != "" {
			line, _ = c.snap.headingLine(path, dl.link.Heading)
		}
		out = append(out, Location{URI: pathToURI(path), Range: pointRange(line)})
	}
	return out, nil
}

// references lists every link to a note: the note under the caret's link when
// there is one, the current note otherwise. It is the editor's backlinks
// panel, drawn from the same graph `bn backlinks` reads.
func (s *Server) references(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[referenceParams](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil || c == nil {
		return nil, err
	}
	targetKey, targetPath := c.key(), c.path
	offset := c.li.offset(p.Position)
	if locs, ok := c.footnoteReferences(offset, p.Context.IncludeDeclaration); ok {
		return locs, nil
	}
	if dl, ok := linkAt(c.links(), offset); ok {
		keys := c.snap.graph.ResolveLink(dl.link)
		if len(keys) != 1 {
			return nil, nil
		}
		targetKey, targetPath = keys[0], c.snap.graph.PathsByTitle[keys[0]]
	}
	if targetKey == "" {
		return nil, nil
	}
	out := c.snap.linksTo(targetKey)
	if p.Context.IncludeDeclaration {
		out = append([]Location{{URI: pathToURI(targetPath), Range: pointRange(0)}}, out...)
	}
	return out, nil
}

// linksTo returns the location of every link that resolves to key, in the
// notes the graph records as linking to it.
func (s *snapshot) linksTo(key string) []Location {
	sources := append([]string(nil), s.graph.Backward[key]...)
	sort.Strings(sources)
	var out []Location
	for _, path := range sources {
		text, ok := s.source(path)
		if !ok {
			continue
		}
		li := newLineIndex(text)
		for _, dl := range parseDocLinks(text) {
			if containsString(s.graph.ResolveLink(dl.link), key) {
				out = append(out, Location{URI: pathToURI(path), Range: li.rangeOf(dl.start, dl.end)})
			}
		}
	}
	return out
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
