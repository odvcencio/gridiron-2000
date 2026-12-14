package dfs

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gridiron-2000/internal/league"
	"m31labs.dev/gosx"
	"m31labs.dev/gosx/auth"
	"m31labs.dev/gosx/route"
	"m31labs.dev/gosx/server"
)

func dfsPageHandler(t *testing.T) http.Handler {
	t.Helper()
	setLayoutAndBuild := func() (http.Handler, error) {
		router := route.NewRouter()
		router.SetLayout(func(ctx *route.RouteContext, body gosx.Node) gosx.Node {
			ctx.SetLanguage("en")
			return server.HTMLDocument(ctx.Document("Test", body))
		})
		if err := router.AddDir(".", route.FileRoutesOptions{}); err != nil {
			return nil, err
		}
		return router.BuildChecked()
	}
	handler, err := setLayoutAndBuild()
	if err != nil {
		t.Fatalf("BuildChecked: %v", err)
	}
	return handler
}

// withDFSAuthRequest runs fn with a request carrying an authenticated
// identity for email, the same gosx auth provider pattern
// internal/league's public-entry tests use.
func withDFSAuthRequest(t *testing.T, email string, fn func(*http.Request)) {
	t.Helper()
	authn := auth.New(nil, auth.Options{
		Provider: auth.ProviderFunc(func(*http.Request) (auth.User, bool) {
			return auth.User{ID: email, Email: email, Name: strings.Split(email, "@")[0]}, true
		}),
	})
	handler := authn.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fn(r)
		w.WriteHeader(http.StatusNoContent)
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
}

func dfsAuthMiddleware(email string) func(http.Handler) http.Handler {
	authn := auth.New(nil, auth.Options{
		Provider: auth.ProviderFunc(func(*http.Request) (auth.User, bool) {
			return auth.User{ID: email, Email: email, Name: strings.Split(email, "@")[0]}, true
		}),
	})
	return authn.Middleware
}

func dfsAssertCleanRender(t *testing.T, body string) {
	t.Helper()
	if strings.Contains(body, "WENT DARK") || strings.Contains(body, "render strict component") {
		t.Fatalf("dfs page rendered an error page: %s", body)
	}
	for _, want := range []string{
		"Playoff Blitz",
		"Wild Card",
		"QB",
		"FLEX",
		"DST",
		"Overall Standings",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("dfs page missing %q: %s", want, body)
		}
	}
	// No stray comment-style markers in the rendered page. The one
	// intentional separator is the masthead eyebrow; strip it (and any
	// asset URL schemes) before checking what remains.
	cleaned := strings.ReplaceAll(body, "POSTSEASON // PLAYOFF BLITZ", "POSTSEASON PLAYOFF BLITZ")
	cleaned = strings.ReplaceAll(cleaned, "https://", "https:")
	cleaned = strings.ReplaceAll(cleaned, "http://", "http:")
	if strings.Contains(cleaned, "//") {
		t.Fatalf("dfs page rendered a stray // marker: %s", body)
	}
}

func TestDfsPageRendersOffline(t *testing.T) {
	t.Setenv("DATA_FILE", filepath.Join(t.TempDir(), "league-state.json"))
	t.Setenv("DEMO_MODE", "true")
	t.Setenv("GOOGLE_CLIENT_ID", "")
	t.Setenv("TANK01_API_KEY", "")
	t.Setenv("TANK01_BASE_URL", "")

	handler := dfsPageHandler(t)
	record := httptest.NewRecorder()
	handler.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/", nil))
	if record.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200; body: %s", record.Code, record.Body.String())
	}
	body := record.Body.String()
	dfsAssertCleanRender(t, body)
	if !strings.Contains(body, "PLAYOFF SCORES NOT OPEN") {
		t.Fatalf("offline dfs copy missing: %s", body)
	}
}

