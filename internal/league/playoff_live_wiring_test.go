package league

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func playoffWiringSetupWithKickoffs(t *testing.T, now time.Time, w15Kickoff time.Time, w15Final bool) (*Service, []Team) {
	t.Helper()
	svc, teams := playoffIntegrationSetup(t, now)
	nflTeams := []string{"BUF", "KC", "PHI", "DET", "BAL", "CIN", "SF", "DAL"}
	svc.SetScheduleSource(func() []GameInfo {
		games := make([]GameInfo, 0, len(nflTeams)*3)
		for _, w := range []int{15, 16, 17} {
			kickoff := now.Add(time.Duration(w-15) * 7 * 24 * time.Hour)
			if w == 15 {
				kickoff = w15Kickoff
			}
			for j := 0; j < len(nflTeams); j += 2 {
				final := w == 15 && w15Final
				games = append(games, GameInfo{
					ID:            fmt.Sprintf("nfl-w%d-%s-%s", w, nflTeams[j], nflTeams[j+1]),
					Week:          w,
					Away:          nflTeams[j],
					Home:          nflTeams[j+1],
					Kickoff:       kickoff,
					Final:         final,
					ScoresPresent: final,
					AwayScore:     20,
					HomeScore:     27,
				})
			}
		}
		return games
	})
	svc.feed = newLiveFeed(scheduleProvider{svc: svc}, svc)
	svc.feed.cacheFor = 45 * time.Second
	return svc, teams
}

func publishEightTeamBracket(t *testing.T, svc *Service, teams []Team, now time.Time) PlayoffState {
	t.Helper()
	addTestMember(t, svc, "commish@example.com", "Commish", teams[0].ID, "commissioner")
	opts := &PlayoffConfig{
		TeamCount: 8, StartWeek: 15, RoundLengthWeeks: 1,
		Qualification: "top-record", Reseed: true,
		BestOfWorst: "round1-losers", BestOfWorstWeeks: 2, ThirdPlace: true,
	}
	var published PlayoffState
	withIntegrationReq(t, svc, "commish@example.com", "/admin", func(r *http.Request) {
		preview, err := svc.AdminPreviewPlayoffsWithOptions(r, now, opts)
		if err != nil {
			t.Fatalf("AdminPreviewPlayoffsWithOptions: %v", err)
		}
		published, err = svc.AdminPublishPlayoffs(r, preview.PreviewID, PlayoffPublishConfirmation, now)
		if err != nil {
			t.Fatalf("AdminPublishPlayoffs: %v", err)
		}
	})
	return published
}

func TestFinalGameStatsRecordsAndBlocksPublishedPlayoffWeeks(t *testing.T) {
	t.Setenv("COMMISSIONER_EMAILS", "commish@example.com")
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	svc, teams := playoffWiringSetupWithKickoffs(t, now, now.Add(-4*time.Hour), true)
	publishEightTeamBracket(t, svc, teams, now)

	qbName := fmt.Sprintf("QB %s R1", teams[0].ID)
	qbKey := normalizePlayerKey(qbName, "QB")
	if err := svc.RecordFinalGameStats(15, "nfl-w15-BUF-KC", "BUF", "KC", []WeekStatLine{
		{Key: qbKey, Stats: map[string]float64{"passTD": 3}},
	}, true); err != nil {
		t.Fatalf("RecordFinalGameStats(15): %v", err)
	}
	lines := svc.store.FinalGameLines(15)
	if len(lines) == 0 {
		t.Fatal("expected Week 15 final game lines to persist for published playoff week")
	}
	merged := weekStatLinesByKey(svc.ApplyFinalGameStats(15, nil))
	if got := merged[qbKey].Stats["passTD"]; got != 3 {
		t.Fatalf("ApplyFinalGameStats(15) passTD = %v, want 3", got)
	}

	// Advance Week 15 QFs -> Week 15 is now final.
	withIntegrationReq(t, svc, "commish@example.com", "/admin", func(r *http.Request) {
		if _, err := svc.AdminAdvancePlayoffsFromLedger(r, now); err != nil {
			t.Fatalf("AdminAdvancePlayoffsFromLedger(15): %v", err)
		}
		if err := svc.AdminReopenFinalGameStats(r, 15, "nfl-w15-BUF-KC"); err == nil || !strings.Contains(err.Error(), "already closed") {
			t.Fatalf("AdminReopenFinalGameStats(15) = %v, want closed error", err)
		}
	})
	if err := svc.RecordFinalGameStats(15, "nfl-w15-PHI-DET", "PHI", "DET", nil, true); err != nil {
		t.Fatalf("RecordFinalGameStats after final: %v", err)
	}
	if got := svc.store.FinalGameLines(15); len(got) != len(lines) {
		t.Fatalf("RecordFinalGameStats wrote into already-final Week 15: before=%d after=%d", len(lines), len(got))
	}
}

