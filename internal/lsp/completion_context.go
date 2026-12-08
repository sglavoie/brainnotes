package lsp

import (
	"strings"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/queryblock"
	"github.com/sglavoie/brainnotes/internal/queryexpr"
)

// queryCompletions completes one line of a `bn-query` block. An expression may
// span lines, but each line is a whole run of terms, so the caret's line alone
// is enough for queryexpr.CompletionAt to see what the caret commits to.
func (c *docContext) queryCompletions(offset int) []CompletionItem {
	lineStart := strings.LastIndexByte(c.text[:offset], '\n') + 1
	lineEnd := len(c.text)
	if nl := strings.IndexByte(c.text[offset:], '\n'); nl >= 0 {
		lineEnd = offset + nl
	}
	line := c.text[lineStart:lineEnd]
	if key, value, ok := queryblock.Option(strings.TrimSpace(line[:offset-lineStart])); ok {
		if key != "view" {
			return nil
		}
		start := offset - len(value)
		return items(c.snap.savedViewCandidates(), c.li.rangeOf(start, offset), func(cd candidate) string { return cd.value })
	}
	comp := queryexpr.CompletionAt(line, offset-lineStart)
	r := c.li.rangeOf(lineStart+comp.Span.Start, lineStart+comp.Span.End)
	return items(c.snap.queryCandidates(comp), r, func(cd candidate) string { return queryInsert(cd, comp) })
}

func (s *snapshot) queryCandidates(comp queryexpr.Completion) []candidate {
	if comp.Kind == queryexpr.CompleteField {
		return s.fieldCandidates()
	}
	return s.queryValueCandidates(comp)
}

// queryInsert spells a value the way the browser's query bar inserts it.
func queryInsert(cd candidate, comp queryexpr.Completion) string {
	if comp.Kind == queryexpr.CompleteField {
		return cd.value + ":"
	}
	if cd.wikilink || comp.Wikilink {
		return queryexpr.Atom{Text: cd.value, Wikilink: true}.String()
	}
	if comp.Quoted {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(cd.value) + `"`
	}
	return queryexpr.Atom{Text: cd.value}.String()
}

// frontmatterCompletions offers property names at the start of a top-level
// line, and the property's values after its colon or on its list items.
func (c *docContext) frontmatterCompletions(offset int) []CompletionItem {
	lineStart := strings.LastIndexByte(c.text[:offset], '\n') + 1
	before := c.text[lineStart:offset]
	if !strings.ContainsAny(before, ":") && !strings.HasPrefix(before, " ") && !strings.HasPrefix(before, "-") {
		return c.propertyNameItems(lineStart, offset)
	}
	key := c.keyAbove(lineStart, before)
	if key == "" {
		return nil
	}
	start := lineStart + valueStart(before)
	return c.propertyValueItems(key, c.li.rangeOf(start, offset))
}

// propertyNameItems lists the declared properties the note does not have yet.
func (c *docContext) propertyNameItems(lineStart, offset int) []CompletionItem {
	present := frontKeyLines(c.text)
	var cands []candidate
	for _, name := range c.snap.cfg.Frontmatter.PropertyNames() {
		if _, ok := present[name]; ok {
			continue
		}
		cands = append(cands, candidate{value: name, kind: completionKindField, detail: c.snap.definitionSummary(name)})
	}
	return items(cands, c.li.rangeOf(lineStart, offset), func(cd candidate) string { return cd.value + ": " })
}

// propertyValueItems offers a declared property's allowed values, note titles
// for a wikilink property, and otherwise the values other notes use.
func (c *docContext) propertyValueItems(key string, r Range) []CompletionItem {
	def, declared := c.snap.cfg.Frontmatter.Definition(key)
	plain := func(cd candidate) string { return cd.value }
	switch {
	case declared && (len(def.Allowed) > 0 || def.ScalarKind() == config.KindBool):
		return items(c.snap.allowedCandidates(key, def), r, plain)
	case declared && def.IsWikilink():
		// Quoted, because a bare [[Note]] is a nested YAML list.
		return items(c.snap.wikilinkValueCandidates(key), r, func(cd candidate) string { return `"[[` + cd.value + `]]"` })
	}
	return items(c.snap.propertyValueCandidates(key), r, plain)
}

// keyAbove finds the top-level key a frontmatter line belongs to: the line's
// own key, or the nearest key line above an indented or list line.
func (c *docContext) keyAbove(lineStart int, before string) string {
	if m := frontKeyLine.FindStringSubmatch(before); m != nil {
		return strings.TrimSpace(m[1])
	}
	key := ""
	forEachLine(c.text, c.layout.frontStart, lineStart, func(_ int, line string) {
		if m := frontKeyLine.FindStringSubmatch(line); m != nil {
			key = strings.TrimSpace(m[1])
		}
	})
	return key
}

// valueStart is where the value being typed starts within the line: after the
// key's colon, a list dash, or the last comma or bracket of a flow list, with
// spaces skipped. An opening quote stays in the range, so a quoted insert
// replaces it rather than doubling it.
func valueStart(before string) int {
	i := strings.LastIndexAny(before, ":,[") + 1
	if j := strings.LastIndex(before, "- "); j >= 0 && j+1 > i && strings.TrimSpace(before[:j]) == "" {
		i = j + 1
	}
	for i < len(before) && before[i] == ' ' {
		i++
	}
	return i
}
