package league

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// PlayoffTruthData is the shared, read-only postseason projection consumed by
// member pages, commissioner surfaces, and the fleet summary. It deliberately
// reads the persisted snapshot only; a preview is never exposed to members
// until the commissioner publishes it.
func (s *Service) PlayoffTruthData(r *http.Request) map[string]any {
	state := s.store.Snapshot()
	commissioner := r != nil && s.IsCommissioner(r)
	return s.playoffTruthMap(state, s.clock(), commissioner)
}

func (s *Service) playoffTruthMap(state PersistedState, now time.Time, commissioner bool) map[string]any {
	phase := state.Phase
	if phase == "" {
		phase = s.SeasonPhase(now)
	}
	base := map[string]any{
		"status":                     "waiting",
		"canonical_status":           "",
		"status_label":               "WAITING",
		"season_phase":               phase,
		"season_phase_label":         playoffPhaseLabel(phase),
		"has_bracket":                false,
		"published":                  false,
		"preview":                    false,
		"is_published":               false,
		"is_preview":                 false,
		"waiting":                    true,
		"headline":                   "PLAYOFF BRACKET WAITING",
		"detail":                     "The persisted playoff bracket is not available yet.",
		"recovery":                   "",
		"source":                     "",
		"source_state":               "",
		"authoritative":              false,
		"snapshot_id":                "",
		"captured_at":                "",
		"published_at":               "",
		"preview_id":                 "",
		"revision":                   0,
		"final_week":                 0,
		"active_week":                0,
		"active_round_label":         "",
		"source_label":               "",
		"seeded_through_label":       "",
		"upcoming_rounds_note":       "",
		"upcoming_bow_note":          "",
		"regular_season_start_week":  0,
		"tiebreak_order":             []string{},
		"config":                     playoffConfigMap(PlayoffConfig{}),
		"seeds":                      []map[string]any{},
		"matchups":                   []map[string]any{},
		"audit":                      []map[string]any{},
		"has_matchups":               false,
		"current_round":              0,
		"next_matchup_count":         0,
		"champion_team_id":           "",
		"champion_name":              "",
		"runner_up_team_id":          "",
		"runner_up_name":             "",
		"consolation_winner_team_id": "",
		"consolation_winner_name":    "",
		"toilet_team_id":             "",
		"toilet_name":                "",
		"third_place_team_id":        "",
		"third_place_winner_team_id": "",
		"third_place_winner_name":    "",
		"has_third_place":            false,
		"third_place_matchup":        map[string]any{},
		"has_best_of_worst":          false,
		"best_of_worst":              map[string]any{},
		"best_of_worst_winner_team_id": "",
		"best_of_worst_winner_name":  "",
		"rounds":                     []map[string]any{},
		"next_advance_week":          0,
		"next_advance_ready":         false,
		"next_advance_reason":        "",
		// The Matchups page is about the active weekly slate during the
		// regular season. Its bracket card becomes relevant only once the
		// league enters a postseason phase or a bracket already exists.
		"show_on_matchups": phase == PhasePlayoffs || phase == PhaseSeasonComplete || state.Playoffs != nil,
	}
	truth := state.Playoffs
	if truth == nil {
		if phase == PhasePlayoffs {
			base["detail"] = "The regular season is final. A commissioner preview and explicit publication are required before bracket truth is available."
			base["recovery"] = "Open the commissioner console, preview from final standings, review provenance, then publish the preview."
		} else if phase == PhaseSeasonComplete {
			base["detail"] = "The season is marked complete, but no persisted playoff bracket is available."
			base["recovery"] = "Commissioner review is required before postseason results can be displayed."
		} else {
			base["headline"] = "PLAYOFFS NOT ACTIVE"
			base["detail"] = "The published season phase is " + playoffPhaseLabel(phase) + "; playoff truth will appear after the regular season is final."
		}
		return base
	}

	copy := clonePlayoffState(truth)
	status := effectivePlayoffStatus(*copy)
	base["canonical_status"] = status
	base["revision"] = copy.Revision
	base["preview_id"] = copy.PreviewID
	base["source"] = copy.Provenance.Source
	base["source_state"] = copy.Provenance.SourceState
	base["authoritative"] = copy.Provenance.Authoritative
	base["snapshot_id"] = copy.Provenance.SnapshotID
	base["captured_at"] = playoffDisplayTime(copy.Provenance.CapturedAt)
	base["published_at"] = playoffDisplayTime(copy.PublishedAt)
	base["final_week"] = copy.Provenance.FinalWeek
	base["regular_season_start_week"] = copy.Provenance.RegularSeasonStartWeek
	base["tiebreak_order"] = append([]string(nil), copy.Provenance.TiebreakOrder...)
	base["config"] = playoffConfigMap(copy.Config)
	provenanceExplicit := strings.TrimSpace(copy.Provenance.Source) != "" || strings.TrimSpace(copy.Provenance.SourceState) != "" || copy.Provenance.Authoritative || !copy.Provenance.CapturedAt.IsZero()
	if provenanceExplicit && (strings.ToLower(strings.TrimSpace(copy.Provenance.SourceState)) != "final" || !copy.Provenance.Authoritative) {
		base["detail"] = "The persisted playoff source is partial, stale, degraded, or non-final; it is not shown as authoritative bracket truth."
		base["recovery"] = "Wait for a complete final source, then have the commissioner build and publish a fresh preview."
		return base
	}

	if status == PlayoffStatusPreview && !commissioner {
		base["status"] = "waiting"
		base["status_label"] = "WAITING"
		base["detail"] = "A commissioner preview exists, but it is not published. Preview is not bracket truth."
		base["recovery"] = "The commissioner must review the final-standings provenance and publish the preview before members can see seeds or matchups."
		return base
	}

	base["status"] = status
	base["has_bracket"] = status == PlayoffStatusPublished || (status == PlayoffStatusPreview && commissioner)
	base["published"] = status == PlayoffStatusPublished
	base["preview"] = status == PlayoffStatusPreview && commissioner
	base["is_published"] = base["published"]
	base["is_preview"] = base["preview"]
	if status == PlayoffStatusPreview {
		base["status_label"] = "PREVIEW"
		base["headline"] = "PLAYOFF BRACKET PREVIEW"
		base["detail"] = "Preview only · not published to managers. Review seeds, tie-break explanations, and provenance before publication."
		base["recovery"] = "Publish this exact preview from the commissioner console with the explicit confirmation phrase."
	} else if status == PlayoffStatusPublished {
		base["status_label"] = "PUBLISHED"
		base["headline"] = "PLAYOFF BRACKET PUBLISHED"
		base["detail"] = "One persisted bracket truth · advancement accepts only complete, final, authoritative scoring ledgers."
		base["recovery"] = "If a round is still open, wait for every source week to become final and retry ledger advancement. Earlier-round corrections require a fresh preview."
	} else {
		base["status_label"] = "WAITING"
		base["detail"] = "The persisted bracket is not in a publishable lifecycle state."
		base["recovery"] = "Commissioner review is required; no degraded or partial bracket is shown as authoritative."
	}

	seeds := make([]map[string]any, 0, len(copy.Seeds))
	for _, seed := range copy.Seeds {
		team := s.playoffTeamMap(state, seed.TeamID)
		seeds = append(seeds, map[string]any{
			"seed": seed.Seed, "team_id": seed.TeamID, "team_name": team["name"],
			"abbreviation": team["abbreviation"], "source": seed.Source,
			"tie_break_explanation": seed.TieBreakExplanation, "team": team,
		})
	}
	base["seeds"] = seeds
	activeWeek := currentFantasyWeek(state, now, copy.Config.StartWeek)
	roundLen := postseasonRoundLen(copy)
	weekSnapshots := make(map[int]matchupStatsSnapshot)
	snapshotForWeek := func(week int) matchupStatsSnapshot {
		if snap, ok := weekSnapshots[week]; ok {
			return snap
		}
		var snap matchupStatsSnapshot
		if s != nil {
			snap = s.matchupStatsSnapshot(week)
		}
		weekSnapshots[week] = snap
		return snap
	}
	matchups := make([]map[string]any, 0, len(copy.Matchups))
	currentRound := 0
	nextCount := 0
	var thirdPlaceMatchup map[string]any
	for _, matchup := range copy.Matchups {
		_, roundLabel := playoffMatchupMeta(copy, matchup.ID)
		home := s.playoffTeamMap(state, matchup.HomeTeamID)
		away := s.playoffTeamMap(state, matchup.AwayTeamID)
		winner := s.playoffTeamMap(state, matchup.WinnerTeamID)
		resultSource, resultState, resultAt, resultAuthoritative := "", "", "", false
		if matchup.ResultProvenance != nil {
			resultSource = matchup.ResultProvenance.Source
			resultState = matchup.ResultProvenance.SourceState
			resultAt = playoffDisplayTime(matchup.ResultProvenance.ObservedAt)
			resultAuthoritative = matchup.ResultProvenance.Authoritative
		}
		if !matchup.Final && matchup.HomeTeamID != "" && matchup.AwayTeamID != "" {
			nextCount++
			if matchup.Bracket == "championship" && (currentRound == 0 || matchup.Round < currentRound) {
				currentRound = matchup.Round
			}
		}
		homeScore, awayScore := matchup.HomeScore, matchup.AwayScore
		liveState := LiveStateLedger
		isActiveWeek := false
		if status == PlayoffStatusPublished && !matchup.Final && matchup.HomeTeamID != "" && matchup.AwayTeamID != "" && s != nil {
			isActiveWeek = activeWeek >= matchup.Week && activeWeek < matchup.Week+roundLen
			started := false
			homeSum, awaySum := 0.0, 0.0
			var activeSnap matchupStatsSnapshot
			var combinedRows []StarterLedgerRow
			for offset := 0; offset < roundLen; offset++ {
				w := matchup.Week + offset
				snap := snapshotForWeek(w)
				if playoffWeekHasStarted(snap, now) {
					started = true
					homeLedger := s.teamWeekLedgerFromSnapshot(state, matchup.HomeTeamID, w, snap)
					awayLedger := s.teamWeekLedgerFromSnapshot(state, matchup.AwayTeamID, w, snap)
					homeSum = roundPoints(homeSum + homeLedger.Total)
					awaySum = roundPoints(awaySum + awayLedger.Total)
					if w == activeWeek || offset == 0 {
						activeSnap = snap
						combinedRows = append(append([]StarterLedgerRow(nil), homeLedger.Rows...), awayLedger.Rows...)
					}
				} else if w == activeWeek || offset == 0 && len(activeSnap.games) == 0 {
					activeSnap = snap
				}
			}
			if started {
				homeScore = homeSum
				awayScore = awaySum
				liveState = matchupLiveState(false, activeSnap, now, combinedRows)
			}
		}
		liveStateLabel := LiveStateLabel(liveState, matchup.Final)
		isLive := !matchup.Final && (liveState == LiveStateLive || liveState == LiveStateUnderway || liveState == LiveStateFinal || liveState == LiveStatePaused)
		isLiveBound := status == PlayoffStatusPublished && isActiveWeek && !matchup.Final && matchup.AwayTeamID != "" && roundLen == 1
		mMap := map[string]any{
			"id": matchup.ID, "bracket": matchup.Bracket, "round": matchup.Round, "round_label": roundLabel, "week": matchup.Week,
			"matchup_href":   fmt.Sprintf("/matchups?week=%d&m=%s", matchup.Week, matchup.ID),
			"home_seed": matchup.HomeSeed, "away_seed": matchup.AwaySeed,
			"home_team_id": matchup.HomeTeamID, "away_team_id": matchup.AwayTeamID,
			"home_team_name": home["name"], "away_team_name": away["name"],
			"home": home, "away": away, "has_away": matchup.AwayTeamID != "", "bye": matchup.AwayTeamID == "",
			"home_score": homeScore, "away_score": awayScore,
			"home_score_text": fmt.Sprintf("%.1f", homeScore), "away_score_text": fmt.Sprintf("%.1f", awayScore),
			"live_state": liveState, "live_state_label": liveStateLabel, "is_live": isLive,
			"is_active_week": isActiveWeek, "is_live_bound": isLiveBound,
			"final": matchup.Final, "winner_team_id": matchup.WinnerTeamID, "winner_name": winner["name"],
			"winner": winner, "tie_break_explanation": matchup.TieBreakExplanation,
			"source": resultSource, "source_state": resultState, "observed_at": resultAt, "authoritative": resultAuthoritative,
		}
		if matchup.Bracket == "third-place" {
			thirdPlaceMatchup = mMap
		}
		matchups = append(matchups, mMap)
	}
	if currentRound == 0 {
		for _, matchup := range copy.Matchups {
			if matchup.Round > currentRound {
				currentRound = matchup.Round
			}
		}
	}
	base["matchups"] = matchups
	base["has_matchups"] = len(matchups) > 0
	base["current_round"] = currentRound
	base["next_matchup_count"] = nextCount
	base["active_week"] = activeWeek
	base["active_round_label"] = playoffActiveRoundLabel(copy, currentRound, nextCount)
	base["source_label"] = playoffSourceDisplayLabel(copy.Provenance.Source)
	if copy.Provenance.FinalWeek > 0 {
		base["seeded_through_label"] = fmt.Sprintf("Seeded through Week %d", copy.Provenance.FinalWeek)
	}
	base["upcoming_rounds_note"] = playoffUpcomingRoundsNote(copy, currentRound, nextCount)
	base["upcoming_bow_note"] = playoffUpcomingBoWNote(copy)
	base["rounds"] = groupPlayoffBracketRounds(matchups, "championship")

	audit := make([]map[string]any, 0, len(copy.Audit))
	for _, entry := range copy.Audit {
		audit = append(audit, map[string]any{
			"action": entry.Action, "actor": entry.Actor, "at": playoffDisplayTime(entry.At),
			"reason": entry.Reason, "preview_id": entry.PreviewID, "matchup_id": entry.MatchupID,
			"winner_team_id": entry.WinnerTeamID, "previous_winner_team_id": entry.PreviousWinnerTeamID,
			"revision": entry.Revision,
		})
	}
	base["audit"] = audit
	base["champion_team_id"] = copy.ChampionTeamID
	base["champion_name"] = s.playoffTeamMap(state, copy.ChampionTeamID)["name"]
	base["runner_up_team_id"] = copy.RunnerUpTeamID
	base["runner_up_name"] = s.playoffTeamMap(state, copy.RunnerUpTeamID)["name"]
	base["consolation_winner_team_id"] = copy.ConsolationWinnerTeamID
	base["consolation_winner_name"] = s.playoffTeamMap(state, copy.ConsolationWinnerTeamID)["name"]
	base["toilet_team_id"] = copy.ToiletTeamID
	base["toilet_name"] = s.playoffTeamMap(state, copy.ToiletTeamID)["name"]
	base["third_place_team_id"] = copy.ThirdPlaceTeamID
	base["third_place_winner_team_id"] = copy.ThirdPlaceTeamID
	base["third_place_winner_name"] = s.playoffTeamMap(state, copy.ThirdPlaceTeamID)["name"]
	if thirdPlaceMatchup != nil {
		base["has_third_place"] = true
		base["third_place_matchup"] = thirdPlaceMatchup
	}
	if copy.BestOfWorst != nil {
		bow := bestOfWorstLiveView(s, state, *copy, now)
		base["has_best_of_worst"] = true
		base["best_of_worst"] = bow
		base["best_of_worst_winner_team_id"] = bow["winner_team_id"]
		base["best_of_worst_winner_name"] = bow["winner_name"]
	}
	nextAdvWeek, nextAdvReady, nextAdvReason := s.playoffAdvanceReadiness(state, *copy, now)
	base["next_advance_week"] = nextAdvWeek
	base["next_advance_ready"] = nextAdvReady
	base["next_advance_reason"] = nextAdvReason

	if status == PlayoffStatusPublished && nextCount == 0 && copy.ChampionTeamID == "" {
		base["detail"] = "Published bracket is waiting for an active round result."
	}
	if copy.ChampionTeamID != "" {
		base["detail"] = fmt.Sprintf("Champion: %s. Runner-up: %s.", base["champion_name"], base["runner_up_name"])
		if copy.ThirdPlaceTeamID != "" {
			base["detail"] = fmt.Sprintf("%s Third place: %s.", base["detail"], base["third_place_winner_name"])
		}
		if copy.BestOfWorstWinnerTeamID != "" {
			base["detail"] = fmt.Sprintf("%s Best of the Worst: %s.", base["detail"], base["best_of_worst_winner_name"])
		} else if copy.ConsolationWinnerTeamID != "" {
			base["detail"] = fmt.Sprintf("%s Losers-bracket winner: %s.", base["detail"], base["consolation_winner_name"])
		}
		base["recovery"] = "A terminal correction requires commissioner confirmation and an audit reason; earlier-round correction requires a fresh preview."
	}
	return base
}

