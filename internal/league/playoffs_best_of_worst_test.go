package league

import (
	"fmt"
	"slices"
	"sort"
	"testing"
	"time"
)

// bowAdvance is a small fatal-on-error wrapper around
// AdvancePlayoffRoundWithWeekScores.
func bowAdvance(t *testing.T, state PlayoffState, results []PlayoffRoundResult, weekScores map[int]map[string]float64) PlayoffState {
	t.Helper()
	next, err := AdvancePlayoffRoundWithWeekScores(state, results, weekScores)
	if err != nil {
		t.Fatalf("AdvancePlayoffRoundWithWeekScores: %v (results=%+v weekScores=%+v)", err, results, weekScores)
	}
	return next
}

// bowMatchupBetween finds the matchup pairing a and b (either orientation)
// in the given week (week <= 0 matches any week).
func bowMatchupBetween(t *testing.T, state PlayoffState, a, b string, week int) PlayoffMatchup {
	t.Helper()
	for _, m := range state.Matchups {
		if week > 0 && m.Week != week {
			continue
		}
		if (m.HomeTeamID == a && m.AwayTeamID == b) || (m.HomeTeamID == b && m.AwayTeamID == a) {
			return m
		}
	}
	t.Fatalf("no matchup between %q and %q in week %d (matchups=%+v)", a, b, week, state.Matchups)
	return PlayoffMatchup{}
}

// bowThirdPlaceBetween finds the third-place matchup pairing a and b.
func bowThirdPlaceBetween(t *testing.T, state PlayoffState, a, b string, week int) PlayoffMatchup {
	t.Helper()
	m := bowMatchupBetween(t, state, a, b, week)
	if got := postseasonBracketKey(m.Bracket); got != "thirdplace" {
		t.Fatalf("matchup %s (%s vs %s, week %d) bracket = %q (key %q), want a third-place matchup", m.ID, a, b, week, m.Bracket, got)
	}
	return m
}

// bowWinnerResult builds a result for matchup m in which winner always wins.
func bowWinnerResult(m PlayoffMatchup, winner string) PlayoffRoundResult {
	res := PlayoffRoundResult{MatchupID: m.ID, HomeScore: 90, AwayScore: 120}
	if winner == m.HomeTeamID {
		res.HomeScore, res.AwayScore = 120, 90
	}
	return res
}

// bowAuthoritativeResult builds a final, authoritative result (the shape
// the store's published-bracket advancement boundary requires) for matchup
// m in which winner always wins.
func bowAuthoritativeResult(m PlayoffMatchup, winner string, at time.Time) PlayoffRoundResult {
	res := bowWinnerResult(m, winner)
	res.Final = true
	res.Authoritative = true
	res.SourceState = "final"
	res.Source = "test-ledger"
	res.ObservedAt = at
	return res
}

func bowWinnerResultBetween(t *testing.T, state PlayoffState, a, b, winner string, week int) PlayoffRoundResult {
	t.Helper()
	return bowWinnerResult(bowMatchupBetween(t, state, a, b, week), winner)
}

func bowStanding(t *testing.T, state PlayoffState, teamID string) BestOfWorstStanding {
	t.Helper()
	if state.BestOfWorst == nil {
		t.Fatalf("BestOfWorst is nil, want a standing for %q", teamID)
	}
	for _, s := range state.BestOfWorst.Standings {
		if s.TeamID == teamID {
			return s
		}
	}
	t.Fatalf("no BestOfWorst standing for %q (standings=%+v)", teamID, state.BestOfWorst.Standings)
	return BestOfWorstStanding{}
}

func bowAssertInts(t *testing.T, label string, got, want []int) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %v, want %v", label, got, want)
	}
}

func bowAssertTeamSet(t *testing.T, label string, got, want []string) {
	t.Helper()
	g := append([]string(nil), got...)
	sort.Strings(g)
	w := append([]string(nil), want...)
	sort.Strings(w)
	if !slices.Equal(g, w) {
		t.Errorf("%s = %v, want set %v (sorted got %v)", label, got, want, g)
	}
}

func bowComplete(state PlayoffState) bool {
	s := state
	return PlayoffsComplete(&s)
}

// bowStorePhase reads the persisted league phase from the test service's
// store (the same locked-state pattern other service tests use).
func bowStorePhase(svc *Service) string {
	svc.store.mu.RLock()
	defer svc.store.mu.RUnlock()
	return svc.store.state.Phase
}

