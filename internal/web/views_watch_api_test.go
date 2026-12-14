package web

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/sglavoie/brainnotes/internal/config"
	"github.com/sglavoie/brainnotes/internal/vault"
	"github.com/sglavoie/brainnotes/internal/watch"
)

const watchTestGamma = "---\nstatus: draft\ntitle: Gamma\n---\nGamma body.\n"

func getWatches(t *testing.T, baseURL string) watchesResponse {
	t.Helper()
	resp, err := http.Get(baseURL + viewsWatchesAPIRoutePath) // #nosec G107 -- test-only local URL
	if err != nil {
		t.Fatalf("GET watches: %v", err)
	}
	raw := readResponseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("watches status = %d, body %q", resp.StatusCode, raw)
	}
	var payload watchesResponse
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("decode watches %q: %v", raw, err)
	}
	return payload
}

func postWatch(t *testing.T, baseURL string, req watchRequest) (int, watchesResponse) {
	t.Helper()
	status, raw := postProperty(t, baseURL, viewsWatchAPIRoutePath, propertyTestToken, req)
	var payload watchesResponse
	if status == http.StatusOK {
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			t.Fatalf("decode watch body %q: %v", raw, err)
		}
	}
	return status, payload
}

func mustPostWatch(t *testing.T, baseURL string, req watchRequest) watchesResponse {
	t.Helper()
	status, payload := postWatch(t, baseURL, req)
	if status != http.StatusOK {
		t.Fatalf("%s %q status = %d", req.Action, req.Name, status)
	}
	return payload
}

func newRelPaths(review watchReview) []string {
	out := []string{}
	for _, n := range review.New {
		out = append(out, n.RelPath)
	}
	return out
}

func viewWatched(t *testing.T, baseURL, name string) bool {
	t.Helper()
	for _, v := range getViews(t, baseURL).Views {
		if v.Name == name {
			return v.Watched
		}
	}
	t.Fatalf("view %q not listed", name)
	return false
}

// expectNew fails unless review's new notes are exactly want, in order.
func expectNew(t *testing.T, step string, review watchReview, want ...string) {
	t.Helper()
	got := newRelPaths(review)
	if len(got) != len(want) {
		t.Fatalf("%s: new = %v, want %v", step, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: new = %v, want %v", step, got, want)
		}
	}
}

func addWatchTestNote(t *testing.T, srv *Server, root, rel, body string) {
	t.Helper()
	writeTestFile(t, root, rel, body)
	srv.state.invalidate()
}

func TestViewWatchWorkflow(t *testing.T) {
	ts, srv, root := newViewsFixtureServer(t)

	if got := getWatches(t, ts.URL).Watches; len(got) != 0 || viewWatched(t, ts.URL, "Active") {
		t.Fatalf("fresh watches = %#v", got)
	}
	watched := mustPostWatch(t, ts.URL, watchRequest{Action: "watch", Name: "active"})
	if watched.View != "Active" || len(watched.Watches) != 1 || watched.Watches[0].Matches != 2 {
		t.Fatalf("watch response = %#v", watched)
	}
	expectNew(t, "after watch", watched.Watches[0])
	if !viewWatched(t, ts.URL, "Active") {
		t.Fatal("views API does not report Active as watched")
	}

	addWatchTestNote(t, srv, root, "Gamma.md", watchTestGamma)
	review := getWatches(t, ts.URL).Watches[0]
	expectNew(t, "after adding Gamma", review, "Gamma.md")
	if review.New[0].Title != "Gamma" || review.New[0].Path == "" {
		t.Fatalf("Gamma entry = %#v", review.New[0])
	}

	addWatchTestNote(t, srv, root, "Delta.md", "---\nstatus: draft\ntitle: Delta\n---\nDelta.\n")
	fingerprint := review.Fingerprint
	partial := mustPostWatch(t, ts.URL, watchRequest{Action: "acknowledge", Name: "Active", Paths: []string{"Gamma.md"}, Fingerprint: fingerprint})
	expectNew(t, "after acknowledging Gamma", partial.Watches[0], "Delta.md")
	all := mustPostWatch(t, ts.URL, watchRequest{Action: "acknowledge", Name: "Active"})
	expectNew(t, "after acknowledging all", all.Watches[0])

	expectUnwatch(t, ts.URL, "Active")
}

