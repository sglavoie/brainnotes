package lsp

// codeFence is one fenced code block of any language.
type codeFence struct {
	start, end int
}

// codeFences finds every fenced block in a note body by the same CommonMark
// rules queryFences uses. An unclosed fence runs to the end of the note.
func codeFences(text string, bodyStart int) []codeFence {
	var out []codeFence
	open := -1
	marker := ""
	forEachLine(text, bodyStart, len(text), func(lineStart int, line string) {
		if open >= 0 {
			if closesFence(line, marker) {
				out = append(out, codeFence{start: open, end: lineStart + len(line)})
				open, marker = -1, ""
			}
			return
		}
		if m := fenceOpen.FindStringSubmatch(line); m != nil {
			open, marker = lineStart, m[1]
		}
	})
	if open >= 0 {
		out = append(out, codeFence{start: open, end: len(text)})
	}
	return out
}