func TestPlayoffWeekFinalUnlocksPlayersAndPinsStarters(t *testing.T) {
	t.Setenv("COMMISSIONER_EMAILS", "commish@example.com")
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	svc, teams := playoffWiringSetupWithKickoffs(t, now, now.Add(-48*time.Hour), true)
	publishEightTeamBracket(t, svc, teams, now)

	qbID := fmt.Sprintf("int-qb-%s", teams[0].ID)
	// Before Week 15 advances, Week 15 kicked-off player must stay locked even in Week 16.
	withIntegrationReq(t, svc, "commish@example.com", "/team", func(r *http.Request) {
		if _, err := svc.DropPlayer(r, teams[0].ID, qbID, playerDropConfirmation); err == nil || !strings.Contains(err.Error(), "locked") {
			t.Fatalf("DropPlayer while Week 15 unfinalized = %v, want locked error", err)
		}
	})

	// Record complete final boxes so Week 15 advances with pins.
	withIntegrationReq(t, svc, "commish@example.com", "/admin", func(r *http.Request) {
		if _, err := svc.AdminAdvancePlayoffsFromLedger(r, now); err != nil {
			t.Fatalf("AdminAdvancePlayoffsFromLedger: %v", err)
		}
	})

	snapBefore := svc.matchupStatsSnapshot(15)
	ledgerBefore := svc.teamWeekLedgerFromSnapshot(svc.store.Snapshot(), teams[0].ID, 15, snapBefore)

	// Once Week 15 playoffs are final and before Week 16 kicks off, the player unlocks for Week 16 drop.
	withIntegrationReq(t, svc, "commish@example.com", "/team", func(r *http.Request) {
		if _, err := svc.DropPlayer(r, teams[0].ID, qbID, playerDropConfirmation); err != nil {
			t.Fatalf("DropPlayer after Week 15 playoff finality failed: %v", err)
		}
	})

	// Week 15 pinned ledger stays unchanged even after dropping that starter in Week 16.
	stateAfter := svc.store.Snapshot()
	ledgerAfter := svc.teamWeekLedgerFromSnapshot(stateAfter, teams[0].ID, 15, snapBefore)
	if ledgerAfter.Total != ledgerBefore.Total || !ledgerAfter.Final {
		t.Fatalf("Week 15 ledger drifted after Week 16 drop: before=%+v after=%+v", ledgerBefore.Total, ledgerAfter.Total)
	}
}

func TestPlayoffTruthMapOverlaysLiveScoresAndMarksActiveWeek(t *testing.T) {
	t.Setenv("COMMISSIONER_EMAILS", "commish@example.com")
	now := time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC)
	svc, teams := playoffWiringSetupWithKickoffs(t, now, now.Add(-2*time.Hour), false)
	publishEightTeamBracket(t, svc, teams, now)

	// Active Week 15: SF/BUF games in progress.
	svc.SetLiveStatusSource(func() LiveStatus {
		return LiveStatus{
			Enabled:   true,
			CheckedAt: now,
			Games: map[string]LiveGameState{
				"BUF": {GameID: "nfl-w15-BUF-KC", Week: 15, Away: "BUF", Home: "KC", InProgress: true, Period: "Q4", Clock: "2:00"},
			},
			GamesByWeek: map[int]map[string]LiveGameState{
				15: {
					"BUF": {GameID: "nfl-w15-BUF-KC", Week: 15, Away: "BUF", Home: "KC", InProgress: true, Period: "Q4", Clock: "2:00"},
				},
			},
		}
	})

	req := httptest.NewRequest(http.MethodGet, "/playoffs", nil)
	page := svc.PlayoffsPageData(t.Context(), req)
	truth, _ := page["playoff_truth"].(map[string]any)
	matchups, _ := truth["matchups"].([]map[string]any)
	if len(matchups) != 4 {
		t.Fatalf("matchups len = %d, want 4", len(matchups))
	}
	first := matchups[0]
	if first["home_score_text"] == "0.0" || first["away_score_text"] == "0.0" {
		t.Fatalf("expected live Week 15 scores overlaid on playoffTruthMap, got home=%v away=%v", first["home_score_text"], first["away_score_text"])
	}
	if first["is_live_bound"] != true {
		t.Fatalf("active Week 15 QF should have is_live_bound=true, got %v", first["is_live_bound"])
	}
	if truth["active_week"] != 15 || truth["active_round_label"] != "Quarterfinals" {
		t.Fatalf("active_week/round_label = (%v, %v), want (15, Quarterfinals)", truth["active_week"], truth["active_round_label"])
	}
	if page["has_upcoming_bow"] != true {
		t.Fatalf("expected has_upcoming_bow=true before Week 15 finishes")
	}
}

