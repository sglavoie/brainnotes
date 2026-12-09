package lsp

import (
	"reflect"
	"strings"
	"testing"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/noteops"
	"github.com/sglavoie/brainnotes/internal/properties"
)

func previewFor(t *testing.T, c *testClient, method string, params any) propertyPreview {
	t.Helper()
	var preview propertyPreview
	if err := c.request(method, params, &preview); err != nil || preview.Receipt == "" {
		t.Fatalf("%s: %+v, %v", method, preview, err)
	}
	return preview
}

func applyReceipt(c *testClient, name, receipt string) *rpcError {
	return c.execute(&command{Command: name, Arguments: []any{map[string]string{"receipt": receipt}}})
}

func TestPropertyMergePreviewApply(t *testing.T) {
	c := newTestClientWith(t, clientOptions{files: map[string]string{
		"A.md": "---\nlabels: [1, \"1\", old, new, keep, keep]\n---\nBody A\n",
		"B.md": "---\nlabels: old\n---\nBody B\n",
	}})
	c.vault.Write(t, "C.md", "---\nlabels: new\n---\nBody C\n")
	req := map[string]any{"key": "labels", "action": "merge-values", "from": []properties.TypedValue{{Kind: "int", Text: "1"}, {Kind: "string", Text: "old"}, {Kind: "string", Text: "new"}}, "to": properties.TypedValue{Kind: "string", Text: "new"}}
	p := previewFor(t, c, "bn/propertyPreview", req)
	if len(p.Notes) != 2 || len(p.Notes[0].Changes) != 1 || p.Notes[0].Changes[0].New.Text != "[new, 1, keep, keep]" || p.Notes[1].Changes[0].New.Text != "new" {
		t.Fatalf("merge preview: %+v", p)
	}
	checkDirtyMerge(t, c, p.Receipt)
	if err := applyReceipt(c, commandPropertyApply, p.Receipt); err != nil {
		t.Fatal(err)
	}
	checkMergedBuckets(t, c)
	if err := applyReceipt(c, commandPropertyApply, p.Receipt); err == nil || err.Data.Code != string(noteops.CodePreviewRequired) {
		t.Fatalf("replay: %v", err)
	}
}

func TestPropertyStaleAfterNewMatch(t *testing.T) {
	c := newTestClient(t, nil)
	req := map[string]any{"key": "status", "action": "rename-value", "from": properties.TypedValue{Kind: "string", Text: "draft"}, "to": properties.TypedValue{Kind: "string", Text: "done"}}
	p := previewFor(t, c, "bn/propertyPreview", req)
	c.vault.Write(t, "New.md", "---\nstatus: draft\n---\n")
	if err := applyReceipt(c, commandPropertyApply, p.Receipt); err == nil || err.Data.Code != string(noteops.CodePreviewStale) {
		t.Fatalf("new match: %v", err)
	}
	if !strings.Contains(c.vault.Read(t, "Alpha.md"), "status: draft") {
		t.Fatal("partially applied stale preview")
	}
}

func TestSchemaPreviewApply(t *testing.T) {
	c := newTestClient(t, nil)
	req := map[string]any{"key": "status", "definition": map[string]any{"type": "list", "items": "string", "allowed": []string{"draft", "done"}, "required": true}}
	p := previewFor(t, c, "bn/schemaPreview", req)
	original := c.openFromDisk(config.FileName)
	c.change(config.FileName, original+"# unsaved\n", 2)
	if err := applyReceipt(c, commandSchemaApply, p.Receipt); err == nil || err.Data.Code != codeUnsaved || !reflect.DeepEqual(err.Data.URIs, []string{c.uri(config.FileName)}) {
		t.Fatalf("dirty config: %v", err)
	}
	c.vault.Write(t, config.FileName, original+"# unsaved\n")
	if err := applyReceipt(c, commandSchemaApply, p.Receipt); err == nil || err.Data.Code != string(noteops.CodePreviewStale) {
		t.Fatalf("saved config: %v", err)
	}
	p = previewFor(t, c, "bn/schemaPreview", req)
	before := c.vault.Read(t, config.FileName)
	if err := applyReceipt(c, commandSchemaApply, p.Receipt); err != nil {
		t.Fatal(err)
	}
	after := c.vault.Read(t, config.FileName)
	if !reflect.DeepEqual(p.Diff, config.DiffText([]byte(before), []byte(after))) {
		t.Fatalf("preview does not match config patch: %+v", p.Diff)
	}
}

func checkDirtyMerge(t *testing.T, c *testClient, receipt string) {
	t.Helper()
	original := c.openFromDisk("A.md")
	c.change("A.md", original+"dirty", 2)
	err := applyReceipt(c, commandPropertyApply, receipt)
	if err == nil || err.Data.Code != codeUnsaved || !reflect.DeepEqual(err.Data.URIs, []string{c.uri("A.md")}) {
		t.Fatalf("dirty: %+v", err)
	}
	if c.vault.Read(t, "A.md") != original {
		t.Fatal("dirty refusal wrote the note")
	}
	c.notify("textDocument/didClose", map[string]any{"textDocument": map[string]string{"uri": c.uri("A.md")}})
}

func checkMergedBuckets(t *testing.T, c *testClient) {
	t.Helper()
	var buckets []propertyBucket
	if err := c.request("bn/propertyDetail", map[string]string{"key": "labels"}, &buckets); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, b := range buckets {
		if len(b.Notes) != b.Count || b.Value.Kind != "string" {
			t.Fatalf("unexpected value: %+v", b)
		}
		counts[b.Value.Text] = b.Count
	}
	if !reflect.DeepEqual(counts, map[string]int{"new": 3, "1": 1, "keep": 1}) {
		t.Fatalf("applied values: %v", counts)
	}
	if !strings.HasSuffix(c.vault.Read(t, "A.md"), "---\nBody A\n") {
		t.Fatal("changed body")
	}
}
