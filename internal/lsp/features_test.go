package lsp

import (
	"reflect"
	"strings"
	"testing"
)

func doc(uri string) map[string]any {
	return map[string]any{"textDocument": map[string]any{"uri": uri}}
}

func TestDocumentLinksOpenTheNoteAndHeading(t *testing.T) {
	c := newTestClient(t, nil)
	c.openFromDisk("Alpha.md")
	var links []documentLink
	if err := c.request("textDocument/documentLink", doc(c.uri("Alpha.md")), &links); err != nil {
		t.Fatalf("documentLink: %v", err)
	}
	targets := map[string]bool{}
	for _, l := range links {
		targets[l.Target] = true
	}
	// Beta.md's "## Second part" is file line 9, so 1-based L10.
	if !targets[c.uri("Hub.md")] || !targets[c.uri("Beta.md")+"#L10"] || len(links) != 3 {
		t.Fatalf("links = %+v; want Hub, Beta#L10 and Beta#Nope (no heading, no fragment), not the broken link", links)
	}
}

func TestDocumentSymbolsNestHeadingsUnderFrontmatter(t *testing.T) {
	c := newTestClient(t, nil)
	c.openFromDisk("Beta.md")
	var syms []documentSymbol
	c.request("textDocument/documentSymbol", doc(c.uri("Beta.md")), &syms)
	if len(syms) != 2 || syms[0].Name != "Frontmatter" || len(syms[0].Children) != 2 {
		t.Fatalf("symbols = %+v, want Frontmatter (status, tags) then Beta", syms)
	}
	beta := syms[1]
	if beta.Name != "Beta" || len(beta.Children) != 1 || beta.Children[0].Name != "Second part" {
		t.Fatalf("Beta outline = %+v", beta)
	}
	if beta.Range.End.Line != 11 {
		t.Fatalf("Beta section should end on the last line, got %+v", beta.Range)
	}
}

func TestWorkspaceSymbolsRankTitlesThenHeadings(t *testing.T) {
	c := newTestClient(t, nil)
	var syms []symbolInformation
	c.request("workspace/symbol", map[string]any{"query": "beta"}, &syms)
	if len(syms) < 2 || syms[0].Name != "Beta" || syms[0].Kind != symbolKindFile {
		t.Fatalf("symbols = %+v, want the note Beta first", syms)
	}
	syms = nil
	c.request("workspace/symbol", map[string]any{"query": "second"}, &syms)
	if len(syms) != 1 || syms[0].Name != "Second part" || syms[0].ContainerName != "Beta" || syms[0].Location.Range.Start.Line != 9 {
		t.Fatalf("symbols = %+v, want the heading in Beta", syms)
	}
	syms = nil
	c.request("workspace/symbol", map[string]any{"query": "cafe"}, &syms)
	if len(syms) != 1 || syms[0].Name != "Café ☕" {
		t.Fatalf("a folded query should find an accented title, got %+v", syms)
	}
}

func TestFoldingRangesCoverFrontmatterSectionsAndFences(t *testing.T) {
	c := newTestClient(t, nil)
	c.openFromDisk("Hub.md")
	var ranges []foldingRange
	c.request("textDocument/foldingRange", doc(c.uri("Hub.md")), &ranges)
	// "# Hub" spans the note; the two query fences fold on their own.
	want := map[[2]int]bool{{0, 8}: true, {2, 4}: true, {6, 8}: true}
	if len(ranges) != len(want) {
		t.Fatalf("ranges = %+v", ranges)
	}
	for _, r := range ranges {
		if !want[[2]int{r.StartLine, r.EndLine}] {
			t.Fatalf("unexpected range %+v in %+v", r, ranges)
		}
	}
}

func TestDocumentHighlightsMarkLinksToTheSameNote(t *testing.T) {
	c := newTestClient(t, nil)
	alpha := c.openFromDisk("Alpha.md")
	line, char := positionOf(t, alpha, "[[Beta#Second part]]", 3)
	var hs []documentHighlight
	c.request("textDocument/documentHighlight", at(c.uri("Alpha.md"), line, char), &hs)
	if len(hs) != 2 {
		t.Fatalf("highlights = %+v, want both links to Beta", hs)
	}
}

func TestCodeLensesCountBacklinks(t *testing.T) {
	c := newTestClient(t, nil)
	c.openFromDisk("Beta.md")
	var lenses []codeLens
	c.request("textDocument/codeLens", doc(c.uri("Beta.md")), &lenses)
	if len(lenses) == 0 || lenses[0].Command.Title != "2 backlinks" || lenses[0].Command.Command != clientShowBacklinks {
		t.Fatalf("lenses = %+v", lenses)
	}
}

