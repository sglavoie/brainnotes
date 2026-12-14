package lsp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/journal"
	"github.com/sglavoie/brainnotes/internal/noteops"
)

// scriptBn answers each bn subcommand from a table and records the calls.
type scriptBn struct {
	calls   [][]string
	answers map[string][]string // by subcommand, consumed in order; the last repeats
}

func (b *scriptBn) run(_ context.Context, args ...string) (string, error) {
	b.calls = append(b.calls, args)
	queue := b.answers[args[0]]
	if len(queue) == 0 {
		return "", nil
	}
	out := queue[0]
	if len(queue) > 1 {
		b.answers[args[0]] = queue[1:]
	}
	return out, nil
}

func (b *scriptBn) last() []string { return b.calls[len(b.calls)-1] }

func TestTodayOpensTheDailyNote(t *testing.T) {
	bn := &scriptBn{answers: map[string][]string{"today": {"Daily/2026-12-06.md\n"}}}
	c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles(), bn: bn.run})
	if err := c.execute(&command{Command: commandToday}); err != nil {
		t.Fatalf("today: %v", err)
	}
	if !reflect.DeepEqual(bn.last(), []string{"today", "--print"}) {
		t.Fatalf("bn ran %v", bn.last())
	}
	c.sync()
	raw, ok := c.notification("bn/noteCreated")
	if !ok || !strings.Contains(string(raw), "Daily/2026-12-06.md") {
		t.Fatalf("bn/noteCreated = %s", raw)
	}
}

func TestUnpinAndRemoveAreOfferedAndRunTheCLI(t *testing.T) {
	files := testFiles()
	files["Pinned.md"] = "---\npinned: 2\n---\n\n# Pinned\n"
	bn := &scriptBn{answers: map[string][]string{"remove": {"removed: Pinned.md -> Trash/Pinned 1.md\n"}}}
	c := newTestClientWith(t, clientOptions{config: testConfig, files: files, bn: bn.run})
	c.openFromDisk("Pinned.md")
	actions := c.actions("Pinned.md", pointRange(4), nil, "source")
	unpin := actionTitled(t, actions, "Unpin this note (removes pinned: 2)")
	if err := c.execute(unpin.Command); err != nil {
		t.Fatalf("unpin: %v", err)
	}
	if !reflect.DeepEqual(bn.last(), []string{"unpin", "Pinned.md"}) {
		t.Fatalf("bn ran %v", bn.last())
	}
	remove := actionTitled(t, actions, "Move this note to Trash/Pinned.md")
	if err := c.execute(remove.Command); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if !reflect.DeepEqual(bn.last(), []string{"remove", "--yes", "Pinned.md"}) {
		t.Fatalf("bn ran %v", bn.last())
	}
	c.sync()
	raw, _ := c.notification("bn/noteRemoved")
	var p noteRemovedParams
	_ = json.Unmarshal(raw, &p)
	if p.URI != c.uri("Pinned.md") || p.TrashURI != c.uri("Trash/Pinned 1.md") {
		t.Fatalf("bn/noteRemoved = %+v", p)
	}
}

func TestArchiveIsOfferedAndRunsTheCLI(t *testing.T) {
	bn := &scriptBn{answers: map[string][]string{"archive": {"archived: Beta.md -> Archive/Beta.md\n"}}}
	c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles(), bn: bn.run})
	c.openFromDisk("Beta.md")
	archive := actionTitled(t, c.actions("Beta.md", pointRange(0), nil, "source"), "Archive this note to Archive/Beta.md")
	if err := c.execute(archive.Command); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if !reflect.DeepEqual(bn.last(), []string{"archive", "Beta.md"}) {
		t.Fatalf("bn ran %v", bn.last())
	}
	c.sync()
	raw, _ := c.notification("bn/noteRemoved")
	var p noteRemovedParams
	_ = json.Unmarshal(raw, &p)
	if p.URI != c.uri("Beta.md") || p.TrashURI != c.uri("Archive/Beta.md") {
		t.Fatalf("bn/noteRemoved = %+v", p)
	}
}

