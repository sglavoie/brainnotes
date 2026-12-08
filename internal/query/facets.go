package query

import (
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/sglavoie/brainnotes/internal/wikilink"
)

type Facets struct {
	Tags       []FacetOption      `json:"tags"`
	Categories []FacetOption      `json:"categories"`
	Status     []FacetOption      `json:"status"`
	Types      []FacetOption      `json:"types"`
	Folders    []FacetOption      `json:"folders"`
	Properties []FacetOption      `json:"properties"`
	Issues     []FacetIssueOption `json:"issues"`
}

type FacetOption struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

type FacetIssueOption struct {
	Param string `json:"param"`
	Value string `json:"value"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

type facetCounter struct {
	entries         map[string]*FacetOption
	caseInsensitive bool
}

func newFacetCounter(caseInsensitive bool) facetCounter {
	return facetCounter{
		entries:         make(map[string]*FacetOption),
		caseInsensitive: caseInsensitive,
	}
}

func (c facetCounter) addValuesForNote(values []string) {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}

		key := value
		if c.caseInsensitive {
			key = strings.ToLower(value)
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}

		entry := c.entries[key]
		if entry == nil {
			c.entries[key] = &FacetOption{Value: value, Count: 1}
			continue
		}
		entry.Count++
		if FacetDisplayLess(value, entry.Value) {
			entry.Value = value
		}
	}
}

func (c facetCounter) options() []FacetOption {
	options := make([]FacetOption, 0, len(c.entries))
	for _, entry := range c.entries {
		options = append(options, *entry)
	}
	sortFacetOptions(options)
	return options
}

// CountFacets counts each selected note once per value. Link issues use the full vault graph.
func CountFacets(root string, notes []*vault.Note, graph *Graph) (Facets, error) {
	if graph == nil {
		return Facets{}, errors.New("nil graph")
	}
	if strings.TrimSpace(root) == "" {
		return Facets{}, errors.New("empty vault root")
	}

	tags := newFacetCounter(true)
	categories := newFacetCounter(true)
	status := newFacetCounter(true)
	types := newFacetCounter(true)
	folders := newFacetCounter(false)
	properties := newFacetCounter(false)

	orphan := Orphan(graph)
	deadEnd := DeadEnd(graph)
	var orphanCount, brokenCount, deadEndCount int

	for _, note := range notes {
		if graph.KeyForNote(note) == "" {
			continue
		}

		folder, err := note.Folder(root)
		if err != nil {
			return Facets{}, fmt.Errorf("folder for %q: %w", note.Path, err)
		}
		folders.addValuesForNote(folderFacetValues(folder))

		if orphan(note) {
			orphanCount++
		}
		if len(UnresolvedLinks(note, graph)) > 0 {
			brokenCount++
		}
		if deadEnd(note) {
			deadEndCount++
		}

		fm, err := note.Front()
		if err != nil {
			continue
		}
		properties.addValuesForNote(fm.Keys())

		rawTags, _ := fm.Get("tags")
		tags.addValuesForNote(normalizeLinkedFacetValues(flattenFacetValues(rawTags)))
		rawCategories, _ := fm.Get("categories")
		categories.addValuesForNote(linkedFacetValues(rawCategories))
		rawStatus, _ := fm.Get("status")
		status.addValuesForNote(flattenFacetValues(rawStatus))
		rawType, _ := fm.Get("type")
		rawKind, _ := fm.Get("kind")
		types.addValuesForNote(append(flattenFacetValues(rawType), flattenFacetValues(rawKind)...))
	}

	issues := []FacetIssueOption{
		{Param: "broken", Value: "1", Label: "Broken links", Count: brokenCount},
		{Param: "dead_end", Value: "1", Label: "Dead ends", Count: deadEndCount},
		{Param: "orphan", Value: "1", Label: "Orphans", Count: orphanCount},
	}
	sortIssueOptions(issues)

	return Facets{
		Tags:       tags.options(),
		Categories: categories.options(),
		Status:     status.options(),
		Types:      types.options(),
		Folders:    folders.options(),
		Properties: properties.options(),
		Issues:     issues,
	}, nil
}

func flattenFacetValues(value any) []string {
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch vv := v.(type) {
		case nil:
			return
		case string:
			out = append(out, vv)
		case []any:
			for _, item := range vv {
				walk(item)
			}
		case []string:
			out = append(out, vv...)
		case map[string]any:
			return
		default:
			out = append(out, stringifyTag(vv))
		}
	}
	walk(value)
	return out
}

func linkedFacetValues(value any) []string {
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch vv := v.(type) {
		case string:
			if value := normalizeLinkedFacetValue(vv); value != "" {
				out = append(out, value)
			}
		case []any:
			for _, item := range vv {
				walk(item)
			}
		case []string:
			for _, item := range vv {
				walk(item)
			}
		}
	}
	walk(value)
	return out
}

func normalizeLinkedFacetValue(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}

	links := wikilink.Parse(value)
	if len(links) == 1 && links[0].Start == 0 && links[0].End == len(value) {
		return stripMarkdownExt(strings.TrimSpace(links[0].Title()))
	}
	return value
}

func normalizeLinkedFacetValues(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if normalized := normalizeLinkedFacetValue(value); normalized != "" {
			out = append(out, normalized)
		}
	}
	return out
}

func folderFacetValues(folder string) []string {
	folder = normalizeFolderFacetValue(folder)
	if folder == "" {
		return nil
	}

	parts := strings.Split(folder, "/")
	values := make([]string, 0, len(parts))
	for i := range parts {
		values = append(values, strings.Join(parts[:i+1], "/"))
	}
	return values
}

func normalizeFolderFacetValue(folder string) string {
	folder = strings.TrimSpace(strings.ReplaceAll(folder, "\\", "/"))
	folder = strings.Trim(folder, "/")
	folder = path.Clean(folder)
	if folder == "." || folder == ".." || strings.HasPrefix(folder, "../") {
		return ""
	}
	return folder
}

func stripMarkdownExt(value string) string {
	ext := path.Ext(value)
	if !strings.EqualFold(ext, ".md") {
		return value
	}
	return strings.TrimSuffix(value, ext)
}

func sortFacetOptions(options []FacetOption) {
	sort.Slice(options, func(i, j int) bool {
		if options[i].Count != options[j].Count {
			return options[i].Count > options[j].Count
		}
		return FacetDisplayLess(options[i].Value, options[j].Value)
	})
}

func sortIssueOptions(options []FacetIssueOption) {
	sort.Slice(options, func(i, j int) bool {
		if options[i].Count != options[j].Count {
			return options[i].Count > options[j].Count
		}
		return FacetDisplayLess(options[i].Label, options[j].Label)
	})
}

// FacetDisplayLess orders display values case-insensitively with a stable spelling tie-break.
func FacetDisplayLess(left, right string) bool {
	leftFolded := strings.ToLower(left)
	rightFolded := strings.ToLower(right)
	if leftFolded != rightFolded {
		return leftFolded < rightFolded
	}
	return left < right
}