func TestInlayHintsShowSpellingAndQueryCounts(t *testing.T) {
	c := newTestClient(t, nil)
	c.open("Note.md", "See [[beta]].\n\n```bn-query\nstatus:draft\n```\n")
	var hints []inlayHint
	c.request("textDocument/inlayHint", map[string]any{
		"textDocument": map[string]any{"uri": c.uri("Note.md")},
		"range":        map[string]any{"start": Position{}, "end": Position{Line: 10}},
	}, &hints)
	labels := map[string]bool{}
	for _, h := range hints {
		labels[h.Label] = true
	}
	if !labels["→ Beta.md"] || !labels["1 match"] {
		t.Fatalf("hints = %+v", hints)
	}
}

func TestCallHierarchyWalksBacklinksAndLinks(t *testing.T) {
	c := newTestClient(t, nil)
	c.openFromDisk("Beta.md")
	var items []callHierarchyItem
	c.request("textDocument/prepareCallHierarchy", at(c.uri("Beta.md"), 6, 0), &items)
	if len(items) != 1 || items[0].Name != "Beta" {
		t.Fatalf("prepare = %+v", items)
	}
	var incoming []callHierarchyIncomingCall
	c.request("callHierarchy/incomingCalls", map[string]any{"item": items[0]}, &incoming)
	if len(incoming) != 1 || incoming[0].From.Name != "Alpha" || len(incoming[0].FromRanges) != 2 {
		t.Fatalf("incoming = %+v", incoming)
	}
	items = nil
	c.openFromDisk("Alpha.md")
	c.request("textDocument/prepareCallHierarchy", at(c.uri("Alpha.md"), 6, 0), &items)
	var outgoing []callHierarchyOutgoingCall
	c.request("callHierarchy/outgoingCalls", map[string]any{"item": items[0]}, &outgoing)
	if len(outgoing) != 2 {
		t.Fatalf("outgoing = %+v, want Hub and Beta", outgoing)
	}
}

func TestEmbedDiagnosticsAndHover(t *testing.T) {
	files := testFiles()
	files["Loop A.md"] = "A body.\n\n![[Loop B]]\n"
	files["Loop B.md"] = "B body.\n\n![[Loop A]]\n"
	c := newTestClientWith(t, clientOptions{config: testConfig, files: files})
	c.open("Host.md", "![[Loop A]]\n\n![[Beta#Second part]]\n\nInline ![[Beta]] stays a link.\n")
	ds := c.diagnostics("Host.md")
	embed := findDiagnostic(t, ds, codeEmbed)
	if !strings.Contains(embed.Message, "cycle") || diagnosticCodes(ds)[codeEmbed] != 1 {
		t.Fatalf("embed diagnostics = %+v, want one cycle through Loop A", ds)
	}
	var h hover
	c.request("textDocument/hover", at(c.uri("Host.md"), 2, 5), &h)
	if !strings.Contains(h.Contents.Value, "**Embedded:** Beta › Second part") || !strings.Contains(h.Contents.Value, "More.") {
		t.Fatalf("embed hover = %q", h.Contents.Value)
	}
}

func TestTitleAndSpellingDiagnostics(t *testing.T) {
	files := testFiles()
	files["Folder/Beta.md"] = "Another beta.\n"
	files["Alphx.md"] = "Close to Alpha.\n"
	c := newTestClientWith(t, clientOptions{config: testConfig, files: files})
	c.openFromDisk("Beta.md")
	if d := findDiagnostic(t, c.diagnostics("Beta.md"), codeDuplicateTitle); !strings.Contains(d.Message, "Folder/Beta.md") {
		t.Fatalf("duplicate = %+v", d)
	}
	c.openFromDisk("Alpha.md")
	if d := findDiagnostic(t, c.diagnostics("Alpha.md"), codeSimilarTitle); !strings.Contains(d.Message, "Alphx.md") {
		t.Fatalf("similar = %+v", d)
	}
	c.open("Note.md", "See [[hub]].\n")
	d := findDiagnostic(t, c.diagnostics("Note.md"), codeLinkSpelling)
	var actions []codeAction
	c.request("textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": c.uri("Note.md")}, "range": d.Range,
		"context": map[string]any{"diagnostics": []Diagnostic{d}, "only": []string{"quickfix"}},
	}, &actions)
	if len(actions) != 1 || actions[0].Title != "Spell the title exactly: [[Hub]]" {
		t.Fatalf("actions = %+v", actions)
	}
}

func TestDailyNoteSeriesAreNotSimilarTitles(t *testing.T) {
	files := testFiles()
	files["2026-12-05.md"] = "x\n"
	files["2026-12-06.md"] = "y\n"
	c := newTestClientWith(t, clientOptions{config: testConfig, files: files})
	c.openFromDisk("2026-12-05.md")
	if codes := diagnosticCodes(c.diagnostics("2026-12-05.md")); codes[codeSimilarTitle] != 0 {
		t.Fatalf("a dated series should stay quiet, got %v", codes)
	}
}

