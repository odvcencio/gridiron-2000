package playoffs

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gridiron-2000/internal/league"
	"m31labs.dev/gosx"
	"m31labs.dev/gosx/route"
	"m31labs.dev/gosx/server"
)

func renderPlayoffsPage(t *testing.T) string {
	t.Helper()
	router := route.NewRouter()
	router.SetLayout(func(ctx *route.RouteContext, body gosx.Node) gosx.Node {
		ctx.SetLanguage("en")
		return server.HTMLDocument(ctx.Document("Test", body))
	})
	if err := router.AddDir(".", route.FileRoutesOptions{}); err != nil {
		t.Fatalf("AddDir: %v", err)
	}
	handler, err := router.BuildChecked()
	if err != nil {
		t.Fatalf("BuildChecked: %v", err)
	}
	record := httptest.NewRecorder()
	handler.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/", nil))
	if record.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200; body: %s", record.Code, record.Body.String())
	}
	return record.Body.String()
}

func assertPlayoffsBodyClean(t *testing.T, body string) {
	t.Helper()
	if strings.Contains(body, "WENT DARK") || strings.Contains(body, "render strict component") {
		t.Fatalf("playoffs page rendered an error page: %s", body)
	}
	if strings.Contains(body, "{/*") {
		t.Fatalf("playoffs page leaked a JSX comment: %s", body)
	}
}

func assertPlayoffsContains(t *testing.T, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Fatalf("playoffs copy %q missing: %s", want, body)
		}
	}
}

// seedPublishedPlayoffs drives the default league through the real
// commissioner flow — generate and close a 14-week regular season, preview
// an 8-team bracket with a round-1-losers Best of the Worst and a third-place
// game, publish it, then advance the quarterfinals and semifinals so the
// Best of the Worst standings and the semifinal-losers third-place matchup
// both exist. It runs against the process-wide default service, so the
// projected-default assertions must run before it.
func seedPublishedPlayoffs(t *testing.T, svc *league.Service, req *http.Request, now time.Time) {
	t.Helper()
	svc.SetWeekStatsSource(func(week int) []league.WeekStatLine { return nil })
	if _, err := svc.AdminGenerateSchedule(req, 14, 1, 42); err != nil {
		t.Fatalf("AdminGenerateSchedule: %v", err)
	}
	for week := 1; week <= 14; week++ {
		if _, _, err := svc.AdminCloseWeek(req, week); err != nil {
			t.Fatalf("AdminCloseWeek(%d): %v", week, err)
		}
	}
	if phase := svc.SeasonPhase(now); phase != "playoffs" {
		t.Fatalf("SeasonPhase after closing week 14 = %q, want playoffs", phase)
	}

	cfg := league.PlayoffConfig{
		TeamCount:        8,
		StartWeek:        15,
		RoundLengthWeeks: 1,
		Reseed:           true,
		BestOfWorst:      "round1-losers",
		BestOfWorstWeeks: 2,
		ThirdPlace:       true,
	}
	preview, err := svc.AdminPreviewPlayoffsWithOptions(req, now, &cfg)
	if err != nil {
		t.Fatalf("AdminPreviewPlayoffsWithOptions: %v", err)
	}
	if len(preview.Seeds) != 8 {
		t.Fatalf("preview seeds = %d, want 8", len(preview.Seeds))
	}

	published, err := svc.AdminPublishPlayoffs(req, preview.PreviewID, "PUBLISH PLAYOFF BRACKET", now)
	if err != nil {
		t.Fatalf("AdminPublishPlayoffs: %v", err)
	}
	if published.Status != "published" {
		t.Fatalf("published status = %q, want published", published.Status)
	}

	advanceRound := func(state league.PlayoffState, round int) league.PlayoffState {
		var results []league.PlayoffRoundResult
		for _, matchup := range state.Matchups {
			if matchup.Bracket == "championship" && matchup.Round == round && !matchup.Final && matchup.AwayTeamID != "" {
				results = append(results, league.PlayoffRoundResult{
					MatchupID:     matchup.ID,
					HomeScore:     100,
					AwayScore:     80,
					Final:         true,
					Authoritative: true,
					SourceState:   "final",
					Source:        "manual",
					ObservedAt:    now,
				})
			}
		}
		if len(results) == 0 {
			t.Fatalf("no championship round %d matchups to advance", round)
		}
		advanced, err := svc.AdminAdvancePlayoffs(req, results)
		if err != nil {
			t.Fatalf("AdminAdvancePlayoffs(round %d): %v", round, err)
		}
		return advanced
	}

	advanced := advanceRound(published, 1)
	if advanced.BestOfWorst == nil {
		t.Fatal("Best of the Worst standings were not spawned after the quarterfinals")
	}
	advanced = advanceRound(advanced, 2)
	hasThirdPlace := false
	for _, matchup := range advanced.Matchups {
		if matchup.Bracket == "third-place" {
			hasThirdPlace = true
		}
	}
	if !hasThirdPlace {
		t.Fatal("third-place matchup was not spawned after the semifinals")
	}
}

