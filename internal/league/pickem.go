package league

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ScheduleSource supplies the real NFL schedule and scores. main.go adapts
// the nflverse mirror; a nil source leaves pick'em empty.
type ScheduleSource func() []GameInfo

// SetScheduleSource attaches the schedule feed. Call it once during startup,
// before the server accepts requests. Clearing or replacing the schedule also
// resets any separately attached Pick'em schedule so callers (including tests on
// league.Default()) never read a stale Pick'em feed left behind by an earlier run.
func (s *Service) SetScheduleSource(source ScheduleSource) {
	s.poolMu.Lock()
	s.scheduleFn = source
	s.pickemScheduleFn = nil
	s.poolMu.Unlock()
}

// schedule returns the current game list, or nil when no source is attached.
func (s *Service) schedule() []GameInfo {
	s.poolMu.Lock()
	source := s.scheduleFn
	s.poolMu.Unlock()
	if source == nil {
		return nil
	}
	return source()
}

// SetPickemScheduleSource attaches the full NFL schedule feed used by Pick'em
// (regular season plus postseason through Super Bowl). When unset, Pick'em
// falls back to ScheduleSource so existing fixtures keep working unchanged.
func (s *Service) SetPickemScheduleSource(source ScheduleSource) {
	s.poolMu.Lock()
	s.pickemScheduleFn = source
	s.poolMu.Unlock()
}

// pickemScheduleBase returns the Pick'em-specific schedule source when attached,
// otherwise falling back to schedule().
func (s *Service) pickemScheduleBase() []GameInfo {
	s.poolMu.Lock()
	source := s.pickemScheduleFn
	if source == nil {
		source = s.scheduleFn
	}
	s.poolMu.Unlock()
	if source == nil {
		return nil
	}
	return source()
}

// SetPickemFinalSource attaches the live poller's independently validated
// game-final results. Those results affect Pick'em grading only; frozen
// markets and every fantasy-stat consumer continue to use schedule().
func (s *Service) SetPickemFinalSource(source ScheduleSource) {
	s.poolMu.Lock()
	s.pickemFinalScheduleFn = source
	s.poolMu.Unlock()
}

// pickemSchedule overlays a complete Tank01 final only while the canonical
// schedule has not yet published a complete final score. Reads are
// side-effect-free, and the overlay preserves the source schedule's market
// fields so the live result can never reprice a frozen Pick'em market.
func (s *Service) pickemSchedule() []GameInfo {
	base := s.pickemScheduleBase()
	s.poolMu.Lock()
	finalSource := s.pickemFinalScheduleFn
	s.poolMu.Unlock()
	if len(base) == 0 || finalSource == nil {
		return base
	}
	return overlayPickemLiveFinals(base, finalSource())
}

func overlayPickemLiveFinals(base, live []GameInfo) []GameInfo {
	if len(base) == 0 || len(live) == 0 {
		return base
	}
	indices := make(map[string]int, len(base))
	for index, game := range base {
		if game.ID != "" {
			indices[game.ID] = index
		}
	}
	var out []GameInfo
	for _, final := range live {
		if final.ID == "" || final.Week < 1 || final.Away == "" || final.Home == "" || !final.Final || !final.ScoresPresent || final.AwayScore < 0 || final.HomeScore < 0 {
			continue
		}
		index, ok := indices[final.ID]
		if !ok {
			continue
		}
		game := base[index]
		if game.Week != final.Week || !strings.EqualFold(strings.TrimSpace(game.Away), strings.TrimSpace(final.Away)) || !strings.EqualFold(strings.TrimSpace(game.Home), strings.TrimSpace(final.Home)) {
			continue
		}
		// Once the canonical schedule has both a final marker and complete
		// scores, it is authoritative. A later mirror correction therefore
		// replaces the temporary live score on the next schedule refresh.
		if game.Final && game.ScoresPresent {
			continue
		}
		if out == nil {
			out = append([]GameInfo(nil), base...)
		}
		game.Final, game.ScoresPresent = true, true
		game.AwayScore, game.HomeScore = final.AwayScore, final.HomeScore
		out[index] = game
	}
	if out == nil {
		return base
	}
	return out
}

// ScheduleSourceForLive exposes the attached schedule to the live poller.
// The returned slice is schedule()'s own, freshly read on every call, not
// a shared mutable slice the poller could corrupt; the poller must still
// treat it as read-only, since schedule() may return the same backing
// array across two calls when nothing has changed.
func (s *Service) ScheduleSourceForLive() ScheduleSource {
	return s.schedule
}

// PickemScheduleSourceForLive exposes the attached full NFL schedule (regular
// season + postseason) so the live poller can also track NFL playoff games
// for Pick'em and Super Bowl Knockout once fantasy play ends.
func (s *Service) PickemScheduleSourceForLive() ScheduleSource {
	return s.pickemScheduleBase
}

// pickemWeek follows the league's open scoring week when it is published.
// The NFL calendar remains the fallback before a league schedule exists
// and lets Pick'em continue after the fantasy league's season ends.
func (s *Service) pickemWeek(games []GameInfo, now time.Time) int {
	return pickemWeekForSchedule(games, now, s.store.scheduleSnapshot())
}

func pickemWeekForSchedule(games []GameInfo, now time.Time, schedule *SeasonSchedule) int {
	weeks := pickemWeeks(games)
	if len(weeks) == 0 {
		return seasonStartWeekForSchedule(schedule)
	}
	calendarWeek := pickemWeekAt(games, now)
	if schedule != nil {
		current := currentScheduleWeek(*schedule)
		if weekIsFinalInSchedule(schedule, current) {
			// Pick'em continues beyond the fantasy league's last matchup.
			if current+1 > calendarWeek && containsInt(weeks, current+1) {
				return current + 1
			}
		} else if containsInt(weeks, current) {
			return current
		}
	}
	return calendarWeek
}

// pickemWeekAt is pickemWeek's pure core, extracted so Store methods that
// need "the current league week" (roster-ops spec's claim-commit Week,
// section 7.1) can resolve it without a Service reference — the same
// week resolver every caller shares, never a second one (spec section
// 4.4: "reuse it; do not write a second week resolver").
func pickemWeekAt(games []GameInfo, now time.Time) int {
	cutoff := now.Add(-4 * time.Hour)
	largestWeek := 0
	upcomingWeek := 0
	haveUpcoming := false
	for _, game := range games {
		if game.Week <= 0 {
			continue
		}
		if game.Week > largestWeek {
			largestWeek = game.Week
		}
		if game.Kickoff.After(cutoff) && (!haveUpcoming || game.Week < upcomingWeek) {
			upcomingWeek = game.Week
			haveUpcoming = true
		}
	}
	if haveUpcoming {
		return upcomingWeek
	}
	if largestWeek == 0 {
		return defaultSeasonStartWeek
	}
	return largestWeek
}

type PickemOutcome string

const (
	pickemPending    PickemOutcome = "pending"
	pickemWin        PickemOutcome = "win"
	pickemLoss       PickemOutcome = "loss"
	pickemMissedLoss PickemOutcome = "missed_loss"
	pickemVoid       PickemOutcome = "void"
)

type pickemGrade struct {
	Outcome        PickemOutcome
	Cover          string
	Push           bool
	AwaitingMarket bool
}

type PickemATSRecord struct {
	Wins         int
	Losses       int
	Participated bool
}

func validPick(game GameInfo, pick string) bool {
	return pick == game.Away || pick == game.Home
}