// redefineView changes name's query through the views API, as another tab would.
func redefineView(t *testing.T, srv *Server, baseURL, name, query string) {
	t.Helper()
	preview := previewView(t, baseURL, viewMutationRequest{Op: viewOpUpsert, Name: name, View: &viewDefinition{Query: query}})
	if status, _ := applyView(t, baseURL, preview.PreviewID); status != http.StatusOK {
		t.Fatalf("redefine %q status = %d", name, status)
	}
	srv.state.invalidate()
}

// briefRow is the single Since-review row the Brief would render now.
func briefRow(t *testing.T, srv *Server) watchReview {
	t.Helper()
	items := briefPage(t, srv).SinceReviewItems()
	if len(items) != 1 {
		t.Fatalf("brief rows = %#v", items)
	}
	return items[0]
}

// A Brief row binds its acknowledgement to the definition it displayed: once
// the query changes, an active or redefined row is refused with a conflict and
// the baseline is untouched; a freshly rendered redefined row still adopts.
func TestBriefWatchRejectsStaleDefinition(t *testing.T) {
	ts, srv, root := newViewsFixtureServer(t)
	statePath := filepath.Join(root, ".bnotes", "watches.json")
	mustPostWatch(t, ts.URL, watchRequest{Action: "watch", Name: "Active"})
	addWatchTestNote(t, srv, root, "Gamma.md", watchTestGamma)
	addWatchTestNote(t, srv, root, "Omega.md", "---\nstatus: done\ntitle: Omega\n---\nOmega.\n")
	active := briefRow(t, srv)
	if active.Status != watch.StatusActive || active.Fingerprint == "" {
		t.Fatalf("active row = %#v", active)
	}
	body := getBrief(t, ts.URL)
	if !strings.Contains(body, `data-since-review-fingerprint="`+active.Fingerprint+`"`) {
		t.Fatal("brief row does not carry its definition fingerprint")
	}

	redefineView(t, srv, ts.URL, "Active", "status:done")
	expectStaleAck(t, ts.URL, statePath, "stale active row", watchRequest{Action: "acknowledge", Name: "Active", Paths: newRelPaths(active), Fingerprint: active.Fingerprint})

	redefined := briefRow(t, srv)
	if redefined.Status != watch.StatusRedefined || redefined.Fingerprint == active.Fingerprint {
		t.Fatalf("redefined row = %#v", redefined)
	}
	redefineView(t, srv, ts.URL, "Active", "status:draft OR status:done")
	expectStaleAck(t, ts.URL, statePath, "stale redefined row", watchRequest{Action: "acknowledge", Name: "Active", Fingerprint: redefined.Fingerprint})

	fresh := briefRow(t, srv)
	adopted := mustPostWatch(t, ts.URL, watchRequest{Action: "acknowledge", Name: "Active", Fingerprint: fresh.Fingerprint})
	if got := adopted.Watches[0]; got.Status != watch.StatusActive || got.Matches != 4 {
		t.Fatalf("adopted review = %#v", got)
	}
	expectNew(t, "after adopting", adopted.Watches[0])
}

