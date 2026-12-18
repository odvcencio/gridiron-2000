package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gridiron-2000/internal/fantasy"
	"gridiron-2000/internal/league"
	"gridiron-2000/internal/openstats"
)

func TestPlayoffDFSFromOpenStatsMapsPostseasonWeeksAndDST(t *testing.T) {
	const scheduleCSV = "game_id,season,game_type,week,gameday,gametime,away_team,away_score,home_team,home_score\n" +
		"2025_19_KC_BUF,2025,WC,19,2026-01-17,16:30,KC,27,BUF,20\n" +
		"2025_20_BAL_KC,2025,DIV,20,2026-01-24,20:15,BAL,,KC,\n" +
		"2025_22_PHI_KC,2025,SB,22,2026-02-08,18:30,PHI,24,KC,31\n"
	const statsCSV = "player_id,player_display_name,position,season,week,season_type,game_id,team,opponent_team,passing_yards,passing_tds,passing_interceptions,rushing_yards,rushing_tds,receptions,receiving_yards,receiving_tds,rushing_fumbles_lost,receiving_fumbles_lost,sack_fumbles_lost,fantasy_points,fantasy_points_ppr\n" +
		"00-0033873,Patrick Mahomes,QB,2025,19,POST,2025_19_KC_BUF,KC,BUF,312,3,0,18,0,0,0,0,0,0,0,26.0,26.0\n" +
		"00-0033873,Patrick Mahomes,QB,2025,22,POST,2025_22_PHI_KC,KC,PHI,280,2,0,22,0,0,0,0,0,0,0,21.0,21.0\n" +
		"00-0033873,Patrick Mahomes,QB,2025,1,REG,2025_01_BAL_KC,KC,BAL,291,1,1,10,0,0,0,0,0,0,0,15.0,15.0\n"
	const teamStatsCSV = "season,week,team,season_type,game_id,opponent_team,def_sacks,def_interceptions,def_tds,fumble_recovery_tds,def_safeties,fumble_recovery_opp,passing_yards,rushing_yards,sack_yards_lost\n" +
		"2025,19,KC,POST,2025_19_KC_BUF,BUF,4,2,1,0,0,1,100,80,-10\n" +
		"2025,19,BUF,POST,2025_19_KC_BUF,KC,1,0,0,0,0,0,312,80,-10\n" +
		"2025,20,KC,POST,2025_20_BAL_KC,BAL,2,0,0,0,0,0,150,50,-5\n"

	const statsPrevCSV = "player_id,player_display_name,position,season,week,season_type,game_id,team,opponent_team,passing_yards,passing_tds,passing_interceptions,rushing_yards,rushing_tds,receptions,receiving_yards,receiving_tds,rushing_fumbles_lost,receiving_fumbles_lost,sack_fumbles_lost,fantasy_points,fantasy_points_ppr\n"
	const injuriesCSV = "season,game_type,team,week,gsis_id,position,full_name,report_primary_injury,report_secondary_injury,report_status,practice_primary_injury,practice_secondary_injury,practice_status,date_modified\n"
	const pbpCSV = "season,week,game_id,posteam,punt_attempt,punt_blocked,punt_inside_twenty,punt_in_endzone,punt_out_of_bounds,punt_downed,punt_fair_catch,touchback,kick_distance,yardline_100,punter_player_id,punter_player_name\n"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/games.csv":
			_, _ = w.Write([]byte(scheduleCSV))
		case "/stats.csv":
			_, _ = w.Write([]byte(statsCSV))
		case "/stats_prev.csv":
			_, _ = w.Write([]byte(statsPrevCSV))
		case "/injuries.csv":
			_, _ = w.Write([]byte(injuriesCSV))
		case "/team_stats.csv":
			_, _ = w.Write([]byte(teamStatsCSV))
		case "/pbp.csv":
			_, _ = w.Write([]byte(pbpCSV))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	svc, err := openstats.NewService(openstats.Config{
		Root:               t.TempDir(),
		Season:             2025,
		Enabled:            false,
		ScheduleURL:        server.URL + "/games.csv",
		PlayerStatsURL:     server.URL + "/stats.csv",
		PlayerStatsPrevURL: server.URL + "/stats_prev.csv",
		InjuryURL:          server.URL + "/injuries.csv",
		TeamStatsURL:       server.URL + "/team_stats.csv",
		PlayByPlayURL:      server.URL + "/pbp.csv",
		ScheduleInterval:   time.Hour,
		PlayerInterval:     time.Hour,
		PlayerPrevInterval: time.Hour,
		InjuryInterval:     time.Hour,
		TeamStatsInterval:  time.Hour,
		PlayByPlayInterval: time.Hour,
		HTTPClient:         server.Client(),
		Now:                func() time.Time { return time.Date(2026, 2, 9, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("openstats.NewService: %v", err)
	}
	if err := svc.SyncNow(t.Context()); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}

	pool := []fantasy.Player{
		{ID: "mahomes-pool-id", Name: "Patrick Mahomes", Position: "QB", NFLTeam: "KC"},
		{ID: "kc-dst-id", Name: "Kansas City Chiefs", Position: "DST", NFLTeam: "KC"},
	}
	now := time.Date(2026, 2, 9, 12, 0, 0, 0, time.UTC)
	games, statsBySlate, season := buildPlayoffDFSFromOpenStats(svc, pool, now)
	if season != 2025 {
		t.Fatalf("season = %d, want 2025", season)
	}
	if len(games) != 3 {
		t.Fatalf("games len = %d, want 3: %+v", len(games), games)
	}
	if got := statsBySlate[league.PlayoffDFSSlateWC]["mahomes-pool-id"]["passYards"]; got != 312 {
		t.Fatalf("WC Mahomes passYards = %v, want 312", got)
	}
	if got := statsBySlate[league.PlayoffDFSSlateSuperBowl]["mahomes-pool-id"]["passTD"]; got != 2 {
		t.Fatalf("SB Mahomes passTD = %v, want 2", got)
	}
	if got := statsBySlate[league.PlayoffDFSSlateWC]["kc-dst-id"]["dstSack"]; got != 4 {
		t.Fatalf("WC KC DST sacks = %v, want 4", got)
	}
	// Week 19 KC@BUF ended 27-20, so KC allowed 20 pts -> pointsAllowed14To20 band key.
	if got := statsBySlate[league.PlayoffDFSSlateWC]["kc-dst-id"][league.PointsAllowedRuleKey(20)]; got != 1 {
		t.Fatalf("WC KC DST points-allowed band = %v, want 1 (%s)", got, league.PointsAllowedRuleKey(20))
	}
	// Week 20 game has no final score, so pointsAllowed band must NOT be awarded.
	if got := statsBySlate[league.PlayoffDFSSlateDivisional]["kc-dst-id"][league.PointsAllowedRuleKey(0)]; got != 0 {
		t.Fatalf("DIV unfinalized game must not award points-allowed 0 band, got %v", got)
	}
}

func TestPlayoffDFSPoolIndexResolvesTeamAliasesAndPositions(t *testing.T) {
	players := []fantasy.Player{
		{ID: "p-mahomes", Name: "Patrick Mahomes", Position: "QB", NFLTeam: "KC"},
		{ID: "p-nacua", Name: "Puka Nacua", Position: "WR", NFLTeam: "LAR"},
		{ID: "p-butker", Name: "Harrison Butker", Position: "K", NFLTeam: "KC"},
		{ID: "dst-lar", Name: "Rams D/ST", Position: "DST", NFLTeam: "LAR"},
		{ID: "dst-was", Name: "Commanders D/ST", Position: "DEF", NFLTeam: "WSH"},
	}
	idx := newPlayoffDFSPoolIndex(players)

	if got := idx.resolvePlayerID("Patrick Mahomes", "QB", "KC"); got != "p-mahomes" {
		t.Fatalf("mahomes = %q, want p-mahomes", got)
	}
	if got := idx.resolvePlayerID("Puka Nacua", "WR", "LA"); got != "p-nacua" {
		t.Fatalf("nacua alias LA->LAR = %q, want p-nacua", got)
	}
	if got := idx.resolvePlayerID("Harrison Butker", "PK", "KC"); got != "p-butker" {
		t.Fatalf("butker PK->K = %q, want p-butker", got)
	}
	if got := idx.resolvePlayerID("Los Angeles Rams", "DST", "LA"); got != "dst-lar" {
		t.Fatalf("LA DST = %q, want dst-lar", got)
	}
	if got := idx.resolvePlayerID("Washington", "DEF", "WAS"); got != "dst-was" {
		t.Fatalf("WAS DEF = %q, want dst-was", got)
	}
}

func TestPlayoffDFSPollerAtomicFinalCacheRoundTrip(t *testing.T) {
	poller := newPlayoffDFSPoller(nil, nil, league.Default())
	poller.cacheDir = t.TempDir()

	want := map[string]map[string]float64{
		"p-mahomes": {"passYards": 310, "passTD": 3},
	}
	poller.persistFinal("2025_19_KC_BUF", league.PlayoffDFSSlateWC, want)

	reloaded := newPlayoffDFSPoller(nil, nil, league.Default())
	reloaded.cacheDir = poller.cacheDir
	reloaded.loadCachedFinals()
	snap := reloaded.Snapshot()
	if got := snap.Stats[league.PlayoffDFSSlateWC]["p-mahomes"]["passTD"]; got != 3 {
		t.Fatalf("cached passTD = %v, want 3", got)
	}
}

func TestCSRFFailurePageNamesIncludesPlayoffRoutes(t *testing.T) {
	if csrfFailurePageNames["/dfs"] != "Playoff Blitz" {
		t.Fatalf("csrfFailurePageNames[/dfs] = %q, want Playoff Blitz", csrfFailurePageNames["/dfs"])
	}
}

func TestPlayoffDFSPoolIndexResolvesByNameAndTeamWithoutPosition(t *testing.T) {
	players := []fantasy.Player{
		{ID: "p-mahomes", Name: "Patrick Mahomes", Position: "QB", NFLTeam: "KC"},
		{ID: "p-nacua", Name: "Puka Nacua", Position: "WR", NFLTeam: "LAR"},
	}
	idx := newPlayoffDFSPoolIndex(players)

	if got := idx.resolvePlayerID("Patrick Mahomes", "", "KC"); got != "p-mahomes" {
		t.Fatalf("mahomes without position = %q, want p-mahomes", got)
	}
	if got := idx.resolvePlayerID("Puka Nacua", "", "LAR"); got != "p-nacua" {
		t.Fatalf("nacua without position + LAR alias = %q, want p-nacua", got)
	}
}

func TestPlayoffDFSPollerSkipsZeroKickoffGames(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"statusCode":200,"body":[]}`))
	}))
	defer srv.Close()

	pool, err := fantasy.NewService(fantasy.Config{
		Root:        t.TempDir(),
		BaseURL:     srv.URL,
		Season:      2026,
		HTTPClient:  srv.Client(),
	})
	if err != nil {
		t.Fatalf("fantasy.NewService: %v", err)
	}

	poller := newPlayoffDFSPoller(nil, pool, nil)
	poller.cacheDir = t.TempDir()
	poller.games = []league.PlayoffDFSGame{{
		ID:      "2026_19_TBD_KC",
		Slate:   league.PlayoffDFSSlateWC,
		Away:    "TBD",
		Home:    "KC",
		Kickoff: time.Time{},
	}}

	poller.tickLiveOverlay(context.Background(), time.Date(2027, 1, 10, 18, 0, 0, 0, time.UTC))
	if requests != 0 {
		t.Fatalf("tickLiveOverlay hit relay %d times for TBA game with zero kickoff, want 0", requests)
	}
}

func TestResolvePlayoffDFSCacheDirUsesDataDir(t *testing.T) {
	lg := league.Default()
	got := resolvePlayoffDFSCacheDir(lg)
	want := filepath.Join(lg.DataDir(), "playoff_dfs")
	if lg.DataDir() != "" && got != want {
		t.Fatalf("resolvePlayoffDFSCacheDir(league.Default()) = %q, want %q", got, want)
	}
	if fallback := resolvePlayoffDFSCacheDir(nil); !strings.HasSuffix(fallback, "playoff_dfs") {
		t.Fatalf("fallback cache dir = %q", fallback)
	}
}
