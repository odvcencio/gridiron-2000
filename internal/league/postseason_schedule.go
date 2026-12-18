package league

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// postseason_schedule.go bridges the published playoff bracket (and the
// Best of the Worst contest) into the regular-season schedule views: which
// fantasy weeks exist once the postseason is included, what a playoff week
// looks like as a ScheduleWeek, which week is "current" during the
// postseason, and how the Best of the Worst standings render with live
// points overlaid. Every helper here is a downstream reader of the bracket,
// so an unpublished (preview) bracket never leaks into schedule truth —
// effectivePlayoffStatus is the one gate, matching postseason.go's rule
// that published is the only bracket truth readers may consume.

// postseasonRoundLen is the number of NFL weeks one playoff round spans:
// configured RoundLengthWeeks, floored at 1 so a zero-value config still
// describes a single-week round.
func postseasonRoundLen(p *PlayoffState) int {
	if p == nil {
		return 1
	}
	if p.Config.RoundLengthWeeks < 1 {
		return 1
	}
	return p.Config.RoundLengthWeeks
}

// postseasonPublished reports whether p is a published bracket (nil-safe).
func postseasonPublished(p *PlayoffState) bool {
	return p != nil && effectivePlayoffStatus(*p) == PlayoffStatusPublished
}

// postseasonBracketKey normalizes a bracket name for label/priority
// comparisons: lowercase, with separators removed, so "third-place",
// "third_place", and "toilet-bowl" all land on one key.
func postseasonBracketKey(bracket string) string {
	replacer := strings.NewReplacer("-", "", "_", "", " ", "")
	return replacer.Replace(strings.ToLower(strings.TrimSpace(bracket)))
}

// postseasonBracketPriority orders brackets for a week's slate:
// championship first, then the third-place game, then consolation, then
// the toilet bowl; anything unknown sorts last (stably).
func postseasonBracketPriority(bracket string) int {
	switch postseasonBracketKey(bracket) {
	case "championship":
		return 0
	case "thirdplace":
		return 1
	case "consolation":
		return 2
	case "toilet", "toiletbowl":
		return 3
	default:
		return 4
	}
}

// playoffWeeksForState lists every NFL week the published postseason
// touches: each matchup spans RoundLengthWeeks weeks starting at its Week,
// and the Best of the Worst contest contributes its own weeks. Sorted and
// de-duplicated; nil for a nil or unpublished bracket.
func playoffWeeksForState(p *PlayoffState) []int {
	if !postseasonPublished(p) {
		return nil
	}
	seen := make(map[int]bool)
	var weeks []int
	add := func(week int) {
		if !seen[week] {
			seen[week] = true
			weeks = append(weeks, week)
		}
	}
	roundLen := postseasonRoundLen(p)
	for _, m := range p.Matchups {
		for offset := 0; offset < roundLen; offset++ {
			add(m.Week + offset)
		}
	}
	if p.BestOfWorst != nil {
		for _, week := range p.BestOfWorst.Weeks {
			add(week)
		}
	}
	sort.Ints(weeks)
	return weeks
}

// playoffWeekIsFinal reports whether every published playoff obligation
// covering week (bracket matchups and Best of the Worst contest weeks) is final.
// Unpublished brackets or weeks outside the published bracket return false.
func playoffWeekIsFinal(p *PlayoffState, week int) bool {
	if !postseasonPublished(p) || week < 1 {
		return false
	}
	roundLen := postseasonRoundLen(p)
	covered := false
	allFinal := true
	for _, m := range p.Matchups {
		if m.HomeTeamID == "" || m.AwayTeamID == "" {
			continue
		}
		if week >= m.Week && week < m.Week+roundLen {
			covered = true
			if !m.Final {
				allFinal = false
			}
		}
	}
	if p.BestOfWorst != nil && containsInt(p.BestOfWorst.Weeks, week) {
		covered = true
		if !p.BestOfWorst.Final && !containsInt(p.BestOfWorst.FinalWeeks, week) {
			allFinal = false
		}
	}
	return covered && allFinal
}

// fantasyWeekIsFinal reports whether week is closed either on the persisted
// regular-season schedule or on the published playoff bracket.
func fantasyWeekIsFinal(state PersistedState, week int) bool {
	return weekIsFinalInSchedule(state.Schedule, week) || playoffWeekIsFinal(state.Playoffs, week)
}