func groupPlayoffBracketRounds(matchups []map[string]any, bracket string) []map[string]any {
	byRound := map[int][]map[string]any{}
	roundNums := []int{}
	for _, m := range matchups {
		if fmt.Sprint(m["bracket"]) != bracket {
			continue
		}
		r, _ := m["round"].(int)
		if _, exists := byRound[r]; !exists {
			roundNums = append(roundNums, r)
		}
		byRound[r] = append(byRound[r], m)
	}
	sort.Ints(roundNums)
	rounds := make([]map[string]any, 0, len(roundNums))
	for _, r := range roundNums {
		list := byRound[r]
		week := 0
		label := fmt.Sprintf("Round %d", r)
		if len(list) > 0 {
			if w, ok := list[0]["week"].(int); ok {
				week = w
			}
			if l, ok := list[0]["round_label"].(string); ok && l != "" {
				label = l
			}
		}
		rounds = append(rounds, map[string]any{
			"round": r, "round_label": label, "week": week, "matchups": list,
		})
	}
	return rounds
}

func (s *Service) playoffAdvanceReadiness(state PersistedState, truth PlayoffState, now time.Time) (int, bool, string) {
	if effectivePlayoffStatus(truth) != PlayoffStatusPublished {
		return 0, false, "Publish the playoff bracket first."
	}
	if _, err := s.playoffRoundResultsFromLedger(state, truth, now); err == nil {
		return currentFantasyWeek(state, now, truth.Config.StartWeek), true, "Final NFL scores and starter ledgers are ready to advance."
	} else {
		nextWeek := currentFantasyWeek(state, now, truth.Config.StartWeek)
		return nextWeek, false, err.Error()
	}
}