func TestRemovePropertyAtItsLine(t *testing.T) {
	c := newTestClient(t, nil)
	beta := c.openFromDisk("Beta.md")
	line, _ := positionOf(t, beta, "tags:", 0)
	a := actionTitled(t, c.actions("Beta.md", pointRange(line), nil), "Remove property tags (was [x, y])")
	if err := c.execute(a.Command); err != nil {
		t.Fatalf("unset: %v", err)
	}
	if got := c.vault.Read(t, "Beta.md"); strings.Contains(got, "tags") || !strings.Contains(got, "status: Done") || !strings.HasSuffix(got, "## Second part\n\nMore.\n") {
		t.Fatalf("Beta.md = %q", got)
	}
}

func TestRelinkChecksItsPreview(t *testing.T) {
	preview := "--- Alpha.md\nbody:1: [[Notes\\\\Gamma]] -> [[Notes/Gamma]]\n\nwould relink 1 file(s)"
	bn := &scriptBn{answers: map[string][]string{"relink": {preview}}}
	c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles(), bn: bn.run})
	c.openFromDisk("Alpha.md")
	d := findDiagnostic(t, c.diagnostics("Alpha.md"), codeBrokenLink)
	a := actionTitled(t, c.actions("Alpha.md", d.Range, []Diagnostic{d}, "quickfix"), "Relink safely (body:1: [[Notes\\\\Gamma]] -> [[Notes/Gamma]])")
	if err := c.execute(a.Command); err != nil {
		t.Fatalf("relink: %v", err)
	}
	if !reflect.DeepEqual(bn.last(), []string{"relink", "Alpha.md"}) {
		t.Fatalf("bn ran %v", bn.last())
	}

	// The vault moved on: the dry run no longer says what was previewed.
	bn.answers["relink"] = []string{"--- Alpha.md\nbody:1: [[x]] -> [[y]]\n\nwould relink 1 file(s)"}
	if err := c.execute(a.Command); err == nil || !strings.Contains(err.Message, "preview again") {
		t.Fatalf("a stale relink = %v, want a refusal", err)
	}

	var vault relinkPreview
	if err := c.request("bn/relinkPreview", map[string]any{}, &vault); err != nil || vault.Files != 1 {
		t.Fatalf("vault preview = %+v (%v)", vault, err)
	}
	if err := c.execute(&command{Command: commandRelinkVault, Arguments: []any{relinkArgs{Preview: vault.Text}}}); err != nil {
		t.Fatalf("relink vault: %v", err)
	}
	if !reflect.DeepEqual(bn.last(), []string{"relink"}) {
		t.Fatalf("bn ran %v", bn.last())
	}
}

func TestSavedViewsComeFromTheCLI(t *testing.T) {
	bn := &scriptBn{answers: map[string][]string{
		"views": {`[{"name":"Drafts","description":"d","query":"status:draft","status":"ok"}]`},
		"find":  {`[{"path":"Alpha.md","abs_path":"/v/Alpha.md","title":"Alpha"}]`},
	}}
	c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles(), bn: bn.run})
	var views []savedView
	if err := c.request("bn/views", map[string]any{}, &views); err != nil || len(views) != 1 || views[0].Name != "Drafts" {
		t.Fatalf("views = %+v (%v)", views, err)
	}
	var notes []savedViewNote
	if err := c.request("bn/viewNotes", map[string]any{"name": "Drafts"}, &notes); err != nil || len(notes) != 1 || notes[0].Title != "Alpha" {
		t.Fatalf("view notes = %+v (%v)", notes, err)
	}
	if !reflect.DeepEqual(bn.last(), []string{"find", "--view", "Drafts", "--json"}) {
		t.Fatalf("bn ran %v", bn.last())
	}
}

