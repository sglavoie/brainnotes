package lsp

import (
	"regexp"
	"strings"

	"github.com/sglavoie/brainnotes/internal/wikilink"
)

// layout is where a note's frontmatter and body sit in its text. It is
// computed from the delimiter lines alone, so a note whose YAML does not
// parse still has a body to find links in.
type layout struct {
	// frontStart and frontEnd bound the YAML between the delimiters; both are
	// zero when the note has no frontmatter.
	frontStart, frontEnd int
	// bodyStart is the byte offset where the body begins.
	bodyStart int
}

// noteLayout mirrors frontmatter.Parse's delimiter rules: an optional BOM, an
// opening `---` line, and the next `---` line closing the block. A block that
// never closes is body.
func noteLayout(text string) layout {
	s := strings.TrimPrefix(text, "\ufeff")
	bom := len(text) - len(s)
	nl := strings.IndexByte(s, '\n')
	if nl < 0 || !isDelimiterLine(s[:nl]) {
		return layout{}
	}
	start := nl + 1
	for i := start; i < len(s); {
		end := strings.IndexByte(s[i:], '\n')
		lineEnd := len(s)
		if end >= 0 {
			lineEnd = i + end + 1
		}
		if isDelimiterLine(s[i:min(lineEnd, len(s))]) {
			return layout{frontStart: bom + start, frontEnd: bom + i, bodyStart: bom + lineEnd}
		}
		if end < 0 {
			break
		}
		i = lineEnd
	}
	return layout{}
}

func isDelimiterLine(line string) bool {
	return strings.TrimRight(line, " \t\r\n") == "---"
}

// docLink is one wikilink with its position in the whole note text.
type docLink struct {
	link wikilink.Link
	// start and end bound the whole `[[...]]` in the note text.
	start, end int
	// frontKey is the top-level frontmatter key holding the link, empty for a
	// link in the body.
	frontKey string
	// embed marks a body link written `![[...]]`.
	embed bool
}

// frontKeyLine matches a top-level YAML key at the start of a line.
var frontKeyLine = regexp.MustCompile(`^([^\s#:'"\-][^:]*?)\s*:(?:\s|$)`)

// parseDocLinks returns every wikilink in a note, body and frontmatter, in
// source order. Body links come from wikilink.Parse over the whole body, so
// code fences mask exactly as they do for the graph. Frontmatter links are
// found line by line, with the leading indentation stripped so a nested YAML
// list item is never mistaken for an indented code block.
func parseDocLinks(text string) []docLink {
	lay := noteLayout(text)
	out := frontmatterLinks(text, lay)
	for _, l := range wikilink.Parse(text[lay.bodyStart:]) {
		start := lay.bodyStart + l.Start
		out = append(out, docLink{link: l, start: start, end: lay.bodyStart + l.End, embed: start > 0 && text[start-1] == '!'})
	}
	return out
}

func frontmatterLinks(text string, lay layout) []docLink {
	var out []docLink
	key := ""
	forEachLine(text, lay.frontStart, lay.frontEnd, func(lineStart int, line string) {
		if m := frontKeyLine.FindStringSubmatch(line); m != nil {
			key = strings.TrimSpace(m[1])
		}
		trimmed := strings.TrimLeft(line, " \t")
		indent := len(line) - len(trimmed)
		for _, l := range wikilink.Parse(trimmed) {
			start := lineStart + indent + l.Start
			out = append(out, docLink{link: l, start: start, end: lineStart + indent + l.End, frontKey: key})
		}
	})
	return out
}

// forEachLine calls fn with each line of text[from:to] (without its newline)
// and the offset where the line starts.
func forEachLine(text string, from, to int, fn func(lineStart int, line string)) {
	for i := from; i < to; {
		end := strings.IndexByte(text[i:to], '\n')
		if end < 0 {
			fn(i, strings.TrimSuffix(text[i:to], "\r"))
			return
		}
		fn(i, strings.TrimSuffix(text[i:i+end], "\r"))
		i += end + 1
	}
}

// frontKeyLines maps each top-level frontmatter key to the line it is
// declared on.
func frontKeyLines(text string) map[string]int {
	lay := noteLayout(text)
	out := make(map[string]int)
	li := newLineIndex(text)
	forEachLine(text, lay.frontStart, lay.frontEnd, func(lineStart int, line string) {
		if m := frontKeyLine.FindStringSubmatch(line); m != nil {
			key := strings.TrimSpace(m[1])
			if _, seen := out[key]; !seen {
				out[key] = li.position(lineStart).Line
			}
		}
	})
	return out
}

func linkAt(links []docLink, offset int) (docLink, bool) {
	for _, l := range links {
		if offset >= l.start && offset <= l.end {
			return l, true
		}
	}
	return docLink{}, false
}