// TestBestOfWorstRound1LosersAll8LifecycleAndThirdPlace drives an 8-team,
// round1-losers Best of the Worst bracket from the quarterfinals through
// the championship, third-place game, and both Best of the Worst weeks.
func TestBestOfWorstRound1LosersAll8LifecycleAndThirdPlace(t *testing.T) {
	cfg := PlayoffConfig{
		TeamCount:        8,
		StartWeek:        15,
		RoundLengthWeeks: 1,
		Reseed:           true,
		BestOfWorst:      "round1-losers",
		BestOfWorstWeeks: 2,
		ThirdPlace:       true,
	}
	state, err := GeneratePlayoffState(fixtureStandings(8), nil, cfg)
	if err != nil {
		t.Fatalf("GeneratePlayoffState: %v", err)
	}
	if state.BestOfWorst != nil {
		t.Fatalf("round1-losers BestOfWorst must not exist before round 1 completes: %+v", state.BestOfWorst)
	}

	// Week 15 quarterfinals: seeds 1-4 win, seeds 5-8 lose.
	round1 := matchupsForRound(state.Matchups, "championship", 1)
	if len(round1) != 4 {
		t.Fatalf("round-1 matchup count = %d, want 4 (%+v)", len(round1), round1)
	}
	winners := map[string]bool{"team-1": true, "team-2": true, "team-3": true, "team-4": true}
	var qfResults []PlayoffRoundResult
	for _, m := range round1 {
		if m.Week != 15 {
			t.Fatalf("quarterfinal %s week = %d, want 15", m.ID, m.Week)
		}
		if winners[m.HomeTeamID] {
			qfResults = append(qfResults, bowWinnerResult(m, m.HomeTeamID))
		} else if winners[m.AwayTeamID] {
			qfResults = append(qfResults, bowWinnerResult(m, m.AwayTeamID))
		} else {
			t.Fatalf("quarterfinal %s does not involve a 1-4 seed winner: %+v", m.ID, m)
		}
	}
	state = bowAdvance(t, state, qfResults, nil)

	// Championship semifinals in Week 16: reseeded 1v4 and 2v3.
	round2 := matchupsForRound(state.Matchups, "championship", 2)
	if len(round2) != 2 {
		t.Fatalf("round-2 matchup count = %d, want 2 (%+v)", len(round2), state.Matchups)
	}
	wantPairs := map[[2]int]bool{{1, 4}: true, {2, 3}: true}
	for _, m := range round2 {
		if m.Week != 16 {
			t.Errorf("semifinal %s week = %d, want 16", m.ID, m.Week)
		}
		pair := [2]int{m.HomeSeed, m.AwaySeed}
		if pair[0] > pair[1] {
			pair[0], pair[1] = pair[1], pair[0]
		}
		if !wantPairs[pair] {
			t.Errorf("semifinal pairing = %v, want 1v4 or 2v3 (%+v)", pair, m)
		}
	}
	_ = bowMatchupBetween(t, state, "team-1", "team-4", 16)
	_ = bowMatchupBetween(t, state, "team-2", "team-3", 16)

	// Best of the Worst initializes from the four quarterfinal losers,
	// covering Weeks 16-17, as a non-head-to-head contest.
	bow := state.BestOfWorst
	if bow == nil {
		t.Fatalf("BestOfWorst must initialize once championship round 1 completes (matchups=%+v)", state.Matchups)
	}
	if bow.Mode != "round1-losers" {
		t.Errorf("BestOfWorst.Mode = %q, want %q", bow.Mode, "round1-losers")
	}
	bowAssertInts(t, "BestOfWorst.Weeks", bow.Weeks, []int{16, 17})
	bowAssertInts(t, "BestOfWorst.FinalWeeks", bow.FinalWeeks, nil)
	if bow.Final || bow.WinnerTeamID != "" {
		t.Errorf("new BestOfWorst must not be final: %+v", bow)
	}
	bowAssertTeamSet(t, "BestOfWorst.TeamIDs", bow.TeamIDs, []string{"team-5", "team-6", "team-7", "team-8"})
	if len(bow.Standings) != 4 {
		t.Fatalf("BestOfWorst standings count = %d, want 4 (%+v)", len(bow.Standings), bow.Standings)
	}
	for _, s := range bow.Standings {
		var seed int
		if _, err := fmt.Sscanf(s.TeamID, "team-%d", &seed); err != nil {
			t.Fatalf("bad fixture team id %q: %v", s.TeamID, err)
		}
		if s.OriginalSeed != seed {
			t.Errorf("standing for %s OriginalSeed = %d, want %d", s.TeamID, s.OriginalSeed, seed)
		}
		if len(s.WeekScores) != 0 || s.TotalScore != 0 || s.BestWeek != 0 || s.WeeksPlayed != 0 {
			t.Errorf("new standing for %s must be zeroed, got %+v", s.TeamID, s)
		}
	}
	// Zero head-to-head matchups for Best of the Worst teams after Week 15:
	// no Week >= 16 matchup may involve a quarterfinal loser.
	bowTeams := map[string]bool{"team-5": true, "team-6": true, "team-7": true, "team-8": true}
	for _, m := range state.Matchups {
		if m.Week >= 16 && (bowTeams[m.HomeTeamID] || bowTeams[m.AwayTeamID]) {
			t.Errorf("Best of the Worst team appears in a head-to-head matchup after Week 15: %+v", m)
		}
	}
	if state.ChampionTeamID != "" || state.BestOfWorstWinnerTeamID != "" {
		t.Errorf("no champion/BestOfWorst winner may be recorded after quarterfinals: champion=%q bowWinner=%q", state.ChampionTeamID, state.BestOfWorstWinnerTeamID)
	}
	if bowComplete(state) {
		t.Error("PlayoffsComplete = true after quarterfinals, want false")
	}

	// Week 16: semifinal winners 1 and 2, semifinal losers 3 and 4, and
	// the first Best of the Worst week.
	week16Scores := map[int]map[string]float64{
		16: {"team-8": 130, "team-7": 115, "team-6": 100, "team-5": 90},
	}
	sfResults := []PlayoffRoundResult{
		bowWinnerResultBetween(t, state, "team-1", "team-4", "team-1", 16),
		bowWinnerResultBetween(t, state, "team-2", "team-3", "team-2", 16),
	}
	state = bowAdvance(t, state, sfResults, week16Scores)

	// Week 17: championship 1v2 and the third-place game 3v4.
	champ := bowMatchupBetween(t, state, "team-1", "team-2", 17)
	if champ.Bracket != "championship" || champ.Round != 3 {
		t.Errorf("Week 17 championship matchup = %+v, want championship round 3", champ)
	}
	bowThirdPlaceBetween(t, state, "team-3", "team-4", 17)
	if bow := state.BestOfWorst; bow == nil {
		t.Fatal("BestOfWorst disappeared after Week 16")
	} else {
		bowAssertInts(t, "BestOfWorst.FinalWeeks after Week 16", bow.FinalWeeks, []int{16})
		if bow.Final || bow.WinnerTeamID != "" {
			t.Errorf("BestOfWorst must not be final after only Week 16: %+v", bow)
		}
	}
	s8 := bowStanding(t, state, "team-8")
	if s8.TotalScore != 130 || s8.BestWeek != 130 || s8.WeeksPlayed != 1 || s8.Rank != 1 {
		t.Errorf("team-8 after Week 16 = %+v, want total/best 130, played 1, rank 1", s8)
	}
	s5 := bowStanding(t, state, "team-5")
	if s5.TotalScore != 90 || s5.BestWeek != 90 || s5.WeeksPlayed != 1 || s5.Rank != 4 {
		t.Errorf("team-5 after Week 16 = %+v, want total/best 90, played 1, rank 4", s5)
	}
	if state.ChampionTeamID != "" || state.ThirdPlaceTeamID != "" {
		t.Errorf("champion/third-place must not be recorded before Week 17 games: champion=%q third=%q", state.ChampionTeamID, state.ThirdPlaceTeamID)
	}
	if bowComplete(state) {
		t.Error("PlayoffsComplete = true after Week 16, want false (championship, third place, and one BestOfWorst week remain)")
	}

	week17Scores := map[int]map[string]float64{
		17: {"team-6": 150, "team-8": 110, "team-7": 80, "team-5": 70},
	}

	// Partial-completion edge: finalizing the championship and third-place
	// games BEFORE Week 17 Best of the Worst scores are recorded must not
	// complete the playoffs; recording Week 17 scores afterwards must.
	partialResults := []PlayoffRoundResult{
		bowWinnerResultBetween(t, state, "team-1", "team-2", "team-1", 17),
		bowWinnerResult(bowThirdPlaceBetween(t, state, "team-3", "team-4", 17), "team-3"),
	}
	partial := bowAdvance(t, state, partialResults, nil)
	if partial.ChampionTeamID != "team-1" {
		t.Errorf("partial: ChampionTeamID = %q, want team-1", partial.ChampionTeamID)
	}
	if partial.ThirdPlaceTeamID != "team-3" {
		t.Errorf("partial: ThirdPlaceTeamID = %q, want team-3 (winner of the third-place game over team-4)", partial.ThirdPlaceTeamID)
	}
	if partial.BestOfWorst == nil || partial.BestOfWorst.Final {
		t.Fatalf("partial: BestOfWorst must exist and stay non-final without Week 17 scores: %+v", partial.BestOfWorst)
	}
	bowAssertInts(t, "partial BestOfWorst.FinalWeeks", partial.BestOfWorst.FinalWeeks, []int{16})
	if bowComplete(partial) {
		t.Error("partial: PlayoffsComplete = true with championship + third place final but Week 17 BestOfWorst scores missing, want false")
	}
	partial = bowAdvance(t, partial, nil, week17Scores)
	if partial.BestOfWorst == nil || !partial.BestOfWorst.Final {
		t.Fatalf("partial after Week 17 scores: BestOfWorst must be final: %+v", partial.BestOfWorst)
	}
	if partial.BestOfWorstWinnerTeamID != "team-6" || !bowComplete(partial) {
		t.Errorf("partial after Week 17 scores: BestOfWorstWinnerTeamID=%q complete=%v, want team-6/true", partial.BestOfWorstWinnerTeamID, bowComplete(partial))
	}

	// Main line: Week 17 championship, third place, and Best of the Worst
	// scores all land together. Seed 6's 150-point surge (100+150=250)
	// overtakes seed 8 (130+110=240).
	finalResults := []PlayoffRoundResult{
		bowWinnerResultBetween(t, state, "team-1", "team-2", "team-1", 17),
		bowWinnerResult(bowThirdPlaceBetween(t, state, "team-3", "team-4", 17), "team-3"),
	}
	state = bowAdvance(t, state, finalResults, week17Scores)

	if state.ChampionTeamID != "team-1" {
		t.Errorf("ChampionTeamID = %q, want team-1", state.ChampionTeamID)
	}
	if state.RunnerUpTeamID != "team-2" {
		t.Errorf("RunnerUpTeamID = %q, want team-2", state.RunnerUpTeamID)
	}
	if state.ThirdPlaceTeamID != "team-3" {
		t.Errorf("ThirdPlaceTeamID = %q, want team-3", state.ThirdPlaceTeamID)
	}
	if got := bowMatchupBetween(t, state, "team-1", "team-2", 17); !got.Final || got.WinnerTeamID != "team-1" {
		t.Errorf("championship matchup = %+v, want final with winner team-1", got)
	}
	if got := bowThirdPlaceBetween(t, state, "team-3", "team-4", 17); !got.Final || got.WinnerTeamID != "team-3" {
		t.Errorf("third-place matchup = %+v, want final with winner team-3", got)
	}
	if state.BestOfWorstWinnerTeamID != "team-6" {
		t.Errorf("BestOfWorstWinnerTeamID = %q, want team-6 (100+150=250 beats team-8's 130+110=240)", state.BestOfWorstWinnerTeamID)
	}
	bow = state.BestOfWorst
	if bow == nil {
		t.Fatal("BestOfWorst is nil at the end of the lifecycle")
	}
	if !bow.Final || bow.WinnerTeamID != "team-6" {
		t.Errorf("BestOfWorst final/winner = final:%v winner:%q, want true/team-6 (%+v)", bow.Final, bow.WinnerTeamID, bow)
	}
	bowAssertInts(t, "BestOfWorst.FinalWeeks at end", bow.FinalWeeks, []int{16, 17})
	wantTotals := map[string]float64{"team-6": 250, "team-8": 240, "team-7": 195, "team-5": 160}
	wantBest := map[string]float64{"team-6": 150, "team-8": 130, "team-7": 115, "team-5": 90}
	wantRanks := map[string]int{"team-6": 1, "team-8": 2, "team-7": 3, "team-5": 4}
	for _, id := range []string{"team-5", "team-6", "team-7", "team-8"} {
		s := bowStanding(t, state, id)
		if s.TotalScore != wantTotals[id] || s.BestWeek != wantBest[id] || s.Rank != wantRanks[id] || s.WeeksPlayed != 2 {
			t.Errorf("%s final standing = %+v, want total %v best %v rank %d played 2", id, s, wantTotals[id], wantBest[id], wantRanks[id])
		}
	}
	if len(bow.Standings) > 0 && bow.Standings[0].TeamID != "team-6" {
		t.Errorf("BestOfWorst standings[0] = %q, want rank-1 team-6 (%+v)", bow.Standings[0].TeamID, bow.Standings)
	}
	if !bowComplete(state) {
		t.Error("PlayoffsComplete = false after championship + third place + all BestOfWorst weeks final, want true")
	}
}