func playoffConfigMap(cfg PlayoffConfig) map[string]any {
	return map[string]any{
		"team_count": cfg.TeamCount, "start_week": cfg.StartWeek, "round_length_weeks": cfg.RoundLengthWeeks,
		"qualification": cfg.Qualification, "tiebreak_order": append([]string(nil), cfg.TiebreakOrder...),
		"byes": cfg.Byes, "division_winners_first": cfg.DivisionWinnersFirst, "reseed": cfg.Reseed,
		"consolation": cfg.Consolation, "toilet_bowl": cfg.ToiletBowl,
		"best_of_worst": cfg.BestOfWorst, "best_of_worst_weeks": cfg.BestOfWorstWeeks, "third_place": cfg.ThirdPlace,
	}
}

// PlayoffsPageData assembles the dedicated /playoffs hub view model: either
// the published multi-round Championship bracket + 3rd Place + live-overlaid
// Best of the Worst 2-week cumulative race, or a clearly labeled PROJECTED
// Playoff Picture from current regular-season standings when not yet published.
func (s *Service) PlayoffsPageData(ctx context.Context, r *http.Request) map[string]any {
	_ = ctx
	state := s.store.Snapshot()
	now := s.clock()
	viewer := s.viewerForSnapshot(r, state)
	commissioner := r != nil && s.IsCommissioner(r)
	truthMap := s.playoffTruthMap(state, now, commissioner)
	hasPublished := truthMap["published"] == true

	var champRounds, consRounds, toiletRounds []map[string]any
	var thirdPlaceMatchup map[string]any
	var bestOfWorst map[string]any
	hasThirdPlace := false
	hasBestOfWorst := false
	var projected map[string]any

	if hasPublished && state.Playoffs != nil {
		matchups, _ := truthMap["matchups"].([]map[string]any)
		// Enrich matchups with full team display metadata and records for /playoffs cards.
		var standings []Standing
		if state.Schedule != nil {
			ids := make([]string, 0, len(s.Teams()))
			for _, team := range s.Teams() {
				ids = append(ids, team.ID)
			}
			standings = ComputeStandings(*state.Schedule, ids, TiebreakInputs{
				Chain:      state.Playoffs.Config.TiebreakOrder,
				SeasonSeed: state.Schedule.Seed,
			})
		}
		recordByTeam := map[string]string{}
		for _, st := range standings {
			recordByTeam[st.TeamID] = fmt.Sprintf("%d-%d", st.Wins, st.Losses)
		}
		enriched := make([]map[string]any, 0, len(matchups))
		for _, m := range matchups {
			item := make(map[string]any, len(m)+4)
			for k, v := range m {
				item[k] = v
			}
			homeID := fmt.Sprint(m["home_team_id"])
			awayID := fmt.Sprint(m["away_team_id"])
			homeCard := s.teamMap(s.teamView(state, homeID))
			if rec := recordByTeam[homeID]; rec != "" {
				homeCard["record"] = rec
			}
			item["home"] = homeCard
			if awayID != "" {
				awayCard := s.teamMap(s.teamView(state, awayID))
				if rec := recordByTeam[awayID]; rec != "" {
					awayCard["record"] = rec
				}
				item["away"] = awayCard
			}
			if fmt.Sprint(item["bracket"]) == "third-place" {
				hasThirdPlace = true
				thirdPlaceMatchup = item
			}
			enriched = append(enriched, item)
		}
		champRounds = groupPlayoffBracketRounds(enriched, "championship")
		consRounds = groupPlayoffBracketRounds(enriched, "consolation")
		toiletRounds = groupPlayoffBracketRounds(enriched, "toilet")
		if bow, ok := truthMap["best_of_worst"].(map[string]any); ok && truthMap["has_best_of_worst"] == true {
			hasBestOfWorst = true
			bestOfWorst = bow
		}
	} else {
		projected = s.projectedPlayoffPicture(state)
	}

	championID := fmt.Sprint(truthMap["champion_team_id"])
	runnerUpID := fmt.Sprint(truthMap["runner_up_team_id"])
	thirdID := fmt.Sprint(truthMap["third_place_winner_team_id"])
	bowWinnerID := fmt.Sprint(truthMap["best_of_worst_winner_team_id"])
	championCard := blankTeamMap()
	if championID != "" {
		championCard = s.teamMap(s.teamView(state, championID))
	}
	runnerUpCard := blankTeamMap()
	if runnerUpID != "" {
		runnerUpCard = s.teamMap(s.teamView(state, runnerUpID))
	}
	thirdCard := blankTeamMap()
	if thirdID != "" {
		thirdCard = s.teamMap(s.teamView(state, thirdID))
	}
	bowWinnerCard := blankTeamMap()
	if bowWinnerID != "" {
		bowWinnerCard = s.teamMap(s.teamView(state, bowWinnerID))
	}

	liveWeek := currentFantasyWeek(state, now, 0)
	if liveWeek == 0 && state.Playoffs != nil {
		liveWeek = state.Playoffs.Config.StartWeek
	}
	livePoll := false
	if hasPublished && s.feed != nil {
		live := s.feed.Snapshot(ctx, now)
		if live.Week > 0 {
			liveWeek = live.Week
		}
		livePoll = livePollingActive(live)
	}
	liveSrc := "/api/live/week"
	if liveWeek > 0 {
		liveSrc = fmt.Sprintf("/api/live/week?week=%d", liveWeek)
	}
	upcomingBowNote := fmt.Sprint(truthMap["upcoming_bow_note"])

	return map[string]any{
		"viewer":                  viewer,
		"league":                  s.leagueMapForSnapshot(r, state),
		"playoff_truth":           truthMap,
		"live_src":                liveSrc,
		"live_interval":           map[bool]string{true: "10s", false: ""}[livePoll],
		"live_poll":               livePoll,
		"has_upcoming_bow":        hasPublished && !hasBestOfWorst && upcomingBowNote != "",
		"has_published_bracket":   hasPublished,
		"is_projected":            !hasPublished,
		"projected_picture":       projected,
		"championship_rounds":     champRounds,
		"has_third_place":         hasThirdPlace,
		"third_place_matchup":     thirdPlaceMatchup,
		"has_best_of_worst":       hasBestOfWorst,
		"best_of_worst":           bestOfWorst,
		"has_consolation":         len(consRounds) > 0,
		"consolation_rounds":      consRounds,
		"has_toilet_bowl":         len(toiletRounds) > 0,
		"toilet_bowl_rounds":      toiletRounds,
		"has_champion":            championID != "",
		"champion":                championCard,
		"runner_up":               runnerUpCard,
		"has_third_place_winner":  thirdID != "",
		"third_place_winner":      thirdCard,
		"has_best_of_worst_winner": bowWinnerID != "",
		"best_of_worst_winner":    bowWinnerCard,
		"playoff_dfs_callout":     s.PlayoffDFSActiveSummary(r, state),
	}
}