func TestToggleATask(t *testing.T) {
	files := testFiles()
	files["Tasks.md"] = "# Tasks\n\n- [ ] write tests\n- [x] ship\n"
	c := newTestClientWith(t, clientOptions{config: testConfig, files: files})
	c.openFromDisk("Tasks.md")
	a := actionTitled(t, c.actions("Tasks.md", pointRange(2), nil), "Mark task done")
	if err := c.execute(a.Command); err != nil {
		t.Fatalf("toggle: %v", err)
	}
	if got := c.vault.Read(t, "Tasks.md"); got != "# Tasks\n\n- [x] write tests\n- [x] ship\n" {
		t.Fatalf("Tasks.md = %q", got)
	}
	// Replaying the same command, once the editor shows the new text, finds
	// the task already done.
	c.change("Tasks.md", c.vault.Read(t, "Tasks.md"), 2)
	if err := c.execute(a.Command); err == nil || !strings.Contains(err.Message, "already done") {
		t.Fatalf("replay = %v", err)
	}
}

func TestConvertAMarkdownLinkToAWikilink(t *testing.T) {
	files := testFiles()
	files["Folder/Links.md"] = "See [the beta](../Beta.md#second-part) and [Alpha](/Alpha.md) and [web](https://x.y).\n"
	c := newTestClientWith(t, clientOptions{config: testConfig, files: files})
	text := c.openFromDisk("Folder/Links.md")
	line, char := positionOf(t, text, "the beta", 0)
	a := actionTitled(t, c.actions("Folder/Links.md", Range{Start: Position{line, char}, End: Position{line, char}}, nil),
		"Convert to wikilink ([the beta](../Beta.md#second-part) -> [[Beta#Second part|the beta]])")
	if err := c.execute(a.Command); err != nil {
		t.Fatalf("convert: %v", err)
	}
	converted := c.vault.Read(t, "Folder/Links.md")
	c.change("Folder/Links.md", converted, 2) // the editor reloads the file the server wrote
	_, char = positionOf(t, converted, "[Alpha]", 1)
	a = actionTitled(t, c.actions("Folder/Links.md", Range{Start: Position{0, char}, End: Position{0, char}}, nil), "Convert to wikilink ([Alpha](/Alpha.md) -> [[Alpha]])")
	if err := c.execute(a.Command); err != nil {
		t.Fatalf("convert: %v", err)
	}
	if got := c.vault.Read(t, "Folder/Links.md"); got != "See [[Beta#Second part|the beta]] and [[Alpha]] and [web](https://x.y).\n" {
		t.Fatalf("Links.md = %q", got)
	}
	final := c.vault.Read(t, "Folder/Links.md")
	c.change("Folder/Links.md", final, 3)
	_, char = positionOf(t, final, "[web]", 1)
	for _, act := range c.actions("Folder/Links.md", Range{Start: Position{0, char}, End: Position{0, char}}, nil) {
		if strings.HasPrefix(act.Title, "Convert to wikilink") {
			t.Fatalf("a web link was offered conversion: %q", act.Title)
		}
	}
}

func TestWriteAndRefreshQueryLinks(t *testing.T) {
	c := newTestClient(t, nil)
	c.openFromDisk("Hub.md")
	a := actionTitled(t, c.actions("Hub.md", pointRange(3), nil), "Write 1 match as a link below the block")
	if err := c.execute(a.Command); err != nil {
		t.Fatalf("write: %v", err)
	}
	want := "# Hub\n\n```bn-query\nstatus:draft\n```\n\n" + queryLinksOpen + "\n- [[Alpha]]\n" + queryLinksClose + "\n\n```bn-query\nnosuchfield:x\n```\n"
	if got := c.vault.Read(t, "Hub.md"); got != want {
		t.Fatalf("Hub.md = %q", got)
	}

	c = newTestClientWith(t, clientOptions{config: testConfig, files: map[string]string{
		"Hub.md": want, "Alpha.md": "---\nstatus: draft\n---\n", "Beta.md": "---\nstatus: draft\n---\n",
	}})
	c.openFromDisk("Hub.md")
	a = actionTitled(t, c.actions("Hub.md", pointRange(3), nil), "Refresh 2 matches as links below the block")
	if err := c.execute(a.Command); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	got := c.vault.Read(t, "Hub.md")
	if strings.Count(got, queryLinksOpen) != 1 || !strings.Contains(got, "- [[Alpha]]\n- [[Beta]]\n"+queryLinksClose) {
		t.Fatalf("Hub.md after refresh = %q", got)
	}
}

