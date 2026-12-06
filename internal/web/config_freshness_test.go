package web

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigFreshness_DueAtMostOncePerInterval(t *testing.T) {
	clock := time.Unix(100, 0)
	f := &configFreshness{interval: 2 * time.Second, now: func() time.Time { return clock }}
	if !f.due() {
		t.Fatal("the first request should refresh")
	}
	clock = clock.Add(time.Second)
	if f.due() {
		t.Fatal("a request inside the interval should not refresh")
	}
	clock = clock.Add(1500 * time.Millisecond)
	if !f.due() {
		t.Fatal("a request after the interval should refresh")
	}
}

// A brainnotes.toml change the server did not make itself, such as a setting
// synchronization applied from another machine, takes effect without a restart
// or a visit to Settings.
func TestConfigFreshness_PicksUpAnOutsideEdit(t *testing.T) {
	without := strings.Replace(filingTestConfigTOML, "[home]\nnote = \"Home.md\"\n", "", 1)
	ts, _, root := newPropertyServer(t, without, filingTestNotes())
	if resp := noRedirectGet(t, ts.URL+"/"); resp.StatusCode != http.StatusOK {
		t.Fatalf("/ before the edit = %d, want the Brief", resp.StatusCode)
	}
	if err := os.WriteFile(filepath.Join(root, "brainnotes.toml"), []byte(filingTestConfigTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(configRefreshInterval + 100*time.Millisecond)
	resp := noRedirectGet(t, ts.URL+"/")
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/n/home" {
		t.Fatalf("/ after the edit = %d %q, want 302 to /n/home", resp.StatusCode, resp.Header.Get("Location"))
	}
}