// IsNFLPlayoff reports whether game belongs to NFL postseason Pick'em (Wild Card
// through Super Bowl, Weeks 19-22), kept separate from Regular Season Weeks 1-18.
func (g GameInfo) IsNFLPlayoff() bool {
	gt := strings.ToUpper(strings.TrimSpace(g.GameType))
	if gt != "" {
		return gt != "REG" && gt != "PRE"
	}
	return g.Week >= 19
}

func pickemFilterGames(games []GameInfo, wantPlayoff bool) []GameInfo {
	out := make([]GameInfo, 0, len(games))
	for _, game := range games {
		if game.IsNFLPlayoff() == wantPlayoff {
			out = append(out, game)
		}
	}
	return out
}

func pickemRegularSeasonGames(games []GameInfo) []GameInfo {
	return pickemFilterGames(games, false)
}

func pickemPlayoffGames(games []GameInfo) []GameInfo {
	return pickemFilterGames(games, true)
}

func pickemWeekLabel(week int, weekGames []GameInfo) string {
	for _, game := range weekGames {
		switch strings.ToUpper(strings.TrimSpace(game.GameType)) {
		case "WC":
			return fmt.Sprintf("WILD CARD · WK %d", week)
		case "DIV":
			return fmt.Sprintf("DIVISIONAL · WK %d", week)
		case "CON":
			return fmt.Sprintf("CONFERENCE · WK %d", week)
		case "SB":
			return fmt.Sprintf("SUPER BOWL · WK %d", week)
		}
	}
	switch week {
	case 19:
		return "WILD CARD · WK 19"
	case 20:
		return "DIVISIONAL · WK 20"
	case 21:
		return "CONFERENCE · WK 21"
	case 22:
		return "SUPER BOWL · WK 22"
	default:
		return fmt.Sprintf("WEEK %d", week)
	}
}

// effectivePlayoffPickemEnteredAt scopes Pick'em obligation tracking to NFL
// playoff games so regular-season entry does not auto-penalize unentered
// playoff weeks, and playoff-only entrants remain independent.
func effectivePlayoffPickemEnteredAt(state PersistedState, owner string, playoffGames []GameInfo) time.Time {
	return legacyPickemEnteredAt(playoffGames, state.Pickems[owner])
}

// legacyPickemEnteredAt is the deterministic read-through authority for a
// pre-v6 owner whose first-submission timestamp has not yet been durably
// backfilled. It deliberately matches Store.BackfillPickemEnteredAt so a
// transient migration-write failure cannot change scoring truth.
func legacyPickemEnteredAt(games []GameInfo, picks map[string]string) time.Time {
	var enteredAt time.Time
	for _, game := range games {
		if game.Kickoff.IsZero() || !validPick(game, picks[game.ID]) {
			continue
		}
		kickoff := game.Kickoff.UTC()
		if enteredAt.IsZero() || kickoff.Before(enteredAt) {
			enteredAt = kickoff
		}
	}
	return enteredAt
}

func effectivePickemEnteredAt(state PersistedState, owner string, games []GameInfo) time.Time {
	if enteredAt := state.PickemEnteredAt[owner]; !enteredAt.IsZero() {
		return enteredAt.UTC()
	}
	return legacyPickemEnteredAt(games, state.Pickems[owner])
}

func pickemGameIsObligation(game GameInfo, enteredAt time.Time) bool {
	return !enteredAt.IsZero() && !game.Kickoff.IsZero() && !game.Kickoff.Before(enteredAt)
}

func pickemEntryAppliesToAnyGame(games []GameInfo, enteredAt time.Time) bool {
	for _, game := range games {
		if pickemGameIsObligation(game, enteredAt) {
			return true
		}
	}
	return false
}

// gradePickemAt is the one ATS authority used by cards, records, streaks, and
// leaderboards. nflverse's positive line means the home team is favored, so
// subtracting it from the home margin yields the covering side. On a push,
// the outright game winner wins the pick. A game never grades from a moving
// candidate or placeholder scores.
func gradePickemAt(game GameInfo, market PickemMarket, pick string, enteredAt, now time.Time) pickemGrade {
	if game.Kickoff.IsZero() || now.Before(game.Kickoff) {
		return pickemGrade{Outcome: pickemPending}
	}
	if market.Void {
		return pickemGrade{Outcome: pickemVoid}
	}
	// The background synchronizer can run just after kickoff. Until it
	// commits a frozen line or a void decision, the result is unresolved.
	// A read must neither invent a terminal void nor freeze the line itself.
	if !market.Frozen {
		return pickemGrade{Outcome: pickemPending, AwaitingMarket: true}
	}
	if !market.LinePresent {
		return pickemGrade{Outcome: pickemVoid}
	}
	if !validPick(game, pick) {
		if pickemGameIsObligation(game, enteredAt) {
			return pickemGrade{Outcome: pickemMissedLoss}
		}
		return pickemGrade{Outcome: pickemPending}
	}
	if !game.Final || !game.ScoresPresent {
		return pickemGrade{Outcome: pickemPending}
	}
	adjustedHomeMarginTenths := (game.HomeScore-game.AwayScore)*10 - market.LineTenths
	push := adjustedHomeMarginTenths == 0
	if push {
		adjustedHomeMarginTenths = (game.HomeScore - game.AwayScore) * 10
	}
	if adjustedHomeMarginTenths == 0 {
		// A tied game at a pick'em line has no outright winner.
		return pickemGrade{Outcome: pickemLoss}
	}
	cover := game.Away
	if adjustedHomeMarginTenths > 0 {
		cover = game.Home
	}
	if pick == cover {
		return pickemGrade{Outcome: pickemWin, Cover: cover, Push: push}
	}
	return pickemGrade{Outcome: pickemLoss, Cover: cover, Push: push}
}

// gamesInWeek filters games to one week, in schedule order (no sort
// guarantee — callers that need kickoff order call sortGamesByKickoff).
func gamesInWeek(games []GameInfo, week int) []GameInfo {
	out := make([]GameInfo, 0, len(games))
	for _, game := range games {
		if game.Week == week {
			out = append(out, game)
		}
	}
	return out
}

// sortGamesByKickoff orders games by kickoff, earliest first, breaking a
// tie by ID for a stable render order.
func sortGamesByKickoff(games []GameInfo) {
	sort.Slice(games, func(i, j int) bool {
		if games[i].Kickoff.Equal(games[j].Kickoff) {
			return games[i].ID < games[j].ID
		}
		return games[i].Kickoff.Before(games[j].Kickoff)
	})
}

// pickemWeeks lists every distinct week present in games, ascending — the
// real span the HQ page's week navigation may move across (build item 2:
// "week navigation across the real schedule").
func pickemWeeks(games []GameInfo) []int {
	seen := make(map[int]bool, 8)
	weeks := make([]int, 0, 8)
	for _, game := range games {
		if game.Week <= 0 {
			continue
		}
		if !seen[game.Week] {
			seen[game.Week] = true
			weeks = append(weeks, game.Week)
		}
	}
	sort.Ints(weeks)
	return weeks
}