func TestFootnoteNavigationAndDiagnostics(t *testing.T) {
	files := testFiles()
	files["Notes.md"] = "Claim[^1] and another[^gone].\n\n[^1]: The source.\n"
	c := newTestClientWith(t, clientOptions{config: testConfig, files: files})
	text := c.openFromDisk("Notes.md")
	line, char := positionOf(t, text, "[^1]", 1)
	var defs []Location
	c.request("textDocument/definition", at(c.uri("Notes.md"), line, char), &defs)
	if len(defs) != 1 || defs[0].Range.Start.Line != 2 {
		t.Fatalf("definition = %+v", defs)
	}
	params := at(c.uri("Notes.md"), 2, 1)
	params["context"] = map[string]any{"includeDeclaration": true}
	var refs []Location
	c.request("textDocument/references", params, &refs)
	if len(refs) != 2 {
		t.Fatalf("references = %+v", refs)
	}
	d := findDiagnostic(t, c.diagnostics("Notes.md"), codeMissingFootnote)
	if !strings.Contains(d.Message, "[^gone]") {
		t.Fatalf("diagnostic = %+v", d)
	}
}

func TestAddAttachmentCommitsTheFileWithTheNote(t *testing.T) {
	c := newTestClient(t, nil)
	beta := c.openFromDisk("Beta.md")
	line, char := positionOf(t, beta, "Intro.", len("Intro."))
	var result attachmentResult
	rerr := c.request("workspace/executeCommand", map[string]any{"command": commandAddAttachment, "arguments": []any{addAttachmentArgs{
		URI: c.uri("Beta.md"), Position: Position{line, char}, Filename: "Screen Shot (1).png",
		Data: base64.StdEncoding.EncodeToString([]byte("PNGDATA")),
	}}}, &result)
	if rerr != nil {
		t.Fatalf("attach: %v", rerr)
	}
	if result.RelPath != "attachments/Screen Shot (1).png" || result.Reference != "![Screen Shot (1).png](attachments/Screen%20Shot%20%281%29.png)" {
		t.Fatalf("result = %+v", result)
	}
	data, err := os.ReadFile(filepath.Join(c.vault.Root, filepath.FromSlash(result.RelPath)))
	if err != nil || string(data) != "PNGDATA" {
		t.Fatalf("attachment = %q (%v)", data, err)
	}
	if got := c.vault.Read(t, "Beta.md"); !strings.Contains(got, "Intro."+result.Reference+"\n") {
		t.Fatalf("Beta.md = %q", got)
	}
	var history []json.RawMessage
	c.request("bn/history", map[string]any{}, &history)
	if len(history) == 0 || !strings.Contains(string(history[0]), "attach") {
		t.Fatalf("no journal entry for the attachment: %s", history)
	}
}

