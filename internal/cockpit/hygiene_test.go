package cockpit

import (
	"reflect"
	"testing"

	"github.com/sglavoie/brainnotes/internal/config"
)

// tasksOfKind returns the queue tasks matching kind, preserving queue order.
func tasksOfKind(q Queue, kind RuleKind) []Task {
	out := make([]Task, 0)
	for _, task := range q.Tasks {
		if task.Kind == kind {
			out = append(out, task)
		}
	}
	return out
}

func TestRulePriorityAndTriageOnly(t *testing.T) {
	cases := []struct {
		kind       RuleKind
		priority   int
		triageOnly bool
	}{
		{RuleFrontmatterError, 10, true},
		{RuleSensitiveContent, 15, true},
		{RuleSchemaViolation, 20, false},
		{RuleBrokenTarget, 30, false},
		{RuleDuplicateTitle, 40, true},
		{RuleMissingReviewDate, 44, true},
		{RuleStaleStatus, 46, true},
		{RuleWIPLimit, 48, true},
		{RuleOrphanNote, 50, true},
		{RuleDeadEndNote, 60, true},
		{RuleLongTailValue, 70, true},
		{RuleHubNeedsSynthesis, 80, true},
		{RuleAIDailyReview, 90, true},
		{RuleKind("unknown_rule"), 100, true},
	}
	for _, tc := range cases {
		if got := rulePriority(tc.kind); got != tc.priority {
			t.Errorf("rulePriority(%q) = %d, want %d", tc.kind, got, tc.priority)
		}
		if got := ruleTriageOnly(tc.kind); got != tc.triageOnly {
			t.Errorf("ruleTriageOnly(%q) = %v, want %v", tc.kind, got, tc.triageOnly)
		}
	}
}

func TestBuildQueueOrphanAndDeadEndTasks(t *testing.T) {
	// Hub links to Leaf and Exempt: Hub has no inbound link (orphan) but has
	// outgoing links (not dead-end); Leaf has an inbound link (not orphan) but
	// no outgoing link (dead-end). Exempt also has no outgoing link, but its
	// boolean dead_end: false frontmatter suppresses only the dead-end task.
	v := newTestVault(t, map[string]string{
		"Hub.md":    "---\n---\n[[Leaf]] [[Exempt]]\n",
		"Leaf.md":   "---\n---\nJust text, no links.\n",
		"Exempt.md": "---\ndead_end: false\n---\nIntentionally terminal.\n",
	})

	got, err := BuildQueue(v, &config.Config{})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}

	orphans := tasksOfKind(got, RuleOrphanNote)
	if len(orphans) != 1 {
		t.Fatalf("orphan tasks = %#v, want exactly one", orphans)
	}
	orphan := orphans[0]
	if orphan.Title != "Orphan note: Hub" || orphan.Summary != "Hub has no inbound links" {
		t.Fatalf("orphan task title/summary = %q / %q", orphan.Title, orphan.Summary)
	}
	if orphan.Priority != 50 || !orphan.TriageOnly {
		t.Fatalf("orphan priority/triage = %d / %v, want 50 / true", orphan.Priority, orphan.TriageOnly)
	}
	if orphan.Count != 1 || !reflect.DeepEqual(affectedRels(orphan.Affected), []string{"Hub.md"}) {
		t.Fatalf("orphan affected = %#v", orphan.Affected)
	}
	if orphan.Affected[0].FileHash == "" {
		t.Fatalf("orphan affected file hash should be populated: %#v", orphan.Affected[0])
	}

	deadEnds := tasksOfKind(got, RuleDeadEndNote)
	if len(deadEnds) != 1 {
		t.Fatalf("dead-end tasks = %#v, want exactly one", deadEnds)
	}
	deadEnd := deadEnds[0]
	if deadEnd.Title != "Dead-end note: Leaf" || deadEnd.Summary != "Leaf has no outgoing links" {
		t.Fatalf("dead-end task title/summary = %q / %q", deadEnd.Title, deadEnd.Summary)
	}
	if deadEnd.Priority != 60 || !deadEnd.TriageOnly {
		t.Fatalf("dead-end priority/triage = %d / %v, want 60 / true", deadEnd.Priority, deadEnd.TriageOnly)
	}
	if !reflect.DeepEqual(affectedRels(deadEnd.Affected), []string{"Leaf.md"}) {
		t.Fatalf("dead-end affected = %#v", deadEnd.Affected)
	}
}