// PickemRedirectTarget returns a safe canonical native-form target. When a
// published game slate exists, an unknown, malformed, or otherwise
// unavailable week resolves to the same current/available week PickemData
// renders. Before games are available, preserve an explicit positive week so
// the form remains compatible with a schedule that is about to publish.
func (s *Service) PickemRedirectTarget(rawWeek string) string {
	raw := strings.TrimSpace(rawWeek)
	parsed, err := strconv.Atoi(raw)
	if raw == "" {
		return "/pickem"
	}
	games := s.pickemSchedule()
	weeks := pickemWeeks(games)
	if len(weeks) == 0 {
		if err == nil && parsed > 0 {
			return "/pickem?week=" + strconv.Itoa(parsed)
		}
		return "/pickem"
	}
	if err == nil && parsed > 0 && containsInt(weeks, parsed) {
		return "/pickem?week=" + strconv.Itoa(parsed)
	}
	return "/pickem?week=" + strconv.Itoa(s.pickemWeek(games, s.clock()))
}

// PickemRedirectTargetForGame is PickemRedirectTarget plus (J3 F8) the
// picked game's own row fragment, so a managed pick keeps landing on the
// game it just answered instead of the top of the page: page.gsx sets
// id={"game-" + props.Game.ID} on every pickem-row article. gameID empty
// (a validation failure with nothing yet to land on) returns
// PickemRedirectTarget's own bare target unchanged.
func (s *Service) PickemRedirectTargetForGame(rawWeek, gameID string) string {
	target := s.PickemRedirectTarget(rawWeek)
	gameID = strings.TrimSpace(gameID)
	if gameID == "" {
		return target
	}
	return target + "#game-" + url.PathEscape(gameID)
}

func tallyPicks(games []GameInfo, markets map[string]PickemMarket, picks map[string]string, enteredAt, now time.Time) PickemATSRecord {
	record := PickemATSRecord{Participated: !enteredAt.IsZero()}
	for _, game := range games {
		switch gradePickemAt(game, markets[game.ID], picks[game.ID], enteredAt, now).Outcome {
		case pickemWin:
			record.Wins++
		case pickemLoss, pickemMissedLoss:
			record.Losses++
		}
	}
	return record
}

// postseasonPickemRecords uses the same frozen-market grading as the
// leaderboard. Only final NFL games through the last regular-season week
// count. A team's primary manager supplies its record; co-managers have
// separate Pick'em entries and do not replace the primary manager's picks.
func (s *Service) postseasonPickemRecords(state PersistedState, finalWeek int, now time.Time) map[string]PickemRecord {
	now = playoffNow(now)
	allGames := s.pickemSchedule()
	if len(allGames) == 0 {
		return nil
	}
	games := make([]GameInfo, 0, len(allGames))
	for _, game := range allGames {
		if game.Week < 1 || game.Week > finalWeek {
			continue
		}
		if !game.Final || !game.ScoresPresent {
			if state.PickemMarkets[game.ID].Void {
				continue
			}
			return nil
		}
		games = append(games, game)
	}
	records := make(map[string]PickemRecord)
	owners := make([]string, 0, len(state.Members))
	for owner := range state.Members {
		owners = append(owners, owner)
	}
	sort.Strings(owners)
	for _, owner := range owners {
		member := state.Members[owner]
		if member.TeamID == "" || member.Role == "co" {
			continue
		}
		if _, exists := records[member.TeamID]; exists {
			continue
		}
		picks := state.Pickems[owner]
		enteredAt := effectivePickemEnteredAt(state, owner, allGames)
		if !pickemEntryAppliesToAnyGame(games, enteredAt) {
			continue
		}
		entry := tallyPicks(games, state.PickemMarkets, picks, enteredAt, now)
		records[member.TeamID] = PickemRecord{Correct: entry.Wins, Total: entry.Wins + entry.Losses}
	}
	return records
}

// pickemStreak computes the viewer's current streak of consecutive ATS
// wins, walking from the most recent kickoff backward. Losses and missed
// losses end the streak; voids and pending games are neutral. Games that
// share one kickoff instant (a full Sunday 1:00 PM slate) have no order
// among themselves, so they grade
// as one block: a loss-free block adds every one of its wins, and a block
// holding any loss ends the walk at its boundary without adding its own
// wins. Without the block rule a loss inside a slate ended the streak at
// whatever position the ID tie-break gave it, so one slate record produced
// different streaks depending on team abbreviations.
func pickemStreak(games []GameInfo, markets map[string]PickemMarket, picks map[string]string, enteredAt, now time.Time) int {
	type graded struct {
		kickoff time.Time
		outcome PickemOutcome
	}
	entries := make([]graded, 0, len(games))
	for _, game := range games {
		outcome := gradePickemAt(game, markets[game.ID], picks[game.ID], enteredAt, now).Outcome
		if outcome == pickemPending || outcome == pickemVoid {
			continue
		}
		entries = append(entries, graded{kickoff: game.Kickoff, outcome: outcome})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].kickoff.After(entries[j].kickoff)
	})
	streak := 0
	for start := 0; start < len(entries); {
		end := start
		blockWins := 0
		blockLost := false
		for end < len(entries) && entries[end].kickoff.Equal(entries[start].kickoff) {
			switch entries[end].outcome {
			case pickemWin:
				blockWins++
			case pickemLoss, pickemMissedLoss:
				blockLost = true
			}
			end++
		}
		if blockLost {
			break
		}
		streak += blockWins
		start = end
	}
	return streak
}

// PickemConsensusView is one game's rendered pick split: the raw counts
// and each side's share, plus precomputed inline-style strings — the
// strict-surface .gsx template only ever does string concatenation on
// server-typed strings (team/page.gsx's --badge-tone precedent), never
// computes a bar width from a raw percentage itself.
type PickemConsensusView struct {
	HasPicks     bool
	Total        int
	AwayPct      int
	HomePct      int
	AwayBarStyle string
	HomeBarStyle string
}

// pickemConsensus reports the league's pick split for one game: how many
// recorded picks went to each side and each side's share of the total.
// Callers must only invoke this once a game is locked (build item 2's
// consensus rule: "never before lock, no information leaks") — the
// function itself does not gate on lock state, so PickemData is the single
// place that decides when consensus may be computed at all.
func pickemConsensus(state PersistedState, game GameInfo) PickemConsensusView {
	awayCount, homeCount := 0, 0
	for _, picks := range state.Pickems {
		switch picks[game.ID] {
		case game.Away:
			awayCount++
		case game.Home:
			homeCount++
		}
	}
	total := awayCount + homeCount
	awayPct, homePct := 0, 0
	if total > 0 {
		awayPct = int((float64(awayCount)/float64(total))*100 + 0.5)
		homePct = 100 - awayPct
	}
	return PickemConsensusView{
		HasPicks:     total > 0,
		Total:        total,
		AwayPct:      awayPct,
		HomePct:      homePct,
		AwayBarStyle: fmt.Sprintf("width:%d%%;", awayPct),
		HomeBarStyle: fmt.Sprintf("width:%d%%;", homePct),
	}
}

// hiddenConsensus is the pre-lock placeholder every game card carries: no
// pick split is computed or shipped before a game locks, so there is
// nothing to leak even if a template were to render it by mistake.
func hiddenConsensus() PickemConsensusView {
	return PickemConsensusView{AwayBarStyle: "width:0%;", HomeBarStyle: "width:0%;"}
}

// PickemData assembles the pick'em HQ page: the viewed week's games with
// the viewer's picks and (once locked) the league's consensus, the
// viewer's weekly and season record and streak, and both the season and
// weekly leaderboards. week defaults to the current pick'em week
// (pickemWeek); ?week=N reuses that same resolver's output only as the
// default, then moves freely across every week the real schedule carries
// (build item 2's week navigation).

