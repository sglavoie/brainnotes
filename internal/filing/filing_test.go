package filing

import (
	"reflect"
	"testing"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/sglavoie/brainnotes/internal/vaultfixture"
)

func buildIndex(t *testing.T, files map[string]string, mutate func(*Options)) *Index {
	t.Helper()
	fx := vaultfixture.New(t, vaultfixture.Options{Files: files})
	v, err := vault.Open(&config.Config{Vault: fx.Root})
	if err != nil {
		t.Fatalf("open vault: %v", err)
	}
	notes, err := v.Notes()
	if err != nil {
		t.Fatalf("notes: %v", err)
	}
	opts := Options{
		Root:          fx.Root,
		HomeNote:      "Home.md",
		InboxNote:     "Inbox.md",
		HubTypes:      []string{"hub"},
		HubProperties: []string{"categories", "area"},
		Exclude:       []string{"Archive", "Trash", "Templates", "Threads"},
	}
	if mutate != nil {
		mutate(&opts)
	}
	return Build(notes, nil, opts)
}

func unfiledPaths(ix *Index) []string {
	out := []string{}
	for _, ref := range ix.UnfiledNotes() {
		out = append(out, ref.RelPath)
	}
	return out
}

// baseVault is a small vault shaped like the real one: Home links an area and
// a category, notes reach hubs through properties or body links in either
// direction, and a person note is only reachable through an ordinary note.
func baseVault() map[string]string {
	return map[string]string{
		"Home.md":   "# Home\n\n- [[Career]]\n- [[Books]]\n",
		"Career.md": "---\ntype: hub\n---\n# Career\n",
		"Books.md":  "# Books\n\nSee also [[Reading List]].\n",
		// Books becomes a hub because a note names it in categories.
		"OAuth 2.0 Simplified.md": "---\ncategories:\n  - \"[[Books]]\"\n---\nBy [[Aaron Parecki]].\n",
		"Aaron Parecki.md":        "Wrote [[OAuth 2.0 Simplified]].\n",
		// Filed because the hub links to it (backward edge into a hub).
		"Reading List.md": "Books to read.\n",
		// Filed by its own body link to a connected hub.
		"Promotion.md": "Notes for [[Career]].\n",
		"Inbox.md":     "## Captures\n- something\n",
		// Excluded folder never appears in triage.
		"Threads/Chat.md": "loose\n",
		"Loose.md":        "No links at all.\n",
	}
}

func TestBuild_FilesThroughHubsInBothDirections(t *testing.T) {
	ix := buildIndex(t, baseVault(), nil)
	if !ix.Active() {
		t.Fatalf("index inactive: %q", ix.Diagnostic)
	}
	got := unfiledPaths(ix)
	want := []string{"Aaron Parecki.md", "Loose.md"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unfiled = %v, want %v", got, want)
	}
}

// The person note links to a book that is in Books. Two hops through an
// ordinary note do not file it: that is the Aaron Parecki rule.
func TestBuild_TwoHopsThroughOrdinaryNoteDoNotFile(t *testing.T) {
	ix := buildIndex(t, baseVault(), nil)
	if !ix.UnfiledRel("Aaron Parecki.md") {
		t.Fatal("Aaron Parecki.md should be unfiled")
	}
	files := baseVault()
	files["Aaron Parecki.md"] = "---\ncategories: \"[[People]]\"\n---\n"
	files["People.md"] = "---\ntype: hub\n---\nLinked from [[Home]].\n"
	ix = buildIndex(t, files, nil)
	if ix.UnfiledRel("Aaron Parecki.md") {
		t.Fatal("Aaron Parecki.md should be filed once it names a connected hub")
	}
}

func TestBuild_HubChainsConnect(t *testing.T) {
	files := baseVault()
	files["Career.md"] = "---\ntype: hub\n---\nSub-area: [[Engineering]]\n"
	files["Engineering.md"] = "---\ntype: hub\n---\n"
	files["Go.md"] = "---\narea: \"[[Engineering]]\"\n---\n"
	ix := buildIndex(t, files, nil)
	if ix.UnfiledRel("Go.md") {
		t.Fatalf("Go.md should be filed through Home → Career → Engineering; unfiled = %v", unfiledPaths(ix))
	}
}

