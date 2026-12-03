package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeEmbedTestNotes(t *testing.T, notes map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range notes {
		path := filepath.Join(root, name+".md")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		content := "---\ntitle: " + filepath.Base(name) + "\n---\n" + body
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return root
}

func renderEmbedTest(t *testing.T, root, hostKey, source string) string {
	t.Helper()
	renderer := newTestMarkdownRenderer(t, root)
	snapshot, err := renderer.state.currentSnapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	out, err := renderer.renderNote(source, snapshot, hostKey)
	if err != nil {
		t.Fatalf("renderNote: %v", err)
	}
	return string(out)
}

func TestNoteEmbed_RendersWholeNoteBodyInPlace(t *testing.T) {
	t.Parallel()
	root := writeEmbedTestNotes(t, map[string]string{
		"Leitner": "Boxes of **cards**, reviewed less often as they move up.\n",
	})

	html := renderEmbedTest(t, root, "", "Before.\n\n![[Leitner]]\n\nAfter.\n")

	for _, want := range []string{
		`<section class="note-embed"`,
		`data-source-line="3"`,
		`data-embed-key="leitner"`,
		`<a class="note-embed-title" href="/n/leitner">Leitner</a>`,
		`<div class="note-embed-body"><p>Boxes of <strong>cards</strong>`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("expected %q in %s", want, html)
		}
	}
	if strings.Contains(html, "title: Leitner") {
		t.Fatalf("frontmatter leaked into the embed: %s", html)
	}
	if strings.Index(html, "Before.") > strings.Index(html, "note-embed") || strings.Index(html, "After.") < strings.Index(html, "</section>") {
		t.Fatalf("embed is not in place: %s", html)
	}
}

func TestNoteEmbed_HeadingFragmentRendersOnlyThatSection(t *testing.T) {
	t.Parallel()
	root := writeEmbedTestNotes(t, map[string]string{
		"Learning": strings.Join([]string{
			"Intro text.",
			"",
			"## Spaced repetition",
			"Reviews spread out.",
			"",
			"### Leitner boxes",
			"Nested stays.",
			"",
			"```md",
			"## Not a heading",
			"```",
			"",
			"## Interleaving",
			"Mixed practice.",
			"",
		}, "\n"),
	})

	html := renderEmbedTest(t, root, "", "![[Learning#spaced repetition]]\n")

	for _, want := range []string{"Reviews spread out.", "Nested stays.", "## Not a heading",
		`<span class="note-embed-heading">Spaced repetition</span>`,
		`href="/n/learning#spaced-repetition"`} {
		if !strings.Contains(html, want) {
			t.Fatalf("expected %q in %s", want, html)
		}
	}
	for _, unwanted := range []string{"Intro text.", "Mixed practice.", `id="`} {
		if strings.Contains(html, unwanted) {
			t.Fatalf("did not expect %q in %s", unwanted, html)
		}
	}
}

func TestNoteEmbed_HeadingSlugFragmentMatches(t *testing.T) {
	t.Parallel()
	root := writeEmbedTestNotes(t, map[string]string{
		"Ideas": "## Key ideas\nOne.\n## Other\nTwo.\n",
	})
	html := renderEmbedTest(t, root, "", "![[Ideas#key-ideas]]\n")
	if !strings.Contains(html, "One.") || strings.Contains(html, "Two.") {
		t.Fatalf("slug fragment did not select the section: %s", html)
	}
}

func TestNoteEmbed_UnavailableTargetsDegradeToLinksWithReasons(t *testing.T) {
	t.Parallel()
	root := writeEmbedTestNotes(t, map[string]string{
		"Ideas":       "## Key ideas\nOne.\n",
		"A/Duplicate": "a",
		"B/Duplicate": "b",
	})

	cases := map[string]string{
		"![[Missing]]\n":       "No note by this name",
		"![[Ideas#Nowhere]]\n": "no heading by that name",
		"![[Duplicate]]\n":     "Several notes share this name",
		"![[Ideas]] inline.\n": "", // shares a line: stays an ordinary link
	}
	for source, reason := range cases {
		html := renderEmbedTest(t, root, "", source)
		if strings.Contains(html, `class="note-embed"`) {
			t.Fatalf("%q expanded unexpectedly: %s", source, html)
		}
		if reason == "" {
			if !strings.Contains(html, `<a href="/n/ideas">Ideas</a> inline.`) {
				t.Fatalf("inline embed should stay a link: %s", html)
			}
			continue
		}
		if !strings.Contains(html, `class="note-embed-unavailable"`) || !strings.Contains(html, reason) {
			t.Fatalf("%q: expected reason %q in %s", source, reason, html)
		}
	}
}

func TestNoteEmbed_CyclesStopWithALink(t *testing.T) {
	t.Parallel()
	root := writeEmbedTestNotes(t, map[string]string{
		"A": "A body.\n\n![[B]]\n",
		"B": "B body.\n\n![[A]]\n",
	})

	html := renderEmbedTest(t, root, "a", "A body.\n\n![[B]]\n")

	if strings.Count(html, `class="note-embed"`) != 1 {
		t.Fatalf("expected B embedded once: %s", html)
	}
	if !strings.Contains(html, "Already shown on this page") {
		t.Fatalf("expected the cycle back to A to show as a link: %s", html)
	}
}

