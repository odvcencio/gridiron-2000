package league

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func playoffIntegrationSetup(t *testing.T, now time.Time) (*Service, []Team) {
	t.Helper()
	svc := newTestService(t, false)
	svc.now = func() time.Time { return now }
	svc.store.draftLifecycleBypass = true
	teams := svc.Teams()
	players := make([]Player, 0, len(teams)*2)
	nflTeams := []string{"BUF", "KC", "PHI", "DET", "BAL", "CIN", "SF", "DAL"}

	svc.store.mu.Lock()
	svc.store.state.DraftStarted = true
	svc.store.state.DraftStartedAt = now.Add(-30 * 24 * time.Hour)
	picks := make([]DraftPick, 0, len(teams)*2)
	if svc.store.state.Lineups == nil {
		svc.store.state.Lineups = map[string]map[int]map[string]string{}
	}
	pickNum := 1
	rounds := CurrentDraftRounds()
	for r := 1; r <= rounds; r++ {
		for i, team := range teams {
			nfl := nflTeams[i%len(nflTeams)]
			pid := fmt.Sprintf("int-r%d-%s", r, team.ID)
			pos := "WR"
			if r == 1 {
				pid = fmt.Sprintf("int-qb-%s", team.ID)
				pos = "QB"
			}
			players = append(players, Player{
				ID: pid, Name: fmt.Sprintf("%s %s R%d", pos, team.ID, r), Position: pos, NFLTeam: nfl, Projection: 12.0,
			})
			picks = append(picks, DraftPick{
				Number: pickNum, Round: r, TeamID: team.ID, PlayerID: pid, MadeAt: now.Add(-24 * time.Hour),
			})
			pickNum++
		}
	}
	for _, team := range teams {
		qbID := fmt.Sprintf("int-qb-%s", team.ID)
		svc.store.state.Lineups[team.ID] = map[int]map[string]string{
			15: {"QB": qbID},
			16: {"QB": qbID},
			17: {"QB": qbID},
		}
	}
	// Fill draft order for complete draft detection, and keep draft complete.
	for _, team := range teams {
		svc.store.state.DraftOrder = append(svc.store.state.DraftOrder, team.ID)
	}
	svc.store.state.Picks = picks

	// Build 14 closed regular-season weeks giving team-1..team-8 distinct records/PF.
	weeks := make([]ScheduleWeek, 0, 14)
	for w := 1; w <= 14; w++ {
		var matchups []LeagueMatchup
		for i := 0; i < 4; i++ {
			home := teams[i]
			away := teams[7-i]
			matchups = append(matchups, LeagueMatchup{
				ID:         fmt.Sprintf("reg-w%d-m%d", w, i+1),
				Week:       w,
				HomeTeamID: home.ID,
				AwayTeamID: away.ID,
				HomeScore:  float64(130 - i*5),
				AwayScore:  float64(100 - i*5),
				Final:      true,
			})
		}
		weeks = append(weeks, ScheduleWeek{Week: w, Matchups: matchups})
	}
	svc.store.state.Schedule = &SeasonSchedule{Season: 2026, StartWeek: 1, Weeks: weeks, Seed: 7}
	svc.store.state.Phase = PhasePlayoffs
	if err := svc.store.persistLocked(colPicks, colDraftOrder, colSchedule, colLineups, colPlayoffs, colScalars); err != nil {
		svc.store.mu.Unlock()
		t.Fatal(err)
	}
	svc.store.mu.Unlock()

	svc.SetPlayerSource(func() ([]Player, int64, string) {
		return players, 1, "live"
	})
	svc.SetScheduleSource(func() []GameInfo {
		games := make([]GameInfo, 0, len(nflTeams)*4)
		for _, w := range []int{15, 16, 17} {
			kickoff := now.Add(time.Duration(w-15) * 48 * time.Hour)
			if w == 15 {
				kickoff = now.Add(-6 * time.Hour) // Week 15 finished
			}
			for j := 0; j < len(nflTeams); j += 2 {
				games = append(games, GameInfo{
					ID:      fmt.Sprintf("nfl-w%d-%s-%s", w, nflTeams[j], nflTeams[j+1]),
					Week:    w,
					Away:    nflTeams[j],
					Home:    nflTeams[j+1],
					Kickoff:       kickoff,
					Final:         w == 15,
					ScoresPresent: w == 15,
					AwayScore:     20,
					HomeScore:     27,
				})
			}
		}
		return games
	})
	svc.SetWeekStatsSource(func(week int) []WeekStatLine {
		out := make([]WeekStatLine, 0, len(teams))
		for i, team := range teams {
			passYards := float64((14 - i) * 25) // Week 15: seed 1 > seed 2 > ... > seed 8
			if week == 16 {
				passYards = float64((i + 1) * 50) // Week 16: seeds 5..8 outscore
			}
			out = append(out, WeekStatLine{
				Key:    normalizePlayerKey(fmt.Sprintf("QB %s R1", team.ID), "QB"),
				Stats:  map[string]float64{"passYards": passYards},
				Source: StatSourceLedger,
			})
		}
		return out
	})
	return svc, teams
}