func TestBuildQueueLongTailValueTasks(t *testing.T) {
	// type=note is the dominant head (three notes), type=idea a lone rare value.
	// Only idea qualifies: it is rare (count 1 <= maxCount 2) and has a dominant
	// sibling to consolidate into (globalMax 3 >= headFactor 3 * 1). The common
	// head value type=note is not flagged.
	v := newTestVault(t, map[string]string{
		"A.md": "---\ntype: note\n---\n[[B]]\n",
		"B.md": "---\ntype: note\n---\n[[A]]\n",
		"D.md": "---\ntype: note\n---\n[[A]]\n",
		"C.md": "---\ntype: idea\n---\n[[A]]\n",
	})

	got, err := BuildQueue(v, &config.Config{})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}

	idea := findTask(t, got, RuleLongTailValue, "type = idea")
	if idea.Title != "Long-tail value: type = idea" {
		t.Fatalf("long-tail title = %q", idea.Title)
	}
	if idea.Priority != 70 || !idea.TriageOnly {
		t.Fatalf("long-tail priority/triage = %d / %v, want 70 / true", idea.Priority, idea.TriageOnly)
	}
	if idea.Count != 1 || !reflect.DeepEqual(affectedRels(idea.Affected), []string{"C.md"}) {
		t.Fatalf("long-tail idea affected = %#v", idea.Affected)
	}
	if idea.Affected[0].Location != "frontmatter.type" {
		t.Fatalf("long-tail affected location = %q, want frontmatter.type", idea.Affected[0].Location)
	}

	// The dominant head value must not be flagged.
	for _, task := range tasksOfKind(got, RuleLongTailValue) {
		if task.Detail == "type = note" {
			t.Fatalf("dominant head value type = note should not be flagged: %#v", task)
		}
	}
}

func TestBuildQueueLongTailHonorsLimit(t *testing.T) {
	// category=zzz is a dominant head (three notes), so the six distinct
	// single-use values all qualify as rare-with-a-head. Only the rarest five
	// survive the long-tail cap. With equal counts the tie-breaker is value
	// ascending, so the first value ("aaa") is dropped. The head itself is not
	// flagged.
	v := newTestVault(t, map[string]string{
		"1.md": "---\ncategory: aaa\n---\nx\n",
		"2.md": "---\ncategory: bbb\n---\nx\n",
		"3.md": "---\ncategory: ccc\n---\nx\n",
		"4.md": "---\ncategory: ddd\n---\nx\n",
		"5.md": "---\ncategory: eee\n---\nx\n",
		"6.md": "---\ncategory: fff\n---\nx\n",
		"7.md": "---\ncategory: zzz\n---\nx\n",
		"8.md": "---\ncategory: zzz\n---\nx\n",
		"9.md": "---\ncategory: zzz\n---\nx\n",
	})

	got, err := BuildQueue(v, &config.Config{})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}

	details := make([]string, 0)
	for _, task := range tasksOfKind(got, RuleLongTailValue) {
		details = append(details, task.Detail)
	}
	want := []string{
		"category = bbb",
		"category = ccc",
		"category = ddd",
		"category = eee",
		"category = fff",
	}
	if !reflect.DeepEqual(details, want) {
		t.Fatalf("long-tail details = %#v, want %#v", details, want)
	}
}

func TestBuildQueueLongTailSkipsCommonAndUniformValues(t *testing.T) {
	// Negative cases for the rarity + dominant-sibling rule:
	//   - author: every value is unique (all count 1, globalMax == count), so no
	//     value has a dominant sibling to consolidate into — none flagged.
	//   - status: active is common (count 3) and done is only slightly rarer
	//     (count 2); with headFactor 3 the head (3) is not >= 3*2, so even the
	//     rarer value is not flagged, and the head is never flagged either.
	v := newTestVault(t, map[string]string{
		"1.md": "---\nauthor: alice\nstatus: active\n---\nx\n",
		"2.md": "---\nauthor: bob\nstatus: active\n---\nx\n",
		"3.md": "---\nauthor: carol\nstatus: active\n---\nx\n",
		"4.md": "---\nauthor: dave\nstatus: done\n---\nx\n",
		"5.md": "---\nauthor: erin\nstatus: done\n---\nx\n",
	})

	got, err := BuildQueue(v, &config.Config{})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}

	if tasks := tasksOfKind(got, RuleLongTailValue); len(tasks) != 0 {
		details := make([]string, len(tasks))
		for i, task := range tasks {
			details[i] = task.Detail
		}
		t.Fatalf("expected no long-tail tasks, got %#v", details)
	}
}

func TestBuildQueueLongTailIgnoresConfiguredProperties(t *testing.T) {
	// type and kind each have a dominant head (note / essay, three notes) plus a
	// lone rare value (idea / poem) that qualifies as long-tail. Ignoring "type"
	// must drop only its long-tail task; "kind" must still flag as before, so the
	// ignore list neither over- nor under-skips.
	v := newTestVault(t, map[string]string{
		"A.md": "---\ntype: note\nkind: essay\n---\n[[B]]\n",
		"B.md": "---\ntype: note\nkind: essay\n---\n[[A]]\n",
		"D.md": "---\ntype: note\nkind: essay\n---\n[[A]]\n",
		"C.md": "---\ntype: idea\nkind: poem\n---\n[[A]]\n",
	})

	cfg := &config.Config{}
	cfg.Cockpit.LongTailIgnoreProperties = []string{"type"}

	got, err := BuildQueue(v, cfg)
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}

	details := make([]string, 0)
	for _, task := range tasksOfKind(got, RuleLongTailValue) {
		details = append(details, task.Detail)
		if task.Detail == "type = idea" {
			t.Fatalf("ignored property type should not be flagged: %#v", task)
		}
	}
	if !reflect.DeepEqual(details, []string{"kind = poem"}) {
		t.Fatalf("long-tail details = %#v, want [kind = poem]", details)
	}
}