func (s *Service) projectedPlayoffPicture(state PersistedState) map[string]any {
	teams := s.Teams()
	teamIDs := make([]string, 0, len(teams))
	divisions := make(map[string]string, len(teams))
	for _, team := range teams {
		teamIDs = append(teamIDs, team.ID)
		divisions[team.ID] = team.Division
	}
	cfg := s.cfg.Postseason
	isDefaultPreview := false
	if cfg.TeamCount < 2 {
		isDefaultPreview = true
		count := len(teams)
		if count > 8 {
			count = 8
		}
		startWeek := 15
		if state.Schedule != nil && len(state.Schedule.Weeks) > 0 {
			maxWk := 0
			for _, wk := range state.Schedule.Weeks {
				if wk.Week > maxWk {
					maxWk = wk.Week
				}
			}
			if maxWk > 0 && maxWk+1 <= 17 {
				startWeek = maxWk + 1
			}
		}
		cfg = PlayoffConfig{
			TeamCount:        count,
			StartWeek:        startWeek,
			RoundLengthWeeks: 1,
			Qualification:    "top-record",
			Reseed:           true,
			BestOfWorst:      "round1-losers",
			BestOfWorstWeeks: 2,
			ThirdPlace:       true,
		}
	}
	var standings []Standing
	if state.Schedule != nil {
		standings = ComputeStandings(*state.Schedule, teamIDs, TiebreakInputs{
			Chain:      cfg.TiebreakOrder,
			SeasonSeed: state.Schedule.Seed,
		})
	} else {
		for i, id := range teamIDs {
			standings = append(standings, Standing{TeamID: id, Rank: i + 1})
		}
	}
	recMap := map[string]Standing{}
	for _, st := range standings {
		recMap[st.TeamID] = st
	}
	seeds, err := SeedPlayoffs(standings, divisions, cfg)
	if err != nil {
		return map[string]any{
			"status_label":       "PROJECTED // NOT YET PUBLISHED",
			"is_default_preview": isDefaultPreview,
			"seeds":              []map[string]any{},
			"quarterfinals":      []map[string]any{},
			"format_summary":     "Playoff seeding will compute once regular-season standings exist.",
		}
	}
	seedViews := make([]map[string]any, 0, len(seeds))
	for _, seed := range seeds {
		card := s.teamMap(s.teamView(state, seed.TeamID))
		st := recMap[seed.TeamID]
		seedViews = append(seedViews, map[string]any{
			"seed":     seed.Seed,
			"team_id":  seed.TeamID,
			"team":     card,
			"record":   fmt.Sprintf("%d-%d", st.Wins, st.Losses),
			"points":   fmt.Sprintf("%.1f", st.PointsFor),
			"source":   seed.Source,
			"tiebreak": seed.TieBreakExplanation,
		})
	}
	round1, _ := pairBracketRound1(seeds, "championship", cfg.StartWeek)
	matchupViews := make([]map[string]any, 0, len(round1))
	for _, m := range round1 {
		awayCard := blankTeamMap()
		if m.AwayTeamID != "" {
			awayCard = s.teamMap(s.teamView(state, m.AwayTeamID))
		}
		matchupViews = append(matchupViews, map[string]any{
			"id":        m.ID,
			"week":      m.Week,
			"home_seed": m.HomeSeed,
			"away_seed": m.AwaySeed,
			"home":      s.teamMap(s.teamView(state, m.HomeTeamID)),
			"away":      awayCard,
			"bye":       m.AwayTeamID == "",
		})
	}
	formatSummary := fmt.Sprintf("Top %d qualify starting Week %d.", cfg.TeamCount, cfg.StartWeek)
	if cfg.BestOfWorst == "round1-losers" {
		formatSummary += " Round 1 losers drop into Best of the Worst (most cumulative points over 2 weeks)."
	} else if cfg.BestOfWorst == "non-playoff" {
		formatSummary += " Non-playoff teams compete in Best of the Worst (most cumulative points over 2 weeks)."
	}
	if cfg.ThirdPlace {
		formatSummary += " Semifinal losers play for 3rd place."
	}
	return map[string]any{
		"status_label":       "PROJECTED // NOT YET PUBLISHED",
		"is_default_preview": isDefaultPreview,
		"start_week":         cfg.StartWeek,
		"seeds":              seedViews,
		"quarterfinals":      matchupViews,
		"format_summary":     formatSummary,
	}
}

