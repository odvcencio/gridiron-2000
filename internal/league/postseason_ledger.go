package league

import (
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

// playoffRoundResultsFromLedger is the only production path that turns
// manager-facing scoring into playoff advancement. Every active bracket slot
// must have a complete final TeamWeekLedger for every week in its configured
// round; missing, partial, stale, unavailable, or non-final inputs fail before
// Store.AdvancePublishedPlayoffRound can mutate the bracket.
func (s *Service) playoffRoundResultsFromLedger(state PersistedState, truth PlayoffState, at time.Time) ([]PlayoffRoundResult, error) {
	results, err := s.playoffRoundResultsWithLedger(state, truth, at, make(map[int]matchupStatsSnapshot), nil)
	return results, err
}

// playoffRoundResultsWithLedger is playoffRoundResultsFromLedger plus the
// starter pins for every scored (team, week). weekSnapshots is shared with
// the caller so a week scored by both a bracket matchup and Best of the
// Worst in one advancement pass reads one authoritative stat slice. pins may
// be nil, in which case no pins are collected (the plain results path above).
func (s *Service) playoffRoundResultsWithLedger(state PersistedState, truth PlayoffState, at time.Time, weekSnapshots map[int]matchupStatsSnapshot, pins map[int]map[string]map[string]string) ([]PlayoffRoundResult, error) {
	maxRound := make(map[string]int)
	for _, matchup := range truth.Matchups {
		if matchup.Round > maxRound[matchup.Bracket] {
			maxRound[matchup.Bracket] = matchup.Round
		}
	}
	active := make([]PlayoffMatchup, 0)
	for _, matchup := range truth.Matchups {
		if matchup.Round != maxRound[matchup.Bracket] || matchup.Final {
			continue
		}
		if matchup.HomeTeamID == "" || matchup.AwayTeamID == "" {
			return nil, fmt.Errorf("playoff matchup %q has no opponent to score", matchup.ID)
		}
		active = append(active, matchup)
	}
	if len(active) == 0 {
		return nil, fmt.Errorf("no unfinished playoff matchup is waiting for advancement")
	}
	if at.IsZero() {
		at = s.clock()
	}
	roundWeeks := truth.Config.RoundLengthWeeks
	if roundWeeks < 1 {
		roundWeeks = 1
	}
	// One page render must use one authoritative weekly stat slice per week
	// (matchupStatsSnapshot's own doc comment; feed.go:148 sets the same
	// pattern). A bracket round can carry several matchups against the same
	// week, and every matchup here reads two ledgers (home, away) per week
	// in its round, so memoize the snapshot per week here too rather than
	// taking a fresh one for every ledger build (round-2 review of commit
	// 8a4ffea, finding 1).
	if weekSnapshots == nil {
		weekSnapshots = make(map[int]matchupStatsSnapshot)
	}
	snapshotForWeek := func(week int) matchupStatsSnapshot {
		snapshot, ok := weekSnapshots[week]
		if !ok {
			snapshot = s.matchupStatsSnapshot(week)
			weekSnapshots[week] = snapshot
		}
		return snapshot
	}
	results := make([]PlayoffRoundResult, 0, len(active))
	for _, matchup := range active {
		homeTotal, awayTotal := 0.0, 0.0
		homeBest, awayBest := 0.0, 0.0
		for offset := 0; offset < roundWeeks; offset++ {
			week := matchup.Week + offset
			if week < 1 {
				return nil, fmt.Errorf("playoff matchup %q has invalid scoring week %d", matchup.ID, week)
			}
			if state.Schedule != nil {
				if scheduled, ok := scheduleWeekByNumber(*state.Schedule, week); ok && !scheduleWeekIsFinal(scheduled) {
					return nil, fmt.Errorf("playoff matchup %q is waiting for final week %d schedule results", matchup.ID, week)
				}
			}
			snapshot := snapshotForWeek(week)
			if len(snapshot.games) == 0 {
				return nil, fmt.Errorf("playoff matchup %q has an unavailable NFL score source for week %d", matchup.ID, week)
			}
			if !playoffWeekGamesFinal(state, snapshot.games, at) {
				return nil, fmt.Errorf("playoff matchup %q is waiting for final NFL scores in week %d", matchup.ID, week)
			}
			home := s.teamWeekLedgerFromSnapshot(state, matchup.HomeTeamID, week, snapshot)
			away := s.teamWeekLedgerFromSnapshot(state, matchup.AwayTeamID, week, snapshot)
			if err := validatePlayoffLedger(matchup.ID, week, home); err != nil {
				return nil, err
			}
			if err := validatePlayoffLedger(matchup.ID, week, away); err != nil {
				return nil, err
			}
			s.pinPlayoffStarters(pins, state, matchup.HomeTeamID, week, at)
			s.pinPlayoffStarters(pins, state, matchup.AwayTeamID, week, at)
			homeTotal += home.Total
			awayTotal += away.Total
			if offset == 0 || home.Total > homeBest {
				homeBest = home.Total
			}
			if offset == 0 || away.Total > awayBest {
				awayBest = away.Total
			}
		}
		results = append(results, PlayoffRoundResult{
			MatchupID: matchup.ID, HomeScore: homeTotal, AwayScore: awayTotal,
			HomeBestWeek: homeBest, AwayBestWeek: awayBest, Final: true,
			Authoritative: true, SourceState: "final", Source: "starter-ledger",
			ObservedAt: at,
		})
	}
	return results, nil
}

// pinPlayoffStarters records the effective starters for one (team, week) as
// slot->player pins so the persisted lineup for a scored playoff week cannot
// drift from the ledger that was actually scored. It is a pure read of the
// supplied state snapshot; pins are only persisted if the caller goes on to
// advance the bracket atomically.
func (s *Service) pinPlayoffStarters(pins map[int]map[string]map[string]string, state PersistedState, teamID string, week int, at time.Time) {
	if pins == nil || teamID == "" {
		return
	}
	if pins[week] == nil {
		pins[week] = make(map[string]map[string]string)
	}
	if _, done := pins[week][teamID]; done {
		return
	}
	preset := CurrentRoster()
	games := s.schedule()
	roster, _ := s.rosterForTeam(state, teamID)
	general, _, _ := splitRosterZones(state, teamID, roster)
	lineup := effectiveLineupWithState(preset, general, state, teamID, week, games, at)
	teamPins := make(map[string]string, len(lineup.Slots))
	for _, assignment := range lineup.Slots {
		if assignment.HasPlayer {
			teamPins[assignment.Slot.ID] = assignment.Player.ID
		}
	}
	pins[week][teamID] = teamPins
}

func validatePlayoffLedger(matchupID string, week int, ledger TeamWeekLedger) error {
	state := strings.ToLower(strings.TrimSpace(ledger.SourceState))
	if state != "available" {
		return fmt.Errorf("playoff matchup %q has a %s scoring source for week %d; only authoritative final results may advance", matchupID, stateOrUnavailable(state), week)
	}
	if !ledger.Final {
		return fmt.Errorf("playoff matchup %q is waiting for a final scoring ledger for week %d", matchupID, week)
	}
	if !ledger.Known {
		return fmt.Errorf("playoff matchup %q has a partial or missing scoring ledger for week %d", matchupID, week)
	}
	return nil
}

func stateOrUnavailable(value string) string {
	if value == "" {
		return "unavailable"
	}
	return value
}

// playoffWeekGamesFinal reports whether every NFL game in week has either a
// final scoreboard with scores present or an accepted complete saved final box.
func playoffWeekGamesFinal(state PersistedState, games []GameInfo, at time.Time) bool {
	if len(games) == 0 {
		return false
	}
	for _, game := range games {
		if game.Final && game.ScoresPresent {
			continue
		}
		if _, complete := weekCloseFinalBoxTime(state, game, at); complete {
			continue
		}
		return false
	}
	return true
}

func playoffWeekAllFinalBoxes(state PersistedState, games []GameInfo, at time.Time) bool {
	if len(games) == 0 {
		return false
	}
	for _, game := range games {
		if _, complete := weekCloseFinalBoxTime(state, game, at); !complete {
			return false
		}
	}
	return true
}

// AdminAdvancePlayoffsFromLedger is the commissioner action seam. It accepts
// no browser-supplied scores: the canonical final starter ledger is read and
// validated on the server, then the persisted Store boundary enforces
// idempotency and the active-round contract.
func (s *Service) AdminAdvancePlayoffsFromLedger(r *http.Request, at time.Time) (PlayoffState, error) {
	if err := s.requireCommissioner(r); err != nil {
		return PlayoffState{}, err
	}
	state := s.store.Snapshot()
	if at.IsZero() {
		at = s.clock()
	}
	advanced, _, err := s.advancePlayoffsFromLedger(state, at, false)
	if err != nil {
		return PlayoffState{}, err
	}
	s.notifyPlayoffUpdate(s.store.Snapshot(), advanced, "advanced", at)
	if _, err := s.RecordCommissionerEvent(r, "playoff.advance", "advanced the playoff bracket", CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: playoff.advance: %v", err)
	}
	return advanced, nil
}

func (s *Service) advancePlayoffsFromLedger(state PersistedState, at time.Time, requireAutoSafety bool) (PlayoffState, []int, error) {
	if state.Playoffs == nil || effectivePlayoffStatus(*state.Playoffs) != PlayoffStatusPublished {
		return PlayoffState{}, nil, fmt.Errorf("published playoff bracket is required before advancement")
	}
	truth := *state.Playoffs
	if at.IsZero() {
		at = s.clock()
	}
	// Unfinished active-round H2H matchups, determined exactly as in
	// playoffRoundResultsFromLedger (max round per bracket, not final).
	maxRound := make(map[string]int)
	for _, matchup := range truth.Matchups {
		if matchup.Round > maxRound[matchup.Bracket] {
			maxRound[matchup.Bracket] = matchup.Round
		}
	}
	active := make([]PlayoffMatchup, 0)
	for _, matchup := range truth.Matchups {
		if matchup.Round != maxRound[matchup.Bracket] || matchup.Final {
			continue
		}
		if matchup.HomeTeamID == "" || matchup.AwayTeamID == "" {
			return PlayoffState{}, nil, fmt.Errorf("playoff matchup %q has no opponent to score", matchup.ID)
		}
		active = append(active, matchup)
	}
	// Next unfinalized Best of the Worst week, if any.
	nextBowWeek := 0
	if truth.BestOfWorst != nil {
		finalBowWeeks := make(map[int]bool, len(truth.BestOfWorst.FinalWeeks))
		for _, week := range truth.BestOfWorst.FinalWeeks {
			finalBowWeeks[week] = true
		}
		for _, week := range truth.BestOfWorst.Weeks {
			if finalBowWeeks[week] {
				continue
			}
			if nextBowWeek == 0 || week < nextBowWeek {
				nextBowWeek = week
			}
		}
	}
	if len(active) == 0 && nextBowWeek == 0 {
		return PlayoffState{}, nil, fmt.Errorf("no unfinished playoff matchup is waiting for advancement")
	}
	roundWeeks := truth.Config.RoundLengthWeeks
	if roundWeeks < 1 {
		roundWeeks = 1
	}
	// Chronological scope: a Best of the Worst week is scored in this pass
	// only once every H2H week up to it is also being scored. A BoW week
	// after the last active H2H week is deferred to a later pass; with no
	// unfinished H2H matchup, the BoW week advances alone.
	includeBow := nextBowWeek != 0
	if includeBow && len(active) > 0 {
		maxEndWeek := 0
		for _, matchup := range active {
			if end := matchup.Week + roundWeeks - 1; end > maxEndWeek {
				maxEndWeek = end
			}
		}
		if nextBowWeek > maxEndWeek {
			includeBow = false
		}
	}
	// Shared snapshot cache so a week scored by both H2H matchups and Best
	// of the Worst in this pass reads one authoritative stat slice.
	weekSnapshots := make(map[int]matchupStatsSnapshot)
	snapshotForWeek := func(week int) matchupStatsSnapshot {
		snapshot, ok := weekSnapshots[week]
		if !ok {
			snapshot = s.matchupStatsSnapshot(week)
			weekSnapshots[week] = snapshot
		}
		return snapshot
	}
	pins := make(map[int]map[string]map[string]string)
	var results []PlayoffRoundResult
	if len(active) > 0 {
		var err error
		results, err = s.playoffRoundResultsWithLedger(state, truth, at, weekSnapshots, pins)
		if err != nil {
			return PlayoffState{}, nil, err
		}
	}
	var bowScores map[int]map[string]float64
	if includeBow {
		const bowLabel = "best-of-the-worst"
		if state.Schedule != nil {
			if scheduled, ok := scheduleWeekByNumber(*state.Schedule, nextBowWeek); ok && !scheduleWeekIsFinal(scheduled) {
				return PlayoffState{}, nil, fmt.Errorf("best of the worst is waiting for final week %d schedule results", nextBowWeek)
			}
		}
		snapshot := snapshotForWeek(nextBowWeek)
		if len(snapshot.games) == 0 {
			return PlayoffState{}, nil, fmt.Errorf("best of the worst has an unavailable NFL score source for week %d", nextBowWeek)
		}
		if !playoffWeekGamesFinal(state, snapshot.games, at) {
			return PlayoffState{}, nil, fmt.Errorf("best of the worst is waiting for final NFL scores in week %d", nextBowWeek)
		}
		participants := make([]string, 0, len(truth.BestOfWorst.TeamIDs))
		seenTeams := make(map[string]bool)
		for _, teamID := range truth.BestOfWorst.TeamIDs {
			if teamID != "" && !seenTeams[teamID] {
				seenTeams[teamID] = true
				participants = append(participants, teamID)
			}
		}
		for _, standing := range truth.BestOfWorst.Standings {
			if standing.TeamID != "" && !seenTeams[standing.TeamID] {
				seenTeams[standing.TeamID] = true
				participants = append(participants, standing.TeamID)
			}
		}
		if len(participants) == 0 {
			return PlayoffState{}, nil, fmt.Errorf("best of the worst week %d has no participating teams to score", nextBowWeek)
		}
		scores := make(map[string]float64, len(participants))
		for _, teamID := range participants {
			ledger := s.teamWeekLedgerFromSnapshot(state, teamID, nextBowWeek, snapshot)
			if err := validatePlayoffLedger(bowLabel, nextBowWeek, ledger); err != nil {
				return PlayoffState{}, nil, err
			}
			scores[teamID] = bestOfWorstRound2(ledger.Total)
			s.pinPlayoffStarters(pins, state, teamID, nextBowWeek, at)
		}
		bowScores = map[int]map[string]float64{nextBowWeek: scores}
	}
	scoredWeeksSet := make(map[int]bool)
	for _, matchup := range active {
		for offset := 0; offset < roundWeeks; offset++ {
			scoredWeeksSet[matchup.Week+offset] = true
		}
	}
	if includeBow {
		scoredWeeksSet[nextBowWeek] = true
	}
	scoredWeeks := make([]int, 0, len(scoredWeeksSet))
	for week := range scoredWeeksSet {
		scoredWeeks = append(scoredWeeks, week)
	}
	if len(scoredWeeks) > 1 {
		for i := 0; i < len(scoredWeeks); i++ {
			for j := i + 1; j < len(scoredWeeks); j++ {
				if scoredWeeks[j] < scoredWeeks[i] {
					scoredWeeks[i], scoredWeeks[j] = scoredWeeks[j], scoredWeeks[i]
				}
			}
		}
	}
	if requireAutoSafety {
		statsUpdatedAt := s.statsUpdatedAt()
		games := s.schedule()
		for _, week := range scoredWeeks {
			snap := snapshotForWeek(week)
			if !playoffWeekAllFinalBoxes(state, snap.games, at) && !WeekCloseReady(games, week, statsUpdatedAt, at) {
				return PlayoffState{}, nil, fmt.Errorf("playoff week %d is awaiting complete final boxes or settled ledger stats", week)
			}
		}
	}
	// Every scored week (H2H and/or Best of the Worst) has now been
	// fail-closed validated and pinned above, before any Store mutation.
	advanced, err := s.store.AdvancePublishedPlayoffWithLedger(results, bowScores, pins)
	if err != nil {
		return PlayoffState{}, nil, err
	}
	return advanced, scoredWeeks, nil
}
