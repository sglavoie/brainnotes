// Package mentions finds plain-text mentions of note titles: prose that names
// a note without linking to it. It is the one definition of an "unlinked
// mention", so every surface that reports them (the language server today)
// answers the same way. It never writes.
package mentions

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sglavoie/brainnotes/internal/textnorm"
	"github.com/sglavoie/brainnotes/internal/wikilink"
)

// MinRunes keeps short titles out: a three-letter title matches too much
// ordinary prose to be worth reporting.
const MinRunes = 4

// Title is a note a mention can name. Key identifies the note to the caller
// and is returned unchanged.
type Title struct {
	Key   string
	Title string
}

// Mention is one plain-text occurrence of a title in a body: Text is the
// span as written, body[Start:End].
type Mention struct {
	Key   string
	Title string
	Text  string
	Start int
	End   int
}

// A one-word title is held to more than a longer one, because most one-word
// titles are also ordinary words ("Work", "Goals", "find"): it must hold an
// uppercase letter, the mention must spell it in the same case, and a title
// capitalized only on its first letter is not matched at the start of a
// sentence, where every word is capitalized. "GitHub", "Terraform" and
// "Cloudflare" mid-sentence are mentions; "Security is hard." is not.

// Eligible reports whether a title can be mentioned at all: long enough,
// holding at least one letter (so dates and numbers, such as daily-note
// titles, stay quiet), and beginning and ending with a letter or digit, so
// a word boundary on each side means something.
func Eligible(title string) bool {
	title = strings.TrimSpace(title)
	if utf8.RuneCountInString(title) < MinRunes {
		return false
	}
	first, _ := utf8.DecodeRuneInString(title)
	last, _ := utf8.DecodeLastRuneInString(title)
	if !isWordRune(first) || !isWordRune(last) {
		return false
	}
	return strings.IndexFunc(title, unicode.IsLetter) >= 0
}

// Matcher finds mentions of a fixed set of titles. Build it once per vault
// state and reuse it across bodies.
type Matcher struct {
	// byFirst indexes candidates by their first folded word.
	byFirst map[string][]candidate
}

type candidate struct {
	Title
	folded string
	first  string
	words  int
	// exact is the NFC title a one-word mention must equal.
	exact string
	// titlecase marks a one-word title whose only uppercase letter is its
	// first, which a sentence start cannot tell from an ordinary word.
	titlecase bool
}

// NewMatcher indexes the eligible titles. A title folded the same way as
// another (two notes whose titles differ only by case) is ambiguous in prose
// and dropped.
func NewMatcher(titles []Title) *Matcher {
	m := &Matcher{byFirst: map[string][]candidate{}}
	seen := map[string]int{}
	var all []candidate
	for _, t := range titles {
		if !Eligible(t.Title) {
			continue
		}
		folded := fold(strings.TrimSpace(t.Title))
		words := wordSpans(folded)
		if len(words) == 0 || (len(words) == 1 && !hasUpper(t.Title)) {
			continue
		}
		seen[folded]++
		c := candidate{Title: t, folded: folded, first: folded[words[0][0]:words[0][1]], words: len(words)}
		if c.words == 1 {
			c.exact = textnorm.NFC(strings.TrimSpace(t.Title))
			c.titlecase = titlecaseOnly(c.exact)
		}
		all = append(all, c)
	}
	for _, c := range all {
		if seen[c.folded] > 1 {
			continue
		}
		m.byFirst[c.first] = append(m.byFirst[c.first], c)
	}
	for _, list := range m.byFirst {
		// Longest first, so "Deep Work Habits" wins over "Deep Work" at the
		// same position.
		sort.SliceStable(list, func(i, j int) bool { return list[i].words > list[j].words })
	}
	return m
}

// Find returns the mentions in body, in order, without overlaps. Matching
// ignores case and Unicode form and respects word boundaries. Text inside
// code (fenced, indented, inline), wikilinks and embeds, Markdown links,
// bare URLs, HTML comments and ATX headings is not prose and is skipped.
func (m *Matcher) Find(body string) []Mention {
	if m == nil || len(m.byFirst) == 0 {
		return nil
	}
	masked := maskedRanges(body)
	// Headings name a section, not another note; completion still offers links there.
	for _, h := range atxHeading.FindAllStringIndex(body, -1) {
		masked = append(masked, [2]int{h[0], h[1]})
	}
	words := wordSpans(body)
	var out []Mention
	for i := 0; i < len(words); i++ {
		if insideAny(words[i][0], words[i][1], masked) {
			continue
		}
		first := fold(body[words[i][0]:words[i][1]])
		for _, c := range m.byFirst[first] {
			last := i + c.words - 1
			if last >= len(words) {
				continue
			}
			start, end := words[i][0], words[last][1]
			if overlapsAny(start, end, masked) || !c.matches(body, start, end) {
				continue
			}
			out = append(out, Mention{Key: c.Key, Title: c.Title.Title, Text: body[start:end], Start: start, End: end})
			i = last
			break
		}
	}
	return out
}

