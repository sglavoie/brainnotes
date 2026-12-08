package lsp

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/sglavoie/brainnotes/internal/mentions"
)

type proseTitle struct {
	folded, title, path string
}

func (s *snapshot) proseIndex() []proseTitle {
	s.proseOnce.Do(func() {
		unique := make(map[string]proseTitle, len(s.notes))
		for _, note := range s.notes {
			title := note.Title()
			key := foldTitle(title)
			if _, seen := unique[key]; seen {
				unique[key] = proseTitle{}
			} else {
				unique[key] = proseTitle{key, title, note.Path}
			}
		}
		for _, entry := range unique {
			if entry.path != "" {
				s.proseTitles = append(s.proseTitles, entry)
			}
		}
		sort.Slice(s.proseTitles, func(i, j int) bool { return s.proseTitles[i].folded < s.proseTitles[j].folded })
	})
	return s.proseTitles
}

func (c *docContext) proseCompletions(end int) []CompletionItem {
	body := c.layout.bodyStart
	for _, offset := range mentions.ProseWordStarts(c.text[body:], end-body, 4) {
		start := body + offset
		typed := c.text[start:end]
		folded := foldTitle(typed)
		if utf8.RuneCountInString(folded) >= 3 {
			items := c.prosePrefixItems(folded, typed, c.li.rangeOf(start, end))
			if len(items) != 0 {
				return items
			}
		}
	}
	return []CompletionItem{}
}

func (c *docContext) prosePrefixItems(prefix, typed string, r Range) []CompletionItem {
	index := c.snap.proseIndex()
	first := sort.Search(len(index), func(i int) bool { return index[i].folded >= prefix })
	var items []CompletionItem
	for _, entry := range index[first:] {
		if !strings.HasPrefix(entry.folded, prefix) || len(items) == 20 {
			break
		}
		if entry.path == c.path {
			continue
		}
		target := entry.title
		if prefix == entry.folded && !strings.EqualFold(typed, target) {
			target += "|" + typed
		}
		items = append(items, CompletionItem{
			Label: entry.title, Detail: c.snap.relPath(entry.path), Kind: completionKindFile,
			FilterText: typed, SortText: "~" + entry.folded,
			TextEdit: &textEdit{Range: r, NewText: "[[" + target + "]]"},
			Data:     mustJSON(completionData{Path: entry.path}),
		})
	}
	return items
}