func withIntegrationReq(t *testing.T, svc *Service, email, rawURL string, fn func(*http.Request)) {
	t.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	withPublicEntryRequest(t, svc, email, func(r *http.Request) {
		clone := r.Clone(r.Context())
		clone.URL = parsed
		fn(clone)
	})
}

func TestPlayoffIntegrationMatchupsTeamLiveScoresAndPage(t *testing.T) {
	t.Setenv("COMMISSIONER_EMAILS", "commish@example.com")
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	svc, teams := playoffIntegrationSetup(t, now)
	addTestMember(t, svc, "commish@example.com", "Commish", teams[0].ID, "commissioner")
	addTestMember(t, svc, "seed8@example.com", "Seed Eight", teams[7].ID, "")

	opts := &PlayoffConfig{
		TeamCount: 8, StartWeek: 15, RoundLengthWeeks: 1,
		Qualification: "top-record", Reseed: true,
		BestOfWorst: "round1-losers", BestOfWorstWeeks: 2, ThirdPlace: true,
	}
	var preview PlayoffState
	withIntegrationReq(t, svc, "commish@example.com", "/admin", func(r *http.Request) {
		var err error
		preview, err = svc.AdminPreviewPlayoffsWithOptions(r, now, opts)
		if err != nil {
			t.Fatalf("AdminPreviewPlayoffsWithOptions: %v", err)
		}
		if _, err := svc.AdminPublishPlayoffs(r, preview.PreviewID, PlayoffPublishConfirmation, now); err != nil {
			t.Fatalf("AdminPublishPlayoffs: %v", err)
		}
	})

	// Week 15 MatchupsData: 4 QF matchups & WEEK 15 · PLAYOFFS label.
	withIntegrationReq(t, svc, "seed8@example.com", "/matchups?week=15", func(r *http.Request) {
		m15 := svc.MatchupsData(t.Context(), r)
		opts15, _ := m15["week_options"].([]map[string]any)
		foundW15Label := false
		for _, opt := range opts15 {
			if opt["value"] == "15" && opt["label"] == "WEEK 15 · PLAYOFFS" {
				foundW15Label = true
			}
		}
		if !foundW15Label {
			t.Fatalf("MatchupsData week_options missing WEEK 15 · PLAYOFFS: %+v", opts15)
		}
		if matchList, _ := m15["matchups"].([]map[string]any); len(matchList) != 4 {
			t.Fatalf("Week 15 matchups len = %d, want 4", len(matchList))
		}
	})

	// Advance Week 15 QFs -> spawns Week 16 SFs + Best of the Worst (Weeks 16-17).
	withIntegrationReq(t, svc, "commish@example.com", "/admin", func(r *http.Request) {
		if _, err := svc.AdminAdvancePlayoffsFromLedger(r, now); err != nil {
			t.Fatalf("AdminAdvancePlayoffsFromLedger W15: %v", err)
		}
	})

	// Week 16 MatchupsData, LiveScoresViewForWeek, TeamData, and PlayoffsPageData.
	withIntegrationReq(t, svc, "seed8@example.com", "/matchups?week=16", func(r *http.Request) {
		m16 := svc.MatchupsData(t.Context(), r)
		if m16["has_best_of_worst_week"] != true {
			t.Fatalf("MatchupsData(week=16) has_best_of_worst_week = %v, want true", m16["has_best_of_worst_week"])
		}
		bowWeek, _ := m16["best_of_worst_week"].(map[string]any)
		if rows, _ := bowWeek["standings"].([]map[string]any); len(rows) != 4 {
			t.Fatalf("Week 16 best_of_worst_week standings len = %d, want 4", len(rows))
		}

		live16, err := svc.LiveScoresViewForWeek(t.Context(), 16)
		if err != nil {
			t.Fatalf("LiveScoresViewForWeek(16): %v", err)
		}
		if live16["week"] != 16 {
			t.Fatalf("LiveScoresViewForWeek(16) week = %v, want 16", live16["week"])
		}

		pData := svc.PlayoffsPageData(t.Context(), r)
		if pData["has_published_bracket"] != true || pData["has_best_of_worst"] != true {
			t.Fatalf("PlayoffsPageData flags: published=%v bow=%v", pData["has_published_bracket"], pData["has_best_of_worst"])
		}
	})

	withIntegrationReq(t, svc, "seed8@example.com", "/team?week=16", func(r *http.Request) {
		team16 := svc.TeamData(r)
		curCard, _ := team16["current_matchup"].(map[string]any)
		if curCard["is_best_of_worst"] != true {
			t.Fatalf("TeamData(week=16) for QF loser current_matchup[is_best_of_worst] = %v, want true (card=%+v)", curCard["is_best_of_worst"], curCard)
		}
		if curCard["href"] != "/playoffs#best-of-worst" {
			t.Fatalf("TeamData BoW href = %v, want /playoffs#best-of-worst", curCard["href"])
		}
		teamWeekOpts, _ := team16["week_options"].([]map[string]any)
		foundTeamW16 := false
		for _, opt := range teamWeekOpts {
			if opt["value"] == "16" {
				foundTeamW16 = true
			}
		}
		if !foundTeamW16 {
			t.Fatalf("TeamData week_options %+v missing Week 16", teamWeekOpts)
		}
	})
}

