package lsp

import (
	"strings"
	"testing"

	"github.com/sglavoie/brainnotes/internal/brief"
	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/vaultfixture"
)

// briefNow asks for today's Brief and returns it with its card for slot.
func briefNow(t *testing.T, c *testClient, slot string) (briefResult, briefCard) {
	t.Helper()
	var b briefResult
	if err := c.request("bn/brief", nil, &b); err != nil {
		t.Fatalf("bn/brief: %v", err)
	}
	for _, card := range b.Cards {
		if card.Slot == slot {
			return b, card
		}
	}
	return b, briefCard{}
}

func briefCommand(c *testClient, name, id string) *rpcError {
	return c.execute(&command{Command: name, Arguments: []any{briefCardArgs{ID: id}}})
}

func TestBriefOpenCountsTheOpen(t *testing.T) {
	c := newTestClient(t, nil)
	before, cont := briefNow(t, c, "continue")
	if cont.ID == "" {
		t.Fatalf("no Continue card in %+v", before.Cards)
	}
	if err := briefCommand(c, commandBriefOpen, cont.ID); err != nil {
		t.Fatalf("briefOpen: %v", err)
	}
	if after, _ := briefNow(t, c, "continue"); after.Opens7d != before.Opens7d+1 {
		t.Fatalf("opens %d -> %d, want one more", before.Opens7d, after.Opens7d)
	}
}

func TestBriefAnotherReplacesTheCard(t *testing.T) {
	c := newTestClient(t, nil)
	_, cont := briefNow(t, c, "continue")
	if err := briefCommand(c, commandBriefAnother, cont.ID); err != nil {
		t.Fatalf("briefAnother: %v", err)
	}
	if _, now := briefNow(t, c, "continue"); now.Source.RelPath == cont.Source.RelPath {
		t.Fatalf("Another kept Continue on %s", cont.Source.RelPath)
	}
	// The replaced card is gone: acting on it says so rather than acting on another.
	if err := briefCommand(c, commandBriefOpen, cont.ID); err == nil || !strings.Contains(err.Message, "no longer") {
		t.Fatalf("open of a replaced card = %v", err)
	}
}

func TestConnectionPairOpensAtTheMentions(t *testing.T) {
	v := vaultfixture.New(t, vaultfixture.Options{Config: testConfig, Files: map[string]string{
		"Source.md":    "---\ntitle: Source\n---\n\nOpening prose.\n\nThis part leans on [[Bridge]] heavily.\n",
		"Candidate.md": "# Candidate\n\nIntro.\n\n## Detail\n\nAlso about [[Bridge]].\n",
		"Bridge.md":    "Links [[Source]] and [[Candidate]].\n",
	}})
	cfg, err := config.Load(config.LoadOptions{VaultFlag: v.Root})
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	s, err := NewServer(Options{Config: cfg, Command: "bn lsp"})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	if _, err := s.ws.snapshot(s.docs); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	card := brief.Card{
		Slot: brief.SlotConnect, Source: brief.NoteRef{RelPath: "Source.md", Title: "Source"},
		Candidate: &brief.NoteRef{RelPath: "Candidate.md", Title: "Candidate"},
		Metadata:  brief.CandidateMetadata{Bridge: "Bridge"},
	}
	pair := s.connectionPair(card)
	if len(pair) != 2 || pair[0].Range.Start.Line != 6 || pair[1].Range.Start.Line != 6 {
		t.Fatalf("pair = %+v, want both notes at their [[Bridge]] line 6", pair)
	}
	if !strings.HasSuffix(pair[1].URI, "Candidate.md") {
		t.Fatalf("second of the pair is %s, want the candidate", pair[1].URI)
	}
}
