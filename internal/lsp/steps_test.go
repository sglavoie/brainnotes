package lsp

import (
	"testing"
	"time"
)

const stepsConfig = `[home]
note = "Home.md"

[frontmatter.properties.status]
type = "string"
allowed = ["Backlog", "Completed"]

[frontmatter.properties.last]
type = "date"

[cockpit]
review_date_property = "last"
`

func stepsClient(t *testing.T, config string) *testClient {
	return newTestClientWith(t, clientOptions{
		config: config,
		now:    func() time.Time { return time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local) },
		files: map[string]string{
			"Home.md":  "# Home\n\n```bn-query\nhas:next\n```\n",
			"Alpha.md": "---\nstatus: Backlog\nnext: Read [[Home|the plan]]\npinned: 1\nlast: 2026-01-02\n---\n\nBody  kept.\n",
		},
	})
}

func (c *testClient) step(cmd string, arg any) *rpcError {
	return c.execute(&command{Command: cmd, Arguments: []any{arg}})
}

func TestHomeRowsCarryTheNextStepShownAndAsWritten(t *testing.T) {
	c := stepsClient(t, stepsConfig)
	var home homeResult
	if err := c.request("bn/home", nil, &home); err != nil {
		t.Fatalf("bn/home: %v", err)
	}
	row := home.Sections[0].Notes[0]
	if row.Detail != "Read the plan" || row.Next != "Read [[Home|the plan]]" {
		t.Fatalf("row = %+v", row)
	}
}

func TestPreviewNamesTheHomeNote(t *testing.T) {
	c := stepsClient(t, stepsConfig)
	for rel, want := range map[string]bool{"Home.md": true, "Alpha.md": false} {
		var got previewResult
		if err := c.request("bn/preview", map[string]any{"uri": c.uri(rel)}, &got); err != nil || got.Home != want {
			t.Fatalf("%s: home = %v, want %v (%v)", rel, got.Home, want, err)
		}
	}
}

func TestNextStepReplacesTheStepAndStampsTheReviewDate(t *testing.T) {
	c := stepsClient(t, stepsConfig)
	if err := c.step(commandNextStep, nextStepArgs{URI: c.uri("Alpha.md"), Text: " 3 "}); err != nil {
		t.Fatal(err)
	}
	want := "---\nlast: 2026-12-30\nnext: \"3\"\npinned: 1\nstatus: Backlog\n---\n\nBody  kept.\n"
	if got := c.vault.Read(t, "Alpha.md"); got != want {
		t.Fatalf("Alpha.md = %q, want %q", got, want)
	}
	if err := c.step(commandNextStep, nextStepArgs{URI: c.uri("Alpha.md"), Text: "  "}); err == nil {
		t.Fatal("a blank step should be refused")
	}
}

func TestCompleteNoteDropsTheStepAndThePin(t *testing.T) {
	c := stepsClient(t, stepsConfig)
	if err := c.step(commandCompleteNote, uriArg{URI: c.uri("Alpha.md")}); err != nil {
		t.Fatal(err)
	}
	want := "---\nlast: 2026-12-30\nstatus: Completed\n---\n\nBody  kept.\n"
	if got := c.vault.Read(t, "Alpha.md"); got != want {
		t.Fatalf("Alpha.md = %q, want %q", got, want)
	}
}

func TestCompleteNoteNeedsAFinishedStatus(t *testing.T) {
	c := stepsClient(t, "")
	before := c.vault.Read(t, "Alpha.md")
	if err := c.step(commandCompleteNote, uriArg{URI: c.uri("Alpha.md")}); err == nil {
		t.Fatal("a vault with no Completed or Done status should refuse")
	}
	if got := c.vault.Read(t, "Alpha.md"); got != before {
		t.Fatalf("a refusal changed the note: %q", got)
	}
}