// A row rendered for query A stays refused after the view goes to B, B is
// adopted, and A is restored: its fingerprint matches the current query again,
// but the stored baseline is B's, so a partial acknowledgement would replace
// it wholesale and clear notes the row never showed.
func TestBriefPartialReviewRejectsRestoredDefinition(t *testing.T) {
	ts, srv, root := newViewsFixtureServer(t)
	statePath := filepath.Join(root, ".bnotes", "watches.json")
	mustPostWatch(t, ts.URL, watchRequest{Action: "watch", Name: "Active"})
	addWatchTestNote(t, srv, root, "Gamma.md", watchTestGamma)
	old := briefRow(t, srv)
	expectNew(t, "query A", old, "Gamma.md")

	redefineView(t, srv, ts.URL, "Active", "status:done")
	mustPostWatch(t, ts.URL, watchRequest{Action: "acknowledge", Name: "Active", Fingerprint: briefRow(t, srv).Fingerprint})
	redefineView(t, srv, ts.URL, "Active", "status:draft")
	addWatchTestNote(t, srv, root, "Delta.md", "---\nstatus: draft\ntitle: Delta\n---\nDelta.\n")
	if restored := briefRow(t, srv); restored.Fingerprint != old.Fingerprint || restored.Status != watch.StatusRedefined {
		t.Fatalf("restored row = %#v", restored)
	}
	expectStaleAck(t, ts.URL, statePath, "old row after restore", watchRequest{Action: "acknowledge", Name: "Active", Paths: newRelPaths(old), Fingerprint: old.Fingerprint})

	adopted := mustPostWatch(t, ts.URL, watchRequest{Action: "acknowledge", Name: "Active", Fingerprint: briefRow(t, srv).Fingerprint})
	if got := adopted.Watches[0]; got.Status != watch.StatusActive || got.Matches != 4 {
		t.Fatalf("adopted review = %#v", got)
	}
	expectNew(t, "after adopting", adopted.Watches[0])
}

// expectStaleAck posts req and fails unless it is refused with a reloadable
// conflict that leaves the watch state file byte-identical.
func expectStaleAck(t *testing.T, baseURL, statePath, step string, req watchRequest) {
	t.Helper()
	before, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	status, raw := postProperty(t, baseURL, viewsWatchAPIRoutePath, propertyTestToken, req)
	if status != http.StatusConflict || !strings.Contains(raw, "reload") {
		t.Fatalf("%s: status = %d, body %s", step, status, raw)
	}
	if after, _ := os.ReadFile(statePath); string(after) != string(before) {
		t.Fatalf("%s: stale acknowledgement changed the baseline", step)
	}
}

// An edit to brainnotes.toml made by hand lands without republishing; the
// acknowledgement must still see it inside the middleware's refresh interval.
func TestBriefWatchRejectsExternalDefinitionChangeBeforeRefresh(t *testing.T) {
	ts, srv, root := newViewsFixtureServer(t)
	statePath := filepath.Join(root, ".bnotes", "watches.json")
	editView := func(from, to string) {
		t.Helper()
		getWatches(t, ts.URL) // start a refresh interval, so the POST below falls inside it
		writeTestFile(t, root, config.FileName, strings.Replace(viewsTestConfigTOML, from, to, 1))
	}
	mustPostWatch(t, ts.URL, watchRequest{Action: "watch", Name: "Active"})
	addWatchTestNote(t, srv, root, "Gamma.md", watchTestGamma)
	active := briefRow(t, srv)

	editView(`query = "status:draft"`, `query = "status:done"`)
	expectStaleAck(t, ts.URL, statePath, "stale active row", watchRequest{Action: "acknowledge", Name: "Active", Paths: newRelPaths(active), Fingerprint: active.Fingerprint})

	redefined := briefRow(t, srv)
	if redefined.Status != watch.StatusRedefined {
		t.Fatalf("redefined row = %#v", redefined)
	}
	editView(`query = "status:draft"`, "query = \"status:done\"\nsearch = \"Gamma\"")
	expectStaleAck(t, ts.URL, statePath, "stale redefined row", watchRequest{Action: "acknowledge", Name: "Active", Fingerprint: redefined.Fingerprint})

	fresh := briefRow(t, srv)
	if fresh.Fingerprint == redefined.Fingerprint {
		t.Fatal("search change did not change the fingerprint")
	}
	mustPostWatch(t, ts.URL, watchRequest{Action: "acknowledge", Name: "Active", Fingerprint: fresh.Fingerprint})
}

