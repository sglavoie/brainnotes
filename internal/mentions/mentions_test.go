package mentions

import (
	"reflect"
	"testing"
)

func texts(ms []Mention) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.Key+"="+m.Text)
	}
	return out
}

func TestFindMatchesWholeWordsIgnoringCase(t *testing.T) {
	m := NewMatcher([]Title{{Key: "a", Title: "Deep Work"}, {Key: "b", Title: "Zettel Kasten"}})
	body := "I read deep work last year. A zettel kasten helps; Zettel Kastens do not count.\n"
	got := texts(m.Find(body))
	want := []string{"a=deep work", "b=zettel kasten"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestFindSkipsWhatIsNotProse(t *testing.T) {
	m := NewMatcher([]Title{{Key: "a", Title: "Deep Work"}})
	body := "# Deep Work\n  ## On Deep Work today\n#Deep Work is a tag, not a heading\n" +
		"[[Deep Work]] and ![[Deep Work]] and `Deep Work` and [Deep Work](https://x.test/Deep Work)\n" +
		"https://example.test/deep-work <!-- Deep Work -->\n\n```\nDeep Work\n```\n\n    Deep Work indented\n\nFinally Deep Work.\n"
	got := m.Find(body)
	if len(got) != 2 || got[0].Start != 37 || got[1].Start < len(body)-12 {
		t.Fatalf("want the tag line and final prose mentions, got %+v", got)
	}
}

func TestFindPrefersTheLongestTitle(t *testing.T) {
	m := NewMatcher([]Title{{Key: "short", Title: "Deep Work"}, {Key: "long", Title: "Deep Work Habits"}})
	got := texts(m.Find("My deep work habits are fine, deep work is hard.\n"))
	want := []string{"long=deep work habits", "short=deep work"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestEligible(t *testing.T) {
	for title, want := range map[string]bool{
		"Go":           false, // too short
		"2026-12-06":   false, // no letter
		"C++ Notes":    true,
		"Notes on C++": false, // ends on punctuation
		"Café":         true,
		"(Draft) Plan": false,
	} {
		if got := Eligible(title); got != want {
			t.Errorf("Eligible(%q) = %v, want %v", title, got, want)
		}
	}
}

func TestTitlesFoldingAlikeAreDropped(t *testing.T) {
	m := NewMatcher([]Title{{Key: "a", Title: "Reading List"}, {Key: "b", Title: "reading list"}})
	if got := m.Find("my reading list\n"); len(got) != 0 {
		t.Fatalf("an ambiguous title must not be reported, got %+v", got)
	}
}

func TestFindIgnoresAccentForm(t *testing.T) {
	m := NewMatcher([]Title{{Key: "a", Title: "Café Notes"}})
	// The body spells é as e + combining acute.
	if got := m.Find("my café notes\n"); len(got) != 1 {
		t.Fatalf("want one mention across Unicode forms, got %+v", got)
	}
}

func TestOneWordTitlesNeedTheirCaseAndNoSentenceStart(t *testing.T) {
	m := NewMatcher([]Title{
		{Key: "gh", Title: "GitHub"}, {Key: "sec", Title: "Security"},
		{Key: "find", Title: "find"}, {Key: "tf", Title: "Terraform"},
	})
	body := "Security is hard. I push to GitHub and github alike.\n" +
		"- Terraform at a bullet start.\n| Security | cell |\nWe find that our Security team uses Terraform.\n"
	got := texts(m.Find(body))
	want := []string{"gh=GitHub", "sec=Security", "tf=Terraform"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v (lowercase title never, wrong case never, titlecase not at a sentence start)", got, want)
	}
}
