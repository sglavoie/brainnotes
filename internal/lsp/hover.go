package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sglavoie/brainnotes/internal/mdsection"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/queryblock"
	"github.com/sglavoie/brainnotes/internal/vault"
)

const (
	// hoverExcerptLines bounds the note text a link hover shows.
	hoverExcerptLines = 12
	// hoverQueryItems bounds the notes a query-block hover lists.
	hoverQueryItems = 10
)

// hover previews a link's note (its properties, backlink count and opening
// lines, or the section a heading names) or a query block's result.
func (s *Server) hover(ctx context.Context, params json.RawMessage) (any, error) {
	p, err := decode[textDocumentPositionParams](params)
	if err != nil {
		return nil, err
	}
	c, err := s.contextFor(p.TextDocument.URI)
	if err != nil || c == nil {
		return nil, err
	}
	offset := c.li.offset(p.Position)
	if dl, ok := linkAt(c.links(), offset); ok {
		if isMediaLink(dl) {
			return c.mediaHover(dl), nil
		}
		return c.linkHover(dl), nil
	}
	for _, f := range queryFences(c.text, c.layout.bodyStart) {
		if f.contains(offset) {
			return c.queryHover(ctx, f), nil
		}
	}
	return nil, nil
}

func (c *docContext) linkHover(dl docLink) any {
	paths := c.snap.resolve(dl.link)
	r := c.li.rangeOf(dl.start, dl.end)
	if blockEmbed(c.text, dl) {
		if preview, ok := c.embedPreview(dl); ok {
			return &hover{Contents: markdown(preview), Range: &r}
		}
	}
	switch len(paths) {
	case 0:
		return &hover{Contents: markdown(fmt.Sprintf("No note named **%s**", dl.link.Target)), Range: &r}
	case 1:
		return &hover{Contents: markdown(c.snap.notePreview(paths[0], dl.link.Heading)), Range: &r}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "**%s** names %d notes; qualify it with a folder:\n\n", dl.link.Target, len(paths))
	for _, path := range paths {
		fmt.Fprintf(&b, "- `%s`\n", c.snap.relPath(path))
	}
	return &hover{Contents: markdown(b.String()), Range: &r}
}

func (s *snapshot) notePreview(path, heading string) string {
	n := s.note(path)
	var b strings.Builder
	key := ""
	if n != nil {
		key = s.graph.KeyForNote(n)
	}
	fmt.Fprintf(&b, "**%s** · `%s` · linked from %s\n\n", s.title(key), s.relPath(path), plural(len(s.graph.Backward[key]), "note", "notes"))
	if n != nil {
		writeProperties(&b, n)
	}
	text, ok := s.source(path)
	if !ok {
		return b.String()
	}
	body := text[noteLayout(text).bodyStart:]
	if heading != "" {
		section, found, ok := mdsection.Section(body, heading)
		if !ok {
			fmt.Fprintf(&b, "_No heading %q._\n", heading)
			return b.String()
		}
		fmt.Fprintf(&b, "### %s\n\n", found)
		body = section
	}
	b.WriteString(excerpt(body, hoverExcerptLines))
	return b.String()
}

// writeProperties lists a note's frontmatter, each value spelled the way a
// dry-run preview spells it.
func writeProperties(b *strings.Builder, n *vault.Note) {
	front, err := n.Front()
	if err != nil || len(front.Keys()) == 0 {
		return
	}
	for _, key := range front.Keys() {
		value, _ := front.Get(key)
		fmt.Fprintf(b, "- %s: `%s`\n", key, noteops.FormatPreviewValue(value))
	}
	b.WriteString("\n")
}

// excerpt returns the first lines of a body that hold text.
func excerpt(body string, limit int) string {
	lines := strings.Split(strings.TrimSpace(body), "\n")
	if len(lines) > limit {
		lines = append(lines[:limit], "…")
	}
	return strings.Join(lines, "\n")
}

func (c *docContext) queryHover(ctx context.Context, f queryFence) any {
	r := c.li.rangeOf(f.start, f.end)
	spec := queryblock.Parse(c.text[f.contentStart:f.contentEnd])
	matched, limit, msg := c.snap.runQueryBlock(ctx, spec)
	if msg != "" {
		return &hover{Contents: markdown("**Query block:** " + msg), Range: &r}
	}
	var b strings.Builder
	if len(matched) == 1 {
		b.WriteString("**1 note matches**\n\n")
	} else {
		fmt.Fprintf(&b, "**%d notes match**\n\n", len(matched))
	}
	shown := min(len(matched), limit, hoverQueryItems)
	for _, n := range matched[:shown] {
		fmt.Fprintf(&b, "- [%s](%s)\n", linkText.Replace(n.Title()), pathToURI(n.Path))
	}
	if len(matched) > shown {
		fmt.Fprintf(&b, "- … and %d more\n", len(matched)-shown)
	}
	return &hover{Contents: markdown(b.String()), Range: &r}
}

// linkText escapes what would end a Markdown link's text early.
var linkText = strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`)

func markdown(value string) markupContent {
	return markupContent{Kind: "markdown", Value: value}
}