func TestCompletionOffersTitlesBrokenLinksAlreadyName(t *testing.T) {
	c := newTestClient(t, nil)
	c.open("Note.md", "[[Mis")
	var list completionList
	c.request("textDocument/completion", at(c.uri("Note.md"), 0, 5), &list)
	item, ok := findItem(list.Items, "Missing Note")
	if !ok || !strings.HasPrefix(item.Detail, "no note yet · 1 link") {
		t.Fatalf("items = %+v", list.Items)
	}
}

func TestAllowedValuesRankByUse(t *testing.T) {
	files := testFiles()
	files["Gamma.md"] = "---\nstatus: done\n---\n"
	files["Delta.md"] = "---\nstatus: done\n---\n"
	c := newTestClientWith(t, clientOptions{config: testConfig, files: files})
	c.open("Note.md", "---\nstatus: \n---\n")
	var list completionList
	c.request("textDocument/completion", at(c.uri("Note.md"), 1, 8), &list)
	if len(list.Items) != 2 || list.Items[0].Label != "done" {
		t.Fatalf("items = %+v, want done (used three times) before draft", list.Items)
	}
}

func TestBriefIsChosenInTheEditor(t *testing.T) {
	c := newTestClient(t, nil)
	b, redisc := briefNow(t, c, "rediscover")
	if len(b.Cards) == 0 || b.Message != "" {
		t.Fatalf("brief = %+v, want today's Brief chosen in the editor", b)
	}
	// The card opens on the file line its excerpt quotes, past the frontmatter.
	lines := strings.Split(c.vault.Read(t, redisc.Source.RelPath), "\n")
	if at := redisc.Open.Range.Start.Line; !strings.Contains(lines[at], strings.Fields(redisc.Excerpt)[0]) {
		t.Fatalf("Rediscover %s opens at line %d (%q), want the line its excerpt %q starts on",
			redisc.Source.RelPath, at, lines[at], redisc.Excerpt)
	}
	if again, _ := briefNow(t, c, "rediscover"); !reflect.DeepEqual(again.Cards, b.Cards) {
		t.Fatalf("a second bn/brief chose again:\n%+v\n%+v", b.Cards, again.Cards)
	}
}

func TestBnRequestsForSideViews(t *testing.T) {
	c := newTestClient(t, nil)
	var related relatedResult
	if err := c.request("bn/related", doc(c.uri("Alpha.md")), &related); err != nil {
		t.Fatalf("related: %v", err)
	}
	if related.Source != "Alpha.md" {
		t.Fatalf("related = %+v", related)
	}
	var unfiled unfiledResult
	c.request("bn/unfiled", nil, &unfiled)
	if unfiled.Active || !strings.Contains(unfiled.Message, "[home]") {
		t.Fatalf("unfiled without Home = %+v", unfiled)
	}
	var templates struct {
		Templates []string `json:"templates"`
	}
	c.request("bn/templates", nil, &templates)
	if templates.Templates == nil {
		t.Fatalf("templates should be an empty list, got nil")
	}
}

func TestOrphanDiagnosticWithoutHome(t *testing.T) {
	files := testFiles()
	files["Lonely.md"] = "Nobody links here.\n"
	c := newTestClientWith(t, clientOptions{config: testConfig, files: files})
	c.openFromDisk("Lonely.md")
	findDiagnostic(t, c.diagnostics("Lonely.md"), codeOrphan)
	c.openFromDisk("Beta.md")
	if codes := diagnosticCodes(c.diagnostics("Beta.md")); codes[codeOrphan] != 0 {
		t.Fatalf("a linked note is not an orphan: %v", codes)
	}
}

func TestConfigCompletesTemplateNamesAsRoutes(t *testing.T) {
	files := testFiles()
	files["Templates/book.md"] = "# {{.Title}}\n"
	files["Templates/idea.md"] = "# {{.Title}}\n"
	files["Templates/Person Template.md"] = "# {{.Title}}\n"
	cfg := testConfig + "\n[new.routes]\nbook = \"Books\"\n"
	c := newTestClientWith(t, clientOptions{config: cfg, files: files})
	text := cfg + "id"
	c.open("brainnotes.toml", text)
	line, char := positionOf(t, text, "id", 2)
	var list completionList
	c.request("textDocument/completion", at(c.uri("brainnotes.toml"), line, char), &list)
	labels := map[string]string{}
	for _, it := range list.Items {
		labels[it.Label] = it.TextEdit.NewText
	}
	if len(labels) != 2 || labels["idea"] != `idea = "` || labels["Person Template"] != `"Person Template" = "` {
		t.Fatalf("items = %+v, want the two unrouted templates", labels)
	}
	line, char = positionOf(t, text, "status]", 0)
	list = completionList{}
	c.request("textDocument/completion", at(c.uri("brainnotes.toml"), line, char), &list)
	if len(list.Items) != 0 {
		t.Fatalf("outside [new.routes] nothing is offered, got %+v", list.Items)
	}
	if ds := c.diagnostics("brainnotes.toml"); len(ds) != 0 {
		t.Fatalf("the config gets no note diagnostics, got %+v", ds)
	}
}
