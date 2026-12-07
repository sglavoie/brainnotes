package lsp

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// recordBn is a stand-in for Options.Bn that records each call and answers
// with output.
type recordBn struct {
	calls  [][]string
	output string
}

func (r *recordBn) run(_ context.Context, args ...string) (string, error) {
	r.calls = append(r.calls, args)
	return r.output, nil
}

func TestRenamePropertyKeyAndValueRunTheCLI(t *testing.T) {
	bn := &recordBn{}
	c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles(), bn: bn.run})
	beta := c.openFromDisk("Beta.md")
	for _, tc := range []struct {
		needle      string
		delta       int
		placeholder string
		want        []string
	}{
		{"status: Done", 2, "status", []string{"rename-key", "status", "phase"}},
		{"status: Done", 9, "Done", []string{"replace", "status", "Done", "phase"}},
		{"[x, y]", 4, "y", []string{"replace", "tags", "y", "phase"}},
	} {
		line, char := positionOf(t, beta, tc.needle, tc.delta)
		var prep prepareRenameResult
		if err := c.request("textDocument/prepareRename", at(c.uri("Beta.md"), line, char), &prep); err != nil || prep.Placeholder != tc.placeholder {
			t.Fatalf("prepare at %q+%d = %+v (%v), want %q", tc.needle, tc.delta, prep, err, tc.placeholder)
		}
		params := at(c.uri("Beta.md"), line, char)
		params["newName"] = "phase"
		if err := c.request("textDocument/rename", params, nil); err != nil {
			t.Fatalf("rename: %v", err)
		}
		if got := bn.calls[len(bn.calls)-1]; !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("bn ran %v, want %v", got, tc.want)
		}
	}
	c.change("Beta.md", beta+"x\n", 2)
	line, char := positionOf(t, beta, "status", 1)
	params := at(c.uri("Beta.md"), line, char)
	params["newName"] = "phase"
	if err := c.request("textDocument/rename", params, nil); err == nil || !strings.Contains(err.Message, "save these notes first") {
		t.Fatalf("a vault-wide rename over unsaved notes = %v, want a refusal", err)
	}
}

func mediaFixture() map[string]string {
	files := testFiles()
	files["Assets/pic.png"] = "\x89PNG fake"
	files["Pics.md"] = "Here ![[Assets/pic.png]] and ![[pic.png]] and ![[gone.png]].\n"
	return files
}

func TestMediaLinksAreCheckedPreviewedAndCompleted(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: testConfig, files: mediaFixture()})
	text := c.openFromDisk("Pics.md")
	var missing []Diagnostic
	for _, d := range c.diagnostics("Pics.md") {
		if d.Code == codeMissingMedia {
			missing = append(missing, d)
		}
	}
	if len(missing) != 2 {
		t.Fatalf("missing media = %+v, want pic.png (not a vault path) and gone.png", missing)
	}
	a := actionTitled(t, c.actions("Pics.md", missing[0].Range, missing[:1], "quickfix"), "Change link to [[Assets/pic.png]]")
	if a.Command.Command != commandRetargetLink {
		t.Fatalf("fix = %+v", a)
	}
	checkMediaHoverAndLink(t, c, text)
	checkMediaCompletion(t, c)
}

func checkMediaHoverAndLink(t *testing.T, c *testClient, text string) {
	t.Helper()
	line, char := positionOf(t, text, "Assets/pic.png", 2)
	var h hover
	if err := c.request("textDocument/hover", at(c.uri("Pics.md"), line, char), &h); err != nil || !strings.Contains(h.Contents.Value, "![pic.png](file://") {
		t.Fatalf("hover = %+v (%v), want the image inline", h, err)
	}
	var links []documentLink
	c.request("textDocument/documentLink", map[string]any{"textDocument": map[string]any{"uri": c.uri("Pics.md")}}, &links)
	if len(links) == 0 || !strings.HasSuffix(links[0].Target, "/Assets/pic.png") {
		t.Fatalf("document links = %+v, want the image file first", links)
	}
}

func checkMediaCompletion(t *testing.T, c *testClient) {
	t.Helper()
	c.change("Pics.md", "![[pi", 2)
	var list completionList
	c.request("textDocument/completion", at(c.uri("Pics.md"), 0, 5), &list)
	found := false
	for _, it := range list.Items {
		found = found || (it.TextEdit != nil && it.TextEdit.NewText == "Assets/pic.png]]")
	}
	if !found {
		t.Fatal("completion does not offer the media file by vault path")
	}
}

func TestPullDiagnosticsReplacePushes(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles(), capabilities: map[string]any{
		"textDocument": map[string]any{"diagnostic": map[string]any{}},
		"workspace":    map[string]any{"diagnostics": map[string]any{"refreshSupport": true}},
	}})
	c.openFromDisk("Alpha.md")
	if d := c.diagnostics("Alpha.md"); d != nil {
		t.Fatalf("a pulling client was pushed %+v", d)
	}
	var doc fullReport
	if err := c.request("textDocument/diagnostic", map[string]any{"textDocument": map[string]any{"uri": c.uri("Alpha.md")}}, &doc); err != nil {
		t.Fatalf("textDocument/diagnostic: %v", err)
	}
	if diagnosticCodes(doc.Items)[codeBrokenLink] != 1 {
		t.Fatalf("pulled %+v", doc.Items)
	}
	items := workspacePull(t, c, []any{})
	prev := []any{}
	var beta workspaceReportItem
	for _, it := range items {
		prev = append(prev, map[string]any{"uri": it.URI, "value": it.ResultID})
		if it.URI == c.uri("Beta.md") {
			beta = it
		}
	}
	if beta.Kind != "full" || len(beta.Items) == 0 {
		t.Fatalf("Beta, never opened, reported %+v; want its schema problem", beta)
	}
	for _, it := range workspacePull(t, c, prev) {
		if it.Kind != "unchanged" {
			t.Fatalf("nothing changed, yet %s was recomputed", it.URI)
		}
	}
}