func (s *Service) playoffTeamMap(state PersistedState, teamID string) map[string]any {
	team := Team{ID: teamID, Name: teamID}
	for _, candidate := range s.Teams() {
		if candidate.ID == teamID {
			team = candidate
			break
		}
	}
	if override := strings.TrimSpace(state.TeamNames[teamID]); override != "" {
		team.Name = override
	}
	return map[string]any{
		"id": teamID, "name": team.Name, "abbreviation": team.Abbreviation, "record": "",
	}
}

func playoffWeekHasStarted(snap matchupStatsSnapshot, now time.Time) bool {
	if len(snap.lines) > 0 {
		return true
	}
	if snap.hasLive {
		for _, g := range snap.live.Games {
			if g.InProgress || g.Final || (!g.Kickoff.IsZero() && !now.Before(g.Kickoff)) {
				return true
			}
		}
	}
	for _, g := range snap.games {
		if g.Final || (!g.Kickoff.IsZero() && !now.Before(g.Kickoff)) {
			return true
		}
	}
	return false
}

func playoffSourceDisplayLabel(source string) string {
	switch strings.TrimSpace(source) {
	case "regular-season-final":
		return "Regular season final"
	case "":
		return ""
	default:
		return source
	}
}

func playoffChampionshipRoundName(totalRounds, round int) string {
	if totalRounds <= 0 {
		return fmt.Sprintf("Round %d", round)
	}
	switch {
	case round >= totalRounds:
		return "Championship"
	case totalRounds-round == 1:
		return "Semifinals"
	case totalRounds-round == 2:
		return "Quarterfinals"
	default:
		return fmt.Sprintf("Round %d", round)
	}
}