// bowRunNonPlayoffWeeks builds a 4-team-playoff/8-team-league bracket and
// records the given Best of the Worst weeks (nil week = not recorded).
func bowRunNonPlayoffWeeks(t *testing.T, cfg PlayoffConfig, week15, week16 map[string]float64) PlayoffState {
	t.Helper()
	state, err := GeneratePlayoffState(fixtureStandings(8), nil, cfg)
	if err != nil {
		t.Fatalf("GeneratePlayoffState: %v", err)
	}
	if week15 != nil {
		state = bowAdvance(t, state, nil, map[int]map[string]float64{15: week15})
	}
	if week16 != nil {
		state = bowAdvance(t, state, nil, map[int]map[string]float64{16: week16})
	}
	return state
}

// TestBestOfWorstTiebreakChain pins the exact Best of the Worst tiebreak
// chain on a tied two-week TotalScore: higher BestWeek wins, then lower
// OriginalSeed, then TeamID ascending.
func TestBestOfWorstTiebreakChain(t *testing.T) {
	cfg := PlayoffConfig{
		TeamCount:        4,
		StartWeek:        15,
		RoundLengthWeeks: 1,
		Reseed:           true,
		BestOfWorst:      "non-playoff",
		BestOfWorstWeeks: 2,
		ThirdPlace:       true,
	}

	t.Run("higher BestWeek breaks a TotalScore tie regardless of seed", func(t *testing.T) {
		// Every contestant totals 150. Best weeks run seed 8 (100) >
		// seed 7 (95) > seed 6 (90) > seed 5 (85), so the worst seed
		// (team-8) must win on BestWeek alone.
		state := bowRunNonPlayoffWeeks(t, cfg,
			map[string]float64{"team-8": 100, "team-7": 95, "team-6": 90, "team-5": 85},
			map[string]float64{"team-8": 50, "team-7": 55, "team-6": 60, "team-5": 65},
		)
		bow := state.BestOfWorst
		if bow == nil || !bow.Final {
			t.Fatalf("BestOfWorst must be final after both weeks: %+v", bow)
		}
		if bow.WinnerTeamID != "team-8" || state.BestOfWorstWinnerTeamID != "team-8" {
			t.Errorf("winner = bow:%q state:%q, want team-8 (highest BestWeek on tied 150 totals)", bow.WinnerTeamID, state.BestOfWorstWinnerTeamID)
		}
		wantOrder := []string{"team-8", "team-7", "team-6", "team-5"}
		wantBest := []float64{100, 95, 90, 85}
		for i, id := range wantOrder {
			s := bow.Standings[i]
			if s.TeamID != id || s.TotalScore != 150 || s.BestWeek != wantBest[i] || s.Rank != i+1 {
				t.Errorf("standings[%d] = %+v, want %s total 150 best %v rank %d", i, s, id, wantBest[i], i+1)
			}
		}
	})

	t.Run("lower OriginalSeed breaks a TotalScore and BestWeek tie", func(t *testing.T) {
		// Every contestant is identical: 100 + 50 = 150, best week 100.
		// The lowest original seed among the contestants (team-5, seed 5)
		// must win.
		equal := map[string]float64{"team-5": 100, "team-6": 100, "team-7": 100, "team-8": 100}
		equal2 := map[string]float64{"team-5": 50, "team-6": 50, "team-7": 50, "team-8": 50}
		state := bowRunNonPlayoffWeeks(t, cfg, equal, equal2)
		bow := state.BestOfWorst
		if bow == nil || !bow.Final {
			t.Fatalf("BestOfWorst must be final after both weeks: %+v", bow)
		}
		if bow.WinnerTeamID != "team-5" || state.BestOfWorstWinnerTeamID != "team-5" {
			t.Errorf("winner = bow:%q state:%q, want team-5 (lowest OriginalSeed on a full tie)", bow.WinnerTeamID, state.BestOfWorstWinnerTeamID)
		}
		wantOrder := []string{"team-5", "team-6", "team-7", "team-8"}
		for i, id := range wantOrder {
			s := bow.Standings[i]
			if s.TeamID != id || s.TotalScore != 150 || s.BestWeek != 100 || s.OriginalSeed != i+5 || s.Rank != i+1 {
				t.Errorf("standings[%d] = %+v, want %s total 150 best 100 seed %d rank %d", i, s, id, i+5, i+1)
			}
		}
	})

	t.Run("TeamID ascending is the final deterministic tiebreak", func(t *testing.T) {
		// Total, BestWeek, and OriginalSeed are all equal (deliberately
		// duplicated seeds, which the generated brackets never produce),
		// so only TeamID ASC can order the field deterministically.
		state := PlayoffState{
			Config: cfg,
			BestOfWorst: &BestOfWorstState{
				Mode:    "non-playoff",
				Weeks:   []int{15, 16},
				TeamIDs: []string{"team-b", "team-a", "team-c"},
				Standings: []BestOfWorstStanding{
					{TeamID: "team-b", OriginalSeed: 7, WeekScores: map[int]float64{}},
					{TeamID: "team-a", OriginalSeed: 7, WeekScores: map[int]float64{}},
					{TeamID: "team-c", OriginalSeed: 7, WeekScores: map[int]float64{}},
				},
			},
		}
		state = bowAdvance(t, state, nil, map[int]map[string]float64{
			15: {"team-a": 100, "team-b": 100, "team-c": 100},
		})
		state = bowAdvance(t, state, nil, map[int]map[string]float64{
			16: {"team-a": 50, "team-b": 50, "team-c": 50},
		})
		bow := state.BestOfWorst
		if bow == nil || !bow.Final {
			t.Fatalf("BestOfWorst must be final after both weeks: %+v", bow)
		}
		if bow.WinnerTeamID != "team-a" || state.BestOfWorstWinnerTeamID != "team-a" {
			t.Errorf("winner = bow:%q state:%q, want team-a (TeamID ASC on a complete tie)", bow.WinnerTeamID, state.BestOfWorstWinnerTeamID)
		}
		wantOrder := []string{"team-a", "team-b", "team-c"}
		for i, id := range wantOrder {
			s := bow.Standings[i]
			if s.TeamID != id || s.TotalScore != 150 || s.BestWeek != 100 || s.Rank != i+1 {
				t.Errorf("standings[%d] = %+v, want %s total 150 best 100 rank %d", i, s, id, i+1)
			}
		}
	})
}