// PickemGameRow is one game on the pick'em slate as the page renders it:
// display fields, the viewer's own pick state, and (once locked) the
// league's consensus. A real struct, not a map, because PickemRow
// (page.gsx) is a strict component and reads it as a named prop.
// PickedAway/PickedHome are precomputed rather than compared in the
// template: the strict server renderer's attribute-value expressions
// support string concatenation only, not a "==" comparison (gosx check),
// so aria-pressed's true/false must already be a bool field.
type PickemGameRow struct {
	ID             string
	Week           int
	Label          string
	KickoffDisplay string
	Away           string
	Home           string
	Pick           string
	PickedAway     bool
	PickedHome     bool
	Picked         bool
	Locked         bool
	Final          bool
	Winner         string
	Correct        bool
	Wrong          bool
	MissedLoss     bool
	Void           bool
	// MarketUnavailable means the durable market has no eligible line for
	// this game. It is separate from Locked: a future game can be void before
	// kickoff, and must show a no-pick state rather than an active form.
	MarketUnavailable bool
	Outcome           string
	ResultLabel       string
	AwayLine          string
	HomeLine          string
	SpreadState       string
	SpreadAsOf        string
	SpreadLock        string
	SpreadSource      string
	ScoreDisplay      string
	HasScores         bool
	GameState         string
	LivePickState     string
	LivePickLabel     string
	Consensus         PickemConsensusView
	// LeaguePicks is the row's permanent record: every entrant's recorded
	// call on this game, with each call's grade once the game is final. It
	// is populated only after the game locks, under the same no-leak rule
	// Consensus follows (pickemConsensus's doc comment), and it never
	// empties again -- a settled week's sheet keeps serving the record.
	LeaguePicks    []PickemGamePickView
	HasLeaguePicks bool
}

// PickemGamePickView is one entrant's recorded call on one game, as a
// locked or settled row renders it. It is the named, per-person record
// PickemConsensusView only summarizes: the split bar says 62% took the
// home side, this says who. Correct and Wrong are precomputed bools
// rather than Outcome comparisons because PickemRow (page.gsx) is a
// strict component, and its expressions support string concatenation
// only, not a "==" comparison -- the same reason PickedAway/PickedHome
// exist on PickemGameRow.
type PickemGamePickView struct {
	Name          string
	PickLabel     string
	HasPick       bool
	Outcome       string
	StateLabel    string
	Correct       bool
	Wrong         bool
	IsViewer      bool
	LivePickState string
	LivePickLabel string
}

// pickemGamePickLedger lists every entrant's call on one game, ordered by
// name so two renders of the same settled week agree: a valid pick
// renders as that pick, and an entrant who owed
// this game a pick but never made one renders as NO PICK so the record
// shows the miss instead of hiding it. Entrants who had not yet entered
// the season when this game kicked off are absent -- the same
// pickemGameIsObligation rule scoring already uses, so the ledger and the
// leaderboard can never disagree.
//
// Callers must only invoke this once a game is locked. Like
// pickemConsensus, the function does not gate on lock state itself;
// pickemData is the single place that decides when a ledger may be built.
func (s *Service) pickemGamePickLedger(state PersistedState, game GameInfo, market PickemMarket, allGames []GameInfo, viewerKey string, now time.Time) []PickemGamePickView {
	return s.pickemGamePickLedgerWithEntered(state, game, market, allGames, effectivePickemEnteredAt, viewerKey, now)
}

func (s *Service) pickemGamePickLedgerWithEntered(state PersistedState, game GameInfo, market PickemMarket, entryGames []GameInfo, enteredFn func(PersistedState, string, []GameInfo) time.Time, viewerKey string, now time.Time) []PickemGamePickView {
	if enteredFn == nil {
		enteredFn = effectivePickemEnteredAt
	}
	type ledgerEntry struct {
		owner string
		view  PickemGamePickView
	}
	entries := make([]ledgerEntry, 0, len(state.Pickems))
	for owner, picks := range state.Pickems {
		pick := picks[game.ID]
		enteredAt := enteredFn(state, owner, entryGames)
		valid := validPick(game, pick)
		if !valid && !pickemGameIsObligation(game, enteredAt) {
			continue
		}
		grade := gradePickemAt(game, market, pick, enteredAt, now)
		member, _ := memberByEmail(state.Members, owner)
		name := s.pickemDisplayName(member, owner)
		label := pick
		if !valid {
			label = "NO PICK"
		}
		entries = append(entries, ledgerEntry{owner: owner, view: PickemGamePickView{
			Name:       name,
			PickLabel:  label,
			HasPick:    valid,
			Outcome:    string(grade.Outcome),
			StateLabel: pickemLedgerStateLabel(grade),
			Correct:    grade.Outcome == pickemWin,
			Wrong:      grade.Outcome == pickemLoss || grade.Outcome == pickemMissedLoss,
			IsViewer:   viewerKey != "" && owner == viewerKey,
		}})
	}
	// Two entrants can share a display name, so the owner key breaks that
	// tie: the order has to be total, not merely weak, or one settled
	// week's record would shuffle between renders of the same truth.
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].view.Name != entries[j].view.Name {
			return entries[i].view.Name < entries[j].view.Name
		}
		return entries[i].owner < entries[j].owner
	})
	out := make([]PickemGamePickView, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.view)
	}
	return out
}

// pickemLedgerStateLabel is the short per-person grade the ledger prints
// beside a name. It is deliberately terser than pickemResultLabel (the
// row's own headline), which names the covering side; a ledger of eight
// entrants repeats that side eight times, so the per-person line carries
// only the outcome.
func pickemLedgerStateLabel(grade pickemGrade) string {
	switch grade.Outcome {
	case pickemWin:
		return "WIN"
	case pickemLoss:
		return "LOSS"
	case pickemMissedLoss:
		return "MISSED LOSS"
	case pickemVoid:
		return "VOID"
	}
	return "PENDING"
}

// pickemMarketUnavailable is the submission/rendering guard for a durable
// market record. A missing market record is still a pre-sync state and does
// not close a game; once a record exists, however, no line means there is no
// against-the-spread contest to enter. Void records are immutable and remain
// unavailable even if a later feed refresh supplies a line.
func pickemMarketUnavailable(market PickemMarket) bool {
	return market.Void || !market.LinePresent
}

func spreadTeamDisplay(team string, lineTenths int) string {
	if lineTenths == 0 {
		return team + " PK"
	}
	sign := "+"
	if lineTenths < 0 {
		sign = "-"
		lineTenths = -lineTenths
	}
	return fmt.Sprintf("%s %s%d.%d", team, sign, lineTenths/10, lineTenths%10)
}

func pickemSpreadView(game GameInfo, market PickemMarket, location *time.Location) (away, home, state, asOf, lock, source string) {
	if location == nil {
		location = time.UTC
	}
	state = "WAITING FOR LINE"
	if market.Void {
		state = "NO LINE · VOID"
	} else if market.Frozen {
		state = "FROZEN LINE"
	} else if market.LinePresent {
		state = "CURRENT LINE"
	}
	awayTeam, homeTeam := market.Away, market.Home
	if awayTeam == "" {
		awayTeam = game.Away
	}
	if homeTeam == "" {
		homeTeam = game.Home
	}
	if market.LinePresent && !market.Void {
		line := pickemContestLine(market.LineTenths, market.LinePresent, market.Frozen)
		away = spreadTeamDisplay(awayTeam, line)
		home = spreadTeamDisplay(homeTeam, -line)
	} else {
		away, home = awayTeam+" —", homeTeam+" —"
	}
	if !market.ObservedAt.IsZero() {
		asOf = "AS OF " + market.ObservedAt.In(location).Format("Mon Jan 2 · 3:04 PM MST")
	}
	if !market.LockAt.IsZero() {
		prefix := "FREEZES "
		if market.Frozen || market.Void {
			prefix = "FROZEN "
		}
		lock = prefix + market.LockAt.In(location).Format("Mon Jan 2 · 3:04 PM MST")
	}
	if market.SourceURL != "" || market.SourceProvenance != "" {
		source = "VEGAS MARKET VIA NFLVERSE"
	}
	return
}

