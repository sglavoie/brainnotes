package lsp

import (
	"fmt"
	"strings"
	"testing"
)

// The marker is the caret, including when the Markdown delimiter is ahead.
func proseAt(t *testing.T, c *testClient, marked string) completionList {
	t.Helper()
	before, after, ok := strings.Cut(marked, "¦")
	if !ok {
		t.Fatal("missing caret")
	}
	c.open("Writing.md", before+after)
	pos := newLineIndex(before).position(len(before))
	var list completionList
	if err := c.request("textDocument/completion", at(c.uri("Writing.md"), pos.Line, pos.Character), &list); err != nil {
		t.Fatal(err)
	}
	return list
}

func TestProseCompletionEdit(t *testing.T) {
	files := map[string]string{"Machine Learning.md": "A preview.", "Learning.md": "", "Café.md": "",
		"One Two Three Four Five.md": "", "Two Three Four Five.md": ""}
	c := newTestClientWith(t, clientOptions{files: files})
	for _, tc := range []struct{ before, typed, title, insert string }{
		{"😊 See ", "Mac", "Machine Learning", "[[Machine Learning]]"},
		{"😊 See ", "Machine Lea", "Machine Learning", "[[Machine Learning]]"},
		{"", "Machine Learning", "Machine Learning", "[[Machine Learning]]"},
		{"", "MACHINE LEARNING", "Machine Learning", "[[Machine Learning]]"},
		{"", "cAFE\u0301", "Café", "[[Café|cAFE\u0301]]"},
		{"", "Cafe\u0301", "Café", "[[Café|Cafe\u0301]]"},
		{"One ", "Two Three Four F", "Two Three Four Five", "[[Two Three Four Five]]"},
	} {
		list := proseAt(t, c, tc.before+tc.typed+"¦")
		if len(list.Items) != 1 || !list.IsIncomplete {
			t.Fatalf("%q: %+v", tc.typed, list)
		}
		item := list.Items[0]
		wantRange := Range{Position{Character: utf16Len(tc.before)}, Position{Character: utf16Len(tc.before + tc.typed)}}
		if item.TextEdit == nil || *item.TextEdit != (textEdit{Range: wantRange, NewText: tc.insert}) ||
			item.FilterText != tc.typed || item.Label != tc.title || item.SortText != "~"+foldTitle(tc.title) {
			t.Errorf("%q: item %+v, edit %+v", tc.typed, item, item.TextEdit)
		}
	}
}

func TestProseCompletionResolve(t *testing.T) {
	c := newTestClientWith(t, clientOptions{files: map[string]string{"Machine Learning.md": "A preview."}})
	item := proseAt(t, c, "Mac¦").Items[0]
	var resolved CompletionItem
	if err := c.request("completionItem/resolve", item, &resolved); err != nil || resolved.Documentation == nil || !strings.Contains(resolved.Documentation.Value, "A preview.") {
		t.Fatalf("resolve: %+v, %v", resolved, err)
	}
}

func TestProseCompletionExclusions(t *testing.T) {
	c := newTestClientWith(t, clientOptions{files: map[string]string{"Machine Learning.md": "", "Writing.md": "",
		"one/Shared.md": "", "two/Shared.md": ""}})
	for _, marked := range []string{
		"Ma¦", "Writ¦", "Shar¦", "Machine\nLea¦",
		"---\nstatus: Mach¦\n---\n", "[[Mach¦]]", "[[Other|Mach¦]]",
		"some `Mach¦`", "    Mach¦", "\tMach¦", "```go\nMach¦\n```", "~~~\nMach¦",
		"[Mach¦](url)", "![Mach¦](img)", "[label](Mach¦)", "[label](Mach¦",
		"https://example.org/Mach¦", "<!--\nMach¦ -->", "<!--\nMach¦", "`Mach¦",
	} {
		for _, item := range proseAt(t, c, marked).Items {
			if item.TextEdit != nil && strings.HasPrefix(item.TextEdit.NewText, "[[") {
				t.Errorf("unexpected prose item for %q: %+v", marked, item)
			}
		}
	}
	for _, marked := range []string{"`code` Mach¦", "<!-- comment --> Mach¦", "[label](url) Mach¦", "[[other]] Mach¦"} {
		if len(proseAt(t, c, marked).Items) != 1 {
			t.Errorf("missing item after closed markup in %q", marked)
		}
	}
}

func TestProseCompletionLimitAndSettings(t *testing.T) {
	files := map[string]string{}
	for i := 0; i < 24; i++ {
		files[fmt.Sprintf("Prefix %02d.md", i)] = ""
	}
	c := newTestClientWith(t, clientOptions{files: files, initializationOptions: map[string]any{"linkSuggestions": false}})
	if got := proseAt(t, c, "Pre¦"); len(got.Items) != 0 {
		t.Fatalf("initially disabled: %+v", got)
	}
	for _, enabled := range []bool{true, false, true} {
		c.notify("workspace/didChangeConfiguration", map[string]any{"settings": map[string]any{"brainnotes": map[string]any{"linkSuggestions": enabled}}})
		list := proseAt(t, c, "Pre¦")
		if enabled && len(list.Items) != 20 || !enabled && len(list.Items) != 0 {
			t.Fatalf("enabled=%v: %v", enabled, labels(list.Items))
		}
		if enabled && list.Items[19].Label != "Prefix 19" {
			t.Fatalf("unstable cap: %v", labels(list.Items))
		}
	}
}
