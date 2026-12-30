package lsp

import (
	"strings"
	"testing"
)

func previewOf(t *testing.T) previewResult {
	t.Helper()
	files := map[string]string{
		"Notes/Top.md": "# Top\n\nSee [[Beta#Second part|beta]] and [[Missing]] and ![[pic.png]].\n\n![[Inner]]\n\n![[Top]]\n\n```bn-query\nstatus:draft\n```\n",
		"Inner.md":     "Inner text with [[Beta]].\n\n![[Deep]]\n\n![[Inner]]\n",
		"Deep.md":      "Deep text.\n",
		"Beta.md":      "---\nstatus: draft\nnext: Ask [[Deep|Dee]]\n---\n\n# Beta\n\n## Second part\n\nMore.\n",
		"pic.png":      "png",
	}
	c := newTestClientWith(t, clientOptions{config: testConfig, files: files})
	var got previewResult
	if err := c.request("bn/preview", map[string]any{"uri": c.uri("Notes/Top.md")}, &got); err != nil {
		t.Fatalf("bn/preview: %v", err)
	}
	return got
}

func TestPreviewResolvesLinksFromThePreviewedNote(t *testing.T) {
	got := previewOf(t)
	want := map[string]previewLink{
		"[[Beta#Second part|beta]]": {Href: "../Beta.md#second-part", Title: "Beta", Kind: "note"},
		"[[Missing]]":               {Title: "Missing", Kind: "broken"},
		"[[pic.png]]":               {Href: "../pic.png", Title: "pic.png", Kind: "media"},
		"[[Beta]]":                  {Href: "../Beta.md", Title: "Beta", Kind: "note"}, // inside an embed
	}
	for raw, w := range want {
		if l := got.Links[raw]; l != w {
			t.Errorf("link %s = %+v, want %+v", raw, l, w)
		}
	}
	if len(got.Queries) != 1 || got.Queries[0].Total != 1 || got.Queries[0].Notes[0].Href != "../Beta.md" || got.Queries[0].Notes[0].Next != "Ask Dee" {
		t.Fatalf("queries = %+v", got.Queries)
	}
}

func TestPreviewExpandsEmbedsUnderTheBrowserLimits(t *testing.T) {
	got := previewOf(t)
	inner := got.Embeds["[[Inner]]"]
	if len(inner) != 1 || inner[0].Reason != "" {
		t.Fatalf("Inner embed = %+v", inner)
	}
	md := inner[0].Markdown
	if !strings.Contains(md, "<div class=\"bn-embed\">") || !strings.Contains(md, "Deep text.") {
		t.Fatalf("the nested embed should be expanded in place: %q", md)
	}
	if !strings.HasSuffix(strings.TrimSpace(md), "[[Inner]]") {
		t.Fatalf("Inner embedding itself is a cycle and shows as a link: %q", md)
	}
	if self := got.Embeds["[[Top]]"]; len(self) != 1 || !strings.Contains(self[0].Reason, "cycle") {
		t.Fatalf("a note embedding itself = %+v, want the cycle reason", self)
	}
}
