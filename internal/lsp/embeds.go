package lsp

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/sglavoie/brainnotes/internal/mdsection"
	"github.com/sglavoie/brainnotes/internal/query"
)

// hoverEmbedLines bounds the embedded text an embed hover shows, the length
// past which the browser folds an embed behind "Show all".
const hoverEmbedLines = 40

const codeEmbed = "embed"

// embedPattern matches one `![[...]]`.
var embedPattern = regexp.MustCompile(`!\[\[[^\n]*?\]\]`)

// blockEmbed reports whether a link is an `![[...]]` the browser renders in
// place: a note (not media) embed on a line that holds only embeds.
func blockEmbed(text string, dl docLink) bool {
	if !dl.embed || query.IsMediaTarget(dl.link.Title()) || dl.link.Target == "" {
		return false
	}
	lineStart := strings.LastIndexByte(text[:dl.start], '\n') + 1
	lineEnd := len(text)
	if nl := strings.IndexByte(text[dl.end:], '\n'); nl >= 0 {
		lineEnd = dl.end + nl
	}
	return strings.TrimSpace(embedPattern.ReplaceAllString(text[lineStart:lineEnd], "")) == ""
}

// embedTarget is what an embed shows: a note body or one of its sections.
type embedTarget struct {
	path, key, body string
}

// embedWalk follows embeds the way the browser expands them: one shared page
// budget, a chain of notes being expanded, and a depth limit.
type embedWalk struct {
	snap   *snapshot
	budget int
}

// loadEmbed resolves an embed, or returns the reason the browser shows it
// as a link instead.
func (w *embedWalk) loadEmbed(dl docLink, chain []string, depth int) (embedTarget, string) {
	keys := w.snap.graph.ResolveLink(dl.link)
	switch {
	case len(keys) == 0:
		return embedTarget{}, "" // reported as a broken link
	case len(keys) > 1:
		return embedTarget{}, "several notes share this name, so none is shown"
	case containsString(chain, keys[0]):
		return embedTarget{}, "it is already shown on this page, so it is not repeated (a cycle)"
	case depth >= mdsection.EmbedMaxDepth:
		return embedTarget{}, fmt.Sprintf("it is nested more than %d embeds deep", mdsection.EmbedMaxDepth)
	case w.budget <= 0:
		return embedTarget{}, fmt.Sprintf("the page already shows %d embeds", mdsection.EmbedMaxPerPage)
	}
	path := w.snap.graph.PathsByTitle[keys[0]]
	text, ok := w.snap.source(path)
	if !ok {
		return embedTarget{}, "the note could not be read"
	}
	body := text[noteLayout(text).bodyStart:]
	if dl.link.Heading != "" {
		section, _, found := mdsection.Section(body, dl.link.Heading)
		if !found {
			return embedTarget{}, "" // reported as a missing heading
		}
		body = section
	}
	if len(body) > mdsection.EmbedMaxSourceBytes {
		return embedTarget{}, fmt.Sprintf("it is larger than %d KiB, so it is not inlined", mdsection.EmbedMaxSourceBytes/1024)
	}
	w.budget--
	return embedTarget{path: path, key: keys[0], body: body}, ""
}

// nestedProblem walks the embeds inside a shown target, depth first in
// document order, and returns the first one the browser would not expand.
func (w *embedWalk) nestedProblem(t embedTarget, chain []string, depth int) string {
	chain = append(append([]string(nil), chain...), t.key)
	for _, dl := range parseDocLinks("\n" + t.body) {
		if !blockEmbed("\n"+t.body, dl) {
			continue
		}
		inner, reason := w.loadEmbed(dl, chain, depth)
		if reason != "" {
			return fmt.Sprintf("%s embeds %s, which is not shown: %s", noteTitle(t.path), dl.link.Raw, reason)
		}
		if inner.key == "" {
			continue
		}
		if msg := w.nestedProblem(inner, chain, depth+1); msg != "" {
			return msg
		}
	}
	return ""
}

// embedDiagnostics reports each embed in the note that the browser would
// show as a link, or that leads to a nested embed it would not expand.
func (c *docContext) embedDiagnostics() []Diagnostic {
	w := &embedWalk{snap: c.snap, budget: mdsection.EmbedMaxPerPage}
	var chain []string
	if key := c.key(); key != "" {
		chain = []string{key}
	}
	var out []Diagnostic
	for _, dl := range c.links() {
		if !blockEmbed(c.text, dl) {
			continue
		}
		t, reason := w.loadEmbed(dl, chain, 0)
		msg := ""
		switch {
		case reason != "":
			msg = "This embed shows as a link: " + reason
		case t.key != "":
			msg = w.nestedProblem(t, chain, 1)
		}
		if msg != "" {
			out = append(out, Diagnostic{
				Range: c.li.rangeOf(dl.start-1, dl.end), Severity: severityWarning, Code: codeEmbed,
				Source: diagnosticSource, Message: msg,
			})
		}
	}
	return out
}

// embedPreview is the hover for a block embed: the text the browser shows in
// place, up to the length it shows before folding, or why it shows a link.
func (c *docContext) embedPreview(dl docLink) (string, bool) {
	w := &embedWalk{snap: c.snap, budget: mdsection.EmbedMaxPerPage}
	var chain []string
	if key := c.key(); key != "" {
		chain = []string{key}
	}
	t, reason := w.loadEmbed(dl, chain, 0)
	if reason != "" {
		return "**Embed shows as a link:** " + reason, true
	}
	if t.key == "" {
		return "", false
	}
	var b strings.Builder
	fmt.Fprintf(&b, "**Embedded:** %s", c.snap.title(t.key))
	if dl.link.Heading != "" {
		fmt.Fprintf(&b, " › %s", dl.link.Heading)
	}
	fmt.Fprintf(&b, " · `%s`\n\n---\n\n", c.snap.relPath(t.path))
	b.WriteString(excerpt(t.body, hoverEmbedLines))
	return b.String(), true
}
