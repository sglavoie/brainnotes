package web

import (
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// configRefreshInterval bounds how stale the published configuration may be
// when brainnotes.toml changes underneath the server: a hand edit, or a change
// another machine made and synchronization applied here. Writes made through
// this server republish at once (finishConfigWrite); this covers the rest.
const configRefreshInterval = 2 * time.Second

// configFreshness re-reads the configuration before a page or API request at
// most once per configRefreshInterval. Refresh reads two small files and
// republishes only when their bytes changed, so an idle vault costs a stat-sized
// read every two seconds of traffic. Static assets never depend on the
// configuration and skip the check.
type configFreshness struct {
	interval time.Duration
	now      func() time.Time
	last     atomic.Int64
}

func (f *configFreshness) due() bool {
	now := f.now().UnixNano()
	last := f.last.Load()
	if last != 0 && now-last < int64(f.interval) {
		return false
	}
	return f.last.CompareAndSwap(last, now)
}

func (srv *Server) withFreshConfig(next http.Handler) http.Handler {
	fresh := &configFreshness{interval: configRefreshInterval, now: time.Now}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/static/") && fresh.due() {
			// A failed read leaves the last valid configuration published and
			// is reported through /api/config/status, so a request never fails
			// on it.
			_ = srv.reloadConfig()
		}
		next.ServeHTTP(w, r)
	})
}