func workspacePull(t *testing.T, c *testClient, previous []any) []workspaceReportItem {
	t.Helper()
	var ws struct {
		Items []workspaceReportItem `json:"items"`
	}
	if err := c.request("workspace/diagnostic", map[string]any{"previousResultIds": previous}, &ws); err != nil {
		t.Fatalf("workspace/diagnostic: %v", err)
	}
	return ws.Items
}

func TestSemanticTokensMarkBrokenLinks(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles()})
	c.openFromDisk("Alpha.md")
	var res struct {
		Data []int `json:"data"`
	}
	if err := c.request("textDocument/semanticTokens/full", map[string]any{"textDocument": map[string]any{"uri": c.uri("Alpha.md")}}, &res); err != nil {
		t.Fatalf("semantic tokens: %v", err)
	}
	if len(res.Data)%5 != 0 || len(res.Data) < 15 {
		t.Fatalf("tokens = %v, want the frontmatter link and three body links", res.Data)
	}
	broken := 0
	for i := 0; i < len(res.Data); i += 5 {
		if res.Data[i+4]&modBroken != 0 {
			broken++
		}
	}
	if broken != 1 {
		t.Fatalf("want exactly [[Missing Note]] struck through, tokens %v", res.Data)
	}
}

func TestSelectionRangeGrowsFromLinkToNote(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles()})
	text := c.openFromDisk("Beta.md")
	line, char := positionOf(t, text, "More.", 1)
	var res []selectionRange
	if err := c.request("textDocument/selectionRange", map[string]any{
		"textDocument": map[string]any{"uri": c.uri("Beta.md")},
		"positions":    []Position{{Line: line, Character: char}},
	}, &res); err != nil || len(res) != 1 {
		t.Fatalf("selectionRange = %+v (%v)", res, err)
	}
	depth := 0
	for r := &res[0]; r != nil; r = r.Parent {
		depth++
	}
	// line, "## Second part" section, "# Beta" section, body, whole note
	if depth != 5 {
		raw, _ := json.Marshal(res[0])
		t.Fatalf("chain depth %d, want 5: %s", depth, raw)
	}
}

func TestCollectSelectionIntoAThread(t *testing.T) {
	files := testFiles()
	files["Question.md"] = "# Question\n\n<!-- bn:thread:v1 -->\n\n<!-- bn:thread:end -->\n"
	c := newTestClientWith(t, clientOptions{config: testConfig, files: files})
	text := c.openFromDisk("Beta.md")
	l1, c1 := positionOf(t, text, "Intro.", 0)
	r := Range{Start: Position{Line: l1, Character: c1}, End: Position{Line: l1, Character: c1 + len("Intro.")}}
	a := actionTitled(t, c.actions("Beta.md", r, nil, "source"), "Collect selection into thread Question (Evidence)")
	if err := c.execute(a.Command); err != nil {
		t.Fatalf("collect: %v", err)
	}
	got := c.vault.Read(t, "Question.md")
	if !strings.Contains(got, "### Evidence\n\nFrom [[Beta]]\n\n> Intro\\.\n") {
		t.Fatalf("Question.md = %q", got)
	}
}

func TestCaptureMoveSearchAndContextUseTheCLI(t *testing.T) {
	bn := &recordBn{output: `[{"path":"Beta.md","abs_path":"/v/Beta.md","title":"Beta","count":1,"matches":[{"line":7,"text":"Intro."}]}]`}
	c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles(), bn: bn.run})
	c.openFromDisk("Beta.md")
	if err := c.execute(&command{Command: commandCapture, Arguments: []any{captureArgs{Text: "  call   back "}}}); err != nil {
		t.Fatalf("capture: %v", err)
	}
	if err := c.execute(&command{Command: commandMoveNote, Arguments: []any{moveNoteArgs{URI: c.uri("Beta.md"), Folder: "Archive/"}}}); err != nil {
		t.Fatalf("move: %v", err)
	}
	var hits []searchHit
	if err := c.request("bn/search", searchArgs{Query: "intro"}, &hits); err != nil || len(hits) != 1 || hits[0].Line != 6 {
		t.Fatalf("search = %+v (%v)", hits, err)
	}
	var packet map[string]string
	if err := c.request("bn/context", contextArgs{URI: c.uri("Beta.md")}, &packet); err != nil {
		t.Fatalf("context: %v", err)
	}
	want := [][]string{
		{"capture", "call back"},
		{"move", "Beta.md", "Archive"},
		{"search", "--json", "--", "intro"},
		{"context", "Beta.md"},
	}
	if !reflect.DeepEqual(bn.calls, want) {
		t.Fatalf("bn calls = %v, want %v", bn.calls, want)
	}
	if raw, ok := c.notification("bn/noteRenamed"); !ok || !strings.Contains(string(raw), "Archive/Beta.md") {
		t.Fatalf("no bn/noteRenamed to the moved note: %s", raw)
	}
}
