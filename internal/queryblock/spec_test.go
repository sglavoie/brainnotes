package queryblock

import "testing"

func TestParseQueryBlock(t *testing.T) {
	spec := Parse("status:wip\nand tag:x\nSort: -modified\nlimit: 500\ntitle: Work\n")
	if spec.Expr != "status:wip and tag:x" || spec.Sort != "-modified" || spec.Limit != MaxLimit || spec.Title != "Work" || spec.Err != "" {
		t.Fatalf("spec = %+v", spec)
	}
	if spec := Parse("view: X\nstatus:wip"); spec.Err == "" {
		t.Fatal("a query and a view together should be refused")
	}
}

// A note says "modified desc"; the CLI says "modified:desc" or "-modified".
func TestSortSpellingAcceptsADirectionWord(t *testing.T) {
	for in, want := range map[string]string{
		"modified desc": "modified:desc",
		"title ASC":     "title:asc",
		"-title":        "-title",
		"title:desc":    "title:desc",
		"title":         "title",
		"made up words": "made up words",
	} {
		if got := SortSpelling(in); got != want {
			t.Errorf("SortSpelling(%q) = %q, want %q", in, got, want)
		}
	}
}