func pickemResultLabel(grade pickemGrade, locked, marketUnavailable, picked bool) string {
	if grade.AwaitingMarket {
		return "LOCKED · WAITING FOR LINE"
	}
	if marketUnavailable {
		if !picked {
			return "NO PICK · MARKET VOID"
		}
		return "VOID · NO FROZEN LINE"
	}
	switch grade.Outcome {
	case pickemWin:
		if grade.Push {
			return "WIN · " + grade.Cover + " WON ON PUSH"
		}
		return "WIN · " + grade.Cover + " COVERED"
	case pickemLoss:
		if grade.Cover == "" {
			return "LOSS · TIE AGAINST SPREAD"
		}
		if grade.Push {
			return "LOSS · " + grade.Cover + " WON ON PUSH"
		}
		return "LOSS · " + grade.Cover + " COVERED"
	case pickemMissedLoss:
		return "MISSED LOSS"
	case pickemVoid:
		return "VOID · NO FROZEN LINE"
	case pickemPending:
		if locked {
			return "LOCKED · IN PROGRESS"
		}
	}
	return ""
}

// pickemViewerKeyForState returns a Pick'em owner only for an admitted
// identity. The demo guest is the one deliberate synthetic exception; a
// signed-in identity must have a persisted Member before Pick'em data or
// controls are exposed. Seatless members, primaries, co-managers, and a
// commissioner overlay all remain eligible because admission is membership,
// not seat ownership or commissioner status.
func (s *Service) pickemViewerKeyForState(r *http.Request, state PersistedState) (string, bool) {
	if user, ok := s.CurrentUser(r); ok {
		email := s.identityResolver.Resolve(user.Email)
		if email == "" {
			return "", false
		}
		if _, exists := memberByEmail(state.Members, email); !exists {
			return "", false
		}
		return email, true
	}
	if s.demoMode {
		return "demo-guest", true
	}
	return "", false
}

// pickemOwner enforces the Pick'em admission boundary using the
// admitted person's durable individual email. It performs no store write, so a denied submission can return with the complete state unchanged.
func (s *Service) pickemOwner(r *http.Request) (string, error) {
	state := s.store.Snapshot()
	viewerKey, admitted := s.pickemViewerKeyForState(r, state)
	if !admitted {
		if user, signedIn := s.CurrentUser(r); signedIn {
			email := s.identityResolver.Resolve(user.Email)
			if pendingTeamID, pending := state.CoInvites[email]; pending {
				return "", fmt.Errorf("complete the pending co-manager invitation for %s before entering Pick'em", s.TeamLabel(pendingTeamID))
			}
			return "", fmt.Errorf("league admission is not recorded for this Google account; ask the commissioner to verify this identity before entering Pick'em")
		}
		return "", fmt.Errorf("Google sign-in is required for Pick'em")
	}
	return viewerKey, nil
}

// PickemDataReadOnly assembles the same authoritative Pick'em projection as
// PickemData. The lifecycle market synchronizer (StartPickemMarketSync's
// ticker) owns every reconciliation/backfill write; neither this nor
// PickemData performs one — a GET must never provision a member or mutate
// durable markets/entry timestamps as a side effect (audit item 10).
func (s *Service) PickemDataReadOnly(r *http.Request) map[string]any {
	return s.pickemData(r)
}

func (s *Service) PickemData(r *http.Request) map[string]any {
	return s.pickemData(r)
}

