package lsp

import (
	"reflect"
	"slices"
	"testing"
)

func sideViewClient(t *testing.T) *testClient {
	files := filingFiles()
	files["Home.md"] = "# Home\n\n[[Projects]]\n\n## Loose ends\n\n```bn-query\nfiled:false\n```\n\n```bn-query\ntitle: Broken\nnosuchfield:x\n```\n"
	files["Pinned.md"] = "---\npinned: 2\n---\n\nSee [[Projects]] for the roadmap.\n"
	files["Inbox.md"] = "- a capture\n"
	return newTestClientWith(t, clientOptions{config: filingConfig, files: files})
}

func TestPinnedView(t *testing.T) {
	c := sideViewClient(t)
	var pinned []viewNote
	if err := c.request("bn/pinned", nil, &pinned); err != nil || len(pinned) != 1 || pinned[0].RelPath != "Pinned.md" || pinned[0].Detail != "#2" {
		t.Fatalf("bn/pinned = %+v (%v)", pinned, err)
	}
}

func TestHomeView(t *testing.T) {
	c := sideViewClient(t)
	var home homeResult
	if err := c.request("bn/home", nil, &home); err != nil {
		t.Fatalf("bn/home: %v", err)
	}
	if !home.Active || home.Home == nil || home.Inbox == nil || len(home.Sections) != 2 {
		t.Fatalf("bn/home = %+v, want Home, the inbox and two sections", home)
	}
	// The first is titled by the heading above it and lists Loose, the one
	// unfiled note; the second by its title: option, and it fails.
	loose, broken := home.Sections[0], home.Sections[1]
	got := []any{loose.Title, loose.Total, loose.Error, broken.Title, broken.Error != ""}
	if want := []any{"Loose ends", 1, "", "Broken", true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("sections = %+v, want %v", home.Sections, want)
	}
}

func TestFixesView(t *testing.T) {
	c := sideViewClient(t)
	var fixes []fixTask
	if err := c.request("bn/fixes", nil, &fixes); err != nil {
		t.Fatalf("bn/fixes: %v", err)
	}
	deadEnd := slices.ContainsFunc(fixes, func(f fixTask) bool {
		return len(f.Actions) == 3 && f.Actions[0].Action == cockpitExemptDeadEnd && len(f.Notes) == 1
	})
	if !deadEnd {
		t.Fatalf("bn/fixes = %+v, want a dead-end task with its exemption and the two triage actions", fixes)
	}
}

func TestBacklinksView(t *testing.T) {
	c := sideViewClient(t)
	c.openFromDisk("Projects.md")
	var links []backlink
	if err := c.request("bn/backlinks", map[string]any{"uri": c.uri("Projects.md")}, &links); err != nil || len(links) != 3 {
		t.Fatalf("bn/backlinks = %+v (%v), want Filed, Home and Pinned", links, err)
	}
	if l := links[2]; l.Title != "Pinned" || l.Line != "See [[Projects]] for the roadmap." || l.Range.Start.Line != 4 {
		t.Fatalf("backlink = %+v, want Pinned's line", l)
	}
}
