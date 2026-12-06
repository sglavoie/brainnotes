package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sglavoie/brainnotes/internal/vaultfixture"
)

// TestFindFiledFalse_MatchesFilingFixture is the CLI third of the filing
// parity test; the Library and Graph thirds live in internal/web and assert
// the same vaultfixture.FilingUnfiled.
func TestFindFiledFalse_MatchesFilingFixture(t *testing.T) {
	root := t.TempDir()
	for rel, body := range vaultfixture.FilingFiles() {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	markVaultRoot(t, root, vaultfixture.FilingConfig)

	var titles []string
	for _, rel := range runFindOrdered(t, root, "find", "-q", "filed:false") {
		titles = append(titles, strings.TrimSuffix(filepath.Base(rel), ".md"))
	}
	if !slices.Equal(titles, vaultfixture.FilingUnfiled) {
		t.Fatalf("find -q filed:false = %v, want %v", titles, vaultfixture.FilingUnfiled)
	}

	hubs := runFindOrdered(t, root, "find", "-q", "hub:true")
	if want := []string{"Books.md", "Career.md", "Home.md"}; !slices.Equal(hubs, want) {
		t.Fatalf("find -q hub:true = %v, want %v", hubs, want)
	}
}

func TestFindFiled_WarnsWhenHomeUnset(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Loose.md"), []byte("loose\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	markVaultRoot(t, root, "")
	out := runFindRaw(t, root, "find", "-q", "filed:false")
	if !strings.Contains(out, "home.note is not set") || strings.Contains(out, "Loose.md") {
		t.Fatalf("output = %q, want the home.note warning and no matches", out)
	}
}