func TestDfsPageRendersConfiguredSlateForSeatlessMember(t *testing.T) {
	t.Setenv("DATA_FILE", filepath.Join(t.TempDir(), "league-state.json"))
	t.Setenv("DEMO_MODE", "true")
	t.Setenv("GOOGLE_CLIENT_ID", "")
	t.Setenv("TANK01_API_KEY", "")
	t.Setenv("TANK01_BASE_URL", "")

	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	league.Default().SetClockForTest(func() time.Time { return now })
	t.Cleanup(func() { league.Default().SetClockForTest(nil) })

	pool := []league.Player{
		{ID: "dfs-kc-qb", Name: "KC Quarterback", Position: "QB", NFLTeam: "KC", Projection: 22.4, ADPRank: 12},
		{ID: "dfs-buf-qb", Name: "BUF Quarterback", Position: "QB", NFLTeam: "BUF", Projection: 23.8, ADPRank: 5},
		{ID: "dfs-kc-rb1", Name: "KC Runner One", Position: "RB", NFLTeam: "KC", Projection: 15.2, ADPRank: 28},
		{ID: "dfs-phi-rb", Name: "PHI Runner", Position: "RB", NFLTeam: "PHI", Projection: 18.1, ADPRank: 9},
		{ID: "dfs-buf-wr1", Name: "BUF Receiver One", Position: "WR", NFLTeam: "BUF", Projection: 15.6, ADPRank: 24},
		{ID: "dfs-phi-wr", Name: "PHI Receiver One", Position: "WR", NFLTeam: "PHI", Projection: 17.4, ADPRank: 14},
		{ID: "dfs-det-te", Name: "DET Tight End", Position: "TE", NFLTeam: "DET", Projection: 13.7, ADPRank: 33},
		{ID: "dfs-phi-k", Name: "PHI Kicker", Position: "K", NFLTeam: "PHI", Projection: 9.2, ADPRank: 105},
		{ID: "DST-KC", Name: "Kansas City", Position: "DST", NFLTeam: "KC", Projection: 8.2, ADPRank: 120},
	}
	league.Default().SetPlayerSource(func() ([]league.Player, int64, string) {
		return pool, 1, "live"
	})
	t.Cleanup(func() { league.Default().SetPlayerSource(nil) })

	games := []league.PlayoffDFSGame{
		{ID: "wc-kc-buf", Slate: "wc", Week: 19, Away: "KC", Home: "BUF", Kickoff: now.Add(3 * time.Hour)},
		{ID: "wc-phi-det", Slate: "wc", Week: 19, Away: "PHI", Home: "DET", Kickoff: now.Add(4 * time.Hour)},
	}
	league.Default().SetPlayoffDFSSource(func() league.PlayoffDFSSnapshot {
		return league.PlayoffDFSSnapshot{
			Version: 1,
			Season:  2026,
			Games:   games,
			Stats:   map[string]map[string]map[string]float64{},
			Health:  league.PlayoffDFSHealth{Enabled: true, State: "live"},
		}
	})
	t.Cleanup(func() { league.Default().SetPlayoffDFSSource(nil) })

	// A seatless member (signed in, admitted, no franchise seat) and a
	// second entrant whose unlocked pick must stay hidden on the board.
	if _, err := league.Default().EnsureMember("seatless@example.com", "Bench Fan"); err != nil {
		t.Fatalf("EnsureMember seatless: %v", err)
	}
	if _, err := league.Default().EnsureMember("alpha@example.com", "Alpha"); err != nil {
		t.Fatalf("EnsureMember alpha: %v", err)
	}
	withDFSAuthRequest(t, "seatless@example.com", func(r *http.Request) {
		if err := league.Default().PlayoffDFSSetSlot(r, "wc", "QB", "dfs-kc-qb"); err != nil {
			t.Fatalf("seatless PlayoffDFSSetSlot: %v", err)
		}
	})
	withDFSAuthRequest(t, "alpha@example.com", func(r *http.Request) {
		if err := league.Default().PlayoffDFSSetSlot(r, "wc", "QB", "dfs-buf-qb"); err != nil {
			t.Fatalf("alpha PlayoffDFSSetSlot: %v", err)
		}
	})

	handler := dfsAuthMiddleware("seatless@example.com")(dfsPageHandler(t))
	record := httptest.NewRecorder()
	handler.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/?slate=wc&slot=RB1", nil))
	if record.Code != http.StatusOK {
		t.Fatalf("GET /?slate=wc&slot=RB1 = %d, want 200; body: %s", record.Code, record.Body.String())
	}
	body := record.Body.String()
	dfsAssertCleanRender(t, body)
	for _, want := range []string{
		"KC Quarterback",
		"KC Runner One",
		"Alpha",
		"Bench Fan",
		"Hidden until kickoff",
		"dfs-overall-table",
		"RB1",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("configured dfs page missing %q: %s", want, body)
		}
	}
	if !strings.Contains(body, ">Add<") {
		t.Fatalf("configured dfs pool should offer an Add action to the seatless member: %s", body)
	}
}
