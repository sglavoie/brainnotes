package web

import (
	"context"
	"fmt"
	"html"
	"html/template"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Live query blocks: a fenced code block whose info string is `bn-query`
// renders, at read time, as the list of notes its query selects. The file
// never changes and the block creates no graph edges. See
// docs/internals/home-triage.md for the syntax.
//
// Like note embeds, every limit is a refusal shown in place: a bad or
// over-budget block never breaks the page around it.
const (
	queryBlockInfo = "bn-query"
	// queryBlockMaxPerPage bounds how many blocks one page runs.
	queryBlockMaxPerPage = 16
	// queryBlockPageBudget bounds the time every block on one page may spend
	// selecting notes, together.
	queryBlockPageBudget = 2 * time.Second
	// queryBlockDefaultLimit and queryBlockMaxLimit bound the listed notes.
	queryBlockDefaultLimit = 50
	queryBlockMaxLimit     = 200
)

var (
	kindQueryBlock   = ast.NewNodeKind("QueryBlock")
	queryBlockCtxKey = parser.NewContextKey()
)

// queryBlockSpec is one parsed block.
type queryBlockSpec struct {
	Expr  string
	View  string
	Sort  string
	Title string
	Limit int
	// Err is a parse failure reported in place of a result.
	Err string
}

// queryBlockItem is one listed note.
type queryBlockItem struct {
	Title string
	Href  string
}

// queryBlockResult is what a block renders: the matches, how many there were
// before the limit, and a link that opens the same query in the Library.
type queryBlockResult struct {
	Items    []queryBlockItem
	Total    int
	OpenHref string
	Err      string
}

// queryBlockRunner executes one block. The server supplies it; the renderer
// knows nothing about configuration, saved views or the filing index.
type queryBlockRunner func(ctx context.Context, spec queryBlockSpec) queryBlockResult

// queryBlockSession is the per-page state: the runner, the remaining block
// budget, and the shared deadline.
type queryBlockSession struct {
	run       queryBlockRunner
	ctx       context.Context
	cancel    context.CancelFunc
	remaining int
}

func newQueryBlockSession(run queryBlockRunner) *queryBlockSession {
	ctx, cancel := context.WithTimeout(context.Background(), queryBlockPageBudget)
	return &queryBlockSession{run: run, ctx: ctx, cancel: cancel, remaining: queryBlockMaxPerPage}
}

func (s *queryBlockSession) close() {
	if s != nil && s.cancel != nil {
		s.cancel()
	}
}

// queryBlockNode replaces a `bn-query` fenced code block.
type queryBlockNode struct {
	ast.BaseBlock
	spec    queryBlockSpec
	session *queryBlockSession
}

func (n *queryBlockNode) Kind() ast.NodeKind { return kindQueryBlock }

func (n *queryBlockNode) Dump(src []byte, level int) {
	ast.DumpHelper(n, src, level, map[string]string{"Expr": n.spec.Expr, "View": n.spec.View}, nil)
}

// queryBlockTransformer swaps each `bn-query` fence for a queryBlockNode. It
// runs only when the render registered a session, so nested (embedded) renders
// and renders with no runner keep the block as code.
type queryBlockTransformer struct{}

func (queryBlockTransformer) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	session, _ := pc.Get(queryBlockCtxKey).(*queryBlockSession)
	if session == nil {
		return
	}
	source := reader.Source()
	var fences []*ast.FencedCodeBlock
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if fence, ok := node.(*ast.FencedCodeBlock); ok && entering {
			if strings.EqualFold(strings.TrimSpace(string(fence.Language(source))), queryBlockInfo) {
				fences = append(fences, fence)
			}
		}
		return ast.WalkContinue, nil
	})
	for _, fence := range fences {
		var body strings.Builder
		lines := fence.Lines()
		for i := 0; i < lines.Len(); i++ {
			seg := lines.At(i)
			body.Write(seg.Value(source))
		}
		node := &queryBlockNode{spec: parseQueryBlock(body.String()), session: session}
		if fence.Info != nil {
			start := fence.Info.Segment.Start
			node.Lines().Append(text.NewSegment(start, start))
		}
		parent := fence.Parent()
		parent.ReplaceChild(parent, fence, node)
	}
}

// parseQueryBlock reads a block body. Lines spelled `sort:`, `limit:`,
// `title:` or `view:` are options; every other non-blank line is part of the
// query expression, joined with spaces.
func parseQueryBlock(body string) queryBlockSpec {
	spec := queryBlockSpec{Limit: queryBlockDefaultLimit}
	var exprLines []string
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if key, value, isOption := queryBlockOption(line); isOption {
			spec.applyOption(key, value)
			continue
		}
		exprLines = append(exprLines, line)
	}
	spec.Expr = strings.Join(exprLines, " ")
	spec.checkQuery()
	return spec
}

// applyOption records one option line on spec.
func (spec *queryBlockSpec) applyOption(key, value string) {
	switch key {
	case "sort":
		spec.Sort = blockSortSpelling(value)
	case "title":
		spec.Title = value
	case "view":
		spec.View = value
	case "limit":
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 {
			spec.Err = fmt.Sprintf("limit must be a whole number from 1 to %d, got %q", queryBlockMaxLimit, value)
			return
		}
		spec.Limit = min(n, queryBlockMaxLimit)
	}
}

