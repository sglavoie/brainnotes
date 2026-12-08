package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/sglavoie/brainnotes/internal/vaultmedia"
)

// completion offers, by where the caret is:
//   - inside a `bn-query` block: query fields and their values;
//   - after an unclosed `[[`: note titles, or a note's headings after `#`;
//   - in the frontmatter: property names, then a property's values;
//   - in prose: unique note titles matching the typed phrase.
func (s *Server) completion(_ context.Context, params json.RawMessage) (any, error) {
	p, err := decode[textDocumentPositionParams](params)
	if err != nil {
		return nil, err
	}
	if doc := s.docs.get(p.TextDocument.URI); doc != nil && s.isVaultConfig(doc.path) {
		return s.configCompletion(doc, p.Position)
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil || c == nil {
		return nil, err
	}
	offset := c.li.offset(p.Position)
	items, incomplete := c.completionsAt(offset, s.linkSuggestions)
	if items == nil {
		return nil, nil
	}
	return completionList{Items: items, IsIncomplete: incomplete}, nil
}

func (c *docContext) completionsAt(offset int, linkSuggestions bool) ([]CompletionItem, bool) {
	for _, f := range queryFences(c.text, c.layout.bodyStart) {
		if f.inContent(offset) {
			return c.queryCompletions(offset), false
		}
	}
	if open, ok := openLinkStart(c.text, offset); ok {
		return c.linkCompletions(open, offset), false
	}
	if c.inFrontmatter(offset) {
		return c.frontmatterCompletions(offset), false
	}
	if linkSuggestions && offset >= c.layout.bodyStart {
		// The span, filter text and capped list may change with every letter.
		return c.proseCompletions(offset), true
	}
	return nil, false
}

// openLinkStart returns the offset just after the `[[` the caret is typing
// inside of, on the same line, with no `]]` closing it before the caret.
func openLinkStart(text string, offset int) (int, bool) {
	lineStart := strings.LastIndexByte(text[:offset], '\n') + 1
	before := text[lineStart:offset]
	open := strings.LastIndex(before, "[[")
	if open < 0 || strings.Contains(before[open:], "]]") {
		return 0, false
	}
	return lineStart + open + 2, true
}

// linkCompletions offers note titles, or after `#` the target's headings. The
// edit replaces what has been typed since `[[` and closes the link when it is
// not closed already.
func (c *docContext) linkCompletions(start, offset int) []CompletionItem {
	typed := c.text[start:offset]
	closing := "]]"
	if strings.HasPrefix(c.text[offset:], "]]") || strings.HasPrefix(c.text[offset:], "|") {
		closing = ""
	}
	if hash := strings.IndexByte(typed, '#'); hash >= 0 {
		return c.headingCompletions(typed[:hash], start+hash+1, offset, closing)
	}
	if strings.Contains(typed, "|") {
		return nil // typing an alias: nothing to suggest
	}
	r := c.li.rangeOf(start, offset)
	out := append(c.snap.titleItems(r, closing), c.snap.pendingTitleItems(r, closing)...)
	return append(out, c.snap.mediaItems(r, closing)...)
}

// pendingTitleItems offers the titles other notes already link to that no
// note has yet, most linked first, so a new link joins the ones waiting for
// that note rather than spelling it another way.
func (s *snapshot) pendingTitleItems(r Range, closing string) []CompletionItem {
	pending := s.pendingTitles()
	items := make([]CompletionItem, 0, len(pending))
	for i, p := range pending {
		items = append(items, CompletionItem{
			Label:      p.title,
			Kind:       completionKindText,
			Detail:     "no note yet · " + plural(p.count, "link", "links"),
			SortText:   fmt.Sprintf("~%05d", i), // after existing notes
			FilterText: p.title,
			TextEdit:   &textEdit{Range: r, NewText: p.title + closing},
		})
	}
	return items
}

// titleItems lists every note as a link target. A title two notes share is
// offered folder-qualified, which is the spelling that resolves to one note.
func (s *snapshot) titleItems(r Range, closing string) []CompletionItem {
	keys := make([]string, 0, len(s.graph.Titles))
	for key := range s.graph.Titles {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	items := make([]CompletionItem, 0, len(keys))
	for _, key := range keys {
		title := s.title(key)
		target := title
		if s.titleAmbiguous(title) {
			target = strings.TrimSuffix(s.relPath(s.graph.PathsByTitle[key]), path.Ext(s.graph.PathsByTitle[key]))
		}
		items = append(items, CompletionItem{
			Label:      title,
			Kind:       completionKindFile,
			Detail:     s.relPath(s.graph.PathsByTitle[key]),
			FilterText: target,
			TextEdit:   &textEdit{Range: r, NewText: target + closing},
			Data:       mustJSON(completionData{Path: s.graph.PathsByTitle[key]}),
		})
	}
	return items
}

// titleAmbiguous reports whether a bare link to title would resolve to more
// than one note.
func (s *snapshot) titleAmbiguous(title string) bool {
	return len(s.graph.ResolveTarget(title)) > 1
}

func (c *docContext) headingCompletions(target string, start, offset int, closing string) []CompletionItem {
	link, ok := linkFor(target)
	if !ok {
		return nil
	}
	paths := c.snap.resolve(link)
	if len(paths) != 1 {
		return nil
	}
	r := c.li.rangeOf(start, offset)
	var items []CompletionItem
	for i, h := range c.snap.headings(paths[0]) {
		items = append(items, CompletionItem{
			Label:    h.Text,
			Kind:     completionKindReference,
			Detail:   strings.Repeat("#", h.Level),
			SortText: fmt.Sprintf("%05d", i),
			TextEdit: &textEdit{Range: r, NewText: h.Text + closing},
			Data:     mustJSON(completionData{Path: paths[0], Heading: h.Text}),
		})
	}
	return items
}

// completionData is what a completion item carries for completionItem/resolve:
// the note (and heading) or media file whose preview becomes its
// documentation. Previews are built only for the item the user selects, not
// for every note in the vault on every keystroke.
type completionData struct {
	Path    string `json:"path,omitempty"`
	Heading string `json:"heading,omitempty"`
	Media   string `json:"media,omitempty"`
}

// resolveCompletion fills in a selected item's documentation: the preview a
// hover on the finished link would show.
func (s *Server) resolveCompletion(_ context.Context, params json.RawMessage) (any, error) {
	var item map[string]json.RawMessage
	if err := json.Unmarshal(params, &item); err != nil {
		return nil, errorf(codeInvalidParams, "invalid params: %v", err)
	}
	var data completionData
	if raw, ok := item["data"]; ok {
		_ = json.Unmarshal(raw, &data)
	}
	doc, err := s.completionDoc(data)
	if err != nil || doc == "" {
		return item, err
	}
	item["documentation"] = mustJSON(markdown(doc))
	return item, nil
}

func (s *Server) completionDoc(data completionData) (string, error) {
	if data.Path == "" && data.Media == "" {
		return "", nil
	}
	snap, err := s.ws.snapshot(s.docs)
	if err != nil {
		return "", err
	}
	if data.Media != "" {
		abs, rel, ok, err := vaultmedia.ResolveTarget(snap.root, data.Media)
		if err != nil || !ok {
			return "", nil
		}
		return mediaPreview(abs, rel), nil
	}
	if snap.note(data.Path) == nil {
		return "", nil // the note left the vault since the list was made
	}
	return snap.notePreview(data.Path, data.Heading), nil
}