func (s *Service) pickemData(r *http.Request) map[string]any {
	now := s.clock()
	allGames := s.pickemSchedule()
	state := s.store.Snapshot()
	viewerKey, _ := s.pickemViewerKeyForState(r, state)
	currentWeek := pickemWeekForSchedule(allGames, now, state.Schedule)
	weeks := pickemWeeks(allGames)
	// While the regular season still has open weeks, limit /pickem's week
	// selector to the published fantasy schedule (plus any published playoff
	// weeks). Once every regular-season week is final, Pick'em continues
	// through the remaining NFL calendar weeks (15-18) instead of clamping
	// to Weeks 1-14 and bouncing back to Week 1.
	if state.Schedule != nil && len(state.Schedule.Weeks) > 0 && !scheduleHasAllFinalWeeks(state.Schedule) {
		if published := seasonScheduleWeeks(*state.Schedule); len(published) > 0 {
			allowed := make(map[int]bool, len(published)+4)
			for _, week := range published {
				allowed[week] = true
			}
			for _, week := range playoffWeeksForState(state.Playoffs) {
				allowed[week] = true
			}
			filtered := make([]int, 0, len(weeks))
			for _, week := range weeks {
				if allowed[week] {
					filtered = append(filtered, week)
				}
			}
			weeks = filtered
		}
	}
	hasWeeks := len(weeks) > 0
	if hasWeeks && !containsInt(weeks, currentWeek) {
		if currentWeek > weeks[len(weeks)-1] {
			currentWeek = weeks[len(weeks)-1]
		} else {
			currentWeek = weeks[0]
		}
	}
	week := currentWeek
	weekNotice := ""
	rawWeek := strings.TrimSpace(r.URL.Query().Get("week"))
	if rawWeek != "" {
		parsed, err := strconv.Atoi(rawWeek)
		switch {
		case err != nil || parsed <= 0:
			weekNotice = fmt.Sprintf("Week %q is not on the available schedule. Showing Week %d.", rawWeek, currentWeek)
		case !hasWeeks:
			weekNotice = fmt.Sprintf("Week %d is not available until the schedule is published. Showing NFL week %d.", parsed, currentWeek)
		case !containsInt(weeks, parsed):
			weekNotice = fmt.Sprintf("Week %d is not on the published schedule. Showing Week %d.", parsed, currentWeek)
		default:
			week = parsed
		}
	}
	weekGames := gamesInWeek(allGames, week)
	sortGamesByKickoff(weekGames)
	regGames := pickemRegularSeasonGames(allGames)
	playoffGames := pickemPlayoffGames(allGames)
	isPlayoffWeek := week >= 19 || (len(weekGames) > 0 && weekGames[0].IsNFLPlayoff())
	weekLabel := pickemWeekLabel(week, weekGames)
	weekOptions := make([]map[string]any, 0, len(weeks))
	for _, w := range weeks {
		weekOptions = append(weekOptions, map[string]any{
			"value":    strconv.Itoa(w),
			"label":    pickemWeekLabel(w, gamesInWeek(allGames, w)),
			"selected": w == week,
		})
	}
	liveStatus, hasLiveStatus := s.liveStatusForWeek(week)
	previousWeekHref, nextWeekHref := "", ""
	hasPreviousWeek, hasNextWeek := false, false
	for index, availableWeek := range weeks {
		if availableWeek != week {
			continue
		}
		if index > 0 {
			hasPreviousWeek = true
			previousWeekHref = "/pickem?week=" + strconv.Itoa(weeks[index-1])
		}
		if index+1 < len(weeks) {
			hasNextWeek = true
			nextWeekHref = "/pickem?week=" + strconv.Itoa(weeks[index+1])
		}
		break
	}

	location := s.draftTZ
	if location == nil {
		location, _ = cachedLoadLocation(DefaultDraftTZ)
	}
	marketLocation, err := cachedLoadLocation("America/New_York")
	if err != nil {
		marketLocation = location
	}

	viewerPicks := state.Pickems[viewerKey]
	regEnteredAt := effectivePickemEnteredAt(state, viewerKey, regGames)
	playoffEnteredAt := effectivePlayoffPickemEnteredAt(state, viewerKey, playoffGames)
	viewerEnteredAt := regEnteredAt
	weekEntryGames := regGames
	weekEnteredFn := effectivePickemEnteredAt
	if isPlayoffWeek {
		viewerEnteredAt = playoffEnteredAt
		weekEntryGames = playoffGames
		weekEnteredFn = effectivePlayoffPickemEnteredAt
	}
	pickedCount, unpickedCount := 0, 0
	openCount, finalCount, voidCount := 0, 0, 0
	games := make([]PickemGameRow, 0, len(weekGames))
	for _, game := range weekGames {
		pick := viewerPicks[game.ID]
		locked := !now.Before(game.Kickoff)
		market, marketExists := state.PickemMarkets[game.ID]
		marketUnavailable := marketExists && pickemMarketUnavailable(market)
		// A durable no-line/VOID game remains visible for auditability, but
		// it is not an actionable pick or a missed obligation. Do not let a
		// legacy pick on that game inflate the viewer's current counters.
		if !marketUnavailable {
			if pick != "" {
				pickedCount++
			} else if !locked {
				unpickedCount++
			}
		}
		grade := gradePickemAt(game, market, pick, viewerEnteredAt, now)
		awayLine, homeLine, spreadState, spreadAsOf, spreadLock, spreadSource := pickemSpreadView(game, market, marketLocation)
		liveView := pickemGameLiveView(game, liveStatus, now)
		livePickState, livePickLabel := pickemLiveStanding(game, market, pick, liveView)
		consensus := hiddenConsensus()
		var ledger []PickemGamePickView
		if locked {
			consensus = pickemConsensus(state, game)
			// The record only opens after kickoff, under the same no-leak
			// rule consensus follows, and it stays open from then on --
			// this is what makes a past week's sheet a permanent record
			// rather than an expired form.
			ledger = s.pickemGamePickLedgerWithEntered(state, game, market, weekEntryGames, weekEnteredFn, viewerKey, now)
			for index := range ledger {
				entry := &ledger[index]
				if entry.HasPick {
					entry.LivePickState, entry.LivePickLabel = pickemLiveStanding(game, market, entry.PickLabel, liveView)
				}
			}
		}
		if !locked && !marketUnavailable {
			openCount++
		}
		if game.Final {
			finalCount++
		}
		if marketUnavailable {
			voidCount++
		}
		games = append(games, PickemGameRow{
			ID:                game.ID,
			Week:              game.Week,
			Label:             game.Away + " @ " + game.Home,
			KickoffDisplay:    game.Kickoff.In(location).Format("Mon Jan 2 · 3:04 PM MST"),
			Away:              game.Away,
			Home:              game.Home,
			Pick:              pick,
			PickedAway:        pick != "" && pick == game.Away,
			PickedHome:        pick != "" && pick == game.Home,
			Picked:            pick != "",
			Locked:            locked,
			Final:             game.Final,
			Winner:            grade.Cover,
			Correct:           grade.Outcome == pickemWin,
			Wrong:             grade.Outcome == pickemLoss || grade.Outcome == pickemMissedLoss,
			MissedLoss:        grade.Outcome == pickemMissedLoss,
			Void:              marketUnavailable || grade.Outcome == pickemVoid,
			MarketUnavailable: marketUnavailable,
			Outcome:           string(grade.Outcome),
			ResultLabel:       pickemResultLabel(grade, locked, marketUnavailable, pick != ""),
			AwayLine:          awayLine,
			HomeLine:          homeLine,
			SpreadState:       spreadState,
			SpreadAsOf:        spreadAsOf,
			SpreadLock:        spreadLock,
			SpreadSource:      spreadSource,
			ScoreDisplay:      liveView.ScoreDisplay,
			HasScores:         liveView.HasScores,
			GameState:         liveView.State,
			LivePickState:     livePickState,
			LivePickLabel:     livePickLabel,
			Consensus:         consensus,
			LeaguePicks:       ledger,
			HasLeaguePicks:    len(ledger) > 0,
		})
	}

	seasonHighlights, standings := s.pickemSeasonHighlights(state, regGames, now)
	seasonLeaderboard := s.pickemLeaderboardWithEntered(state, regGames, regGames, effectivePickemEnteredAt, now, standings)
	playoffHighlights, playoffStandings := s.pickemPlayoffHighlights(state, playoffGames, now)
	playoffLeaderboard := s.pickemLeaderboardWithEntered(state, playoffGames, playoffGames, effectivePlayoffPickemEnteredAt, now, playoffStandings)
	weekLeaderboard := s.pickemLeaderboardWithEntered(state, weekGames, weekEntryGames, weekEnteredFn, now, nil)

	// A week whose last game has gone final is a closed book: the sheet
	// stops being a form and starts being the record. weekSettled drives
	// that switch, and it can never flip back, because a final game never
	// un-finals and a locked game never reopens.
	weekSettled := len(games) > 0 && openCount == 0 && finalCount+voidCount >= len(games)
	weekState := "OPEN"
	weekStateNote := "Every game on this sheet accepts picks until its own kickoff."
	switch {
	case len(games) == 0:
	case weekSettled:
		weekState = "FINAL"
		weekStateNote = fmt.Sprintf("Week %d is settled. This sheet is the permanent record of who called what.", week)
	case openCount == 0:
		weekState = "IN PROGRESS"
		weekStateNote = "Every game on this sheet is locked. Results fill in as games go final."
	// A locked game is never counted open, so any progress at all leaves
	// fewer open games than the week has contested ones.
	case openCount < len(games)-voidCount:
		weekState = "IN PROGRESS"
		weekStateNote = fmt.Sprintf("%d of %d games are locked. The rest accept picks until their own kickoff.", len(games)-voidCount-openCount, len(games)-voidCount)
	}
	weekWinnerNames, weekWinnerRecord, hasWeekWinner := pickemWeekWinner(weekLeaderboard)

	seasonRecord := tallyPicks(regGames, state.PickemMarkets, viewerPicks, regEnteredAt, now)
	playoffRecord := tallyPicks(playoffGames, state.PickemMarkets, viewerPicks, playoffEnteredAt, now)
	weekRecord := tallyPicks(weekGames, state.PickemMarkets, viewerPicks, viewerEnteredAt, now)
	seasonStreak := pickemStreak(regGames, state.PickemMarkets, viewerPicks, regEnteredAt, now)
	playoffStreak := pickemStreak(playoffGames, state.PickemMarkets, viewerPicks, playoffEnteredAt, now)
	streak := seasonStreak
	if isPlayoffWeek {
		streak = playoffStreak
	}
	showPlayoffBoard := len(playoffGames) > 0 || scheduleHasAllFinalWeeks(state.Schedule)
	notEntered := s.pickemNotEnteredNames(state)
	viewer := s.viewerForSnapshot(r, state)
	liveScoreNote := "Live ATS standings are provisional. Records settle when games are final."
	if !hasLiveStatus || !liveStatus.Enabled {
		liveScoreNote = "Live scores unavailable. Reload Pick'em for the latest saved scores."
	} else if liveStatus.Degraded {
		liveScoreNote = "Live updates paused. Showing the last available scores and ATS standings."
	}

	return map[string]any{
		"live_score_note": liveScoreNote,
		"viewer":          viewer,
		// The canonical public-entry projection (public_entry.go) is the
		// one source of "why can't I pick" copy: an anonymous visitor reads
		// sign-in, a signed-in account with no recorded membership reads
		// that, and a pending co-manager reads their invite — the same
		// projection /board and /blitz already render. A page-local
		// "sign in required" line used to cover all three, which told a
		// signed-in, unlinked account to do the one thing it had done.
		"public_entry":       s.publicEntryDataForViewerState(r, viewer, state),
		"week":               week,
		"week_label":         weekLabel,
		"is_playoff_week":    isPlayoffWeek,
		"has_playoff_games":  len(playoffGames) > 0,
		"show_playoff_board": showPlayoffBoard,
		"current_week":       currentWeek,
		"is_current_week":    week == currentWeek,
		"has_prev_week":      hasPreviousWeek,
		"prev_week_href":     previousWeekHref,
		"has_next_week":      hasNextWeek,
		"next_week_href":     nextWeekHref,
		"current_week_href":  "/pickem?week=" + strconv.Itoa(currentWeek),
		"week_options":       weekOptions,
		"has_weeks":          hasWeeks,
		"week_notice":        weekNotice,
		"has_week_notice":    weekNotice != "",
		"can_pick":           viewerKey != "",
		"games":              games,
		"games_empty":        len(games) == 0,
		"picked_count":       pickedCount,
		"unpicked_count":     unpickedCount,
		"has_open_games":     openCount > 0,
		"week_settled":       weekSettled,
		"week_state":         weekState,
		"week_state_note":    weekStateNote,
		"week_winner_names":  weekWinnerNames,
		"week_winner_record": weekWinnerRecord,
		"has_week_winner":    hasWeekWinner,
		"record": map[string]any{
			"week_correct":       weekRecord.Wins,
			"week_total":         weekRecord.Wins + weekRecord.Losses,
			"week_wins":          weekRecord.Wins,
			"week_losses":        weekRecord.Losses,
			"season_correct":     seasonRecord.Wins,
			"season_total":       seasonRecord.Wins + seasonRecord.Losses,
			"season_wins":        seasonRecord.Wins,
			"season_losses":      seasonRecord.Losses,
			"has_record":         seasonRecord.Participated,
			"playoff_correct":    playoffRecord.Wins,
			"playoff_total":      playoffRecord.Wins + playoffRecord.Losses,
			"playoff_wins":       playoffRecord.Wins,
			"playoff_losses":     playoffRecord.Losses,
			"has_playoff_record": playoffRecord.Participated,
			"playoff_streak":     playoffStreak,
			"has_playoff_streak": playoffStreak > 0,
			"streak":             streak,
			"has_streak":         streak > 0,
		},
		"leaderboard":               seasonLeaderboard,
		"leaderboard_empty":         len(seasonLeaderboard) == 0,
		"season_highlights":         seasonHighlights,
		"playoff_leaderboard":       playoffLeaderboard,
		"playoff_leaderboard_empty": len(playoffLeaderboard) == 0,
		"playoff_highlights":        playoffHighlights,
		"not_entered_names":         strings.Join(notEntered, ", "),
		"not_entered_count":         len(notEntered),
		"has_not_entered":           len(notEntered) > 0,
		"week_leaderboard":          weekLeaderboard,
		"week_leaderboard_empty":    len(weekLeaderboard) == 0,
		"league":                    s.leagueMapForSnapshot(r, state),
	}
}