// blockSortSpelling accepts the spelling a person writes in a note,
// "modified desc", beside the CLI's "modified:desc" and "-modified": a trailing
// word asc or desc becomes the colon suffix ParseSort reads.
func blockSortSpelling(value string) string {
	fields := strings.Fields(value)
	if len(fields) == 2 {
		switch strings.ToLower(fields[1]) {
		case "asc", "desc", "ascending", "descending":
			return fields[0] + ":" + strings.ToLower(fields[1])
		}
	}
	return value
}

// checkQuery refuses a block with neither a query nor a view, or with both.
func (spec *queryBlockSpec) checkQuery() {
	if spec.Err != "" {
		return
	}
	switch {
	case spec.Expr == "" && spec.View == "":
		spec.Err = "this block has no query: write an expression, or view: followed by a saved view's name"
	case spec.Expr != "" && spec.View != "":
		spec.Err = "write either a query or view:, not both"
	}
}

func queryBlockOption(line string) (key, value string, ok bool) {
	colon := strings.IndexByte(line, ':')
	if colon <= 0 {
		return "", "", false
	}
	key = strings.ToLower(strings.TrimSpace(line[:colon]))
	switch key {
	case "sort", "limit", "title", "view":
		return key, strings.TrimSpace(line[colon+1:]), true
	}
	return "", "", false
}

// queryBlockRenderer writes a queryBlockNode.
type queryBlockRenderer struct{}

func (queryBlockRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(kindQueryBlock, func(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		n, ok := node.(*queryBlockNode)
		if !ok {
			return ast.WalkStop, fmt.Errorf("unexpected node %T, expected *queryBlockNode", node)
		}
		writeQueryBlock(w, n, n.session.execute(n.spec))
		return ast.WalkSkipChildren, nil
	})
}

func (s *queryBlockSession) execute(spec queryBlockSpec) queryBlockResult {
	if spec.Err != "" {
		return queryBlockResult{Err: spec.Err}
	}
	if s.remaining <= 0 {
		return queryBlockResult{Err: fmt.Sprintf("this page already runs %d query blocks, the most it can", queryBlockMaxPerPage)}
	}
	s.remaining--
	if s.ctx.Err() != nil {
		return queryBlockResult{Err: "this page's query time is used up; open the note again to retry"}
	}
	result := s.run(s.ctx, spec)
	if result.Err == "" && s.ctx.Err() != nil {
		return queryBlockResult{Err: "this query ran out of time"}
	}
	return result
}

func queryBlockLabel(spec queryBlockSpec) string {
	switch {
	case spec.Title != "":
		return spec.Title
	case spec.View != "":
		return spec.View
	}
	return spec.Expr
}

func writeQueryBlock(w util.BufWriter, n *queryBlockNode, result queryBlockResult) {
	label := queryBlockLabel(n.spec)
	class := "query-block"
	if result.Err != "" {
		class += " query-block--error"
	}
	_, _ = fmt.Fprintf(w, `<section class="%s"`, class)
	writeSourceLineAttr(w, n)
	_, _ = fmt.Fprintf(w, ` aria-label="%s">`, html.EscapeString("Query: "+label))
	_, _ = fmt.Fprintf(w, `<header class="query-block-header"><span class="query-block-title">%s</span>`, html.EscapeString(label))
	if result.Err == "" {
		count := pluralNotes(result.Total)
		if len(result.Items) < result.Total {
			count = fmt.Sprintf("%d of %s", len(result.Items), count)
		}
		_, _ = fmt.Fprintf(w, `<span class="query-block-count">%s</span>`, html.EscapeString(count))
		if result.OpenHref != "" {
			_, _ = fmt.Fprintf(w, `<a class="query-block-open" href="%s">Open in Library</a>`, html.EscapeString(result.OpenHref))
		}
	}
	_, _ = w.WriteString(`</header>`)
	switch {
	case result.Err != "":
		_, _ = w.WriteString(`<p class="query-block-error" role="note">`)
		if n.spec.Expr != "" {
			_, _ = fmt.Fprintf(w, `<code>%s</code> `, html.EscapeString(n.spec.Expr))
		}
		_, _ = fmt.Fprintf(w, `%s</p>`, html.EscapeString(result.Err))
	case len(result.Items) == 0:
		_, _ = w.WriteString(`<p class="query-block-empty">No notes match.</p>`)
	default:
		_, _ = w.WriteString(`<ul class="query-block-list">`)
		for _, item := range result.Items {
			_, _ = fmt.Fprintf(w, `<li><a class="query-block-link" href="%s">%s</a></li>`,
				html.EscapeString(item.Href), html.EscapeString(item.Title))
		}
		_, _ = w.WriteString(`</ul>`)
	}
	_, _ = w.WriteString("</section>\n")
}

func pluralNotes(n int) string {
	if n == 1 {
		return "1 note"
	}
	return strconv.Itoa(n) + " notes"
}

// queryBlockLibraryHref opens a block's query in the Library.
func queryBlockLibraryHref(expr, sort string) string {
	params := url.Values{}
	if expr != "" {
		params.Set("expr", expr)
	}
	if sort != "" {
		params.Set("sort", sort)
	}
	return libraryRoutePath + "?" + params.Encode()
}

// hasQueryBlocks reports whether rendered HTML holds a query block, so a page
// loads the query-block stylesheet only when it needs it.
func hasQueryBlocks(rendered template.HTML) bool {
	return strings.Contains(string(rendered), `<section class="query-block`)
}
