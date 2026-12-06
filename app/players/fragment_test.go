package players

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"gridiron-2000/internal/league"
	"m31labs.dev/gosx/session"
)

func TestPlayersFragmentURLPreservesBrowseState(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/players?pos=RB&q=wide+receiver&page=3&ignored=drop", nil)
	if got, want := playersFragmentURL(request, "pool"), "/players/fragment/pool?page=3&pos=RB&q=wide+receiver"; got != want {
		t.Fatalf("pool fragment URL = %q, want %q", got, want)
	}
	if got, want := playersFragmentURL(&http.Request{URL: &url.URL{}}, "waivers"), "/players/fragment/waivers"; got != want {
		t.Fatalf("empty waiver fragment URL = %q, want %q", got, want)
	}
}

func TestPlayersFragmentContract(t *testing.T) {
	if playersRegionInterval != league.PollPeriod.String() {
		t.Fatalf("players region interval = %q, league poll period = %q", playersRegionInterval, league.PollPeriod)
	}
	page, err := os.ReadFile("page.gsx")
	if err != nil {
		t.Fatal(err)
	}
	pageSource := string(page)
	for _, want := range []string{
		`data-gosx-region-url={data.pool_fragment_url}`,
		`data-gosx-region-url={data.waiver_fragment_url}`,
		`data-gosx-region-interval={data.pool_fragment_interval}`,
		`data-gosx-region-signal="$players.state.refresh"`,
		`func PlayerPoolRegion() Node`,
		`func WaiverDeskRegion() Node`,
		`data-gosx-action-signal="$players.state.refresh"`,
		`name="pos"`, `name="q"`, `name="page"`,
	} {
		if !strings.Contains(pageSource, want) {
			t.Errorf("players page missing synchronization contract %q", want)
		}
	}
	server, err := os.ReadFile("page.server.go")
	if err != nil {
		t.Fatal(err)
	}
	// Wave-1 stale-state fix: a managed mutation must redirect like every
	// other GoSX-managed action (team-rename, notification-set), not answer
	// a bare {ok:true, data:{value:"refresh"}} the managed-form runtime
	// never reads. See playersMutationSuccess.
	for _, want := range []string{"EnableBootstrap", "playersMutationSuccess(ctx,"} {
		if !strings.Contains(string(server), want) {
			t.Errorf("players server missing synchronization contract %q", want)
		}
	}
	if strings.Contains(string(server), `map[string]any{"value": "refresh"}`) {
		t.Error("players server still answers a managed mutation with a dead refresh signal instead of a redirect")
	}
	fragment, err := os.ReadFile("fragment.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(fragment), "PlayersDataReadOnly") {
		t.Fatal("players fragment does not use the read-only service projection")
	}
}

// TestPlayersPageRendersRehearsalModeDisclosure is item 13's own
// regression test (coordinator-added, 2026-09-01 post-wave audit):
// /players had no REHEARSAL MODE disclosure for an anonymous demo
// visitor, unlike /team, /admin, and /draft. page.gsx must gate one on
// data.viewer.demo, matching /team's exact key and wording.
func TestPlayersPageRendersRehearsalModeDisclosure(t *testing.T) {
	source, err := os.ReadFile("page.gsx")
	if err != nil {
		t.Fatal(err)
	}
	pageSource := string(source)
	for _, want := range []string{
		`<If cond={data.viewer.demo}>`,
		`<strong>REHEARSAL MODE:</strong>`,
		"Public demo.",
	} {
		if !strings.Contains(pageSource, want) {
			t.Errorf("players page missing rehearsal-mode disclosure %q", want)
		}
	}
}

// TestWaiverDeskExplainerHasExactlyOneSourceOfTruth is item 10's own
// regression test (2026-08-31 post-wave audit), updated for item 1's
// root-cause fix (2026-09-02 route-crawl finding — rowan): the
// "waiver-desk-explainer" paragraph used to be hand-duplicated between
// Page() and WaiverDeskRegion(), and the two copies drifted apart
// ("controls which requests run first" vs "controls which of your
// requests runs first"). Page() now embeds
// <WaiverDeskRegion></WaiverDeskRegion> directly instead of duplicating
// its markup, so the paragraph has exactly one definition in page.gsx —
// drift between the initial render and the 4s-interval fragment poll is
// now structurally impossible, not just tested for.
func TestWaiverDeskExplainerHasExactlyOneSourceOfTruth(t *testing.T) {
	source, err := os.ReadFile("page.gsx")
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`<p class="scoring-note waiver-desk-explainer">([\s\S]*?)</p>`)
	matches := pattern.FindAllStringSubmatch(string(source), -1)
	if len(matches) != 1 {
		t.Fatalf("found %d waiver-desk-explainer paragraphs, want exactly 1 (WaiverDeskRegion() only; Page() embeds it)", len(matches))
	}
	if !strings.Contains(string(source), "<WaiverDeskRegion></WaiverDeskRegion>") {
		t.Fatal("page.gsx no longer embeds <WaiverDeskRegion></WaiverDeskRegion> from Page() — the region and the fragment can drift again")
	}
	whitespace := regexp.MustCompile(`\s+`)
	normalized := strings.TrimSpace(whitespace.ReplaceAllString(matches[0][1], " "))
	if !strings.Contains(normalized, "controls which of your requests runs first") {
		t.Fatalf("waiver-desk-explainer = %q, want the \"of your requests\" phrasing", normalized)
	}
}