func TestMatchupsFeaturedNextWeekIncludesPlayoffs(t *testing.T) {
	t.Setenv("COMMISSIONER_EMAILS", "commish@example.com")
	now := time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC)
	svc, teams := playoffWiringSetupWithKickoffs(t, now, now.Add(-2*time.Hour), false)
	publishEightTeamBracket(t, svc, teams, now)

	withIntegrationReq(t, svc, "commish@example.com", "/matchups?week=15", func(r *http.Request) {
		mData := svc.MatchupsData(t.Context(), r)
		myMatchup, _ := mData["my_matchup"].(map[string]any)
		if myMatchup["has_next_week"] != true || myMatchup["next_week"] != 15 {
			t.Fatalf("Matchups my_matchup next_week = (%v, %v), want (true, 15)", myMatchup["has_next_week"], myMatchup["next_week"])
		}
		if myMatchup["next_lineup_href"] != "/team?week=15#lineup" {
			t.Fatalf("next_lineup_href = %v, want /team?week=15#lineup", myMatchup["next_lineup_href"])
		}
	})
}

func TestTeamCurrentMatchupCardShowsLivePlayoffScore(t *testing.T) {
	t.Setenv("COMMISSIONER_EMAILS", "commish@example.com")
	now := time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC)
	svc, teams := playoffWiringSetupWithKickoffs(t, now, now.Add(-2*time.Hour), false)
	publishEightTeamBracket(t, svc, teams, now)
	svc.SetLiveStatusSource(func() LiveStatus {
		return LiveStatus{
			Enabled:   true,
			CheckedAt: now,
			Games: map[string]LiveGameState{
				"BUF": {GameID: "nfl-w15-BUF-KC", Week: 15, Away: "BUF", Home: "KC", InProgress: true},
			},
			GamesByWeek: map[int]map[string]LiveGameState{
				15: {
					"BUF": {GameID: "nfl-w15-BUF-KC", Week: 15, Away: "BUF", Home: "KC", InProgress: true},
				},
			},
		}
	})

	withIntegrationReq(t, svc, "commish@example.com", "/team?week=15", func(r *http.Request) {
		teamData := svc.TeamData(r)
		card, _ := teamData["current_matchup"].(map[string]any)
		if card["has_score"] != true {
			t.Fatalf("expected has_score=true during active Week 15 playoff game, card=%+v", card)
		}
		if card["score_mine"] == "" || card["score_mine"] == "0.0" {
			t.Fatalf("expected live score_mine, got %v", card["score_mine"])
		}
		if card["proj_mine"] == "" {
			t.Fatalf("expected proj_mine preserved alongside live score")
		}
	})
}

func TestWeekFingerprintAndFeedCacheRespondToPlayoffTransitions(t *testing.T) {
	t.Setenv("COMMISSIONER_EMAILS", "commish@example.com")
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	svc, teams := playoffWiringSetupWithKickoffs(t, now, now.Add(-4*time.Hour), true)

	// Warm the live feed cache BEFORE publishing playoffs (Week 14 final).
	beforeSnap := svc.feed.Snapshot(t.Context(), now)
	if beforeSnap.Week != 14 {
		t.Fatalf("initial cached week = %d, want 14", beforeSnap.Week)
	}
	fpBefore := svc.WeekFingerprint()

	publishEightTeamBracket(t, svc, teams, now)

	fpPublished := svc.WeekFingerprint()
	if fpPublished == fpBefore {
		t.Fatalf("WeekFingerprint did not change after AdminPublishPlayoffs: %q", fpPublished)
	}
	afterPublishSnap := svc.feed.Snapshot(t.Context(), now)
	if afterPublishSnap.Week != 15 {
		t.Fatalf("feed.Snapshot immediately after publish returned cached week %d, want 15", afterPublishSnap.Week)
	}

	withIntegrationReq(t, svc, "commish@example.com", "/admin", func(r *http.Request) {
		if _, err := svc.AdminAdvancePlayoffsFromLedger(r, now); err != nil {
			t.Fatalf("AdminAdvancePlayoffsFromLedger: %v", err)
		}
	})
	fpAdvanced := svc.WeekFingerprint()
	if fpAdvanced == fpPublished {
		t.Fatalf("WeekFingerprint did not change after playoff advancement: %q", fpAdvanced)
	}
	afterAdvanceSnap := svc.feed.Snapshot(t.Context(), now)
	if afterAdvanceSnap.Week != 16 {
		t.Fatalf("feed.Snapshot immediately after Week 15 advance returned week %d, want 16", afterAdvanceSnap.Week)
	}
}