func TestNoteEmbed_DepthIsBounded(t *testing.T) {
	t.Parallel()
	root := writeEmbedTestNotes(t, map[string]string{
		"L1": "one\n\n![[L2]]\n",
		"L2": "two\n\n![[L3]]\n",
		"L3": "three\n\n![[L4]]\n",
		"L4": "four\n",
	})

	html := renderEmbedTest(t, root, "", "![[L1]]\n")

	if got := strings.Count(html, `class="note-embed"`); got != noteEmbedMaxDepth {
		t.Fatalf("expected %d nested embeds, got %d: %s", noteEmbedMaxDepth, got, html)
	}
	if strings.Contains(html, "<p>four</p>") || !strings.Contains(html, "Embedded too deeply") {
		t.Fatalf("expected the fourth level as a link: %s", html)
	}
}

func TestNoteEmbed_PageBudgetBoundsFanOut(t *testing.T) {
	t.Parallel()
	var many strings.Builder
	for i := 0; i < noteEmbedMaxPerPage+5; i++ {
		many.WriteString("![[Leaf]]\n\n")
	}
	root := writeEmbedTestNotes(t, map[string]string{"Leaf": "leaf\n"})

	html := renderEmbedTest(t, root, "", many.String())

	if got := strings.Count(html, `class="note-embed"`); got != noteEmbedMaxPerPage {
		t.Fatalf("expected %d expanded embeds, got %d", noteEmbedMaxPerPage, got)
	}
	if got := strings.Count(html, "as many embeds as it can"); got != 5 {
		t.Fatalf("expected 5 over-budget links, got %d", got)
	}
}

func TestNoteEmbed_ConsecutiveEmbedLinesEachExpand(t *testing.T) {
	t.Parallel()
	root := writeEmbedTestNotes(t, map[string]string{"One": "first\n", "Two": "second\n"})
	html := renderEmbedTest(t, root, "", "![[One]]\n![[Two]]\n")
	if strings.Count(html, `class="note-embed"`) != 2 || strings.Index(html, "first") > strings.Index(html, "second") {
		t.Fatalf("expected both embeds in order: %s", html)
	}
}

func TestNoteEmbed_FootnoteIDsDoNotCollideWithThePage(t *testing.T) {
	t.Parallel()
	root := writeEmbedTestNotes(t, map[string]string{
		"Cited": "Claim.[^1]\n\n[^1]: Embedded source.\n",
	})
	html := renderEmbedTest(t, root, "", "Host claim.[^1]\n\n![[Cited]]\n\n[^1]: Host source.\n")
	if strings.Count(html, `id="fn:1"`) != 1 || !strings.Contains(html, `id="embed-1-fn:1"`) {
		t.Fatalf("expected distinct footnote ids: %s", html)
	}
}

func TestNoteEmbed_MediaEmbedsAreUnchanged(t *testing.T) {
	t.Parallel()
	root := writeEmbedTestNotes(t, map[string]string{"Note": "x\n"})
	if err := os.WriteFile(filepath.Join(root, "pic.png"), []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	html := renderEmbedTest(t, root, "", "![[pic.png]]\n")
	if !strings.Contains(html, `<img src="/media/pic.png"`) || strings.Contains(html, "note-embed") {
		t.Fatalf("media embed changed: %s", html)
	}
}

func TestNoteEmbed_EscapesTitlesAndKeepsRawHTMLOut(t *testing.T) {
	t.Parallel()
	root := writeEmbedTestNotes(t, map[string]string{
		"Danger": "<script>alert(1)</script>\n\nok\n",
	})
	html := renderEmbedTest(t, root, "", "![[Danger]]\n")
	if strings.Contains(html, "<script>") {
		t.Fatalf("embedded raw HTML must stay escaped/omitted: %s", html)
	}
}

func TestMarkdownSection(t *testing.T) {
	t.Parallel()
	body := "# Top\nintro\n## A ##\na1\n### A.1\na2\n## B\nb\n"
	cases := []struct {
		fragment, section, heading string
		ok                         bool
	}{
		{"A", "a1\n### A.1\na2\n", "A", true},
		{"  a  ", "a1\n### A.1\na2\n", "A", true},
		{"A.1", "a2\n", "A.1", true},
		{"B", "b\n", "B", true},
		{"Top", "intro\n## A ##\na1\n### A.1\na2\n## B\nb\n", "Top", true},
		{"Nope", "", "", false},
		{"", "", "", false},
	}
	for _, tc := range cases {
		section, heading, ok := markdownSection(body, tc.fragment)
		if section != tc.section || heading != tc.heading || ok != tc.ok {
			t.Fatalf("markdownSection(%q) = %q, %q, %v; want %q, %q, %v",
				tc.fragment, section, heading, ok, tc.section, tc.heading, tc.ok)
		}
	}
}

func TestNoteEmbed_LongBodiesFoldBehindShowAll(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("line\n\n", noteEmbedFoldLines)
	root := writeEmbedTestNotes(t, map[string]string{"Long": long, "Short": "brief\n"})

	html := renderEmbedTest(t, root, "", "![[Long]]\n\n![[Short]]\n")

	if strings.Count(html, "note-embed--long") != 1 || strings.Count(html, `class="note-embed-more"`) != 1 {
		t.Fatalf("expected only the long embed to fold: %s", html)
	}
	if !strings.Contains(html, "Show all 79 lines") {
		t.Fatalf("expected the fold to count the body's lines: %s", html)
	}
}