func TestPlayersFragmentETagPrivacyAndConvergence(t *testing.T) {
	var version atomic.Int64
	version.Store(1)
	handler := playersFragmentHandlerWithRenderer(
		func(*http.Request) bool { return true },
		func(request *http.Request) map[string]any {
			return map[string]any{"version": version.Load(), "query": request.URL.RawQuery}
		},
		func(data map[string]any, _ *http.Request) (string, error) {
			return fmt.Sprintf(`<section data-pool-version="%v" data-query="%v">pool</section>`, data["version"], data["query"]), nil
		},
	)
	first := httptest.NewRecorder()
	handler.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/players/fragment/pool?pos=RB&q=wide&page=2", nil))
	if first.Code != http.StatusOK || !strings.Contains(first.Body.String(), `data-pool-version="1"`) || !strings.Contains(first.Body.String(), `pos=RB&q=wide&page=2`) {
		t.Fatalf("first fragment = %d %q", first.Code, first.Body.String())
	}
	etag := first.Header().Get("ETag")
	if etag == "" || first.Header().Get("Cache-Control") != "private, no-store" || first.Header().Get("Vary") != "Cookie" {
		t.Fatalf("privacy/etag headers = %#v", first.Header())
	}
	unchanged := httptest.NewRecorder()
	unchangedRequest := httptest.NewRequest(http.MethodGet, "/players/fragment/pool?pos=RB&q=wide&page=2", nil)
	unchangedRequest.Header.Set("If-None-Match", etag)
	handler.ServeHTTP(unchanged, unchangedRequest)
	if unchanged.Code != http.StatusNotModified || unchanged.Body.Len() != 0 {
		t.Fatalf("unchanged fragment = %d %q", unchanged.Code, unchanged.Body.String())
	}
	version.Store(2)
	converged := httptest.NewRecorder()
	convergedRequest := httptest.NewRequest(http.MethodGet, "/players/fragment/pool?pos=RB&q=wide&page=2", nil)
	convergedRequest.Header.Set("If-None-Match", etag)
	handler.ServeHTTP(converged, convergedRequest)
	if converged.Code != http.StatusOK || !strings.Contains(converged.Body.String(), `data-pool-version="2"`) || converged.Header().Get("ETag") == etag {
		t.Fatalf("converged fragment = %d etag=%q body=%q", converged.Code, converged.Header().Get("ETag"), converged.Body.String())
	}
}

func TestPlayersFragmentRejectsMutationAndUnauthorized(t *testing.T) {
	var rendered atomic.Int64
	handler := playersFragmentHandlerWithRenderer(
		func(*http.Request) bool { return true },
		func(*http.Request) map[string]any { return map[string]any{"ok": true} },
		func(map[string]any, *http.Request) (string, error) {
			rendered.Add(1)
			return "<section>pool</section>", nil
		},
	)
	post := httptest.NewRecorder()
	handler.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/players/fragment/pool", nil))
	if post.Code != http.StatusMethodNotAllowed || post.Header().Get("Allow") != http.MethodGet || rendered.Load() != 0 {
		t.Fatalf("POST = %d allow=%q rendered=%d", post.Code, post.Header().Get("Allow"), rendered.Load())
	}
	unauthorized := playersFragmentHandlerWithRenderer(
		func(*http.Request) bool { return false },
		func(*http.Request) map[string]any { t.Fatal("unauthorized request reached loader"); return nil },
		func(map[string]any, *http.Request) (string, error) {
			t.Fatal("unauthorized request reached renderer")
			return "", nil
		},
	)
	response := httptest.NewRecorder()
	unauthorized.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/players/fragment/pool", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized = %d, want 401", response.Code)
	}
}

func TestPlayersFragmentConcurrentReads(t *testing.T) {
	handler := playersFragmentHandlerWithRenderer(
		func(*http.Request) bool { return true },
		func(*http.Request) map[string]any { return map[string]any{"ok": true} },
		func(map[string]any, *http.Request) (string, error) { return "<section>stable pool</section>", nil },
	)
	const readers = 24
	var wait sync.WaitGroup
	wait.Add(readers)
	for i := 0; i < readers; i++ {
		go func() {
			defer wait.Done()
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/players/fragment/pool", nil))
			if response.Code != http.StatusOK || response.Body.String() != "<section>stable pool</section>" {
				t.Errorf("concurrent fragment = %d %q", response.Code, response.Body.String())
			}
		}()
	}
	wait.Wait()
}