func TestPlayoffIntegrationActionCenterSeatedAndSeatless(t *testing.T) {
	t.Setenv("COMMISSIONER_EMAILS", "commish@example.com")
	now := time.Date(2027, 1, 12, 12, 0, 0, 0, time.UTC)
	svc, teams := playoffIntegrationSetup(t, now)
	basePool := append(playoffDFSFixturePool(), func() []Player {
		var out []Player
		for _, team := range teams {
			out = append(out, Player{ID: fmt.Sprintf("int-qb-%s", team.ID), Name: fmt.Sprintf("QB %s", team.ID), Position: "QB", NFLTeam: "BUF", Projection: 20.0})
		}
		return out
	}()...)
	svc.SetPlayerSource(func() ([]Player, int64, string) { return basePool, 1, "live" })
	svc.SetPlayoffDFSSource(func() PlayoffDFSSnapshot {
		return PlayoffDFSSnapshot{
			Version: 1,
			Season:  2026,
			Games:   playoffDFSFixtureGames(now),
			Stats:   map[string]map[string]map[string]float64{},
			Health:  PlayoffDFSHealth{Enabled: true, State: "ready", ActiveSlate: PlayoffDFSSlateWC, GameCount: 3},
		}
	})

	addTestMember(t, svc, "commish@example.com", "Commish", teams[0].ID, "commissioner")
	addTestMember(t, svc, "seed8@example.com", "Seed Eight", teams[7].ID, "")
	addTestMember(t, svc, "seatless@example.com", "Seatless Member", "", "")

	opts := &PlayoffConfig{
		TeamCount: 8, StartWeek: 15, RoundLengthWeeks: 1,
		Qualification: "top-record", Reseed: true,
		BestOfWorst: "round1-losers", BestOfWorstWeeks: 2, ThirdPlace: true,
	}
	withIntegrationReq(t, svc, "commish@example.com", "/admin", func(r *http.Request) {
		preview, err := svc.AdminPreviewPlayoffsWithOptions(r, now, opts)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.AdminPublishPlayoffs(r, preview.PreviewID, PlayoffPublishConfirmation, now); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.AdminAdvancePlayoffsFromLedger(r, now); err != nil {
			t.Fatal(err)
		}
	})

	withIntegrationReq(t, svc, "seatless@example.com", "/", func(r *http.Request) {
		dash := svc.DashboardData(t.Context(), r)
		ac, _ := dash["action_center"].(map[string]any)
		if !actionCenterHasID(ac, "playoff-dfs-entry") {
			t.Fatalf("seatless admitted member missing playoff-dfs-entry in ActionCenter: %+v", ac["actions"])
		}
	})

	withIntegrationReq(t, svc, "seed8@example.com", "/", func(r *http.Request) {
		dash := svc.DashboardData(t.Context(), r)
		ac, _ := dash["action_center"].(map[string]any)
		for _, wantID := range []string{"playoff-dfs-entry", "playoffs-best-of-worst", "playoffs-hub"} {
			if !actionCenterHasID(ac, wantID) {
				t.Fatalf("seated BoW member missing %q in ActionCenter: %+v", wantID, ac["actions"])
			}
		}
	})
}

func actionCenterHasID(ac map[string]any, want string) bool {
	actions, _ := ac["actions"].([]map[string]any)
	for _, a := range actions {
		if fmt.Sprint(a["id"]) == want {
			return true
		}
	}
	return false
}
