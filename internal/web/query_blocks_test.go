package web

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sglavoie/brainnotes/internal/config"
)

func queryBlockServer(t *testing.T, files map[string]string, configure func(*config.Config)) string {
	t.Helper()
	raw := make(map[string][]byte, len(files))
	for rel, body := range files {
		raw[rel] = []byte(body)
	}
	ts, _ := newHTTPServerForFilesWithOptions(t, raw, configure, Options{})
	return ts.URL
}

func fence(body string) string { return "```bn-query\n" + body + "\n```\n" }

func TestQueryBlock_ListsMatchesAndLoadsItsStylesheet(t *testing.T) {
	base := queryBlockServer(t, map[string]string{
		"Home.md":  "# Home\n\n" + fence("status:wip\ntitle: In progress"),
		"Alpha.md": "---\nstatus: wip\n---\nA\n",
		"Beta.md":  "---\nstatus: wip\n---\nB\n",
		"Gamma.md": "---\nstatus: done\n---\nG\n",
		"Plain.md": "No blocks.\n",
	}, nil)
	page := getNotePageBody(t, base+"/n/home")
	for _, want := range []string{
		`href="/static/query-blocks.css"`,
		`<span class="query-block-title">In progress</span>`,
		`<span class="query-block-count">2 notes</span>`,
		`>Alpha</a>`, `>Beta</a>`,
		`class="query-block-open" href="/library?expr=status%3Awip"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("home page missing %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, ">Gamma</a>") || strings.Contains(page, "language-bn-query") {
		t.Fatalf("block listed a non-match or rendered as code:\n%s", page)
	}
	if plain := getNotePageBody(t, base+"/n/plain"); strings.Contains(plain, "query-blocks.css") {
		t.Fatal("a page without blocks must not load the query-block stylesheet")
	}
}

func TestQueryBlock_ErrorAndEmptyStatesKeepThePage(t *testing.T) {
	base := queryBlockServer(t, map[string]string{
		"Home.md": "Before.\n\n" + fence("statuz:wip") + "\nMiddle.\n\n" + fence("status:nothing") +
			"\n" + fence("limit: lots\nstatus:wip") + "\n" + fence("") + "\nAfter.\n",
		"Alpha.md": "---\nstatus: wip\n---\nA\n",
	}, nil)
	page := getNotePageBody(t, base+"/n/home")
	for _, want := range []string{
		">Before.</p>", ">Middle.</p>", ">After.</p>",
		`query-block--error`, `unknown field`,
		`<p class="query-block-empty">No notes match.</p>`,
		`limit must be a whole number`,
		`this block has no query`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("page missing %q:\n%s", want, page)
		}
	}
}

func TestQueryBlock_SortLimitAndView(t *testing.T) {
	base := queryBlockServer(t, map[string]string{
		"Home.md":  fence("status:wip\nsort: -title\nlimit: 2") + "\n" + fence("view: Done notes"),
		"Alpha.md": "---\nstatus: wip\n---\n",
		"Beta.md":  "---\nstatus: wip\n---\n",
		"Gamma.md": "---\nstatus: wip\n---\n",
		"Delta.md": "---\nstatus: done\n---\n",
	}, func(cfg *config.Config) {
		cfg.Views = []config.SavedView{{Name: "Done notes", Query: "status:done"}}
	})
	page := getNotePageBody(t, base+"/n/home")
	gamma, beta, alpha := strings.Index(page, ">Gamma</a>"), strings.Index(page, ">Beta</a>"), strings.Index(page, ">Alpha</a>")
	if gamma < 0 || beta < 0 || alpha >= 0 || gamma > beta {
		t.Fatalf("sort -title limit 2 should list Gamma then Beta only:\n%s", page)
	}
	if !strings.Contains(page, "2 of 3 notes") {
		t.Fatalf("truncated count missing:\n%s", page)
	}
	if !strings.Contains(page, `<span class="query-block-title">Done notes</span>`) || !strings.Contains(page, ">Delta</a>") {
		t.Fatalf("view block missing:\n%s", page)
	}
}

func TestQueryBlock_FiledFalseListsTheTriageQueue(t *testing.T) {
	base := queryBlockServer(t, map[string]string{
		"Home.md":   "- [[Career]]\n\n" + fence("filed:false\ntitle: Unfiled"),
		"Career.md": "---\ntype: hub\n---\n",
		"Filed.md":  "---\narea: \"[[Career]]\"\n---\n",
		"Loose.md":  "Loose.\n",
	}, func(cfg *config.Config) {
		cfg.Home.Note = "Home.md"
		cfg.Home.HubProperties = []string{"categories", "area"}
		cfg.Cockpit.HubTypeValues = []string{"hub"}
	})
	page := getNotePageBody(t, base+"/n/home")
	if !strings.Contains(page, ">Loose</a>") || strings.Contains(page, ">Filed</a>") || !strings.Contains(page, "1 note<") {
		t.Fatalf("unfiled block wrong:\n%s", page)
	}
}

// Inside an embed a block stays code (O7), so an embed's cost stays bounded.
func TestQueryBlock_InsideEmbedRendersAsCode(t *testing.T) {
	base := queryBlockServer(t, map[string]string{
		"Host.md":  "![[Dash]]\n",
		"Dash.md":  fence("status:wip"),
		"Alpha.md": "---\nstatus: wip\n---\n",
	}, nil)
	page := getNotePageBody(t, base+"/n/host")
	if strings.Contains(page, `class="query-block"`) || !strings.Contains(page, "status:wip") {
		t.Fatalf("embedded block should render as code:\n%s", page)
	}
}

func TestQueryBlock_PageCapsTheNumberOfBlocks(t *testing.T) {
	var body strings.Builder
	for i := 0; i < queryBlockMaxPerPage+2; i++ {
		body.WriteString(fence(fmt.Sprintf("status:wip\ntitle: Block %d", i)))
		body.WriteString("\n")
	}
	base := queryBlockServer(t, map[string]string{
		"Home.md":  body.String(),
		"Alpha.md": "---\nstatus: wip\n---\n",
	}, nil)
	page := getNotePageBody(t, base+"/n/home")
	if got := strings.Count(page, `<span class="query-block-count">1 note</span>`); got != queryBlockMaxPerPage {
		t.Fatalf("ran %d blocks, want %d", got, queryBlockMaxPerPage)
	}
	if got := strings.Count(page, "the most it can"); got != 2 {
		t.Fatalf("over-budget notices = %d, want 2", got)
	}
}

func TestParseQueryBlock(t *testing.T) {
	spec := parseQueryBlock("status:wip\nand tag:x\nSort: -modified\nlimit: 500\ntitle: Work\n")
	if spec.Expr != "status:wip and tag:x" || spec.Sort != "-modified" || spec.Limit != queryBlockMaxLimit || spec.Title != "Work" || spec.Err != "" {
		t.Fatalf("spec = %+v", spec)
	}
	if spec := parseQueryBlock("view: X\nstatus:wip"); spec.Err == "" {
		t.Fatal("a query and a view together should be refused")
	}
}

// A note says "modified desc"; the CLI says "modified:desc" or "-modified".
// A block accepts all three, and still refuses a key it does not know.
func TestQueryBlock_SortAcceptsADirectionWord(t *testing.T) {
	for in, want := range map[string]string{
		"modified desc": "modified:desc",
		"title ASC":     "title:asc",
		"-title":        "-title",
		"title:desc":    "title:desc",
		"title":         "title",
		"made up words": "made up words",
	} {
		if got := blockSortSpelling(in); got != want {
			t.Errorf("blockSortSpelling(%q) = %q, want %q", in, got, want)
		}
	}
	base := queryBlockServer(t, map[string]string{
		"Home.md":  fence("status:wip\nsort: title desc\ntitle: Work") + "\n" + fence("status:wip\nsort: wibble desc"),
		"Alpha.md": "---\nstatus: wip\n---\n",
		"Beta.md":  "---\nstatus: wip\n---\n",
	}, nil)
	page := getNotePageBody(t, base+"/n/home")
	beta, alpha := strings.Index(page, ">Beta</a>"), strings.Index(page, ">Alpha</a>")
	if beta < 0 || alpha < 0 || beta > alpha {
		t.Fatalf("sort: title desc should list Beta before Alpha:\n%s", page)
	}
	if strings.Count(page, "query-block--error") != 1 || !strings.Contains(page, "wibble") {
		t.Fatalf("an unknown sort key should still be an error, once:\n%s", page)
	}
}