// pickemNotEnteredNames lists, sorted by display name, every persisted
// member with no pick row at all. Entry begins at a member's first valid
// pick, so the boards and ledgers omit these members by design; the season
// board names them so "why is X not on the board?" answers itself instead
// of reading as a missing person. A member's pick rows live under their
// own email, the same key pickemViewerKeyForState admits.
func (s *Service) pickemNotEnteredNames(state PersistedState) []string {
	names := make([]string, 0, len(state.Members))
	for key, member := range state.Members {
		owner := strings.ToLower(strings.TrimSpace(member.Email))
		if owner == "" {
			owner = strings.ToLower(strings.TrimSpace(key))
		}
		if len(state.Pickems[owner]) > 0 || len(state.Pickems[key]) > 0 || len(state.Pickems[member.Email]) > 0 {
			continue
		}
		names = append(names, s.pickemDisplayName(member, owner))
	}
	sort.Strings(names)
	return names
}

// PickemLeaderboardEntry is one leaderboard row: a member's rank, display
// name, team mark, and correct/total tally. A real struct, not a map,
// because LeaderboardRow (page.gsx) is a strict component and reads it
// through a spread.
type PickemLeaderboardEntry struct {
	Rank         string
	Name         string
	Team         string
	HasTeam      bool
	Correct      int
	Total        int
	Wins         int
	Losses       int
	Record       string
	WeeksWon     int
	ShowWeeksWon bool
	// TrophyHref deep-links the name to that manager's trophy case.
	TrophyHref string
	bestWeek   PickemATSRecord
}

func pickemLeaderboardCompare(a, b PickemLeaderboardEntry) int {
	if weeks := cmp.Compare(a.WeeksWon, b.WeeksWon); weeks != 0 {
		return weeks
	}
	if wins := cmp.Compare(a.Wins, b.Wins); wins != 0 {
		return wins
	}
	return pickemRecordCompare(a.bestWeek, b.bestWeek)
}

// assignSharedRanks gives equal entries the same competition rank.
func assignSharedRanks(out []PickemLeaderboardEntry) {
	rank := 0
	for index := range out {
		if index == 0 || pickemLeaderboardCompare(out[index], out[index-1]) != 0 {
			rank = index + 1
		}
		out[index].Rank = fmt.Sprintf("%02d", rank)
	}
}

// pickemLeaderboard uses settled weekly standings for the season board and
// ATS wins for a single week's board.
func (s *Service) pickemLeaderboard(state PersistedState, games, entryGames []GameInfo, now time.Time, standings map[string]pickemSeasonStanding) []PickemLeaderboardEntry {
	return s.pickemLeaderboardWithEntered(state, games, entryGames, effectivePickemEnteredAt, now, standings)
}