// An invalid edit keeps the old definition published, so its fingerprint would
// still match; the acknowledgement must be refused anyway, while unwatch works.
func TestBriefWatchRejectsAcknowledgementWithInvalidConfig(t *testing.T) {
	ts, srv, root := newViewsFixtureServer(t)
	statePath := filepath.Join(root, ".bnotes", "watches.json")
	mustPostWatch(t, ts.URL, watchRequest{Action: "watch", Name: "Active"})
	addWatchTestNote(t, srv, root, "Gamma.md", watchTestGamma)
	active := briefRow(t, srv)

	getWatches(t, ts.URL) // start a refresh interval, so the POST below falls inside it
	invalid := strings.Replace(viewsTestConfigTOML, `query = "status:draft"`, `query = "status:done"`, 1) + "\n[broken\n"
	writeTestFile(t, root, config.FileName, invalid)
	expectStaleAck(t, ts.URL, statePath, "invalid config", watchRequest{Action: "acknowledge", Name: "Active", Paths: newRelPaths(active), Fingerprint: active.Fingerprint})
	if status := srv.configState.Status(); status.Status != ReloadInvalid {
		t.Fatalf("config status = %#v, want invalid", status)
	}
	mustPostWatch(t, ts.URL, watchRequest{Action: "unwatch", Name: "Active"})
}

// expectUnwatch unwatches name once, then checks a second unwatch is a 404.
func expectUnwatch(t *testing.T, baseURL, name string) {
	t.Helper()
	if got := mustPostWatch(t, baseURL, watchRequest{Action: "unwatch", Name: name}); len(got.Watches) != 0 {
		t.Fatalf("after unwatch = %#v", got.Watches)
	}
	if status, _ := postWatch(t, baseURL, watchRequest{Action: "unwatch", Name: name}); status != http.StatusNotFound {
		t.Fatalf("second unwatch status = %d", status)
	}
}

func TestViewWatchRefusals(t *testing.T) {
	ts, srv, root := newViewsFixtureServer(t)
	cases := []struct {
		req  watchRequest
		want int
	}{
		{watchRequest{Action: "watch", Name: "No such view"}, http.StatusNotFound},
		{watchRequest{Action: "acknowledge", Name: "Active"}, http.StatusNotFound},
		{watchRequest{Action: "watch", Name: "Rotted"}, http.StatusNotFound},
		{watchRequest{Action: "snooze", Name: "Active"}, http.StatusBadRequest},
		{watchRequest{Action: "watch"}, http.StatusBadRequest},
	}
	for _, c := range cases {
		if status, _ := postWatch(t, ts.URL, c.req); status != c.want {
			t.Errorf("%s %q status = %d, want %d", c.req.Action, c.req.Name, status, c.want)
		}
	}
	if status, _ := postProperty(t, ts.URL, viewsWatchAPIRoutePath, "", watchRequest{Action: "watch", Name: "Active"}); status != http.StatusForbidden {
		t.Errorf("missing CSRF status = %d", status)
	}
	resp, err := http.Get(ts.URL + viewsWatchAPIRoutePath) // #nosec G107 -- test-only local URL
	if err != nil {
		t.Fatal(err)
	}
	if _ = readResponseBody(t, resp); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET watch status = %d", resp.StatusCode)
	}

	// A note that fails to load would silently leave the baseline.
	writeTestFile(t, root, "Broken.md", "---\nstatus: [draft\n---\nbody\n")
	srv.state.invalidate()
	if status, _ := postWatch(t, ts.URL, watchRequest{Action: "watch", Name: "Active"}); status != http.StatusConflict {
		t.Errorf("watch over a partial snapshot status = %d", status)
	}
	if _, err := os.Stat(filepath.Join(root, ".bnotes", "watches.json")); !os.IsNotExist(err) {
		t.Fatalf("refused requests wrote watch state: %v", err)
	}
}

func TestViewWatchCapabilityGating(t *testing.T) {
	ts, srv, _ := newViewsFixtureServer(t)
	srv.caps = capabilitiesFor(ModeHosted)
	mustPostWatch(t, ts.URL, watchRequest{Action: "watch", Name: "Active"})

	srv.caps = capabilitiesFor(ModeReadOnly)
	if status, _ := postWatch(t, ts.URL, watchRequest{Action: "unwatch", Name: "Active"}); status != http.StatusForbidden {
		t.Fatalf("watch write without document writes status = %d", status)
	}
}

func TestReplicaServesWatchList(t *testing.T) {
	srv := replicaFixture(t, t.TempDir(), t.TempDir())
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, viewsWatchesAPIRoutePath, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("replica watches status = %d %s", rec.Code, rec.Body.String())
	}
}

