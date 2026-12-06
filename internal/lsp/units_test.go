package lsp

import (
	"testing"
)

func TestLineIndexCountsUTF16(t *testing.T) {
	t.Parallel()
	text := "é☕😀x\nnext"
	li := newLineIndex(text)
	x := len("é☕😀")
	if got := li.position(x); got != (Position{Line: 0, Character: 4}) {
		t.Fatalf("position(x) = %+v, want character 4 (é=1, ☕=1, 😀=2)", got)
	}
	if got := li.offset(Position{Line: 0, Character: 4}); got != x {
		t.Fatalf("offset = %d, want %d", got, x)
	}
	if got := li.offset(Position{Line: 0, Character: 99}); got != len("é☕😀x") {
		t.Fatalf("a character past the line end should clamp to it, got %d", got)
	}
	if got := li.position(len(text)); got != (Position{Line: 1, Character: 4}) {
		t.Fatalf("end position = %+v", got)
	}
}

func TestParseDocLinksPlacesFrontmatterAndBodyLinks(t *testing.T) {
	t.Parallel()
	text := "---\nparent: \"[[Hub]]\"\nrelated:\n    - \"[[Deep]]\"\n---\n```\n[[Fenced]]\n```\nSee [[Beta#H|b]].\n"
	links := parseDocLinks(text)
	if len(links) != 3 {
		t.Fatalf("links = %+v, want Hub, Deep and Beta (the fenced one is masked)", links)
	}
	want := []struct{ raw, key string }{{"[[Hub]]", "parent"}, {"[[Deep]]", "related"}, {"[[Beta#H|b]]", ""}}
	for i, w := range want {
		got := links[i]
		if text[got.start:got.end] != w.raw || got.frontKey != w.key {
			t.Fatalf("link %d = %q in %q, want %q in %q", i, text[got.start:got.end], got.frontKey, w.raw, w.key)
		}
	}
}

func TestNoteLayoutKeepsAnUnclosedBlockAsBody(t *testing.T) {
	t.Parallel()
	if lay := noteLayout("---\nnot closed\n"); lay.bodyStart != 0 || lay.frontEnd != 0 {
		t.Fatalf("an unclosed block is body, got %+v", lay)
	}
	text := "\ufeff---\nk: v\n---\nbody"
	lay := noteLayout(text)
	if text[lay.bodyStart:] != "body" || text[lay.frontStart:lay.frontEnd] != "k: v\n" {
		t.Fatalf("layout %+v splits %q wrongly", lay, text)
	}
}

func TestQueryFencesFollowCommonMarkFences(t *testing.T) {
	t.Parallel()
	text := "# H\n````md\n```bn-query\nnot a block\n```\n````\n~~~ BN-QUERY\ntag:x\n~~~\n```bn-query\nopen to the end"
	fences := queryFences(text, 0)
	if len(fences) != 2 {
		t.Fatalf("fences = %+v, want the tilde block and the unclosed one", fences)
	}
	if got := text[fences[0].contentStart:fences[0].contentEnd]; got != "tag:x\n" {
		t.Fatalf("first block body = %q", got)
	}
	if got := text[fences[1].contentStart:fences[1].contentEnd]; got != "open to the end" {
		t.Fatalf("unclosed block body = %q", got)
	}
}

func TestValueStart(t *testing.T) {
	t.Parallel()
	for before, want := range map[string]int{
		"status: dr":   len("status: "),
		"  - ite":      len("  - "),
		"tags: [a, b":  len("tags: [a, "),
		`parent: "Hu`:  len("parent: "),
		"title: a - b": len("title: "),
	} {
		if got := valueStart(before); got != want {
			t.Errorf("valueStart(%q) = %d, want %d", before, got, want)
		}
	}
}

func TestURIRoundTrip(t *testing.T) {
	t.Parallel()
	path := "/tmp/vault/Folder/Café ☕ #1.md"
	got, ok := uriToPath(pathToURI(path))
	if !ok || got != path {
		t.Fatalf("round trip = %q, %v", got, ok)
	}
	if _, ok := uriToPath("untitled:Untitled-1"); ok {
		t.Fatal("an untitled buffer is not a vault file")
	}
}