// matches reports whether body[start:end] mentions c (see the note on
// one-word titles above Eligible).
func (c candidate) matches(body string, start, end int) bool {
	if fold(body[start:end]) != c.folded {
		return false
	}
	if c.words > 1 {
		return true
	}
	return textnorm.NFC(body[start:end]) == c.exact && !(c.titlecase && sentenceStart(body, start))
}

func hasUpper(s string) bool { return strings.IndexFunc(s, unicode.IsUpper) >= 0 }

// titlecaseOnly reports whether the first rune is the only uppercase one.
func titlecaseOnly(s string) bool {
	first, size := utf8.DecodeRuneInString(s)
	return unicode.IsUpper(first) && !hasUpper(s[size:])
}

// sentenceStart reports whether offset begins a sentence: only spaces and
// Markdown markers (list bullets, quote and heading marks, emphasis, an
// opening bracket or quote, a table cell's bar) lie between it and the start of its line or the
// end of the previous sentence.
func sentenceStart(body string, offset int) bool {
	for i := offset - 1; i >= 0; i-- {
		switch body[i] {
		case '\n':
			return true
		case ' ', '\t', '*', '_', '>', '#', '-', '+', '(', '[', '"', '\'', '|':
			continue
		case '.', '!', '?', ':':
			return true
		default:
			return false
		}
	}
	return true
}

func fold(s string) string { return textnorm.Fold(textnorm.NFC(s)) }

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r)
}

// wordSpans lists the [start, end) byte ranges of maximal runs of letters,
// digits and combining marks.
func wordSpans(s string) [][2]int {
	var out [][2]int
	start := -1
	for i, r := range s {
		switch {
		case isWordRune(r) && start < 0:
			start = i
		case !isWordRune(r) && start >= 0:
			out = append(out, [2]int{start, i})
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, [2]int{start, len(s)})
	}
	return out
}

var (
	markdownLink = regexp.MustCompile(`!?\[[^\]\n]*\]\([^)\n]*\)`)
	bareURL      = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s<>()\[\]]+`)
	htmlComment  = regexp.MustCompile(`(?s)<!--.*?-->`)
	atxHeading   = regexp.MustCompile(`(?m)^ {0,3}#{1,6}(?:[ \t].*)?$`)
)

// maskedRanges is everything in body that is not prose.
func maskedRanges(body string) [][2]int {
	out := wikilink.CodeSpans(body)
	for _, l := range wikilink.Parse(body) {
		start := l.Start
		if start > 0 && body[start-1] == '!' {
			start--
		}
		out = append(out, [2]int{start, l.End})
	}
	for _, re := range []*regexp.Regexp{markdownLink, bareURL, htmlComment} {
		for _, m := range re.FindAllStringIndex(body, -1) {
			out = append(out, [2]int{m[0], m[1]})
		}
	}
	return out
}

func insideAny(start, end int, ranges [][2]int) bool {
	for _, r := range ranges {
		if start >= r[0] && end <= r[1] {
			return true
		}
	}
	return false
}

func overlapsAny(start, end int, ranges [][2]int) bool {
	for _, r := range ranges {
		if start < r[1] && end > r[0] {
			return true
		}
	}
	return false
}

// ProseWordStarts returns the last limit word starts on the caret's line,
// longest suffix first. A replacement must end in a word and stay in prose.
func ProseWordStarts(body string, end, limit int) []int {
	start := strings.LastIndexByte(body[:end], '\n') + 1
	words := wordSpans(body[start:end])
	if len(words) == 0 || words[len(words)-1][1] != end-start {
		return nil
	}
	masked := maskedRanges(body)
	// While typing, a Markdown destination or comment may still lack its
	// closing delimiter. Ignore openers that are themselves quoted in code.
	if unfinishedProseMarkup(body, end, masked) {
		return nil
	}
	var starts []int
	for _, w := range words[max(0, len(words)-limit):] {
		if !overlapsAny(start+w[0], end, masked) {
			starts = append(starts, start+w[0])
		}
	}
	return starts
}

func unfinishedProseMarkup(body string, end int, masked [][2]int) bool {
	before := body[:end]
	if i := strings.LastIndex(before, "<!--"); i >= 0 && !strings.Contains(before[i:], "-->") && !insideAny(i, i+4, masked) {
		return true
	}
	line := strings.LastIndexByte(before, '\n') + 1
	for _, span := range masked {
		if span[1] <= end {
			line = max(line, span[1])
		}
	}
	tail := before[line:]
	if i := strings.LastIndex(tail, "]("); i >= 0 && !strings.Contains(tail[i:], ")") {
		return true
	}
	return strings.Contains(tail, "`") || strings.LastIndexByte(tail, '[') > strings.LastIndexByte(tail, ']')
}