func TestPlayoffsPageRendersProjectedAndPublished(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	t.Setenv("DATA_FILE", filepath.Join(t.TempDir(), "league-state.json"))
	t.Setenv("DEMO_MODE", "true")
	t.Setenv("GOOGLE_CLIENT_ID", "")
	t.Setenv("TANK01_API_KEY", "")
	t.Setenv("TANK01_BASE_URL", "")

	sourceBytes, err := os.ReadFile("page.gsx")
	if err != nil {
		t.Fatal(err)
	}
	source := string(sourceBytes)
	if strings.Contains(source, "//") {
		t.Fatalf("page.gsx contains stray //: %s", source)
	}
	for _, want := range []string{
		`<header class="playoffs-hero blitz-masthead">`,
		`<If cond={data.has_champion}>`,
		`<If cond={data.has_best_of_worst_winner}>`,
		`<If cond={data.is_projected}>`,
		`<If cond={data.has_published_bracket}>`,
		`id="championship-bracket"`,
		`class="playoff-bracket-grid"`,
		`<If cond={data.has_third_place}>`,
		`id="third-place"`,
		`<If cond={data.has_best_of_worst}>`,
		`id="best-of-worst"`,
		`{"Not head-to-head · Most cumulative points over " + data.best_of_worst.weeks_label}`,
		`class="playoff-bow-table-wrap"`,
		`<Each of={standing.week_cells} as="cell">`,
		`<If cond={data.has_consolation}>`,
		`<If cond={data.has_toilet_bowl}>`,
		`id="playoff-dfs-promo"`,
		`class="playoff-dfs-callout"`,
		`<a href="/dfs" data-gosx-link class="button button--compact">Open Playoff Blitz →</a>`,
		`data-gosx-live-src={data.live_src}`,
		`data-gosx-live-bind={"scores." + props.Matchup.home_team_id}`,
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("page.gsx missing %q", want)
		}
	}

	// Default state: no bracket published yet, so the projected picture
	// (with the default 8-team preview) is the page's main story.
	body := renderPlayoffsPage(t)
	assertPlayoffsBodyClean(t, body)
	assertPlayoffsContains(t, body,
		"Playoffs",
		"PROJECTED PLAYOFF PICTURE",
		"NOT YET PUBLISHED",
		"Projected Quarterfinals",
		"Open Playoff Blitz",
		"Every signed-in league member gets seats through Wild Card, Divisional, Conference",
	)

	// Published state: drive the league through preview/publish/advance and
	// re-render — the championship bracket, third-place game, and Best of
	// the Worst standings replace the projected picture.
	svc := league.Default()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	seedPublishedPlayoffs(t, svc, req, now)

	body = renderPlayoffsPage(t)
	assertPlayoffsBodyClean(t, body)
	assertPlayoffsContains(t, body,
		"Championship Bracket",
		"Quarterfinal",
		"Winner:",
		"100.0",
		"80.0",
		"Semifinal Losers 3rd Place Game",
		"Best of the Worst",
		"Not head-to-head · Most cumulative points over Weeks 16-17",
		"Rank",
		"Best Week",
		"Total",
		"Gap",
		"Open Playoff Blitz",
	)
	if strings.Contains(body, "PROJECTED PLAYOFF PICTURE") {
		t.Fatalf("published playoffs page still shows the projected picture: %s", body)
	}
}
