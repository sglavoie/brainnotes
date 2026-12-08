package lsp

import (
	"context"
	"os"
	"sort"
	"strings"
)

// propertyToken is a frontmatter key or one scalar value under the caret.
// F2 on a key runs `bn rename-key`, on a value `bn replace`, both across the
// vault: the same commands, journaled as one entry each.
type propertyToken struct {
	key   string
	value string // empty for the key itself
	start int    // byte span of the token, quotes excluded
	end   int
}

func (t propertyToken) isKey() bool { return t.value == "" }

// propertyAt finds the key or value token at offset, outside any link. It
// understands `key: value`, `key: [a, b]` and `- value` items under a key;
// nested maps and block scalars are left alone.
func (c *docContext) propertyAt(offset int) (propertyToken, bool) {
	if c.front == nil || !c.inFrontmatter(offset) {
		return propertyToken{}, false
	}
	if _, onLink := linkAt(c.links(), offset); onLink {
		return propertyToken{}, false
	}
	key, lineStart, line := "", -1, ""
	forEachLine(c.text, c.layout.frontStart, c.layout.frontEnd, func(start int, text string) {
		if lineStart >= 0 {
			return
		}
		if m := frontKeyLine.FindStringSubmatch(text); m != nil {
			key = strings.TrimSpace(m[1])
		}
		if offset >= start && offset <= start+len(text) {
			lineStart, line = start, text
		}
	})
	if lineStart < 0 || key == "" {
		return propertyToken{}, false
	}
	return tokenOnLine(line, lineStart, key, offset)
}

// tokenOnLine reads the token at offset on one frontmatter line belonging
// to key: the key line itself, or a `- value` list item under it.
func tokenOnLine(line string, lineStart int, key string, offset int) (propertyToken, bool) {
	if m := frontKeyLine.FindStringSubmatchIndex(line); m != nil {
		return tokenOnKeyLine(line, lineStart, m, key, offset)
	}
	rest, isItem := strings.CutPrefix(strings.TrimLeft(line, " \t"), "- ")
	if !isItem {
		return propertyToken{}, false
	}
	return scalarToken(key, rest, lineStart+len(line)-len(rest), offset)
}

// tokenOnKeyLine returns the key when offset is on it, otherwise the scalar
// or inline-list element after the colon.
func tokenOnKeyLine(line string, lineStart int, m []int, key string, offset int) (propertyToken, bool) {
	if offset <= lineStart+m[3] {
		return propertyToken{key: key, start: lineStart + m[2], end: lineStart + m[2] + len(key)}, true
	}
	value := line[m[1]:]
	start := lineStart + m[1]
	trimmed := strings.TrimSpace(value)
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		open := start + strings.Index(value, "[") + 1
		inner := trimmed[1 : len(trimmed)-1]
		pos := open
		for _, part := range strings.Split(inner, ",") {
			if offset >= pos && offset <= pos+len(part) {
				return scalarToken(key, part, pos, offset)
			}
			pos += len(part) + 1
		}
		return propertyToken{}, false
	}
	return scalarToken(key, value, start, offset)
}

// scalarToken trims spaces and one pair of quotes from text (which starts at
// byte start) and returns it as a value token when offset lies on it.
func scalarToken(key, text string, start, offset int) (propertyToken, bool) {
	lead := len(text) - len(strings.TrimLeft(text, " \t"))
	text = strings.TrimSpace(text)
	start += lead
	if len(text) >= 2 && (text[0] == '"' || text[0] == '\'') && text[len(text)-1] == text[0] {
		text, start = text[1:len(text)-1], start+1
	}
	if text == "" || strings.ContainsAny(text[:1], "{[|>&*!") || offset < start || offset > start+len(text) {
		return propertyToken{}, false
	}
	return propertyToken{key: key, value: text, start: start, end: start + len(text)}, true
}

// renameProperty runs `bn rename-key` or `bn replace` for a token. Both scan
// the whole vault, so every open note must be saved first.
func (s *Server) renameProperty(ctx context.Context, t propertyToken, newName string) error {
	newName = strings.TrimSpace(newName)
	if newName == "" {
		return errorf(codeInvalidParams, "the new name is empty")
	}
	if dirty := s.unsavedNotes(); len(dirty) > 0 {
		return unsavedError(dirty, "save these notes first, since the rename rewrites notes across the vault on disk: %s", titles(dirty))
	}
	if t.isKey() {
		return s.runBn(ctx, "rename-key", t.key, newName)
	}
	return s.runBn(ctx, "replace", t.key, t.value, newName)
}

// unsavedNotes lists the open notes whose text differs from the disk.
func (s *Server) unsavedNotes() []*document {
	var out []*document
	for _, doc := range s.docs.all() {
		if !isNotePath(doc.path) {
			continue
		}
		if onDisk, err := os.ReadFile(doc.path); err != nil || string(onDisk) != doc.text {
			out = append(out, doc)
		}
	}
	sortDocs(out)
	return out
}

func sortDocs(docs []*document) {
	sort.Slice(docs, func(i, j int) bool { return noteTitle(docs[i].path) < noteTitle(docs[j].path) })
}

func (t propertyToken) placeholder() string {
	if t.isKey() {
		return t.key
	}
	return t.value
}
