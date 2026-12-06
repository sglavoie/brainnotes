package lsp

import (
	"fmt"
	"sort"
	"strings"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/queryexpr"
)

// maxCandidates bounds one completion list. The editor filters what it
// receives, so this only caps the payload for a large vault.
const maxCandidates = 500

// candidate is one suggestion before it becomes a completion item.
type candidate struct {
	value    string
	kind     int
	detail   string
	count    int
	wikilink bool
}

// facetProperties are the frontmatter keys behind each facet field, as the
// browser's facet counters read them.
var facetProperties = map[string][]string{
	"tag":      {"tags"},
	"category": {"categories"},
	"status":   {"status"},
	"type":     {"type", "kind"},
}

var booleanFields = map[string]bool{
	"pinned": true, "orphan": true, "dead-end": true, "broken-links": true, "filed": true, "hub": true,
}

var noteTargetFields = map[string]bool{
	"links-to": true, "linked-from": true, "near": true, "path-to": true,
}

// fieldCandidates is the whole query vocabulary: the reserved fields plus every
// declared property, which is exactly the set a bare name resolves against.
func (s *snapshot) fieldCandidates() []candidate {
	var out []candidate
	for _, f := range queryexpr.Fields() {
		out = append(out, candidate{value: f.Name, kind: completionKindKeyword, detail: f.Hint})
	}
	for _, name := range s.cfg.Frontmatter.PropertyNames() {
		if queryexpr.IsReservedField(name) {
			continue // a reserved name wins; prop:<name> reaches the property
		}
		out = append(out, candidate{value: name, kind: completionKindField, detail: s.definitionSummary(name)})
	}
	return out
}

// queryValueCandidates is what may follow a field's operator.
func (s *snapshot) queryValueCandidates(c queryexpr.Completion) []candidate {
	if keys, ok := facetProperties[c.Field]; ok {
		return s.facetCandidates(keys...)
	}
	if cands, ok := s.reservedValueCandidates(c); ok {
		return cands
	}
	if _, ok := s.cfg.Frontmatter.Definition(c.Field); ok {
		return s.propertyValueCandidates(c.Field)
	}
	return nil
}

// reservedValueCandidates answers the reserved fields whose values are not a
// facet's, reporting false for a field it does not handle.
func (s *snapshot) reservedValueCandidates(c queryexpr.Completion) ([]candidate, bool) {
	switch {
	case c.Field == "folder":
		return s.folderCandidates(), true
	case c.Field == "has" || c.Field == "missing" || (c.Field == "prop" && c.Arg == ""):
		return s.propertyNameCandidates(), true
	case c.Field == "prop":
		return s.propertyValueCandidates(c.Arg), true
	case booleanFields[c.Field]:
		return booleanCandidates(), true
	case noteTargetFields[c.Field] && c.Arg == "":
		return s.titleCandidates(), true
	}
	return nil, false
}

func booleanCandidates() []candidate {
	return []candidate{{value: "true", kind: completionKindValue}, {value: "false", kind: completionKindValue}}
}

func (s *snapshot) definitionSummary(name string) string {
	if def, ok := s.cfg.Frontmatter.Definition(name); ok {
		return def.Summary()
	}
	return ""
}

func (s *snapshot) propertyNameCandidates() []candidate {
	var out []candidate
	for _, prop := range s.properties().Properties {
		if prop == nil {
			continue
		}
		out = append(out, candidate{value: prop.Name, kind: completionKindField, detail: s.definitionSummary(prop.Name), count: prop.NoteCount})
	}
	return out
}

// propertyValueCandidates lists the values notes already give a property,
// list elements one by one.
func (s *snapshot) propertyValueCandidates(name string) []candidate {
	prop, ok := s.properties().Property(name)
	if !ok {
		return nil
	}
	var out []candidate
	for _, value := range prop.Values {
		for _, logical := range value.Value.Logical() {
			if text := strings.TrimSpace(logical.Text); text != "" {
				out = append(out, candidate{value: text, kind: completionKindValue, count: value.Notes})
			}
		}
	}
	return dedupeCandidates(out)
}

// facetCandidates lists a facet's values with any [[ ]] removed, the way the
// facet counters show a linked category.
func (s *snapshot) facetCandidates(keys ...string) []candidate {
	var out []candidate
	for _, key := range keys {
		for _, c := range s.propertyValueCandidates(key) {
			c.value = strings.TrimSuffix(strings.TrimPrefix(c.value, "[["), "]]")
			out = append(out, c)
		}
	}
	return dedupeCandidates(out)
}

func (s *snapshot) folderCandidates() []candidate {
	counts := make(map[string]int)
	for _, n := range s.notes {
		rel := s.relPath(n.Path)
		for dir := parentDir(rel); dir != ""; dir = parentDir(dir) {
			counts[dir]++
		}
	}
	out := make([]candidate, 0, len(counts))
	for dir, n := range counts {
		out = append(out, candidate{value: dir, kind: completionKindFile, count: n})
	}
	return out
}

func parentDir(rel string) string {
	i := strings.LastIndexByte(rel, '/')
	if i < 0 {
		return ""
	}
	return rel[:i]
}

func (s *snapshot) titleCandidates() []candidate {
	out := make([]candidate, 0, len(s.graph.OriginalTitles))
	for _, title := range s.graph.OriginalTitles {
		if title = strings.TrimSpace(title); title != "" {
			out = append(out, candidate{value: title, kind: completionKindFile, wikilink: true})
		}
	}
	return dedupeCandidates(out)
}

func (s *snapshot) savedViewCandidates() []candidate {
	out := make([]candidate, 0, len(s.cfg.Views))
	for _, v := range s.cfg.Views {
		out = append(out, candidate{value: v.Name, kind: completionKindValue, detail: v.Query})
	}
	return out
}

// allowedCandidates lists a declared property's allowed values, or true and
// false for a boolean.
func allowedCandidates(def config.PropertyDefinition) []candidate {
	if def.ScalarKind() == config.KindBool {
		return booleanCandidates()
	}
	out := make([]candidate, 0, len(def.Allowed))
	for _, v := range def.Allowed {
		out = append(out, candidate{value: v, kind: completionKindValue, detail: "allowed value"})
	}
	return out
}

// dedupeCandidates collapses values that differ only by case, summing counts.
func dedupeCandidates(in []candidate) []candidate {
	seen := make(map[string]int, len(in))
	out := make([]candidate, 0, len(in))
	for _, c := range in {
		key := strings.ToLower(c.value)
		if i, ok := seen[key]; ok {
			out[i].count += c.count
			continue
		}
		seen[key] = len(out)
		out = append(out, c)
	}
	return out
}

// items turns candidates into completion items replacing r, the most used
// first. insert spells each candidate's replacement text.
func items(cands []candidate, r Range, insert func(candidate) string) []CompletionItem {
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].count != cands[j].count {
			return cands[i].count > cands[j].count
		}
		return strings.ToLower(cands[i].value) < strings.ToLower(cands[j].value)
	})
	if len(cands) > maxCandidates {
		cands = cands[:maxCandidates]
	}
	out := make([]CompletionItem, 0, len(cands))
	for i, c := range cands {
		detail := c.detail
		if c.count > 0 {
			detail = strings.TrimSpace(fmt.Sprintf("%s (%d)", detail, c.count))
		}
		text := insert(c)
		out = append(out, CompletionItem{
			Label: c.value, Kind: c.kind, Detail: detail, SortText: fmt.Sprintf("%05d", i),
			FilterText: text, TextEdit: &textEdit{Range: r, NewText: text},
		})
	}
	return out
}