// TestBestOfWorstNonPlayoffModeAndSeasonCompleteGate covers the
// "non-playoff" Best of the Worst mode (the teams that missed a 4-team
// playoff out of 8): the bottom four enter at bracket generation across
// Weeks 15-16, and the league phase must not leave PhasePlayoffs for
// PhaseSeasonComplete until the championship, third-place game, and Best
// of the Worst are all final.
func TestBestOfWorstNonPlayoffModeAndSeasonCompleteGate(t *testing.T) {
	cfg := PlayoffConfig{
		TeamCount:        4,
		StartWeek:        15,
		RoundLengthWeeks: 1,
		Reseed:           true,
		BestOfWorst:      "non-playoff",
		BestOfWorstWeeks: 2,
		ThirdPlace:       true,
	}
	standings := fixtureStandings(8)
	state, err := GeneratePlayoffState(standings, nil, cfg)
	if err != nil {
		t.Fatalf("GeneratePlayoffState: %v", err)
	}
	if len(state.Seeds) != 4 {
		t.Fatalf("playoff seed count = %d, want 4 (%+v)", len(state.Seeds), state.Seeds)
	}
	// The bottom four teams (seeds 5-8 by rank) enter Best of the Worst
	// immediately, across Weeks 15-16.
	bow := state.BestOfWorst
	if bow == nil {
		t.Fatal("non-playoff BestOfWorst must exist right at GeneratePlayoffState")
	}
	if bow.Mode != "non-playoff" {
		t.Errorf("BestOfWorst.Mode = %q, want %q", bow.Mode, "non-playoff")
	}
	bowAssertInts(t, "BestOfWorst.Weeks", bow.Weeks, []int{15, 16})
	bowAssertTeamSet(t, "BestOfWorst.TeamIDs", bow.TeamIDs, []string{"team-5", "team-6", "team-7", "team-8"})
	for _, s := range bow.Standings {
		var rank int
		if _, err := fmt.Sscanf(s.TeamID, "team-%d", &rank); err != nil {
			t.Fatalf("bad fixture team id %q: %v", s.TeamID, err)
		}
		if s.OriginalSeed != rank {
			t.Errorf("standing for %s OriginalSeed = %d, want its overall rank/seed %d", s.TeamID, s.OriginalSeed, rank)
		}
	}
	if bow.Final || bowComplete(state) {
		t.Errorf("new non-playoff BestOfWorst must not be final and playoffs must not be complete: %+v", bow)
	}

	// Pure lifecycle through the final week.
	week15Scores := map[int]map[string]float64{15: {"team-8": 130, "team-7": 115, "team-6": 100, "team-5": 90}}
	week16Scores := map[int]map[string]float64{16: {"team-5": 160, "team-8": 110, "team-7": 80, "team-6": 70}}
	sfResults := []PlayoffRoundResult{
		bowWinnerResultBetween(t, state, "team-1", "team-4", "team-1", 15),
		bowWinnerResultBetween(t, state, "team-2", "team-3", "team-2", 15),
	}
	state = bowAdvance(t, state, sfResults, week15Scores)
	_ = bowMatchupBetween(t, state, "team-1", "team-2", 16)
	bowThirdPlaceBetween(t, state, "team-3", "team-4", 16)
	if state.BestOfWorst == nil {
		t.Fatal("BestOfWorst disappeared after Week 15")
	}
	bowAssertInts(t, "pure BestOfWorst.FinalWeeks after Week 15", state.BestOfWorst.FinalWeeks, []int{15})
	if bowComplete(state) {
		t.Error("pure: PlayoffsComplete = true after Week 15, want false")
	}
	finalResults := []PlayoffRoundResult{
		bowWinnerResultBetween(t, state, "team-1", "team-2", "team-1", 16),
		bowWinnerResult(bowThirdPlaceBetween(t, state, "team-3", "team-4", 16), "team-3"),
	}
	state = bowAdvance(t, state, finalResults, week16Scores)
	if state.ChampionTeamID != "team-1" || state.ThirdPlaceTeamID != "team-3" {
		t.Errorf("pure: champion/third = %q/%q, want team-1/team-3", state.ChampionTeamID, state.ThirdPlaceTeamID)
	}
	if state.BestOfWorstWinnerTeamID != "team-5" || state.BestOfWorst == nil || state.BestOfWorst.WinnerTeamID != "team-5" {
		t.Errorf("pure: BestOfWorst winner = state:%q bow:%+v, want team-5 (90+160=250)", state.BestOfWorstWinnerTeamID, state.BestOfWorst)
	} else {
		bowAssertInts(t, "pure BestOfWorst.FinalWeeks at end", state.BestOfWorst.FinalWeeks, []int{15, 16})
	}
	if !bowComplete(state) {
		t.Error("pure: PlayoffsComplete = false after championship + third place + BestOfWorst all final, want true")
	}

	// The same lifecycle through a real Service/Store (sqlite-backed test
	// store): preview -> publish -> ledger advancement, keyed on the
	// persisted phase gate.
	svc := newTestService(t, false)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	provenance, err := NewPlayoffProvenance(fixtureStandings(8), 14, now, nil)
	if err != nil {
		t.Fatalf("NewPlayoffProvenance: %v", err)
	}
	preview, err := BuildPlayoffPreview(fixtureStandings(8), nil, cfg, provenance)
	if err != nil {
		t.Fatalf("BuildPlayoffPreview: %v", err)
	}
	if err := svc.store.SetPlayoffPreview(preview, "commissioner", now); err != nil {
		t.Fatalf("SetPlayoffPreview: %v", err)
	}
	published, err := svc.store.PublishPlayoffPreview(preview.PreviewID, PlayoffPublishConfirmation, "commissioner", now)
	if err != nil {
		t.Fatalf("PublishPlayoffPreview: %v", err)
	}
	if published.Status != PlayoffStatusPublished {
		t.Fatalf("published bracket status = %q, want %q", published.Status, PlayoffStatusPublished)
	}
	if err := svc.store.SetPhase(PhasePlayoffs); err != nil {
		t.Fatalf("SetPhase(%q): %v", PhasePlayoffs, err)
	}
	if got := bowStorePhase(svc); got != PhasePlayoffs {
		t.Fatalf("store phase after publish = %q, want %q", got, PhasePlayoffs)
	}
	truth := svc.store.PlayoffTruth()
	if truth == nil || truth.BestOfWorst == nil {
		t.Fatalf("published bracket truth must carry BestOfWorst: %+v", truth)
	}
	bowAssertInts(t, "store BestOfWorst.Weeks", truth.BestOfWorst.Weeks, []int{15, 16})
	bowAssertTeamSet(t, "store BestOfWorst.TeamIDs", truth.BestOfWorst.TeamIDs, []string{"team-5", "team-6", "team-7", "team-8"})

	advanceStore := func(results []PlayoffRoundResult, weekScores map[int]map[string]float64) PlayoffState {
		t.Helper()
		next, err := svc.store.AdvancePublishedPlayoffWithLedger(results, weekScores, nil)
		if err != nil {
			t.Fatalf("AdvancePublishedPlayoffWithLedger: %v (results=%+v weekScores=%+v)", err, results, weekScores)
		}
		return next
	}
	assertPhaseGate := func(label string, wantComplete bool) {
		t.Helper()
		phase := bowStorePhase(svc)
		seasonPhase := svc.SeasonPhase(now)
		if wantComplete {
			if phase != PhaseSeasonComplete {
				t.Errorf("%s: store phase = %q, want %q once championship + third place + BestOfWorst are all final", label, phase, PhaseSeasonComplete)
			}
			if seasonPhase != PhaseSeasonComplete {
				t.Errorf("%s: SeasonPhase = %q, want %q", label, seasonPhase, PhaseSeasonComplete)
			}
		} else {
			if phase != PhasePlayoffs {
				t.Errorf("%s: store phase = %q, want %q (must not transition to %q yet)", label, phase, PhasePlayoffs, PhaseSeasonComplete)
			}
			if seasonPhase == PhaseSeasonComplete {
				t.Errorf("%s: SeasonPhase reached %q before championship + third place + BestOfWorst were all final", label, PhaseSeasonComplete)
			}
		}
	}

	// Week 15 semifinals + first Best of the Worst week through the store.
	truth = svc.store.PlayoffTruth()
	week15Results := []PlayoffRoundResult{
		bowAuthoritativeResult(bowMatchupBetween(t, *truth, "team-1", "team-4", 15), "team-1", now),
		bowAuthoritativeResult(bowMatchupBetween(t, *truth, "team-2", "team-3", 15), "team-2", now),
	}
	next := advanceStore(week15Results, week15Scores)
	if next.BestOfWorst == nil {
		t.Fatal("store: BestOfWorst disappeared after Week 15")
	}
	bowAssertInts(t, "store BestOfWorst.FinalWeeks after Week 15", next.BestOfWorst.FinalWeeks, []int{15})
	_ = bowMatchupBetween(t, next, "team-1", "team-2", 16)
	bowThirdPlaceBetween(t, next, "team-3", "team-4", 16)
	assertPhaseGate("store after Week 15", false)

	// Week 16 championship + third place through the store, deliberately
	// WITHOUT Week 16 Best of the Worst scores: the phase must stay in
	// PhasePlayoffs even though a champion and third place now exist.
	truth = svc.store.PlayoffTruth()
	week16Results := []PlayoffRoundResult{
		bowAuthoritativeResult(bowMatchupBetween(t, *truth, "team-1", "team-2", 16), "team-1", now),
		bowAuthoritativeResult(bowThirdPlaceBetween(t, *truth, "team-3", "team-4", 16), "team-3", now),
	}
	next = advanceStore(week16Results, nil)
	if next.ChampionTeamID != "team-1" || next.ThirdPlaceTeamID != "team-3" {
		t.Fatalf("store: champion/third after Week 16 games = %q/%q, want team-1/team-3", next.ChampionTeamID, next.ThirdPlaceTeamID)
	}
	if next.BestOfWorstWinnerTeamID != "" || next.BestOfWorst.Final {
		t.Fatalf("store: BestOfWorst must stay non-final without Week 16 scores: winner=%q bow=%+v", next.BestOfWorstWinnerTeamID, next.BestOfWorst)
	}
	if bowComplete(next) {
		t.Error("store: PlayoffsComplete = true before BestOfWorst Week 16 scores, want false")
	}
	assertPhaseGate("store after Week 16 games but before BestOfWorst Week 16", false)

	// Recording the final Best of the Worst week alone completes the
	// playoffs and only now flips the season complete.
	next = advanceStore(nil, week16Scores)
	if next.BestOfWorstWinnerTeamID != "team-5" || next.BestOfWorst == nil || next.BestOfWorst.WinnerTeamID != "team-5" {
		t.Fatalf("store: BestOfWorst winner = state:%q bow:%+v, want team-5", next.BestOfWorstWinnerTeamID, next.BestOfWorst)
	}
	bowAssertInts(t, "store BestOfWorst.FinalWeeks at end", next.BestOfWorst.FinalWeeks, []int{15, 16})
	if !bowComplete(next) {
		t.Error("store: PlayoffsComplete = false after all finals, want true")
	}
	assertPhaseGate("store after BestOfWorst Week 16", true)

	// The persisted truth (sqlite-backed store) agrees with the return value.
	truth = svc.store.PlayoffTruth()
	if truth == nil || truth.ChampionTeamID != "team-1" || truth.ThirdPlaceTeamID != "team-3" || truth.BestOfWorstWinnerTeamID != "team-5" {
		t.Fatalf("persisted truth = %+v, want champion team-1, third team-3, BestOfWorst winner team-5", truth)
	}
	if s := bowStanding(t, *truth, "team-5"); s.TotalScore != 250 || s.Rank != 1 {
		t.Errorf("persisted team-5 BestOfWorst standing = %+v, want total 250 rank 1", s)
	}
}