func TestSynthesisPreviewThenCreate(t *testing.T) {
	c := newTestClient(t, nil)
	args := synthesisArgs{Title: "Beta and Alpha", Draft: "They agree.", Sources: []string{c.uri("Beta.md"), c.uri("Alpha.md")}}
	preview := synthesisPreviewOf(t, c, args)
	if preview.RelPath != "Beta and Alpha.md" || !strings.Contains(preview.Markdown, "They agree.") || !strings.Contains(preview.Markdown, "[[Beta") {
		t.Fatalf("preview = %+v", preview)
	}
	if _, err := os.Stat(filepath.Join(c.vault.Root, "Beta and Alpha.md")); err == nil {
		t.Fatal("the preview wrote the note")
	}

	// A source edited after the preview makes its receipt stale.
	c.vault.Write(t, "Beta.md", c.vault.Read(t, "Beta.md")+"Edited.\n")
	args.Receipt = preview.Receipt
	if err := c.execute(&command{Command: commandCreateSynthesis, Arguments: []any{args}}); err == nil || !strings.Contains(err.Message, "preview again") {
		t.Fatalf("a stale synthesis = %v, want a refusal", err)
	}
	args.Receipt = ""
	preview = synthesisPreviewOf(t, c, args)
	args.Receipt = preview.Receipt
	if err := c.execute(&command{Command: commandCreateSynthesis, Arguments: []any{args}}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := c.vault.Read(t, "Beta and Alpha.md"); got != preview.Markdown {
		t.Fatalf("created note differs from its preview:\n%q\n%q", got, preview.Markdown)
	}
}

func synthesisPreviewOf(t *testing.T, c *testClient, args synthesisArgs) synthesisPreview {
	t.Helper()
	var preview synthesisPreview
	if err := c.request("bn/synthesisPreview", args, &preview); err != nil {
		t.Fatalf("preview: %v", err)
	}
	return preview
}

func TestMarkdownLinkAtFindsAdjacentLinksAndSkipsImages(t *testing.T) {
	text := "[a](A.md)[b](B.md) ![img](C.png) \\[no](D.md)"
	for _, tc := range []struct {
		offset int
		want   string
		ok     bool
	}{
		{1, "A.md", true},
		{10, "B.md", true},
		{22, "", false},
		{37, "", false},
	} {
		l, ok := markdownLinkAt(text, 0, tc.offset)
		if ok != tc.ok || l.target != tc.want {
			t.Fatalf("at %d: %+v %v, want %q %v", tc.offset, l, ok, tc.want, tc.ok)
		}
	}
}

func TestSaveViewRefusals(t *testing.T) {
	c := newTestClient(t, nil)
	save := func(a saveViewArgs) *rpcError {
		return c.execute(&command{Command: commandSaveView, Arguments: []any{a}})
	}
	if err := save(saveViewArgs{Name: "Review", Expr: "tag:alpha or tag:beta"}); err != nil {
		t.Fatal(err)
	}
	var receipt string
	for _, tc := range []struct{ name, expr, code string }{
		{"Review", "tag:beta", "duplicateView"},
		{"Invalid", "tag:alpha or", string(noteops.CodeInvalidRequest)},
	} {
		before, entries := c.vault.Read(t, config.FileName), viewHistory(t, c)
		err := save(saveViewArgs{Name: tc.name, Expr: tc.expr})
		if err == nil || err.Data == nil || err.Data.Code != tc.code {
			t.Fatalf("save %q: got %v, want %s", tc.expr, err, tc.code)
		}
		if after := c.vault.Read(t, config.FileName); after != before || !reflect.DeepEqual(entries, viewHistory(t, c)) {
			t.Fatalf("refusing %q changed the configuration or journal", tc.expr)
		}
		if tc.code == "duplicateView" {
			receipt = err.Data.Receipt
		}
	}
	checkConfirmedView(t, c, receipt)
}

func checkConfirmedView(t *testing.T, c *testClient, receipt string) {
	t.Helper()
	save := func(a saveViewArgs) *rpcError {
		return c.execute(&command{Command: commandSaveView, Arguments: []any{a}})
	}
	if err := save(saveViewArgs{Name: "Review", Expr: "tag:beta", Replace: true, Receipt: receipt}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.vault.Read(t, config.FileName), `query = "tag:beta"`) {
		t.Fatal("replacement was not written")
	}
	if err := save(saveViewArgs{Name: "Review", Expr: "tag:beta", Replace: true, Receipt: receipt}); err == nil || err.Data.Code != "conflict" {
		t.Fatalf("replayed confirmation: %v", err)
	}
}

func viewHistory(t *testing.T, c *testClient) []journal.Entry {
	t.Helper()
	entries, warnings, err := journal.ListEntries(noteops.JournalRoot(c.vault.Root))
	if err != nil || len(warnings) > 0 || len(entries) == 0 {
		t.Fatalf("journal: %v, %v, %v", entries, warnings, err)
	}
	return entries
}