func (s *Service) pickemLeaderboardWithEntered(state PersistedState, games, entryGames []GameInfo, enteredFn func(PersistedState, string, []GameInfo) time.Time, now time.Time, standings map[string]pickemSeasonStanding) []PickemLeaderboardEntry {
	if enteredFn == nil {
		enteredFn = effectivePickemEnteredAt
	}
	tallies := make(map[string]PickemATSRecord)
	for owner, picks := range state.Pickems {
		enteredAt := enteredFn(state, owner, entryGames)
		if pickemEntryAppliesToAnyGame(games, enteredAt) {
			tallies[owner] = tallyPicks(games, state.PickemMarkets, picks, enteredAt, now)
		}
	}

	out := make([]PickemLeaderboardEntry, 0, len(tallies))
	for email, entry := range tallies {
		member, _ := memberByEmail(state.Members, email)
		standing := standings[email]
		name := s.pickemDisplayName(member, email)
		team := ""
		if member.TeamID != "" {
			team = s.teamView(state, member.TeamID).Abbreviation
		}
		out = append(out, PickemLeaderboardEntry{
			TrophyHref:   TrophyManagerHref(email),
			Name:         name,
			Team:         team,
			HasTeam:      team != "",
			Correct:      entry.Wins,
			Total:        entry.Wins + entry.Losses,
			Wins:         entry.Wins,
			Losses:       entry.Losses,
			Record:       pickemRecordText(entry),
			WeeksWon:     standing.weeksWon,
			ShowWeeksWon: standings != nil,
			bestWeek:     standing.bestWeek,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if cmp := pickemLeaderboardCompare(out[i], out[j]); cmp != 0 {
			return cmp > 0
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].TrophyHref < out[j].TrophyHref
	})
	assignSharedRanks(out)
	return out
}

// pickemWeekWinner names the leader (or every tied leader) of one week's
// board, and that leader's record. It reads the already ranked, already
// sorted board rather than re-tallying, so the sheet's record header and
// the week leaderboard beneath it can never disagree. A board with no
// graded win yet has no winner to name.
func pickemWeekWinner(board []PickemLeaderboardEntry) (names, record string, ok bool) {
	if len(board) == 0 || board[0].Wins == 0 {
		return "", "", false
	}
	best := board[0].Wins
	leaders := make([]string, 0, 2)
	for _, entry := range board {
		if entry.Wins != best {
			break
		}
		leaders = append(leaders, entry.Name)
	}
	return strings.Join(leaders, " · "), fmt.Sprintf("%d-%d", board[0].Wins, board[0].Losses), true
}

// teamAbbreviation resolves a known team ID to its abbreviation, ignoring
// commissioner name overrides which never touch the abbreviation.
func (s *Service) teamAbbreviation(teamID string) string {
	for _, team := range s.Teams() {
		if team.ID == teamID {
			return team.Abbreviation
		}
	}
	return ""
}

// PickemSet stores the viewer's pick for one real game after validating the
// game exists, the team is one of the two sides, the durable market is
// available, and the game has not kicked off yet. It records only a pick,
// never a team seat: pickemOwner verifies persisted admission, then
// Store.SetPickem writes under the admitted person's individual email.
// Neither the admission check nor this path creates a Member record.
func (s *Service) PickemSet(r *http.Request, gameID, team string) (GameInfo, error) {
	owner, err := s.pickemOwner(r)
	if err != nil {
		return GameInfo{}, err
	}
	now := s.clock()
	gameID = strings.TrimSpace(gameID)
	team = strings.TrimSpace(team)
	allGames := s.pickemSchedule()
	var game GameInfo
	found := false
	for _, candidate := range allGames {
		if candidate.ID == gameID {
			game = candidate
			found = true
			break
		}
	}
	if !found {
		return GameInfo{}, fmt.Errorf("unknown game")
	}
	if team != game.Away && team != game.Home {
		return GameInfo{}, fmt.Errorf("pick one of the two teams")
	}
	if game.Kickoff.IsZero() || !now.Before(game.Kickoff) {
		return GameInfo{}, fmt.Errorf("this game is locked")
	}
	// Reconcile before any legacy-entry backfill. A durable no-line/VOID
	// market is a terminal contest decision; rejecting here guarantees an
	// invalid game cannot create either a pick or the owner's season-entry
	// timestamp as a side effect.
	if err := s.store.ReconcilePickemMarkets(now, allGames, nil); err != nil {
		return GameInfo{}, err
	}
	if market, exists := s.store.Snapshot().PickemMarkets[gameID]; exists && pickemMarketUnavailable(market) {
		return GameInfo{}, fmt.Errorf("this game has no eligible market line; pick'em is void")
	}
	if err := s.store.BackfillPickemEnteredAt(allGames); err != nil {
		return GameInfo{}, err
	}
	if err := s.store.SetPickem(owner, gameID, team, now); err != nil {
		return GameInfo{}, err
	}
	return game, nil
}

// pickemHomeSummary assembles the seatless-member home dashboard's pick'em
// panel: this week's outstanding pick count and the viewer's season record
// and streak, so signing in without a team seat lands on a complete,
// honest home screen instead of an empty fantasy dashboard (build item 3).
//
// It no longer reconciles/backfills inline (audit item 10): a GET must not
// write to the store. StartPickemMarketSync's ticker keeps both current
// instead, so the Snapshot() below is at most pickemMarketSyncPeriod
// stale — the same staleness bound a caller already accepted for any other
// GET path this fix touches.
func (s *Service) pickemHomeSummary(r *http.Request, now time.Time) map[string]any {
	state := s.store.Snapshot()
	return s.pickemHomeSummaryFromSnapshot(r, state, now)
}

func (s *Service) pickemHomeSummaryFromSnapshot(r *http.Request, state PersistedState, now time.Time) map[string]any {
	viewerKey, _ := s.pickemViewerKeyForState(r, state)
	allGames := s.pickemSchedule()
	regGames := pickemRegularSeasonGames(allGames)
	playoffGames := pickemPlayoffGames(allGames)
	week := s.pickemWeek(allGames, now)
	weekGames := gamesInWeek(allGames, week)

	picks := state.Pickems[viewerKey]
	enteredAt := effectivePickemEnteredAt(state, viewerKey, regGames)
	playoffEnteredAt := effectivePlayoffPickemEnteredAt(state, viewerKey, playoffGames)
	gameCount := 0
	pickedCount := 0
	openUnpicked := 0
	lockedUnpicked := 0
	var nextOpenLock time.Time
	for _, game := range weekGames {
		market, marketExists := state.PickemMarkets[game.ID]
		if marketExists && pickemMarketUnavailable(market) {
			// Keep the game on the full Pick'em page, but do not present a
			// void/no-line market as an actionable home-dashboard task.
			continue
		}
		gameCount++
		if picks[game.ID] != "" {
			pickedCount++
			continue
		}
		if !game.Kickoff.IsZero() && now.Before(game.Kickoff) {
			openUnpicked++
			if nextOpenLock.IsZero() || game.Kickoff.Before(nextOpenLock) {
				nextOpenLock = game.Kickoff
			}
			continue
		}
		lockedUnpicked++
	}
	record := tallyPicks(regGames, state.PickemMarkets, picks, enteredAt, now)
	playoffRecord := tallyPicks(playoffGames, state.PickemMarkets, picks, playoffEnteredAt, now)
	streak := pickemStreak(regGames, state.PickemMarkets, picks, enteredAt, now)
	if week >= 19 || (len(weekGames) > 0 && weekGames[0].IsNFLPlayoff()) {
		streak = pickemStreak(playoffGames, state.PickemMarkets, picks, playoffEnteredAt, now)
	}
	nextOpenLockAt := ""
	if !nextOpenLock.IsZero() {
		nextOpenLockAt = nextOpenLock.Format(time.RFC3339)
	}

	return map[string]any{
		"week":                  week,
		"unpicked_count":        openUnpicked,
		"game_count":            gameCount,
		"picked_count":          pickedCount,
		"open_unpicked_count":   openUnpicked,
		"locked_unpicked_count": lockedUnpicked,
		"has_next_open_lock":    !nextOpenLock.IsZero(),
		"next_open_lock_at":     nextOpenLockAt,
		"season_correct":        record.Wins,
		"season_total":          record.Wins + record.Losses,
		"season_wins":           record.Wins,
		"season_losses":         record.Losses,
		"has_record":            record.Participated,
		"playoff_wins":          playoffRecord.Wins,
		"playoff_losses":        playoffRecord.Losses,
		"has_playoff_record":    playoffRecord.Participated,
		"streak":                streak,
		"has_streak":            streak > 0,
		"has_games_this_week":   len(weekGames) > 0,
	}
}
