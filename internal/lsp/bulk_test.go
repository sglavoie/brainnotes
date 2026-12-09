package lsp

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/sglavoie/brainnotes/internal/noteops"
)

func TestBulkOperations(t *testing.T) {
	for _, tc := range []struct{ op, key, value, after string }{
		{"set", "status", "true", "true"}, {"add", "tags", "z", "[x, y, z]"}, {"remove", "tags", "x", "[y]"}, {"unset", "status", "", ""},
	} {
		t.Run(tc.op, func(t *testing.T) {
			original := "---\nstatus: draft\ntags: [x, y]\n---\nBody draft\r\n"
			c := newTestClientWith(t, clientOptions{config: testConfig, files: map[string]string{"A.md": original, "B.md": original, "C.md": original}})
			req := map[string]any{"op": tc.op, "key": tc.key, "uris": []string{c.uri("A.md"), c.uri("B.md"), c.uri("A.md")}}
			if tc.op != "unset" {
				req["value"] = tc.value
			}
			p := previewFor(t, c, "bn/bulkPreview", req)
			if len(p.Notes) != 2 || p.Notes[0].Changes[0].New.Text != tc.after {
				t.Fatalf("preview: %+v", p)
			}
			if err := applyReceipt(c, commandBulkApply, p.Receipt); err != nil {
				t.Fatal(err)
			}
			checkBulkSelection(t, c, original)
			if replay := applyReceipt(c, commandBulkApply, p.Receipt); replay == nil {
				t.Fatal("receipt replayed")
			}
		})
	}
}

func TestBulkStaleAndUnsaved(t *testing.T) {
	c := newTestClient(t, nil)
	req := map[string]any{"op": "set", "key": "status", "value": "done", "uris": []string{c.uri("Alpha.md"), c.uri("Beta.md")}}
	p := previewFor(t, c, "bn/bulkPreview", req)
	b := c.openFromDisk("Beta.md")
	c.change("Beta.md", b+"dirty", 2)
	if e := applyReceipt(c, commandBulkApply, p.Receipt); e == nil || e.Data.Code != codeUnsaved || !slices.Equal(e.Data.URIs, []string{c.uri("Beta.md")}) {
		t.Fatalf("unsaved: %v", e)
	}
	c.vault.Write(t, "Beta.md", b+"dirty")
	if e := applyReceipt(c, commandBulkApply, p.Receipt); e == nil || e.Data.Code != string(noteops.CodePreviewStale) {
		t.Fatalf("stale: %v", e)
	}
	if !strings.Contains(c.vault.Read(t, "Alpha.md"), "status: draft") {
		t.Fatal("partial stale write")
	}
	p = previewFor(t, c, "bn/bulkPreview", req)
	c.vault.Write(t, "brainnotes.local.toml", "# changed layer\n")
	if e := applyReceipt(c, commandBulkApply, p.Receipt); e == nil || e.Data.Code != string(noteops.CodePreviewStale) {
		t.Fatalf("config: %v", e)
	}
}

func TestReplaceEmptyScopes(t *testing.T) {
	c := newTestClientWith(t, clientOptions{files: testFiles(), bn: func(context.Context, ...string) (string, error) {
		t.Error("explicit empty scope invoked bn")
		return emptyReplace, nil
	}})
	for _, scope := range []map[string]any{{"uris": []string{}}, {"expr": "tag:missing"}} {
		scope["key"] = "status"
		scope["from"] = "draft"
		scope["to"] = "done"
		var p replacePreview
		if e := c.request("bn/replacePreview", scope, &p); e != nil || p.Changed || p.Text != emptyReplace {
			t.Fatalf("empty: %+v %v", p, e)
		}
		if e := applyReceipt(c, commandReplaceValues, p.Receipt); e != nil {
			t.Fatal(e)
		}
	}
	for _, scope := range []map[string]any{{"uris": nil}, {"expr": nil}, {"uris": []string{}, "expr": ""}} {
		scope["key"] = "status"
		scope["from"] = "draft"
		scope["to"] = "done"
		if e := c.request("bn/replacePreview", scope, nil); e == nil {
			t.Fatalf("accepted malformed scope %v", scope)
		}
	}
}

func TestReplaceRechecksQueryBeforeApply(t *testing.T) {
	c := newTestClientWith(t, clientOptions{config: testConfig, files: testFiles(), bn: func(_ context.Context, args ...string) (string, error) {
		if !slices.Contains(args, "--dry-run") {
			t.Error("stale preview reached write")
		}
		return "--- Alpha.md\nfrontmatter[status]: draft -> done\nwould replace 1 file(s)", nil
	}})
	req := map[string]string{"key": "status", "from": "draft", "to": "done", "expr": "status:draft"}
	p := previewFor(t, c, "bn/replacePreview", req)
	original := c.openFromDisk("Alpha.md")
	c.change("Alpha.md", original+"dirty", 2)
	if e := applyReceipt(c, commandReplaceValues, p.Receipt); e == nil || e.Data.Code != codeUnsaved {
		t.Fatalf("dirty: %v", e)
	}
	c.notify("textDocument/didClose", map[string]any{"textDocument": map[string]string{"uri": c.uri("Alpha.md")}})
	c.vault.Write(t, "Alpha.md", "# no longer matches\n")
	if e := applyReceipt(c, commandReplaceValues, p.Receipt); e == nil || e.Data.Code != string(noteops.CodeConflict) {
		t.Fatalf("query became empty: %v", e)
	}
}

func checkBulkSelection(t *testing.T, c *testClient, original string) {
	t.Helper()
	a := c.vault.Read(t, "A.md")
	if a == original || !strings.HasSuffix(a, "Body draft\r\n") || a != c.vault.Read(t, "B.md") || c.vault.Read(t, "C.md") != original {
		t.Fatalf("bulk result %q", a)
	}
}

func TestReplaceRechecksEmptyPreview(t *testing.T) {
	for _, tc := range []struct{ output, wantCode string }{
		{"\nwould replace 0 file(s)\n", ""},
		{"--- Alpha.md\nfrontmatter[status]: draft -> done\nwould replace 1 file(s)", "conflict"},
	} {
		c := newTestClientWith(t, clientOptions{files: testFiles(), bn: func(_ context.Context, args ...string) (string, error) {
			if !slices.Contains(args, "--dry-run") || !strings.HasSuffix(args[len(args)-1], "/Alpha.md") {
				t.Errorf("unexpected command: %q", args)
			}
			return tc.output, nil
		}})
		req := map[string]string{"key": "status", "from": "draft", "to": "done", "expr": "tag:new"}
		p := previewFor(t, c, "bn/replacePreview", req)
		c.vault.Write(t, "Alpha.md", "---\ntags: [new]\nstatus: draft\n---\nBody\n")
		e := applyReceipt(c, commandReplaceValues, p.Receipt)
		if tc.wantCode == "" {
			if e != nil {
				t.Fatal(e)
			}
		} else if e == nil || e.Data.Code != tc.wantCode {
			t.Fatalf("new change: %v", e)
		}
	}
}