func TestBuild_DisconnectedHubReportsGain(t *testing.T) {
	files := baseVault()
	files["Health.md"] = "---\ntype: hub\n---\n"
	files["Running.md"] = "---\narea: \"[[Health]]\"\n---\n"
	files["Sleep.md"] = "See [[Health]].\n"
	ix := buildIndex(t, files, nil)
	for _, rel := range []string{"Health.md", "Running.md", "Sleep.md"} {
		if !ix.UnfiledRel(rel) {
			t.Fatalf("%s should be unfiled while Health is disconnected", rel)
		}
	}
	hubs := ix.DisconnectedHubs()
	if len(hubs) != 1 || hubs[0].RelPath != "Health.md" || hubs[0].WouldFile != 3 {
		t.Fatalf("disconnected = %+v, want Health.md filing 3", hubs)
	}
}

// A note linking only into a disconnected hub stays unfiled: the hub itself
// does not reach Home.
func TestBuild_LinkIntoDisconnectedHubDoesNotFile(t *testing.T) {
	files := baseVault()
	files["Purpose.md"] = "---\ntype: hub\n---\n"
	files["Be Kind.md"] = "Part of [[Purpose]].\n"
	ix := buildIndex(t, files, nil)
	if !ix.UnfiledRel("Be Kind.md") {
		t.Fatal("Be Kind.md should be unfiled")
	}
}

func TestBuild_HomeMissingReportsNothingUnfiled(t *testing.T) {
	files := baseVault()
	delete(files, "Home.md")
	ix := buildIndex(t, files, nil)
	if ix.Active() || ix.Diagnostic != DiagnosticMissing {
		t.Fatalf("diagnostic = %q, want %q", ix.Diagnostic, DiagnosticMissing)
	}
	if n := len(ix.UnfiledNotes()); n != 0 {
		t.Fatalf("unfiled = %d, want 0 when Home is missing", n)
	}
}

func TestBuild_HomeRenamedIsMissing(t *testing.T) {
	files := baseVault()
	files["Start.md"] = files["Home.md"]
	delete(files, "Home.md")
	ix := buildIndex(t, files, nil)
	if ix.Diagnostic != DiagnosticMissing {
		t.Fatalf("diagnostic = %q, want missing after rename", ix.Diagnostic)
	}
	ix = buildIndex(t, files, func(o *Options) { o.HomeNote = "Start.md" })
	if !ix.Active() || !reflect.DeepEqual(unfiledPaths(ix), []string{"Aaron Parecki.md", "Loose.md"}) {
		t.Fatalf("renamed home: diag=%q unfiled=%v", ix.Diagnostic, unfiledPaths(ix))
	}
}

func TestBuild_DisabledWhenHomeUnset(t *testing.T) {
	ix := buildIndex(t, baseVault(), func(o *Options) { o.HomeNote = "" })
	if ix.Diagnostic != DiagnosticDisabled || len(ix.UnfiledNotes()) != 0 {
		t.Fatalf("diag=%q unfiled=%v", ix.Diagnostic, unfiledPaths(ix))
	}
}

func TestBuild_ExcludedFoldersAndInboxNeverListed(t *testing.T) {
	ix := buildIndex(t, baseVault(), nil)
	for _, rel := range []string{"Threads/Chat.md", "Inbox.md", "Home.md"} {
		if ix.UnfiledRel(rel) {
			t.Fatalf("%s must never be listed", rel)
		}
	}
}

func TestPreferredProperty_UsesHistory(t *testing.T) {
	files := baseVault()
	files["Go.md"] = "---\narea: \"[[Career]]\"\n---\n"
	files["Rust.md"] = "---\narea: \"[[Career]]\"\ncategories: \"[[Career]]\"\n---\n"
	ix := buildIndex(t, files, nil)
	order := []string{"categories", "area"}
	if got := ix.PreferredProperty("Career.md", order, "categories"); got != "area" {
		t.Fatalf("Career preferred = %q, want area", got)
	}
	if got := ix.PreferredProperty("Books.md", order, "categories"); got != "categories" {
		t.Fatalf("Books preferred = %q, want categories", got)
	}
	if got := ix.PreferredProperty("Loose.md", order, "categories"); got != "categories" {
		t.Fatalf("no-history preferred = %q, want fallback", got)
	}
}
