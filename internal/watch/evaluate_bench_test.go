package watch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/vault"
)

// benchViews mixes the costs a watch list can carry: frontmatter, tags, a
// graph-dependent query, a time-dependent one and a near: traversal.
var benchViews = []config.SavedView{
	{Name: "Drafts", Query: "status:draft"},
	{Name: "Group3", Query: "tag:group3"},
	{Name: "Orphans", Query: "orphan:true"},
	{Name: "Due", Query: "due<=today"},
	{Name: "Near", Query: "near:[[Research/Record00000]]<=2"},
}

// benchSnapshot writes a vault shaped like internal/web/e2e/performance-seed.mjs
// (linked Research records with status and tags) and loads it once.
func benchSnapshot(b *testing.B, count int) (*Store, *Snapshot) {
	b.Helper()
	root := b.TempDir()
	body := strings.Repeat("Measurements and supporting observations. ", 20)
	for i := range count {
		rel := filepath.Join(root, "Research", fmt.Sprintf("Record%05d.md", i))
		text := fmt.Sprintf("---\ntitle: Record%05d\nstatus: %s\ntags: [research, group%d]\n---\n\n# Observation %d\n\nCompare [[Research/Record%05d]].\n\n%s\n",
			i, map[bool]string{true: "draft", false: "reference"}[i%2 == 1], i%10, i, (i+1)%count, body)
		if err := os.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(rel, []byte(text), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	cfg := &config.Config{Vault: root, Views: benchViews}
	cfg.Frontmatter.Properties = map[string]config.PropertyDefinition{"due": {Type: config.KindDate}}
	v, err := vault.Open(cfg)
	if err != nil {
		b.Fatal(err)
	}
	notes, err := v.Notes()
	if err != nil {
		b.Fatal(err)
	}
	now := func() time.Time { return time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC) }
	store := NewStore(root, WithClock(now))
	snap := &Snapshot{Root: v.Root, Notes: notes, Config: cfg, Now: now}
	for _, view := range benchViews {
		if _, _, err := WatchView(context.Background(), store, snap, view.Name); err != nil {
			b.Fatal(err)
		}
	}
	return store, snap
}

// BenchmarkPending measures evaluating five watched views against an already
// loaded vault, as the Daily Brief does: one shared note set and graph.
// Recorded results live in docs/internals/watched-views.md.
func BenchmarkPending(b *testing.B) {
	for _, count := range []int{1000, 10000} {
		b.Run(fmt.Sprintf("notes=%d", count), func(b *testing.B) {
			store, snap := benchSnapshot(b, count)
			b.ResetTimer()
			for b.Loop() {
				// A fresh snapshot per run, so the graph is rebuilt each time as in a
				// request that is the first to need it.
				fresh := &Snapshot{Root: snap.Root, Notes: snap.Notes, Config: snap.Config, Now: snap.Now}
				if _, err := Pending(context.Background(), store, fresh); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