// fantasyWeekExistsAndFinal reports whether week belongs to the persisted
// regular-season schedule or published playoff bracket, and whether it is final.
func fantasyWeekExistsAndFinal(state PersistedState, week int) (exists, final bool) {
	if state.Schedule != nil {
		if wk, ok := scheduleWeekByNumber(*state.Schedule, week); ok {
			return true, scheduleWeekIsFinal(wk)
		}
	}
	if postseasonPublished(state.Playoffs) && containsInt(playoffWeeksForState(state.Playoffs), week) {
		return true, playoffWeekIsFinal(state.Playoffs, week)
	}
	return false, false
}

// allFantasyWeeks is the sorted union of the regular-season schedule weeks
// and the published postseason weeks: the full span of fantasy weeks a
// schedule page may need to render.
func allFantasyWeeks(state PersistedState) []int {
	seen := make(map[int]bool)
	var weeks []int
	add := func(list []int) {
		for _, week := range list {
			if !seen[week] {
				seen[week] = true
				weeks = append(weeks, week)
			}
		}
	}
	if state.Schedule != nil {
		add(seasonScheduleWeeks(*state.Schedule))
	}
	add(playoffWeeksForState(state.Playoffs))
	sort.Ints(weeks)
	return weeks
}

// playoffMatchupMeta returns a matchup's bracket and a human round label:
// the championship round names itself by how far it is from the final
// (Championship / Semifinal / Quarterfinal / Round N), and the side
// brackets carry their own names (3rd Place / Consolation / Toilet Bowl).
// An unknown matchup ID yields ("", "").
func playoffMatchupMeta(p *PlayoffState, matchupID string) (bracket, roundLabel string) {
	if p == nil {
		return "", ""
	}
	var m *PlayoffMatchup
	for i := range p.Matchups {
		if p.Matchups[i].ID == matchupID {
			m = &p.Matchups[i]
			break
		}
	}
	if m == nil {
		return "", ""
	}
	switch postseasonBracketKey(m.Bracket) {
	case "thirdplace":
		return m.Bracket, "3rd Place"
	case "consolation":
		return m.Bracket, "Consolation"
	case "toilet", "toiletbowl":
		return m.Bracket, "Toilet Bowl"
	}
	key := postseasonBracketKey(m.Bracket)
	if key != "" && key != "championship" {
		return m.Bracket, fmt.Sprintf("Round %d", m.Round)
	}
	total := bracketTotalRounds(p, "championship")
	if total <= 0 {
		// No usable config team count: fall back to the highest
		// championship round actually present.
		for _, other := range p.Matchups {
			if postseasonBracketKey(other.Bracket) == "championship" && other.Round > total {
				total = other.Round
			}
		}
	}
	switch {
	case total > 0 && m.Round >= total:
		return m.Bracket, "Championship"
	case total > 0 && total-m.Round == 1:
		return m.Bracket, "Semifinal"
	case total > 0 && total-m.Round == 2:
		return m.Bracket, "Quarterfinal"
	default:
		return m.Bracket, fmt.Sprintf("Round %d", m.Round)
	}
}

// playoffWeekSchedule renders one published playoff week's slate as a
// ScheduleWeek: every non-bye matchup covering week, ordered championship,
// third-place, consolation, then toilet. Nil when the bracket is not
// published or nothing covers the week. Scores ride along unchanged; the
// per-matchup Week is the requested week (a multi-week round's second week
// still shows the round's summed score).
func playoffWeekSchedule(p *PlayoffState, week int) *ScheduleWeek {
	if !postseasonPublished(p) {
		return nil
	}
	roundLen := postseasonRoundLen(p)
	var covering []PlayoffMatchup
	for _, m := range p.Matchups {
		if m.HomeTeamID == "" || m.AwayTeamID == "" {
			continue // bye (or not-yet-seeded slot): no game to show
		}
		if week < m.Week || week >= m.Week+roundLen {
			continue
		}
		covering = append(covering, m)
	}
	if len(covering) == 0 {
		return nil
	}
	sort.SliceStable(covering, func(i, j int) bool {
		return postseasonBracketPriority(covering[i].Bracket) < postseasonBracketPriority(covering[j].Bracket)
	})
	out := &ScheduleWeek{Week: week, Matchups: make([]LeagueMatchup, 0, len(covering))}
	for _, m := range covering {
		out.Matchups = append(out.Matchups, LeagueMatchup{
			ID:         m.ID,
			Week:       week,
			HomeTeamID: m.HomeTeamID,
			AwayTeamID: m.AwayTeamID,
			HomeScore:  m.HomeScore,
			AwayScore:  m.AwayScore,
			Final:      m.Final,
		})
	}
	return out
}

