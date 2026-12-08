package lsp

import (
	"sort"
	"unicode/utf16"
	"unicode/utf8"
)

// lineIndex converts between byte offsets into a document and LSP positions,
// whose character is counted in UTF-16 code units. Every range the server
// reports goes through it, so a note with accents, CJK or emoji before a link
// still gets the squiggle under the link.
type lineIndex struct {
	text   string
	starts []int
}

func newLineIndex(text string) *lineIndex {
	starts := []int{0}
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	return &lineIndex{text: text, starts: starts}
}

// position converts a byte offset, clamped into the text, to a position.
func (li *lineIndex) position(offset int) Position {
	offset = max(0, min(offset, len(li.text)))
	line := sort.Search(len(li.starts), func(i int) bool { return li.starts[i] > offset }) - 1
	return Position{Line: line, Character: utf16Len(li.text[li.starts[line]:offset])}
}

// offset converts a position to a byte offset. A character past the end of its
// line lands at the line's end, and a line past the end lands at the text's.
func (li *lineIndex) offset(p Position) int {
	if p.Line < 0 {
		return 0
	}
	if p.Line >= len(li.starts) {
		return len(li.text)
	}
	start := li.starts[p.Line]
	end := len(li.text)
	if p.Line+1 < len(li.starts) {
		end = li.starts[p.Line+1] - 1
	}
	return start + byteOffsetUTF16(li.text[start:end], p.Character)
}

func byteOffsetUTF16(text string, offset int) int {
	units := 0
	for i, r := range text {
		if units >= offset {
			return i
		}
		units += utf16.RuneLen(r)
	}
	return len(text)
}

func (li *lineIndex) rangeOf(start, end int) Range {
	return Range{Start: li.position(start), End: li.position(end)}
}

// lineRange is the whole of one line, without its newline.
func (li *lineIndex) lineRange(line int) Range {
	if line < 0 || line >= len(li.starts) {
		return Range{}
	}
	start := li.starts[line]
	end := len(li.text)
	if line+1 < len(li.starts) {
		end = li.starts[line+1] - 1
	}
	return li.rangeOf(start, end)
}

func utf16Len(s string) int {
	n := 0
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		s = s[size:]
		if r == utf8.RuneError && size == 1 {
			n++
			continue
		}
		n += utf16.RuneLen(r)
	}
	return n
}
