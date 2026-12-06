// Package mdsection finds ATX headings and the sections under them in a note
// body. It is the one definition of "the heading a `[[Note#Heading]]` link
// names": the browser's `![[Note#Heading]]` embeds and the language server's
// go-to-definition, hover and heading completion all match through it, so a
// fragment that finds a section in one finds the same section in the other.
package mdsection

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/sglavoie/brainnotes/internal/textnorm"
	"github.com/sglavoie/brainnotes/internal/wikilink"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

var atxHeadingLine = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*?))??(?:[ \t]+#+)?[ \t]*\r?$`)

// Heading is one ATX heading outside fenced code.
type Heading struct {
	// Line is the heading's 0-based line within the body.
	Line int
	// Level is the number of leading #s, 1 to 6.
	Level int
	// Text is the heading text with its markers and surrounding space removed.
	Text string
}

// Headings lists every ATX heading in body that sits outside fenced code, in
// source order.
func Headings(body string) []Heading {
	var out []Heading
	var fence wikilink.FenceScanner
	for i, line := range strings.SplitAfter(body, "\n") {
		if fence.Line(line) {
			continue
		}
		m := atxHeadingLine.FindStringSubmatch(strings.TrimSuffix(line, "\n"))
		if m == nil {
			continue
		}
		out = append(out, Heading{Line: i, Level: len(m[1]), Text: strings.TrimSpace(m[2])})
	}
	return out
}

// Find returns the first heading in body that fragment names.
func Find(body, fragment string) (Heading, bool) {
	for _, h := range Headings(body) {
		if Matches(h.Text, fragment) {
			return h, true
		}
	}
	return Heading{}, false
}

// Section returns the body under the first ATX heading, outside fenced code,
// whose text matches fragment, up to the next heading of the same or a higher
// level. The heading line itself is left out: an embed's header names it.
// Matching ignores case and surrounding space, and also accepts the heading's
// slug, so `#Key ideas` and `#key-ideas` both find `## Key ideas`.
func Section(body, fragment string) (section, heading string, ok bool) {
	start, ok := Find(body, fragment)
	if !ok {
		return "", "", false
	}
	lines := strings.SplitAfter(body, "\n")
	end := len(lines)
	for _, h := range Headings(body) {
		if h.Line > start.Line && h.Level <= start.Level {
			end = h.Line
			break
		}
	}
	return strings.Join(lines[start.Line+1:end], ""), start.Text, true
}

// Matches reports whether a heading with this text is the one fragment names.
func Matches(headingText, fragment string) bool {
	want := key(fragment)
	if want == "" {
		return false
	}
	return key(headingText) == want || Slug(headingText) == want
}

func key(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(textnorm.NFC(s)), " "))
}

// Slug approximates goldmark's auto heading id for a plain heading, so a link
// can point at the section on the target's rendered page.
func Slug(heading string) string {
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