// currentFantasyWeek resolves the week a schedule page should open on.
// During the playoffs (or once the season is complete) with a published
// bracket, that is the earliest playoff week still in play — covered by an
// unfinalized matchup or an unfinalized Best of the Worst week — or the
// latest playoff week once everything is final. Otherwise it falls back to
// the regular schedule's current week, and finally to fallback.
func currentFantasyWeek(state PersistedState, now time.Time, fallback int) int {
	if (state.Phase == PhasePlayoffs || state.Phase == PhaseSeasonComplete) && postseasonPublished(state.Playoffs) {
		p := state.Playoffs
		if weeks := playoffWeeksForState(p); len(weeks) > 0 {
			roundLen := postseasonRoundLen(p)
			bowFinal := make(map[int]bool)
			bowWeeks := make(map[int]bool)
			bowFinalAll := false
			if p.BestOfWorst != nil {
				bowFinalAll = p.BestOfWorst.Final
				for _, week := range p.BestOfWorst.FinalWeeks {
					bowFinal[week] = true
				}
				for _, week := range p.BestOfWorst.Weeks {
					bowWeeks[week] = true
				}
			}
			for _, week := range weeks {
				if bowWeeks[week] && !bowFinalAll && !bowFinal[week] {
					return week
				}
				for _, m := range p.Matchups {
					if !m.Final && week >= m.Week && week < m.Week+roundLen {
						return week
					}
				}
			}
			return weeks[len(weeks)-1]
		}
	}
	if state.Schedule != nil {
		if week := currentScheduleWeek(*state.Schedule); week > 0 {
			return week
		}
	}
	return fallback
}

// teamHasPlayoffWeek reports whether a team plays (or, for the Best of the
// Worst, scores) in the given week of the published postseason: some
// bracket matchup covering the week lists it, or it is a Best of the Worst
// contestant and the week is a contest week.
func teamHasPlayoffWeek(p *PlayoffState, teamID string, week int) bool {
	if !postseasonPublished(p) || teamID == "" {
		return false
	}
	roundLen := postseasonRoundLen(p)
	for _, m := range p.Matchups {
		if (m.HomeTeamID == teamID || m.AwayTeamID == teamID) && week >= m.Week && week < m.Week+roundLen {
			return true
		}
	}
	if bow := p.BestOfWorst; bow != nil {
		contestWeek := false
		for _, w := range bow.Weeks {
			if w == week {
				contestWeek = true
				break
			}
		}
		if contestWeek {
			for _, id := range bow.TeamIDs {
				if id == teamID {
					return true
				}
			}
			for _, standing := range bow.Standings {
				if standing.TeamID == teamID {
					return true
				}
			}
		}
	}
	return false
}

// teamBestOfWorstStatus summarizes one team's Best of the Worst contest:
// whether it is active for the team in the given week, the team's rank and
// total, the leader's total, and the contest weeks. Inactive (not a
// contestant that week, or no published contest) returns the zero values.
func teamBestOfWorstStatus(p *PlayoffState, teamID string, week int) (active bool, rank int, total float64, leaderTotal float64, weeks []int) {
	if !postseasonPublished(p) || teamID == "" {
		return false, 0, 0, 0, nil
	}
	bow := p.BestOfWorst
	if bow == nil {
		return false, 0, 0, 0, nil
	}
	contestWeek := false
	for _, w := range bow.Weeks {
		if w == week {
			contestWeek = true
			break
		}
	}
	if !contestWeek {
		return false, 0, 0, 0, nil
	}
	var standing *BestOfWorstStanding
	for i := range bow.Standings {
		if bow.Standings[i].TotalScore > leaderTotal {
			leaderTotal = bow.Standings[i].TotalScore
		}
		if bow.Standings[i].TeamID == teamID {
			standing = &bow.Standings[i]
		}
	}
	if standing == nil {
		return false, 0, 0, 0, nil
	}
	rank = standing.Rank
	if rank <= 0 {
		ranked := append([]BestOfWorstStanding(nil), bow.Standings...)
		sort.SliceStable(ranked, func(i, j int) bool {
			if ranked[i].TotalScore != ranked[j].TotalScore {
				return ranked[i].TotalScore > ranked[j].TotalScore
			}
			if ranked[i].BestWeek != ranked[j].BestWeek {
				return ranked[i].BestWeek > ranked[j].BestWeek
			}
			if ranked[i].OriginalSeed != ranked[j].OriginalSeed {
				return ranked[i].OriginalSeed < ranked[j].OriginalSeed
			}
			return ranked[i].TeamID < ranked[j].TeamID
		})
		for i := range ranked {
			if ranked[i].TeamID == teamID {
				rank = i + 1
				break
			}
		}
	}
	return true, rank, standing.TotalScore, leaderTotal, append([]int(nil), bow.Weeks...)
}