func playoffActiveRoundLabel(p *PlayoffState, currentRound, nextCount int) string {
	if p == nil || currentRound <= 0 || nextCount == 0 {
		return ""
	}
	return playoffChampionshipRoundName(bracketTotalRounds(p, "championship"), currentRound)
}

func playoffUpcomingRoundsNote(p *PlayoffState, currentRound, nextCount int) string {
	if p == nil || !postseasonPublished(p) || nextCount == 0 || p.ChampionTeamID != "" {
		return ""
	}
	totalRounds := bracketTotalRounds(p, "championship")
	if totalRounds <= currentRound || currentRound <= 0 {
		return ""
	}
	parts := make([]string, 0, totalRounds-currentRound)
	for r := currentRound + 1; r <= totalRounds; r++ {
		name := playoffChampionshipRoundName(totalRounds, r)
		if r == totalRounds && p.Config.ThirdPlace {
			name = "Championship & 3rd Place"
		}
		parts = append(parts, fmt.Sprintf("%s (Week %d)", name, roundWeek(p.Config, r)))
	}
	return "Next up: " + strings.Join(parts, " · ")
}

func playoffUpcomingBoWNote(p *PlayoffState) string {
	if p == nil || !postseasonPublished(p) || p.BestOfWorst != nil || p.Config.BestOfWorst == "" {
		return ""
	}
	weeksCount := effectiveBestOfWorstWeeks(p.Config)
	start := p.Config.StartWeek
	if p.Config.BestOfWorst == "round1-losers" {
		start = roundWeek(p.Config, 2)
	}
	end := start + weeksCount - 1
	weeksLabel := fmt.Sprintf("Weeks %d–%d", start, end)
	if weeksCount == 1 {
		weeksLabel = fmt.Sprintf("Week %d", start)
	}
	return fmt.Sprintf("Best of the Worst starts Week %d — the Round 1 losers compete for most cumulative points over %s (not head-to-head).", start, weeksLabel)
}

func playoffDisplayTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}

func playoffPhaseLabel(phase string) string {
	switch strings.ToLower(strings.TrimSpace(phase)) {
	case PhasePlayoffs:
		return "PLAYOFFS"
	case PhaseSeasonComplete:
		return "SEASON COMPLETE"
	case PhaseRegularSeason:
		return "REGULAR SEASON"
	case "preseason":
		return "PRESEASON"
	default:
		return "WAITING"
	}
}