func TestPlayersFragmentETagRemainsStableAcrossSessionCSRFMaskRotation(t *testing.T) {
	sessions := session.MustNew("0123456789abcdef0123456789abcdef", session.Options{
		AllowInsecure: true,
	})
	inner := playersFragmentHandlerWithRenderer(
		func(*http.Request) bool { return true },
		func(*http.Request) map[string]any { return map[string]any{} },
		func(_ map[string]any, _ *http.Request) (string, error) {
			return `<form><input type="hidden" name="csrf_token" value="` + playersCSRFPlaceholder + `"></form>`, nil
		},
	)
	handler := sessions.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session.Current(r).Set("viewer", "seat-1")
		inner.ServeHTTP(w, r)
	}))

	first := httptest.NewRecorder()
	handler.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/players/fragment/waivers", nil))
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d", first.Code)
	}
	if strings.Contains(first.Body.String(), playersCSRFPlaceholder) || !strings.Contains(first.Body.String(), "masked:") {
		t.Fatalf("expected live masked CSRF token in 200 body, got %q", first.Body.String())
	}
	cookies := first.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("expected session cookie")
	}
	etag := first.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected ETag")
	}

	secondReq := httptest.NewRequest(http.MethodGet, "/players/fragment/waivers", nil)
	for _, c := range cookies {
		secondReq.AddCookie(c)
	}
	second := httptest.NewRecorder()
	innerHandler := sessions.Middleware(inner)
	innerHandler.ServeHTTP(second, secondReq)
	secondETag := second.Header().Get("ETag")

	thirdReq := httptest.NewRequest(http.MethodGet, "/players/fragment/waivers", nil)
	for _, c := range cookies {
		thirdReq.AddCookie(c)
	}
	thirdReq.Header.Set("If-None-Match", secondETag)
	third := httptest.NewRecorder()
	innerHandler.ServeHTTP(third, thirdReq)
	if third.Code != http.StatusNotModified || third.Body.Len() != 0 {
		t.Fatalf("expected 304 Not Modified on unchanged session poll despite rotating CSRF mask, got %d body=%q", third.Code, third.Body.String())
	}
}

func TestPlayersPoolRegionRendersStableRowIDsAndSearchClear(t *testing.T) {
	data := map[string]any{
		"has_trending":       false,
		"pos":                "WR",
		"positions":          []map[string]any{},
		"query":              "chase",
		"has_query":          true,
		"clear_query_href":   "/players?pos=WR&avail=free",
		"clear_all_href":     "/players?avail=free",
		"avail":              "free",
		"avail_free_href":    "/players?pos=WR&q=chase&avail=free",
		"avail_all_href":     "/players?pos=WR&q=chase&avail=all",
		"avail_watch_href":   "/players?pos=WR&q=chase&avail=watch",
		"can_watch":          false,
		"watch_count":        0,
		"sort":               "week",
		"sort_week_href":     "/players?pos=WR&q=chase&avail=free",
		"sort_rank_href":     "/players?pos=WR&q=chase&avail=free&sort=rank",
		"week_points_label":  "WK 12",
		"week_points_total":  "WK 12",
		"week_points_note":   "",
		"pool_unavailable":   false,
		"players_empty":      false,
		"pool_total":         1,
		"pool_total_noun":    "player",
		"pool_page":          2,
		"pool_pages":         2,
		"pool_page_start":    51,
		"pool_page_end":      51,
		"pool_has_previous":  true,
		"pool_has_next":      false,
		"pool_previous_href": "/players?pos=WR&q=chase&avail=free",
		"pool_next_href":     "",
		"can_edit":           false,
		"players": []map[string]any{
			{
				"id":                "p-chase-1",
				"rank":              "1",
				"has_house_rank":    false,
				"has_headshot":      false,
				"name":              "Ja'Marr Chase",
				"has_draft_capital": false,
				"detail_team_bye":   "CIN · Bye 10",
				"has_opponent":      false,
				"position":          "WR",
				"nfl_team":          "CIN",
				"has_injury":        false,
				"projection":        "18.4",
				"rostered":          false,
				"on_waivers":        false,
				"free_agent":        true,
				"claimed_by_me":     false,
				"needs_drop":        false,
				"can_add":           false,
				"has_hist":          false,
				"has_news":          false,
				"has_week_points":   false,
				"week_points":       "—",
			},
		},
	}
	rendered, err := playersFragmentRender(data, httptest.NewRequest(http.MethodGet, "/players/fragment/pool?pos=WR&q=chase&page=2", nil), "PlayerPoolRegion")
	if err != nil {
		t.Fatalf("playersFragmentRender: %v", err)
	}
	if !strings.Contains(rendered, `id="players-pool-results"`) {
		t.Fatalf("missing #players-pool-results wrapper:\n%s", rendered)
	}
	if !strings.Contains(rendered, `id="pool-player-p-chase-1"`) {
		t.Fatalf("missing stable player row id:\n%s", rendered)
	}
	if !strings.Contains(rendered, `class="pool-search-clear"`) {
		t.Fatalf("missing clear-search control when query is set:\n%s", rendered)
	}
	// The search form must not pin page=2 when starting a new search.
	searchFormEnd := strings.Index(rendered, "</form>")
	if searchFormEnd > 0 && strings.Contains(rendered[:searchFormEnd], `name="page"`) {
		t.Fatalf("search form retained hidden page input:\n%s", rendered[:searchFormEnd])
	}
}