func TestBuildQueueLongTailSkipsSchemaVocabularyAndWikilinks(t *testing.T) {
	// status has an allowed list and people holds wikilinks: a rare status or
	// a person named once is legitimate, so only kind = poem is flagged.
	v := newTestVault(t, map[string]string{
		"A.md": "---\nstatus: Backlog\npeople: [\"[[Ann]]\"]\nkind: essay\n---\n[[B]]\n",
		"B.md": "---\nstatus: Backlog\npeople: [\"[[Ann]]\"]\nkind: essay\n---\n[[A]]\n",
		"D.md": "---\nstatus: Backlog\npeople: [\"[[Ann]]\"]\nkind: essay\n---\n[[A]]\n",
		"C.md": "---\nstatus: In Progress\npeople: [\"[[Bob]]\"]\nkind: poem\n---\n[[A]]\n",
	})

	cfg := &config.Config{}
	cfg.Frontmatter.Properties = map[string]config.PropertyDefinition{
		"status": {Type: config.KindString, Allowed: []string{"Backlog", "In Progress"}},
		"people": {Type: config.KindList, Items: config.KindWikilink},
	}

	got, err := BuildQueue(v, cfg)
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}

	details := make([]string, 0)
	for _, task := range tasksOfKind(got, RuleLongTailValue) {
		details = append(details, task.Detail)
	}
	if !reflect.DeepEqual(details, []string{"kind = poem"}) {
		t.Fatalf("long-tail details = %#v, want [kind = poem]", details)
	}
}

func TestBuildQueueLongTailSkipsDateValues(t *testing.T) {
	// A bulk import leaves one dominant created date; the other dates (and any
	// date-valued key such as last) are naturally unique, not typos. Quoted
	// strings stay plain strings, so kind = poem proves the rule still runs.
	v := newTestVault(t, map[string]string{
		"A.md": "---\ncreated: 2026-01-01\nlast: 2026-01-01T10:00:00Z\nkind: essay\n---\n[[B]]\n",
		"B.md": "---\ncreated: 2026-01-01\nlast: 2026-01-01T10:00:00Z\nkind: essay\n---\n[[A]]\n",
		"C.md": "---\ncreated: 2026-01-01\nlast: 2026-01-01T10:00:00Z\nkind: essay\n---\n[[A]]\n",
		"D.md": "---\ncreated: 2026-02-03\nlast: 2026-02-03T09:00:00Z\nkind: poem\n---\n[[A]]\n",
	})

	got, err := BuildQueue(v, &config.Config{})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}

	details := make([]string, 0)
	for _, task := range tasksOfKind(got, RuleLongTailValue) {
		details = append(details, task.Detail)
	}
	if !reflect.DeepEqual(details, []string{"kind = poem"}) {
		t.Fatalf("long-tail details = %#v, want [kind = poem]", details)
	}
}

func TestBuildQueueHygieneTasksSortAfterCoreRules(t *testing.T) {
	// A broken target (priority 30) must sort before orphan (50), dead-end
	// (60), and long-tail (70) tasks in the assembled queue. type=note is the
	// dominant head (three notes) so the rare type=idea qualifies as a long-tail
	// value, guaranteeing the queue contains a RuleLongTailValue task.
	v := newTestVault(t, map[string]string{
		"Hub.md":  "---\ntype: note\n---\n[[Leaf]] [[Missing]]\n",
		"Leaf.md": "---\ntype: note\n---\nNo links.\n",
		"More.md": "---\ntype: note\n---\n[[Leaf]]\n",
		"Solo.md": "---\ntype: idea\n---\nNo links.\n",
	})

	got, err := BuildQueue(v, &config.Config{})
	if err != nil {
		t.Fatalf("BuildQueue: %v", err)
	}

	lastPriority := -1
	for _, task := range got.Tasks {
		if task.Priority < lastPriority {
			t.Fatalf("tasks not sorted by priority: %#v", taskKinds(got.Tasks))
		}
		lastPriority = task.Priority
	}

	// Sanity: the queue actually contains the hygiene kinds under test.
	for _, kind := range []RuleKind{RuleBrokenTarget, RuleOrphanNote, RuleDeadEndNote, RuleLongTailValue} {
		if len(tasksOfKind(got, kind)) == 0 {
			t.Fatalf("expected at least one %q task; kinds=%#v", kind, taskKinds(got.Tasks))
		}
	}
}
