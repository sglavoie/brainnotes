package mdsection

import "testing"

func TestSection(t *testing.T) {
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
		section, heading, ok := Section(body, tc.fragment)
		if section != tc.section || heading != tc.heading || ok != tc.ok {
			t.Fatalf("Section(%q) = %q, %q, %v; want %q, %q, %v",
				tc.fragment, section, heading, ok, tc.section, tc.heading, tc.ok)
		}
	}
}

func TestHeadingsSkipFencedCode(t *testing.T) {
	t.Parallel()
	body := "# One\n```\n# not a heading\n```\n## Two words ##\n"
	got := Headings(body)
	want := []Heading{{Line: 0, Level: 1, Text: "One"}, {Line: 4, Level: 2, Text: "Two words"}}
	if len(got) != len(want) {
		t.Fatalf("Headings = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Headings[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestMatchesAcceptsTheSlug(t *testing.T) {
	t.Parallel()
	if !Matches("Key ideas", "key-ideas") || !Matches("Key ideas", " KEY   ideas ") {
		t.Fatal("a heading should match its slug and its case-folded text")
	}
	if Matches("Key ideas", "") {
		t.Fatal("an empty fragment names no heading")
	}
}