// bestOfWorstScoreText renders a contest score the way the matchup ledger
// renders team totals: one decimal place.
func bestOfWorstScoreText(v float64) string {
	return fmt.Sprintf("%.1f", v)
}

func bestOfWorstRound2(v float64) float64 {
	return math.Round(v*100) / 100
}

// bestOfWorstLiveView builds the Best of the Worst standings view from the
// bracket truth, overlaying live points for the earliest unfinalized
// contest week when a stats snapshot actually has data for it. The truth
// (and the caller's state) is never mutated: standings are copied, the
// live week's score replaces any stored score for that week, totals and
// best weeks are recomputed, and the field is re-ranked (total, then best
// week, then original seed, then team ID).
func bestOfWorstLiveView(s *Service, state PersistedState, truth PlayoffState, now time.Time) map[string]any {
	bow := truth.BestOfWorst
	if bow == nil {
		return map[string]any{}
	}

	weeks := append([]int{}, bow.Weeks...)
	sort.Ints(weeks)
	finalWeeks := append([]int{}, bow.FinalWeeks...)
	sort.Ints(finalWeeks)
	finalSet := make(map[int]bool, len(finalWeeks))
	for _, w := range finalWeeks {
		finalSet[w] = true
	}

	isFinal := bow.Final
	if len(weeks) > 0 {
		allFinal := true
		for _, w := range weeks {
			if !finalSet[w] {
				allFinal = false
				break
			}
		}
		if allFinal {
			isFinal = true
		}
	}

	liveWeek := 0
	if !isFinal {
		for _, w := range weeks {
			if !finalSet[w] {
				liveWeek = w
				break
			}
		}
	}

	// Live overlay: only when a snapshot for the live week actually
	// carries games or stat lines; an empty snapshot leaves the stored
	// standings exactly as recorded.
	isLive := false
	var snapshot matchupStatsSnapshot
	if s != nil && liveWeek > 0 && !isFinal {
		snapshot = s.matchupStatsSnapshot(liveWeek)
		if len(snapshot.games) > 0 || len(snapshot.lines) > 0 {
			isLive = true
		}
	}

	type bowRow struct {
		teamID     string
		seed       int
		total      float64
		best       float64
		weekScores map[int]float64
		starters   []StarterLedgerRow
	}
	rows := make([]bowRow, 0, len(bow.Standings))
	for _, standing := range bow.Standings {
		scores := make(map[int]float64, len(standing.WeekScores))
		for w, score := range standing.WeekScores {
			scores[w] = score
		}
		row := bowRow{
			teamID:     standing.TeamID,
			seed:       standing.OriginalSeed,
			total:      standing.TotalScore,
			best:       standing.BestWeek,
			weekScores: scores,
		}
		liveScore := 0.0
		if isLive {
			ledger := s.teamWeekLedgerFromSnapshot(state, standing.TeamID, liveWeek, snapshot)
			liveScore = bestOfWorstRound2(ledger.Total)
			row.weekScores[liveWeek] = liveScore
			row.starters = ledger.Rows
		}
		// Recompute total/best from the weekly scores when the row
		// carries any (the recorded shape); a row with no weekly
		// scores keeps its stored totals, adjusted by the live week.
		var present []int
		if len(weeks) > 0 {
			for _, w := range weeks {
				if _, ok := row.weekScores[w]; ok {
					present = append(present, w)
				}
			}
		} else {
			for w := range row.weekScores {
				present = append(present, w)
			}
		}
		if len(present) > 0 {
			sum := 0.0
			best := 0.0
			for i, w := range present {
				sum += row.weekScores[w]
				if i == 0 || row.weekScores[w] > best {
					best = row.weekScores[w]
				}
			}
			row.total = bestOfWorstRound2(sum)
			row.best = bestOfWorstRound2(best)
		} else if isLive {
			row.total = bestOfWorstRound2(standing.TotalScore + liveScore)
			if liveScore > row.best {
				row.best = liveScore
			}
		}
		if row.starters == nil {
			row.starters = []StarterLedgerRow{}
		}
		rows = append(rows, row)
	}

	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].total != rows[j].total {
			return rows[i].total > rows[j].total
		}
		if rows[i].best != rows[j].best {
			return rows[i].best > rows[j].best
		}
		if rows[i].seed != rows[j].seed {
			return rows[i].seed < rows[j].seed
		}
		return rows[i].teamID < rows[j].teamID
	})

	leaderTotal := 0.0
	if len(rows) > 0 {
		leaderTotal = rows[0].total
	}

	winnerID := ""
	if isFinal {
		winnerID = bow.WinnerTeamID
		if winnerID == "" {
			winnerID = truth.BestOfWorstWinnerTeamID
		}
		if winnerID == "" && len(rows) > 0 {
			winnerID = rows[0].teamID
		}
	}
	winnerName := ""
	if winnerID != "" && s != nil {
		if meta := s.playoffTeamMap(state, winnerID); meta != nil {
			if name, ok := meta["name"].(string); ok {
				winnerName = name
			}
		}
	}

	standings := make([]map[string]any, 0, len(rows))
	for i, row := range rows {
		teamName, abbreviation := "", ""
		if s != nil {
			if meta := s.playoffTeamMap(state, row.teamID); meta != nil {
				if name, ok := meta["name"].(string); ok {
					teamName = name
				}
				if abbr, ok := meta["abbreviation"].(string); ok {
					abbreviation = abbr
				}
			}
		}
		gap := bestOfWorstRound2(leaderTotal - row.total)
		cells := make([]map[string]any, 0, len(weeks))
		for _, w := range weeks {
			points := bestOfWorstRound2(row.weekScores[w])
			cells = append(cells, map[string]any{
				"week":        w,
				"points":      points,
				"points_text": bestOfWorstScoreText(points),
				"final":       finalSet[w],
				"is_final":    finalSet[w],
				"is_live":     isLive && w == liveWeek,
			})
		}
		standings = append(standings, map[string]any{
			"rank":           i + 1,
			"team_id":        row.teamID,
			"team_name":      teamName,
			"abbreviation":   abbreviation,
			"original_seed":  row.seed,
			"total_score":    row.total,
			"total_text":     bestOfWorstScoreText(row.total),
			"best_week":      row.best,
			"best_week_text": bestOfWorstScoreText(row.best),
			"gap":            gap,
			"gap_text":       bestOfWorstScoreText(gap),
			"week_cells":     cells,
			"starters":       row.starters,
			"is_winner":      isFinal && winnerID != "" && row.teamID == winnerID,
		})
	}

	modeLabel := "Best of the Worst"
	switch bow.Mode {
	case "round1-losers":
		modeLabel = "Best of the Worst: Round 1 Losers"
	case "non-playoff":
		modeLabel = "Best of the Worst: Non-Playoff Teams"
	}

	weeksLabel := ""
	switch {
	case len(weeks) == 1:
		weeksLabel = fmt.Sprintf("Week %d", weeks[0])
	case len(weeks) > 1:
		weeksLabel = fmt.Sprintf("Weeks %d-%d", weeks[0], weeks[len(weeks)-1])
	}

	return map[string]any{
		"mode":           bow.Mode,
		"mode_label":     modeLabel,
		"weeks":          weeks,
		"weeks_label":    weeksLabel,
		"final_weeks":    finalWeeks,
		"live_week":      liveWeek,
		"is_live":        isLive,
		"is_final":       isFinal,
		"winner_team_id": winnerID,
		"winner_name":    winnerName,
		"standings":      standings,
	}
}