func TestPlayoffAutoAdvanceViaRosterOpsAfterCompleteFinalBoxes(t *testing.T) {
	t.Setenv("COMMISSIONER_EMAILS", "commish@example.com")
	now := time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC)
	kickoff := now.Add(-8 * time.Hour)
	svc, teams := playoffWiringSetupWithKickoffs(t, now, kickoff, false)
	publishEightTeamBracket(t, svc, teams, now)
	svc.SetStatsUpdatedSource(func() time.Time { return kickoff.Add(-time.Hour) }) // ledger still behind
	svc.SetWeekStatsSource(func(week int) []WeekStatLine { return svc.ApplyFinalGameStats(week, nil) })

	// While Week 15 games have not settled via complete boxes or settled ledger, rosterOpsTick is a no-op.
	svc.rosterOpsTick(now)
	if got := len(svc.store.PlayoffTruth().Matchups); got != 4 {
		t.Fatalf("auto-advance fired prematurely before final boxes: matchups=%d", got)
	}

	// Record complete final boxes for all four Week 15 NFL games.
	nflTeams := []string{"BUF", "KC", "PHI", "DET", "BAL", "CIN", "SF", "DAL"}
	for j := 0; j < len(nflTeams); j += 2 {
		away, home := nflTeams[j], nflTeams[j+1]
		gameID := fmt.Sprintf("nfl-w15-%s-%s", away, home)
		var lines []WeekStatLine
		for i, team := range teams {
			if nflTeams[i%len(nflTeams)] == away || nflTeams[i%len(nflTeams)] == home {
				lines = append(lines, WeekStatLine{
					Key:   normalizePlayerKey(fmt.Sprintf("QB %s R1", team.ID), "QB"),
					Stats: map[string]float64{"passYards": float64((14 - i) * 25)},
				})
			}
		}
		if err := svc.RecordFinalGameStats(15, gameID, away, home, lines, true); err != nil {
			t.Fatalf("RecordFinalGameStats(%s): %v", gameID, err)
		}
	}

	svc.rosterOpsTick(now.Add(time.Minute))
	truth := svc.store.PlayoffTruth()
	if len(truth.Matchups) <= 4 || truth.BestOfWorst == nil {
		t.Fatalf("rosterOpsTick did not auto-advance Week 15 with complete final boxes: matchups=%d bow=%v", len(truth.Matchups), truth.BestOfWorst)
	}
	foundAudit := false
	for _, ev := range svc.store.Snapshot().CommissionerEvents {
		if ev.Kind == "playoff.auto_advance" {
			foundAudit = true
			break
		}
	}
	if !foundAudit {
		t.Fatalf("missing playoff.auto_advance commissioner event")
	}
}

func TestTeamWeekOptionsForStateUsesBestOfWorstFinality(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	games := make([]GameInfo, 0, 2)
	games = append(games, GameInfo{ID: "g16", Week: 16, Kickoff: now.Add(24 * time.Hour), Away: "BUF", Home: "KC"})
	games = append(games, GameInfo{ID: "g17", Week: 17, Kickoff: now.Add(8 * 24 * time.Hour), Away: "PHI", Home: "DET"})
	state := PersistedState{
		Schedule: &SeasonSchedule{Weeks: []ScheduleWeek{
			{Week: 14, Matchups: []LeagueMatchup{{HomeTeamID: "t1", AwayTeamID: "t2", Final: true}}},
		}},
		Playoffs: &PlayoffState{
			Status: PlayoffStatusPublished,
			Config: PlayoffConfig{TeamCount: 4, StartWeek: 16, RoundLengthWeeks: 1},
			Matchups: []PlayoffMatchup{
				{ID: "r1-1", Round: 1, Week: 16, HomeTeamID: "t1", AwayTeamID: "t4", Final: true},
				{ID: "r1-2", Round: 1, Week: 16, HomeTeamID: "t2", AwayTeamID: "t3", Final: true},
				{ID: "championship", Round: 2, Week: 17, HomeTeamID: "t1", AwayTeamID: "t2"},
			},
			BestOfWorst: &BestOfWorstState{
				Weeks: []int{16, 17},
			},
		},
	}

	// Bracket W16 matchups are Final, but Best of the Worst W16 is NOT final yet:
	// W16 must stay editable (ReadOnly == false, no closed notice).
	sel := teamWeekOptionsForState("16", state, games, now)
	if !containsInt(sel.Weeks, 16) || sel.Week != 16 || sel.ReadOnly || sel.Notice != "" {
		t.Fatalf("W16 BoW still open but marked closed/readonly: %+v", sel)
	}

	// Once BoW W16 is recorded final, W16 becomes ReadOnly with closed notice.
	state.Playoffs.BestOfWorst.FinalWeeks = []int{16}
	selFinal := teamWeekOptionsForState("16", state, games, now)
	if !containsInt(selFinal.Weeks, 16) || selFinal.Week != 16 || !selFinal.ReadOnly || !strings.Contains(selFinal.Notice, "closed") {
		t.Fatalf("W16 BoW final should mark W16 closed/readonly: %+v", selFinal)
	}
}