// briefPage builds the Brief's page data the way renderBrief does.
func briefPage(t *testing.T, srv *Server) rootPageData {
	t.Helper()
	snapshot, err := srv.state.currentSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	data, err := srv.buildRootPageData(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	srv.configureSinceReview(context.Background(), &data, snapshot)
	return data
}

func getBrief(t *testing.T, baseURL string) string {
	t.Helper()
	resp, err := http.Get(baseURL + briefRoutePath) // #nosec G107 -- test-only local URL
	if err != nil {
		t.Fatal(err)
	}
	body := readResponseBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("brief status = %d", resp.StatusCode)
	}
	return body
}

// The rendered section stays out of the brief until a watched view has news,
// then lists the new note, the full view and the acknowledge control.
func TestBriefSinceReviewRendering(t *testing.T) {
	ts, srv, root := newViewsFixtureServer(t)
	mustPostWatch(t, ts.URL, watchRequest{Action: "watch", Name: "Active"})
	if body := getBrief(t, ts.URL); strings.Contains(body, "data-since-review") {
		t.Fatalf("quiet watch rendered the section:\n%s", body)
	}
	addWatchTestNote(t, srv, root, "Gamma.md", watchTestGamma)
	body := getBrief(t, ts.URL)
	for _, want := range []string{
		"Since your last review", `data-since-review-view="Active"`, "1 new match",
		`data-since-review-note="Gamma.md"`, `href="/library?expr=status%3Adraft&amp;saved_view=Active"`,
		`data-since-review-action="acknowledge"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("brief section lacks %q", want)
		}
	}
}

func TestWatchReviewSummaryAndHref(t *testing.T) {
	cases := map[string]watchReview{
		"2 new matches":               {Status: watch.StatusActive, New: make([]watchReviewNote, 2)},
		"saved view no longer exists": {Status: watch.StatusMissing},
		"query no longer runs":        {Status: watch.StatusDisabled},
	}
	for want, review := range cases {
		if got := review.Summary(); got != want {
			t.Errorf("Summary(%s) = %q, want %q", review.Status, got, want)
		}
	}
	data := rootPageData{SinceReview: []watchReview{{View: "Quiet", Status: watch.StatusActive}, {View: "Changed", Status: watch.StatusRedefined}}}
	if items := data.SinceReviewItems(); len(items) != 1 || items[0].View != "Changed" {
		t.Errorf("SinceReviewItems = %#v", items)
	}
	href := savedViewLibraryHref(config.SavedView{Name: "Tide", Query: `""`, Search: "tide", Sort: "-modified", Limit: 5})
	if href != "/library?limit=5&q=tide&saved_view=Tide&sort=-modified" {
		t.Errorf("search-only href = %q", href)
	}
}

// The brief's section is computed on demand, leaves the stable daily cards as
// they were, and rendering the brief acknowledges nothing.
func TestBriefSinceReviewSection(t *testing.T) {
	ts, srv, root := newViewsFixtureServer(t)
	before := briefPage(t, srv)
	if len(before.SinceReview) != 0 || before.SinceReviewError != "" || before.ViewWatchesEndpoint != viewsWatchesAPIRoutePath {
		t.Fatalf("brief without watches = %#v / %q", before.SinceReview, before.SinceReviewError)
	}
	if _, err := os.Stat(filepath.Join(root, ".bnotes", "watches.json")); !os.IsNotExist(err) {
		t.Fatalf("brief without watches created watch state: %v", err)
	}

	mustPostWatch(t, ts.URL, watchRequest{Action: "watch", Name: "Active"})
	addWatchTestNote(t, srv, root, "Gamma.md", watchTestGamma)
	getBrief(t, ts.URL)
	getBrief(t, ts.URL)
	after := briefPage(t, srv)
	if len(after.SinceReview) != 1 {
		t.Fatalf("since review after opening the brief = %#v", after.SinceReview)
	}
	expectNew(t, "brief section", after.SinceReview[0], "Gamma.md")
	for _, pair := range [][2]rootBriefSlotView{{before.Continue, after.Continue}, {before.Rediscover, after.Rediscover}, {before.Connect, after.Connect}} {
		if cardID(pair[0]) != cardID(pair[1]) {
			t.Errorf("%s card changed: %q -> %q", pair[0].Slot, cardID(pair[0]), cardID(pair[1]))
		}
	}
}

func cardID(slot rootBriefSlotView) string {
	if slot.Card == nil {
		return ""
	}
	return string(slot.Card.ID)
}

// A watched view whose query stops compiling keeps its saved definition, so the
// Library cannot show its toggle; the Brief row must offer Stop watching to a
// writable browser and omit it when read-only.
func TestBriefOffersUnwatchForDisabledView(t *testing.T) {
	ts, srv, root := newViewsFixtureServer(t)
	mustPostWatch(t, ts.URL, watchRequest{Action: "watch", Name: "Active"})
	// The views API refuses a query that does not compile, so rot it by hand.
	rotted := strings.Replace(viewsTestConfigTOML, `query = "status:draft"`, `query = "statuz:draft"`, 1)
	writeTestFile(t, root, config.FileName, rotted)
	if err := srv.reloadConfig(); err != nil {
		t.Fatal(err)
	}
	if row := briefRow(t, srv); row.Status != watch.StatusDisabled {
		t.Fatalf("row status = %q, want disabled", row.Status)
	}
	const control = `data-since-review-action="unwatch" aria-label="Stop watching: Active"`
	if body := getBrief(t, ts.URL); !strings.Contains(body, control) {
		t.Fatalf("writable brief lacks the unwatch control:\n%s", body)
	}
	if body := getBrief(t, readOnlyTwin(t, srv)); !strings.Contains(body, `data-since-review-view="Active"`) || strings.Contains(body, "data-since-review-action") {
		t.Fatalf("read-only brief must show the row without write controls:\n%s", body)
	}
	expectUnwatch(t, ts.URL, "Active")
	if viewWatched(t, ts.URL, "Active") { // viewWatched also fails if the definition is gone
		t.Fatal("Active still watched")
	}
}

// readOnlyTwin serves srv's vault and watch store in read-only mode; the
// template's write predicate is fixed when a server is built.
func readOnlyTwin(t *testing.T, srv *Server) string {
	t.Helper()
	cfg := srv.vault.Config()
	v, err := vault.OpenReadOnly(cfg)
	if err != nil {
		t.Fatal(err)
	}
	twin, err := NewServer(cfg, v, Options{CSRFToken: propertyTestToken, ReadOnly: true, StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	twin.watches = srv.watches
	ts := httptest.NewServer(twin.Handler())
	t.Cleanup(ts.Close)
	return ts.URL
}

// A decomposed on-disk filename (as macOS writes it) still joins the NFC watch
// path: the Brief shows the note's title and links to a note that opens.
func TestBriefWatchResolvesDecomposedPath(t *testing.T) {
	ts, srv, root := newViewsFixtureServer(t)
	mustPostWatch(t, ts.URL, watchRequest{Action: "watch", Name: "Active"})
	addWatchTestNote(t, srv, root, "Café.md", watchTestGamma)

	row := briefRow(t, srv)
	expectNew(t, "after adding Café", row, "Café.md")
	note := row.New[0]
	if note.Title != "Café" || note.Path == "" {
		t.Fatalf("decomposed entry = %#v", note)
	}
	resp, err := http.Get(ts.URL + note.Path) // #nosec G107 -- test-only local URL
	if err != nil {
		t.Fatal(err)
	}
	if body := readResponseBody(t, resp); resp.StatusCode != http.StatusOK {
		t.Fatalf("note link %q status = %d: %s", note.Path, resp.StatusCode, body)
	}
	if body := getBrief(t, ts.URL); !strings.Contains(body, "Café</") {
		t.Fatalf("brief does not render the note title:\n%s", body)
	}
}

// Saved views resolve names by strings.EqualFold, under which "ΟΣ" and "ος"
// are equal though their ToLower forms differ (final sigma). A watch taken
// under one spelling stays the same watch after a case-equivalent rename.
func TestViewsWatchStatusUsesSavedViewCaseFolding(t *testing.T) {
	ts, srv, root := newViewsFixtureServer(t)
	renameView := func(name string) {
		t.Helper()
		writeTestFile(t, root, config.FileName, strings.Replace(viewsTestConfigTOML, `name = "Active"`, `name = "`+name+`"`, 1))
		if err := srv.reloadConfig(); err != nil {
			t.Fatal(err)
		}
	}
	renameView("ΟΣ")
	mustPostWatch(t, ts.URL, watchRequest{Action: "watch", Name: "ΟΣ"})
	renameView("ος")

	if !viewWatched(t, ts.URL, "ος") {
		t.Fatal("views API does not report the renamed view as watched")
	}
	addWatchTestNote(t, srv, root, "Gamma.md", watchTestGamma)
	if row := briefRow(t, srv); row.Status != watch.StatusActive || row.View != "ος" {
		t.Fatalf("brief row = %#v, want ος active", row)
	}
	if got := mustPostWatch(t, ts.URL, watchRequest{Action: "watch", Name: "ος"}); len(got.Watches) != 1 {
		t.Fatalf("re-watch made a second record: %#v", got.Watches)
	}
	mustPostWatch(t, ts.URL, watchRequest{Action: "acknowledge", Name: "ος"})
	expectUnwatch(t, ts.URL, "ος")
	if viewWatched(t, ts.URL, "ος") {
		t.Fatal("view still reported watched after unwatch")
	}
}

// expectDottedIWatched fails unless the views API reports I and İ watched as
// want says.
func expectDottedIWatched(t *testing.T, baseURL, step string, i, dotted bool) {
	t.Helper()
	got := map[string]bool{}
	for _, v := range getViews(t, baseURL).Views {
		got[v.Name] = v.Watched
	}
	if got["I"] != i || got["İ"] != dotted {
		t.Fatalf("%s: watched I=%v İ=%v, want I=%v İ=%v", step, got["I"], got["İ"], i, dotted)
	}
}

// expectLegacyDottedI fails unless the legacy İ record is still untouched.
func expectLegacyDottedI(t *testing.T, srv *Server, step string) {
	t.Helper()
	record, ok, err := srv.watches.Get("İ")
	if err != nil || !ok || record.View != "İ" || record.Fingerprint != "legacy" {
		t.Fatalf("%s: legacy İ record = %#v, %v, %v", step, record, ok, err)
	}
}

// EqualFold keeps I and İ apart, so config accepts both as views, though
// ToLower maps both to "i". A legacy record keyed "i" stays with the view its
// recorded name identifies, and each view keeps its own watch.
func TestViewsWatchDistinguishesDottedI(t *testing.T) {
	ts, srv, root := newPropertyServer(t, viewsTestConfigTOML+`
[[views]]
name = "I"
query = "status:draft"

[[views]]
name = "İ"
query = "tag:alpha"
`, propertyTestNotes())
	writeTestFile(t, root, ".bnotes/watches.json", `{"version": 1, "watches": {"i": {"view": "İ", "fingerprint": "legacy", "baseline": []}}}`)
	expectDottedIWatched(t, ts.URL, "legacy", false, true)

	if got := mustPostWatch(t, ts.URL, watchRequest{Action: "watch", Name: "I"}); len(got.Watches) != 2 {
		t.Fatalf("watching I replaced the İ record: %#v", got.Watches)
	}
	expectDottedIWatched(t, ts.URL, "both watched", true, true)
	expectLegacyDottedI(t, srv, "after watching I")

	addWatchTestNote(t, srv, root, "Gamma.md", watchTestGamma)
	mustPostWatch(t, ts.URL, watchRequest{Action: "acknowledge", Name: "I"})
	mustPostWatch(t, ts.URL, watchRequest{Action: "acknowledge", Name: "i"})
	expectLegacyDottedI(t, srv, "after acknowledging I")
	mustPostWatch(t, ts.URL, watchRequest{Action: "acknowledge", Name: "İ"})

	if got := mustPostWatch(t, ts.URL, watchRequest{Action: "unwatch", Name: "I"}); len(got.Watches) != 1 || got.Watches[0].View != "İ" {
		t.Fatalf("unwatching I left %#v", got.Watches)
	}
	expectDottedIWatched(t, ts.URL, "I unwatched", false, true)
	expectUnwatch(t, ts.URL, "İ")
	expectDottedIWatched(t, ts.URL, "both unwatched", false, false)
}

// With nothing watched the Brief's evaluation never walks the notes: its
// allocations do not grow with the vault.
func TestWatchReviewsSkipNotesWithoutWatches(t *testing.T) {
	_, srv, root := newViewsFixtureServer(t)
	snapshotOf := func(n int) vaultSnapshot {
		notes := make([]*vault.Note, n)
		for i := range notes {
			notes[i] = &vault.Note{Path: filepath.Join(root, "dir", "Note"+strconv.Itoa(i)+".md")}
		}
		return vaultSnapshot{notes: notes}
	}
	allocs := func(snapshot vaultSnapshot) float64 {
		return testing.AllocsPerRun(5, func() {
			reviews, err := srv.watchReviews(context.Background(), snapshot)
			if err != nil || reviews == nil || len(reviews) != 0 {
				t.Fatalf("reviews = %#v, err = %v", reviews, err)
			}
		})
	}
	if small, large := allocs(snapshotOf(1)), allocs(snapshotOf(2000)); large != small {
		t.Fatalf("allocations grow with the vault: %v for 1 note, %v for 2000", small, large)
	}
}

// The empty watch list answers [] even when no snapshot could be loaded;
// once a view is watched the list needs, and reports, the snapshot.
func TestViewWatchesWithoutWatchesSkipsSnapshot(t *testing.T) {
	ts, srv, _ := newViewsFixtureServer(t)
	srv.state.source = failingNoteSource{}
	srv.state.invalidate()
	resp, err := http.Get(ts.URL + viewsWatchesAPIRoutePath) // #nosec G107 -- test-only local URL
	if err != nil {
		t.Fatal(err)
	}
	if body := readResponseBody(t, resp); resp.StatusCode != http.StatusOK || !strings.Contains(body, `"watches":[]`) {
		t.Fatalf("empty watches = %d %s", resp.StatusCode, body)
	}

	if _, _, err := srv.watches.Watch("Active", "fp", nil); err != nil {
		t.Fatal(err)
	}
	resp, err = http.Get(ts.URL + viewsWatchesAPIRoutePath) // #nosec G107 -- test-only local URL
	if err != nil {
		t.Fatal(err)
	}
	if body := readResponseBody(t, resp); resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("watched list without a snapshot = %d %s", resp.StatusCode, body)
	}
}

// Two views can share one query shape; the Brief's Open view link must name
// its own view (as the nav strip does), or the Library would offer the first
// view's watch control on the second view's row.
func TestBriefOpenViewPreservesSavedViewIdentity(t *testing.T) {
	cfg := viewsTestConfigTOML + `
[[views]]
name = "Focus"
query = "status:draft"
sort = "-modified"
limit = 20

[[views]]
name = "Focus Twin"
query = "status:draft"
sort = "-modified"
limit = 20
`
	ts, srv, root := newPropertyServer(t, cfg, propertyTestNotes())
	mustPostWatch(t, ts.URL, watchRequest{Action: "watch", Name: "Focus"})
	mustPostWatch(t, ts.URL, watchRequest{Action: "watch", Name: "Focus Twin"})
	addWatchTestNote(t, srv, root, "Gamma.md", watchTestGamma)

	hrefs := map[string]string{}
	for _, review := range briefPage(t, srv).SinceReviewItems() {
		hrefs[review.View] = review.Href
	}
	shape := url.Values{"expr": {"status:draft"}, "sort": {"-modified"}, "limit": {"20"}}
	body := html.UnescapeString(getBrief(t, ts.URL))
	for _, name := range []string{"Focus", "Focus Twin"} {
		parsed, err := url.Parse(hrefs[name])
		if err != nil || parsed.Path != libraryRoutePath {
			t.Fatalf("%s href = %q (%v)", name, hrefs[name], err)
		}
		want := url.Values{"saved_view": {name}}
		for key, value := range shape {
			want[key] = value
		}
		if got := parsed.Query(); got.Encode() != want.Encode() {
			t.Errorf("%s href params = %v, want %v", name, got, want)
		}
		if !strings.Contains(body, `href="`+hrefs[name]+`" data-since-review-open`) {
			t.Errorf("rendered brief lacks %s's Open view href %q", name, hrefs[name])
		}
	}
}
