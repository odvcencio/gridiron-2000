package league

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// pickemFixture returns four games across two weeks, anchored on now:
//   - g-final:     week 1, kicked off long ago, final, BUF beats MIA 24-17.
//   - g-locked:    week 1, kicked off 30 minutes ago, still in progress.
//   - g-open:      week 1, kicks off in 3 hours, not yet locked.
//   - g-nextweek:  week 2, kicks off in 7 days.
func pickemFixture(now time.Time) []GameInfo {
	return []GameInfo{
		{ID: "g-final", Week: 1, Kickoff: now.Add(-72 * time.Hour), Away: "BUF", Home: "MIA", AwayScore: 24, HomeScore: 17, Final: true, ScoresPresent: true, SpreadLinePresent: true, SourceObservedAt: now.Add(-14 * 24 * time.Hour)},
		{ID: "g-locked", Week: 1, Kickoff: now.Add(-30 * time.Minute), Away: "DAL", Home: "PHI", SpreadLinePresent: true, SourceObservedAt: now.Add(-14 * 24 * time.Hour)},
		{ID: "g-open", Week: 1, Kickoff: now.Add(3 * time.Hour), Away: "KC", Home: "DEN", SpreadLinePresent: true, SourceObservedAt: now.Add(-14 * 24 * time.Hour)},
		{ID: "g-nextweek", Week: 2, Kickoff: now.Add(7 * 24 * time.Hour), Away: "SF", Home: "SEA", SpreadLinePresent: true, SourceObservedAt: now.Add(-14 * 24 * time.Hour)},
	}
}

func frozenPickemMarkets(games []GameInfo) map[string]PickemMarket {
	markets := make(map[string]PickemMarket, len(games))
	for _, game := range games {
		markets[game.ID] = PickemMarket{LinePresent: true, Frozen: true, LockAt: game.Kickoff}
	}
	return markets
}

func TestPickemWeekSelection(t *testing.T) {
	service := newTestService(t, true)
	now := time.Now()
	games := pickemFixture(now)

	if got := service.pickemWeek(games, now); got != 1 {
		t.Fatalf("mid-season week = %d, want 1", got)
	}

	allPast := now.Add(30 * 24 * time.Hour)
	if got := service.pickemWeek(games, allPast); got != 2 {
		t.Fatalf("all-past week = %d, want the largest week (2)", got)
	}

	if got := service.pickemWeek(nil, now); got != 1 {
		t.Fatalf("empty schedule week = %d, want 1", got)
	}
}

func TestPickemWeekSelectionUsesPublishedStartWeekAndNormalizesUnavailableQueries(t *testing.T) {
	service := newTestService(t, true)
	now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	schedule, err := GenerateSchedule(ScheduleParams{
		Season:    2026,
		TeamIDs:   teamIDList(service.teams),
		StartWeek: 3,
		Weeks:     2,
		Seed:      73,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.store.SetSchedule(schedule); err != nil {
		t.Fatal(err)
	}
	games := []GameInfo{
		{ID: "week-3", Week: 3, Kickoff: now.Add(time.Hour), Away: "BUF", Home: "MIA", SpreadLinePresent: true},
		{ID: "week-4", Week: 4, Kickoff: now.Add(8 * 24 * time.Hour), Away: "KC", Home: "DEN", SpreadLinePresent: true},
	}
	service.SetScheduleSource(func() []GameInfo { return games })

	if got := service.seasonStartWeek(); got != 3 {
		t.Fatalf("seasonStartWeek = %d, want published schedule start week 3", got)
	}
	for _, test := range []struct {
		name       string
		target     string
		wantWeek   int
		wantNotice bool
	}{
		{name: "missing query", target: "/pickem", wantWeek: 3},
		{name: "hostile query", target: "/pickem?week=not-a-week", wantWeek: 3, wantNotice: true},
		{name: "nonexistent query", target: "/pickem?week=999", wantWeek: 3, wantNotice: true},
		{name: "real future week", target: "/pickem?week=4", wantWeek: 4},
	} {
		t.Run(test.name, func(t *testing.T) {
			request, err := http.NewRequest(http.MethodGet, test.target, nil)
			if err != nil {
				t.Fatal(err)
			}
			data := service.PickemData(request)
			if got := data["week"]; got != test.wantWeek {
				t.Fatalf("week = %v, want %d", got, test.wantWeek)
			}
			if got := data["has_week_notice"]; got != test.wantNotice {
				t.Fatalf("has_week_notice = %v, want %v; notice=%v", got, test.wantNotice, data["week_notice"])
			}
		})
	}
	if got := service.PickemRedirectTarget("999"); got != "/pickem?week=3" {
		t.Fatalf("invalid action week redirect = %q, want /pickem?week=3", got)
	}
	if got := service.PickemRedirectTarget("4"); got != "/pickem?week=4" {
		t.Fatalf("valid action week redirect = %q, want /pickem?week=4", got)
	}
	if got := service.PickemRedirectTarget("not-a-week"); got != "/pickem?week=3" {
		t.Fatalf("hostile action week redirect = %q, want /pickem?week=3", got)
	}
	// J3 F8: a managed pick must land back on the game it just answered.
	if got := service.PickemRedirectTargetForGame("4", "g-42"); got != "/pickem?week=4#game-g-42" {
		t.Fatalf("game-row redirect = %q, want /pickem?week=4#game-g-42", got)
	}
	if got := service.PickemRedirectTargetForGame("4", ""); got != "/pickem?week=4" {
		t.Fatalf("no game id: redirect = %q, want the bare PickemRedirectTarget", got)
	}
}

// TestPickemDataLimitsWeekSelectorToPublishedSeasonSchedule is item 12's
// own regression test (2026-08-31 post-wave audit, coordinator-added):
// /pickem's week selector must offer only the weeks THIS league's own
// published season schedule carries (14, in this fixture), not every
// week the raw NFL schedule mirror carries (18) — the same /matchups-vs-
// /team gap item 6 already closed for the Team terminal, applied here to
// /pickem's own week list (pickemData, pickem.go).
func TestPickemDataLimitsWeekSelectorToPublishedSeasonSchedule(t *testing.T) {
	service := newTestService(t, true)
	now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	schedule, err := GenerateSchedule(ScheduleParams{
		Season:    2026,
		TeamIDs:   teamIDList(service.teams),
		StartWeek: 1,
		Weeks:     14,
		Seed:      73,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.store.SetSchedule(schedule); err != nil {
		t.Fatal(err)
	}
	// The raw NFL mirror spans the full 18-week regular season.
	games := make([]GameInfo, 0, 18)
	for week := 1; week <= 18; week++ {
		games = append(games, GameInfo{ID: fmt.Sprintf("g-week%d", week), Week: week, Kickoff: now.Add(time.Duration(week) * 7 * 24 * time.Hour), Away: "BUF", Home: "MIA", SpreadLinePresent: true})
	}
	service.SetScheduleSource(func() []GameInfo { return games })

	request, _ := http.NewRequest(http.MethodGet, "/pickem", nil)
	data := service.PickemData(request)
	weekOptions, ok := data["week_options"].([]map[string]any)
	if !ok {
		t.Fatalf("week_options = %#v, want []map[string]any", data["week_options"])
	}
	if len(weekOptions) != 14 {
		t.Fatalf("week_options carries %d entries, want exactly 14 (the published schedule length), not 18 (the raw NFL mirror)", len(weekOptions))
	}
	for _, option := range weekOptions {
		value, _ := option["value"].(string)
		n, atoiErr := strconv.Atoi(value)
		if atoiErr != nil || n > 14 {
			t.Errorf("week_options carries %q, want only published weeks 1-14", value)
		}
	}

	// Week 15 is a real NFL week (inside the 18-week mirror) but past this
	// league's own published 14-week season: it must read a notice, not
	// silently render as if valid.
	request, _ = http.NewRequest(http.MethodGet, "/pickem?week=15", nil)
	data = service.PickemData(request)
	if data["has_week_notice"] != true {
		t.Fatal("week=15 (inside the NFL calendar, past the published 14-week season) produced no notice")
	}
	if data["week"] != 1 {
		t.Fatalf("week=15 fell back to %v, want the published season's first week (1)", data["week"])
	}
}

func TestPickemDataContinuesIntoWeek15AfterRegularSeasonFinal(t *testing.T) {
	service := newTestService(t, true)
	week1Kickoff := time.Date(2026, 9, 10, 20, 20, 0, 0, time.UTC)
	now := week1Kickoff.Add(14 * 7 * 24 * time.Hour) // Week 15 window, after Week 14 MNF
	service.now = func() time.Time { return now }

	schedule, err := GenerateSchedule(ScheduleParams{
		Season:    2026,
		TeamIDs:   teamIDList(service.teams),
		StartWeek: 1,
		Weeks:     14,
		Seed:      73,
	})
	if err != nil {
		t.Fatal(err)
	}
	for wi := range schedule.Weeks {
		for mi := range schedule.Weeks[wi].Matchups {
			schedule.Weeks[wi].Matchups[mi].Final = true
			schedule.Weeks[wi].Matchups[mi].HomeScore = 100
			schedule.Weeks[wi].Matchups[mi].AwayScore = 90
		}
	}
	if err := service.store.SetSchedule(schedule); err != nil {
		t.Fatal(err)
	}

	games := make([]GameInfo, 0, 18)
	for week := 1; week <= 18; week++ {
		kickoff := week1Kickoff.Add(time.Duration(week-1) * 7 * 24 * time.Hour)
		games = append(games, GameInfo{
			ID:                fmt.Sprintf("g-week%d", week),
			Week:              week,
			Kickoff:           kickoff,
			Final:             week <= 14,
			Away:              "BUF",
			Home:              "MIA",
			SpreadLinePresent: true,
		})
	}
	service.SetScheduleSource(func() []GameInfo { return games })

	req, _ := http.NewRequest(http.MethodGet, "/pickem", nil)
	data := service.PickemData(req)
	if data["week"] != 15 {
		t.Fatalf("PickemData default week after closed Week 14 = %v, want 15", data["week"])
	}
	weekOptions, ok := data["week_options"].([]map[string]any)
	if !ok || len(weekOptions) != 18 {
		t.Fatalf("week_options = %d entries, want 18 (Weeks 1-18 once regular season closes)", len(weekOptions))
	}

	req15, _ := http.NewRequest(http.MethodGet, "/pickem?week=15", nil)
	data15 := service.PickemData(req15)
	if data15["has_week_notice"] == true {
		t.Fatalf("week=15 after closed Week 14 unexpectedly emitted notice: %v", data15["week_notice"])
	}
	if data15["week"] != 15 {
		t.Fatalf("week=15 returned week=%v, want 15", data15["week"])
	}

	// While regular season still has open weeks but calendarWeek exceeds the last
	// published week, clamp to the last published week instead of Week 1.
	openSchedule := schedule
	openSchedule.Weeks = append([]ScheduleWeek(nil), schedule.Weeks...)
	openMatchups := append([]LeagueMatchup(nil), openSchedule.Weeks[13].Matchups...)
	openMatchups[0].Final = false
	openSchedule.Weeks[13].Matchups = openMatchups
	if err := service.store.SetSchedule(openSchedule); err != nil {
		t.Fatal(err)
	}
	// Simulate pickemWeekForSchedule yielding > 14 by testing an unclosed 10-week schedule while in week 15.
	shortSchedule, err := GenerateSchedule(ScheduleParams{
		Season:    2026,
		TeamIDs:   teamIDList(service.teams),
		StartWeek: 1,
		Weeks:     10,
		Seed:      11,
	})
	if err != nil {
		t.Fatal(err)
	}
	for wi := 0; wi < 9; wi++ {
		for mi := range shortSchedule.Weeks[wi].Matchups {
			shortSchedule.Weeks[wi].Matchups[mi].Final = true
		}
	}
	// Mark week 10 final while leaving week 1 open so scheduleHasAllFinalWeeks is false and current=1 -> calendar=15?
	// No: leave week 1 open, so currentScheduleWeek = 1. Instead test clamp directly:
	if err := service.store.SetSchedule(shortSchedule); err != nil {
		t.Fatal(err)
	}
	req11, _ := http.NewRequest(http.MethodGet, "/pickem?week=11", nil)
	data11 := service.PickemData(req11)
	if data11["week"] != 10 {
		t.Fatalf("expected fallback to currentWeek 10, got %v", data11["week"])
	}
}

func TestPickemPlayoffWeeksSeparateFromRegularSeasonAndFreezeAtFirstPlayoffKickoff(t *testing.T) {
	eastern := easternTestLocation(t)
	svc := newTestService(t, true)
	if _, _, err := svc.store.AssignMember("alice@example.com", "Alice"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.store.AssignMember("bob@example.com", "Bob"); err != nil {
		t.Fatal(err)
	}

	regKickoff := time.Date(2026, 9, 13, 13, 0, 0, 0, eastern)
	wcSatKickoff := time.Date(2027, 1, 9, 16, 30, 0, 0, eastern)
	sbKickoff := time.Date(2027, 2, 14, 18, 30, 0, 0, eastern)

	// Schedule closed through Week 14 so Pick'em spans through Week 22.
	schedule, err := GenerateSchedule(ScheduleParams{
		Season:    2026,
		TeamIDs:   teamIDList(svc.teams),
		StartWeek: 1,
		Weeks:     14,
		Seed:      7,
	})
	if err != nil {
		t.Fatal(err)
	}
	for wi := range schedule.Weeks {
		for mi := range schedule.Weeks[wi].Matchups {
			schedule.Weeks[wi].Matchups[mi].Final = true
		}
	}
	if err := svc.store.SetSchedule(schedule); err != nil {
		t.Fatal(err)
	}

	games := []GameInfo{
		{ID: "reg-1", Week: 1, GameType: "REG", Kickoff: regKickoff, Away: "BUF", Home: "MIA", AwayScore: 28, HomeScore: 14, Final: true, ScoresPresent: true, SpreadLinePresent: true, SpreadLineTenths: 35, SourceObservedAt: regKickoff.Add(-7 * 24 * time.Hour)},
		{ID: "reg-18", Week: 18, GameType: "REG", Kickoff: regKickoff.Add(17 * 7 * 24 * time.Hour), Away: "KC", Home: "DEN", AwayScore: 24, HomeScore: 10, Final: true, ScoresPresent: true, SpreadLinePresent: true, SpreadLineTenths: 35, SourceObservedAt: regKickoff},
		{ID: "wc-1", Week: 19, GameType: "WC", Kickoff: wcSatKickoff, Away: "BAL", Home: "PIT", AwayScore: 31, HomeScore: 17, Final: true, ScoresPresent: true, SpreadLinePresent: true, SpreadLineTenths: 35, SourceObservedAt: wcSatKickoff.Add(-2 * time.Hour)},
		{ID: "sb-1", Week: 22, GameType: "SB", Kickoff: sbKickoff, Away: "BUF", Home: "SF", SpreadLinePresent: true, SpreadLineTenths: 15, SourceObservedAt: sbKickoff.Add(-24 * time.Hour)},
	}
	// Separate PickemScheduleSource includes WC/SB while ScheduleSource can stay REG-only.
	svc.SetScheduleSource(func() []GameInfo { return games[:2] })
	svc.SetPickemScheduleSource(func() []GameInfo { return games })

	// Verify playoff week market lock uses Saturday WC kickoff (not preceding Thursday 8:15 PM ET).
	if got := pickemWeekMarketLock([]GameInfo{games[2]}, eastern); !got.Equal(wcSatKickoff) {
		t.Fatalf("WC market lock = %v, want first playoff kickoff %v", got, wcSatKickoff)
	}

	now := sbKickoff.Add(-2 * time.Hour)
	svc.now = func() time.Time { return now }
	if err := svc.pickemMarketTick(now); err != nil {
		t.Fatal(err)
	}

	// Alice played both Regular Season and Playoffs; Bob ONLY played Regular Season.
	if err := svc.store.SetPickem("alice@example.com", "reg-1", "BUF", regKickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := svc.store.SetPickem("alice@example.com", "reg-18", "KC", regKickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := svc.store.SetPickem("alice@example.com", "wc-1", "BAL", wcSatKickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := svc.store.SetPickem("bob@example.com", "reg-1", "BUF", regKickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := svc.store.SetPickem("bob@example.com", "reg-18", "DEN", regKickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/pickem?week=22", nil)
	req.Header.Set("X-Test-User", "alice@example.com|Alice")
	// Use TestAuth proxy if active, or look up via state/headers directly using demo fallback:
	_ = req
	// Inspect PickemData as Alice by setting X-Test-User disabled -> instead inspect via store/service helper with CurrentUser hook?
	// Check how test user authenticates in pickem_test.go or use direct viewer key check:
	state := svc.store.Snapshot()
	if got := pickemWeekLabel(22, []GameInfo{games[3]}); got != "SUPER BOWL · WK 22" {
		t.Fatalf("week 22 label = %q, want SUPER BOWL · WK 22", got)
	}
	if got := pickemWeekLabel(19, []GameInfo{games[2]}); got != "WILD CARD · WK 19" {
		t.Fatalf("week 19 label = %q, want WILD CARD · WK 19", got)
	}

	regGames := pickemRegularSeasonGames(games)
	playGames := pickemPlayoffGames(games)
	aliceReg := tallyPicks(regGames, state.PickemMarkets, state.Pickems["alice@example.com"], effectivePickemEnteredAt(state, "alice@example.com", regGames), now)
	alicePlay := tallyPicks(playGames, state.PickemMarkets, state.Pickems["alice@example.com"], effectivePlayoffPickemEnteredAt(state, "alice@example.com", playGames), now)
	bobPlay := tallyPicks(playGames, state.PickemMarkets, state.Pickems["bob@example.com"], effectivePlayoffPickemEnteredAt(state, "bob@example.com", playGames), now)

	if aliceReg.Wins != 2 || aliceReg.Losses != 0 {
		t.Fatalf("Alice regular season record = %+v, want 2-0 (playoffs must not leak into regular season)", aliceReg)
	}
	if alicePlay.Wins != 1 || alicePlay.Losses != 0 {
		t.Fatalf("Alice playoff record = %+v, want 1-0", alicePlay)
	}
	if bobPlay.Participated || bobPlay.Wins != 0 || bobPlay.Losses != 0 {
		t.Fatalf("Bob unentered playoffs record = %+v, want non-participating 0-0 (no missed-loss penalty)", bobPlay)
	}

	// Verify PickemData output separates regular vs playoff leaderboards and exposes Week 22.
	dataReq, _ := http.NewRequest(http.MethodGet, "/pickem?week=22", nil)
	data := svc.PickemData(dataReq)
	if data["week"] != 22 || data["week_label"] != "SUPER BOWL · WK 22" || data["is_playoff_week"] != true {
		t.Fatalf("PickemData week 22 fields wrong: week=%v label=%v playoff=%v", data["week"], data["week_label"], data["is_playoff_week"])
	}
	regBoard, _ := data["leaderboard"].([]PickemLeaderboardEntry)
	playBoard, _ := data["playoff_leaderboard"].([]PickemLeaderboardEntry)
	if len(regBoard) != 2 {
		t.Fatalf("regular leaderboard len = %d, want 2 (Alice + Bob)", len(regBoard))
	}
	if len(playBoard) != 1 || playBoard[0].Record != "1-0" {
		t.Fatalf("playoff leaderboard = %+v, want 1 entrant (Alice 1-0 only)", playBoard)
	}
	if regBoard[0].Record != "2-0" {
		t.Fatalf("regular leaderboard leader = %+v, want 2-0 (separate from 1-0 playoff)", regBoard[0])
	}
}

func TestPickemDataShape(t *testing.T) {
	service := newTestService(t, true) // demo mode: viewer key is "demo-guest"
	now := time.Now()
	games := pickemFixture(now)
	service.SetScheduleSource(func() []GameInfo { return games })
	// PickemData no longer reconciles inline on GET (audit item 10); the
	// market lifecycle ticker (pickemMarketTick) owns that write, so a
	// test that sets up markets synchronously must call it too.
	if err := service.pickemMarketTick(now); err != nil {
		t.Fatal(err)
	}

	if err := service.store.SetPickem("demo-guest", "g-final", "BUF", games[0].Kickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	request, _ := http.NewRequest(http.MethodGet, "/pickem", nil)
	data := service.PickemData(request)

	if data["week"] != 1 {
		t.Fatalf("week = %v, want 1", data["week"])
	}
	if data["can_pick"] != true {
		t.Error("can_pick should be true for a demo-mode viewer")
	}
	if data["games_empty"] != false {
		t.Error("games_empty should be false")
	}
	if data["picked_count"] != 1 {
		t.Fatalf("picked_count = %v, want 1", data["picked_count"])
	}

	gamesOut, ok := data["games"].([]PickemGameRow)
	if !ok || len(gamesOut) != 3 {
		t.Fatalf("games = %+v, want 3 week-1 entries", data["games"])
	}
	if gamesOut[0].ID != "g-final" || gamesOut[1].ID != "g-locked" || gamesOut[2].ID != "g-open" {
		t.Fatalf("games must sort by kickoff: %v %v %v", gamesOut[0].ID, gamesOut[1].ID, gamesOut[2].ID)
	}

	final := gamesOut[0]
	if final.Final != true || final.Winner != "BUF" {
		t.Fatalf("final game shape wrong: %+v", final)
	}
	if final.Pick != "BUF" || final.Correct != true || final.Wrong != false {
		t.Fatalf("correct pick not reflected: %+v", final)
	}
	if final.Locked != true {
		t.Error("a final game must also read as locked")
	}
	if final.Label != "BUF @ MIA" {
		t.Fatalf("label = %v, want BUF @ MIA", final.Label)
	}

	locked := gamesOut[1]
	if locked.Locked != true || locked.Final != false {
		t.Fatalf("past-kickoff, not-yet-final game must be locked and not final: %+v", locked)
	}

	open := gamesOut[2]
	if open.Locked != false {
		t.Fatalf("future game must not be locked: %+v", open)
	}
}

func TestPickemDataWrongPickFlag(t *testing.T) {
	service := newTestService(t, true)
	now := time.Now()
	games := pickemFixture(now)
	service.SetScheduleSource(func() []GameInfo { return games })
	// PickemData no longer reconciles inline on GET (audit item 10); see
	// TestPickemDataShape's identical comment.
	if err := service.pickemMarketTick(now); err != nil {
		t.Fatal(err)
	}
	if err := service.store.SetPickem("demo-guest", "g-final", "MIA", games[0].Kickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	request, _ := http.NewRequest(http.MethodGet, "/pickem", nil)
	data := service.PickemData(request)
	gamesOut, _ := data["games"].([]PickemGameRow)
	final := gamesOut[0]
	if final.Pick != "MIA" || final.Correct != false || final.Wrong != true {
		t.Fatalf("wrong pick not reflected: %+v", final)
	}
}

func TestPickemDataEmptySchedule(t *testing.T) {
	service := newTestService(t, true)
	request, _ := http.NewRequest(http.MethodGet, "/pickem", nil)
	data := service.PickemData(request)
	if data["week"] != 1 || data["games_empty"] != true {
		t.Fatalf("empty-schedule shape wrong: week=%v games_empty=%v", data["week"], data["games_empty"])
	}
	if data["leaderboard_empty"] != true {
		t.Error("leaderboard_empty should be true with no picks")
	}
}

func TestPickemDataCanPickFalseWithoutViewer(t *testing.T) {
	service := newTestService(t, false)
	now := time.Now()
	games := pickemFixture(now)
	service.SetScheduleSource(func() []GameInfo { return games })
	request, _ := http.NewRequest(http.MethodGet, "/pickem", nil)
	data := service.PickemData(request)
	if data["can_pick"] != false {
		t.Error("can_pick should be false when nobody is signed in outside demo mode")
	}
}

func TestPickemLeaderboardRanking(t *testing.T) {
	service := newTestService(t, true)
	now := time.Now()
	games := pickemFixture(now)
	service.SetScheduleSource(func() []GameInfo { return games })
	// PickemData no longer reconciles inline on GET (audit item 10); see
	// TestPickemDataShape's identical comment.
	if err := service.pickemMarketTick(now); err != nil {
		t.Fatal(err)
	}

	if _, _, err := service.store.AssignMember("a@example.com", "Alice"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.store.AssignMember("b@example.com", "Bob"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.store.AssignMember("c@example.com", "Cara"); err != nil {
		t.Fatal(err)
	}

	// Alice picks the final game correctly and also picks an open game, which
	// must not count toward her total.
	if err := service.store.SetPickem("a@example.com", "g-final", "BUF", games[0].Kickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := service.store.SetPickem("a@example.com", "g-open", "KC", now); err != nil {
		t.Fatal(err)
	}
	// Bob picks the final game wrong.
	if err := service.store.SetPickem("b@example.com", "g-final", "MIA", games[0].Kickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	// Cara has only a pick on a non-final game, so she must not rank.
	if err := service.store.SetPickem("c@example.com", "g-open", "KC", now); err != nil {
		t.Fatal(err)
	}

	request, _ := http.NewRequest(http.MethodGet, "/pickem", nil)
	data := service.PickemData(request)
	board, ok := data["leaderboard"].([]PickemLeaderboardEntry)
	if !ok || len(board) != 3 {
		t.Fatalf("leaderboard = %+v, want all 3 weekly participants", data["leaderboard"])
	}
	if data["leaderboard_empty"] != false {
		t.Error("leaderboard_empty should be false")
	}

	alice := board[0]
	teamAbbr := service.teamAbbreviation("team-1")
	if alice.Name != "Alice" || alice.Wins != 1 || alice.Losses != 1 || alice.Total != 2 || alice.Rank != "01" {
		t.Fatalf("alice entry wrong: %+v", alice)
	}
	if alice.Team != teamAbbr {
		t.Fatalf("alice team = %v, want %v", alice.Team, teamAbbr)
	}

	bob := board[1]
	if bob.Name != "Bob" || bob.Wins != 0 || bob.Losses != 2 || bob.Total != 2 || bob.Rank != "02" {
		t.Fatalf("bob entry wrong: %+v", bob)
	}

	if cara := board[2]; cara.Name != "Cara" || cara.Wins != 0 || cara.Losses != 0 || cara.Total != 0 {
		t.Fatalf("Cara's first pick must not create retroactive losses: %+v", cara)
	}
}

func TestPickemSetGuards(t *testing.T) {
	service := newTestService(t, true) // demo mode: viewer key is "demo-guest"
	now := time.Now()
	clockCalls := 0
	service.now = func() time.Time {
		clockCalls++
		return now
	}
	games := pickemFixture(now)
	service.SetScheduleSource(func() []GameInfo { return games })
	request, _ := http.NewRequest(http.MethodGet, "/pickem", nil)

	if _, err := service.PickemSet(request, "no-such-game", "BUF"); err == nil {
		t.Error("unknown game accepted")
	}
	if _, err := service.PickemSet(request, "g-open", "NYJ"); err == nil {
		t.Error("a team that is not in the game must be rejected")
	}
	if _, err := service.PickemSet(request, "g-locked", "DAL"); err == nil {
		t.Error("a game that has already kicked off must reject new picks")
	}
	if enteredAt := service.store.Snapshot().PickemEnteredAt["demo-guest"]; !enteredAt.IsZero() {
		t.Fatalf("invalid or locked mutations established entry at %v", enteredAt)
	}

	clockCalls = 0
	game, err := service.PickemSet(request, "g-open", "KC")
	if err != nil {
		t.Fatal(err)
	}
	if game.ID != "g-open" {
		t.Fatalf("returned game = %+v, want g-open", game)
	}
	if got := service.store.Snapshot().Pickems["demo-guest"]["g-open"]; got != "KC" {
		t.Fatalf("pick not stored: %q, want KC", got)
	}
	if clockCalls != 1 {
		t.Fatalf("successful PickemSet read the clock %d times, want exactly 1", clockCalls)
	}
	if enteredAt := service.store.Snapshot().PickemEnteredAt["demo-guest"]; !enteredAt.Equal(now) {
		t.Fatalf("entry time = %v, want request clock %v", enteredAt, now)
	}
}

func TestPickemSetRejectsDurableUnavailableMarketBeforeLegacyBackfill(t *testing.T) {
	service := newTestService(t, true)
	now := time.Date(2026, 9, 20, 16, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	games := []GameInfo{
		{ID: "legacy-entry", Week: 1, Kickoff: now.Add(-2 * time.Hour), Away: "LEG", Home: "ACY", SpreadLinePresent: true, SourceObservedAt: now.Add(-14 * 24 * time.Hour)},
		{ID: "void-game", Week: 1, Kickoff: now.Add(2 * time.Hour), Away: "AAA", Home: "BBB", SourceObservedAt: now},
		{ID: "no-line-game", Week: 1, Kickoff: now.Add(3 * time.Hour), Away: "CCC", Home: "DDD", SourceObservedAt: now},
		{ID: "neighbor", Week: 1, Kickoff: now.Add(4 * time.Hour), Away: "EEE", Home: "FFF", SpreadLinePresent: true, SpreadLineTenths: 25, SourceObservedAt: now.Add(-14 * 24 * time.Hour)},
	}
	service.SetScheduleSource(func() []GameInfo { return games })
	if err := service.store.SetPickem("demo-guest", "legacy-entry", "LEG", games[0].Kickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	// Model a pre-v6 owner whose valid pick exists but whose immutable entry
	// timestamp still needs the legacy backfill. Both durable unavailable
	// market shapes must be rejected before that migration can run.
	service.store.mu.Lock()
	delete(service.store.state.PickemEnteredAt, "demo-guest")
	service.store.state.PickemMarkets["void-game"] = PickemMarket{
		Week: 1, Kickoff: games[1].Kickoff, Away: "AAA", Home: "BBB", LockAt: now.Add(time.Hour),
		Void: true, VoidReason: "no eligible market line before lock",
	}
	service.store.state.PickemMarkets["no-line-game"] = PickemMarket{
		Week: 1, Kickoff: games[2].Kickoff, Away: "CCC", Home: "DDD", LockAt: now.Add(2 * time.Hour),
	}
	service.store.mu.Unlock()

	request, _ := http.NewRequest(http.MethodPost, "/pickem", nil)
	for _, test := range []struct {
		gameID string
		team   string
	}{
		{gameID: "void-game", team: "AAA"},
		{gameID: "no-line-game", team: "CCC"},
	} {
		_, err := service.PickemSet(request, test.gameID, test.team)
		if err == nil || !strings.Contains(err.Error(), "no eligible market line") {
			t.Fatalf("PickemSet(%s) error = %v, want unavailable-market rejection", test.gameID, err)
		}
	}
	state := service.store.Snapshot()
	if got := state.Pickems["demo-guest"]["void-game"]; got != "" {
		t.Fatalf("void game pick mutated to %q", got)
	}
	if got := state.Pickems["demo-guest"]["no-line-game"]; got != "" {
		t.Fatalf("no-line game pick mutated to %q", got)
	}
	if enteredAt := state.PickemEnteredAt["demo-guest"]; !enteredAt.IsZero() {
		t.Fatalf("unavailable submission ran legacy backfill at %v", enteredAt)
	}
	if got := state.Pickems["demo-guest"]["legacy-entry"]; got != "LEG" {
		t.Fatalf("legacy pick changed during unavailable submission: %q", got)
	}
}

func TestPickemSetKeepsValidNeighborPickableWhenAnotherMarketIsVoid(t *testing.T) {
	service := newTestService(t, true)
	now := time.Date(2026, 9, 20, 16, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	games := []GameInfo{
		{ID: "void-game", Week: 1, Kickoff: now.Add(2 * time.Hour), Away: "AAA", Home: "BBB", SourceObservedAt: now},
		{ID: "neighbor", Week: 1, Kickoff: now.Add(4 * time.Hour), Away: "EEE", Home: "FFF", SpreadLinePresent: true, SpreadLineTenths: 25, SourceObservedAt: now.Add(-14 * 24 * time.Hour)},
	}
	service.SetScheduleSource(func() []GameInfo { return games })
	service.store.mu.Lock()
	service.store.state.PickemMarkets["void-game"] = PickemMarket{
		Week: 1, Kickoff: games[0].Kickoff, Away: "AAA", Home: "BBB", LockAt: now.Add(time.Hour), Void: true,
	}
	service.store.mu.Unlock()

	request, _ := http.NewRequest(http.MethodPost, "/pickem", nil)
	if _, err := service.PickemSet(request, "neighbor", "EEE"); err != nil {
		t.Fatalf("valid neighboring game rejected: %v", err)
	}
	state := service.store.Snapshot()
	if got := state.Pickems["demo-guest"]["neighbor"]; got != "EEE" {
		t.Fatalf("neighbor pick = %q, want EEE", got)
	}
	if enteredAt := state.PickemEnteredAt["demo-guest"]; !enteredAt.Equal(now) {
		t.Fatalf("neighbor entry time = %v, want request time %v", enteredAt, now)
	}
}

func TestPickemDataMarksFutureUnavailableMarketWithoutClosingNeighbor(t *testing.T) {
	service := newTestService(t, true)
	now := time.Date(2026, 9, 20, 16, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	games := []GameInfo{
		{ID: "void-game", Week: 1, Kickoff: now.Add(2 * time.Hour), Away: "AAA", Home: "BBB", SourceObservedAt: now},
		{ID: "neighbor", Week: 1, Kickoff: now.Add(4 * time.Hour), Away: "EEE", Home: "FFF", SpreadLinePresent: true, SpreadLineTenths: 25, SourceObservedAt: now.Add(-14 * 24 * time.Hour)},
	}
	service.SetScheduleSource(func() []GameInfo { return games })
	// PickemData no longer reconciles inline on GET (audit item 10); see
	// TestPickemDataShape's identical comment. This reconciles "neighbor"
	// into an open, pickable market before "void-game" is forced below.
	if err := service.pickemMarketTick(now); err != nil {
		t.Fatal(err)
	}
	service.store.mu.Lock()
	service.store.state.PickemMarkets["void-game"] = PickemMarket{
		Week: 1, Kickoff: games[0].Kickoff, Away: "AAA", Home: "BBB", LockAt: now.Add(time.Hour), Void: true,
	}
	service.store.mu.Unlock()

	request, _ := http.NewRequest(http.MethodGet, "/pickem", nil)
	data := service.PickemData(request)
	rows := data["games"].([]PickemGameRow)
	byID := make(map[string]PickemGameRow, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	voidRow := byID["void-game"]
	if !voidRow.MarketUnavailable || !voidRow.Void || voidRow.Locked || voidRow.Picked {
		t.Fatalf("future void row = %+v, want unavailable/unlocked/unpicked", voidRow)
	}
	if voidRow.ResultLabel != "NO PICK · MARKET VOID" {
		t.Fatalf("future void result label = %q, want explicit no-pick state", voidRow.ResultLabel)
	}
	if data["picked_count"] != 0 || data["unpicked_count"] != 1 {
		t.Fatalf("Pick'em counters = picked:%v unpicked:%v, want void excluded and neighbor actionable", data["picked_count"], data["unpicked_count"])
	}
	neighbor := byID["neighbor"]
	if neighbor.MarketUnavailable || neighbor.Locked || neighbor.AwayLine != "EEE +2.5" || neighbor.HomeLine != "FFF -2.5" {
		t.Fatalf("valid neighbor row = %+v, want open frozen-line controls", neighbor)
	}
	summary := service.pickemHomeSummaryFromSnapshot(request, service.store.Snapshot(), now)
	if summary["game_count"] != 1 || summary["open_unpicked_count"] != 1 || summary["locked_unpicked_count"] != 0 || summary["unpicked_count"] != 1 {
		t.Fatalf("home Pick'em summary = %+v, want only the valid neighbor in actionable counts", summary)
	}
}

func TestPickemSetRequiresAuthOutsideDemoMode(t *testing.T) {
	service := newTestService(t, false)
	now := time.Now()
	games := pickemFixture(now)
	service.SetScheduleSource(func() []GameInfo { return games })
	request, _ := http.NewRequest(http.MethodGet, "/pickem", nil)

	if _, err := service.PickemSet(request, "g-open", "KC"); err == nil {
		t.Error("an unauthenticated pick outside demo mode must be rejected")
	}
}

// ---------------------------------------------------------------------
// Seatless membership (pick'em HQ task, build item 1)
// ---------------------------------------------------------------------

// TestSeatlessMemberPicksAppearsOnLeaderboardNoSeatAssigned is the task's
// named acceptance test: a seatless member (EnsureMember, never
// AssignMember) picks, appears on the leaderboard with the right name and
// no team abbreviation, and still holds no seat afterward. The pick is
// written the same way PickemSet writes it — Store.SetPickem, keyed by
// email only — since forging a signed-in, non-demo identity is not
// reachable from this test package (see TestCommissionerForceAutopick's
// doc comment); PickemData's own leaderboard and PickemSet's own guards
// are both viewer-independent, so this test still exercises the exact
// code paths build item 1 is about.
func TestSeatlessMemberPicksAppearsOnLeaderboardNoSeatAssigned(t *testing.T) {
	service := newTestService(t, true)
	now := time.Now()
	games := pickemFixture(now)
	service.SetScheduleSource(func() []GameInfo { return games })
	// PickemData no longer reconciles inline on GET (audit item 10); see
	// TestPickemDataShape's identical comment.
	if err := service.pickemMarketTick(now); err != nil {
		t.Fatal(err)
	}

	member, err := service.EnsureMember("seatless@example.com", "Sea Tless")
	if err != nil {
		t.Fatal(err)
	}
	if member.TeamID != "" {
		t.Fatalf("EnsureMember assigned a team seat: %+v", member)
	}

	if err := service.store.SetPickem("seatless@example.com", "g-final", "BUF", games[0].Kickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	request, _ := http.NewRequest(http.MethodGet, "/pickem", nil)
	data := service.PickemData(request)
	board, ok := data["leaderboard"].([]PickemLeaderboardEntry)
	if !ok || len(board) != 1 {
		t.Fatalf("leaderboard = %+v, want the seatless member's one entry", data["leaderboard"])
	}
	entry := board[0]
	if entry.Name != "Sea Tless" || entry.Wins != 1 || entry.Losses != 1 || entry.Total != 2 {
		t.Fatalf("seatless leaderboard entry wrong: %+v", entry)
	}
	if entry.Team != "" {
		t.Fatalf("a seatless member must show no team abbreviation: %+v", entry)
	}

	after, ok := service.store.MemberByEmail("seatless@example.com")
	if !ok || after.TeamID != "" {
		t.Fatalf("picking must never assign a team seat: %+v", after)
	}
}

// ---------------------------------------------------------------------
// Consensus (build item 2): hidden before lock, correct after
// ---------------------------------------------------------------------

func TestPickemConsensusHiddenBeforeLockVisibleAfter(t *testing.T) {
	service := newTestService(t, true)
	now := time.Now()
	games := pickemFixture(now)
	service.SetScheduleSource(func() []GameInfo { return games })

	// g-open has not kicked off yet: picks here must never surface a split.
	if err := service.store.SetPickem("a@example.com", "g-open", "KC", now); err != nil {
		t.Fatal(err)
	}
	if err := service.store.SetPickem("b@example.com", "g-open", "DEN", now); err != nil {
		t.Fatal(err)
	}
	// g-locked already kicked off: 2 of 3 picked DAL (away), 1 picked PHI.
	if err := service.store.SetPickem("a@example.com", "g-locked", "DAL", games[1].Kickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := service.store.SetPickem("b@example.com", "g-locked", "DAL", games[1].Kickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := service.store.SetPickem("c@example.com", "g-locked", "PHI", games[1].Kickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	request, _ := http.NewRequest(http.MethodGet, "/pickem", nil)
	data := service.PickemData(request)
	gamesOut, _ := data["games"].([]PickemGameRow)

	var open, locked *PickemGameRow
	for index := range gamesOut {
		switch gamesOut[index].ID {
		case "g-open":
			open = &gamesOut[index]
		case "g-locked":
			locked = &gamesOut[index]
		}
	}
	if open == nil || locked == nil {
		t.Fatalf("fixture games missing from output: %+v", gamesOut)
	}

	openConsensus := open.Consensus
	if openConsensus.HasPicks != false || openConsensus.Total != 0 {
		t.Fatalf("an unlocked game must never expose a pick split: %+v", openConsensus)
	}

	lockedConsensus := locked.Consensus
	if lockedConsensus.HasPicks != true {
		t.Fatalf("a locked game with picks must expose a split: %+v", lockedConsensus)
	}
	if lockedConsensus.Total != 3 {
		t.Fatalf("consensus total = %v, want 3", lockedConsensus.Total)
	}
	if lockedConsensus.AwayPct != 67 || lockedConsensus.HomePct != 33 {
		t.Fatalf("consensus split = %+v, want away 67 / home 33", lockedConsensus)
	}
}

// ---------------------------------------------------------------------
// Streak (build item 2): consecutive correct on final games, backward
// ---------------------------------------------------------------------

func TestPickemStreakMostRecentBackward(t *testing.T) {
	now := time.Now()
	games := []GameInfo{
		{ID: "g1", Week: 1, Kickoff: now.Add(-96 * time.Hour), Away: "AAA", Home: "BBB", AwayScore: 10, HomeScore: 20, Final: true, ScoresPresent: true}, // winner BBB
		{ID: "g2", Week: 1, Kickoff: now.Add(-72 * time.Hour), Away: "CCC", Home: "DDD", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true}, // winner CCC
		{ID: "g3", Week: 1, Kickoff: now.Add(-48 * time.Hour), Away: "EEE", Home: "FFF", AwayScore: 10, HomeScore: 20, Final: true, ScoresPresent: true}, // winner FFF
		{ID: "g4", Week: 1, Kickoff: now.Add(-24 * time.Hour), Away: "GGG", Home: "HHH", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true}, // winner GGG
	}
	picks := map[string]string{
		"g1": "AAA", // wrong (winner BBB) — breaks the streak here
		"g2": "CCC", // correct
		"g3": "FFF", // correct
		"g4": "GGG", // correct — most recent
	}
	if got := pickemStreak(games, frozenPickemMarkets(games), picks, games[0].Kickoff.Add(-time.Hour), now); got != 3 {
		t.Fatalf("streak = %d, want 3 (g4, g3, g2 correct; g1 breaks it)", got)
	}
}

// TestPickemStreakLabeledBreakStopsAtLossOrMissedLoss pins pickemStreak's
// loop-exit behavior after replacing the switch's own ineffective break
// (it exited only the switch, never the loop) with a labeled break on the
// enclosing loop. The streak result was already correct either way — a
// redundant check after the switch also stopped the loop — but this test
// locks in that a wrong pick (loss) and an unpicked final game (missed
// loss) both still stop the count at the first one hit, walking
// most-recent-first.
func TestPickemStreakLabeledBreakStopsAtLossOrMissedLoss(t *testing.T) {
	now := time.Now()
	lossGames := []GameInfo{
		{ID: "g1", Week: 1, Kickoff: now.Add(-48 * time.Hour), Away: "AAA", Home: "BBB", AwayScore: 10, HomeScore: 20, Final: true, ScoresPresent: true}, // winner BBB
		{ID: "g2", Week: 1, Kickoff: now.Add(-24 * time.Hour), Away: "CCC", Home: "DDD", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true}, // winner CCC
	}
	lossPicks := map[string]string{
		"g1": "AAA", // wrong — loss, breaks the streak
		"g2": "CCC", // correct, most recent
	}
	if got := pickemStreak(lossGames, frozenPickemMarkets(lossGames), lossPicks, lossGames[0].Kickoff.Add(-time.Hour), now); got != 1 {
		t.Fatalf("streak with trailing loss = %d, want 1 (g2 correct; g1 loss breaks it)", got)
	}

	missedGames := []GameInfo{
		{ID: "g1", Week: 1, Kickoff: now.Add(-48 * time.Hour), Away: "AAA", Home: "BBB", AwayScore: 10, HomeScore: 20, Final: true, ScoresPresent: true},
		{ID: "g2", Week: 1, Kickoff: now.Add(-24 * time.Hour), Away: "CCC", Home: "DDD", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true},
	}
	missedPicks := map[string]string{
		"g2": "CCC", // correct, most recent; g1 left unpicked — missed loss
	}
	if got := pickemStreak(missedGames, frozenPickemMarkets(missedGames), missedPicks, missedGames[0].Kickoff.Add(-time.Hour), now); got != 1 {
		t.Fatalf("streak with trailing missed pick = %d, want 1 (g2 correct; g1 missed-loss breaks it)", got)
	}
}

// TestPickemStreakNoFinalsYet pins the explicit edge case: with no final
// games at all, the streak is 0, not an error or a panic on empty input.
func TestPickemStreakNoFinalsYet(t *testing.T) {
	now := time.Now()
	games := []GameInfo{
		{ID: "g1", Week: 1, Kickoff: now.Add(3 * time.Hour), Away: "AAA", Home: "BBB"},
	}
	picks := map[string]string{"g1": "AAA"}
	if got := pickemStreak(games, frozenPickemMarkets(games), picks, now, now); got != 0 {
		t.Fatalf("streak with no finals yet = %d, want 0", got)
	}
	if got := pickemStreak(nil, nil, nil, time.Time{}, now); got != 0 {
		t.Fatalf("streak over an empty schedule = %d, want 0", got)
	}
}

// TestPickemStreakDeterministicOnSimultaneousKickoffs pins a real-world
// edge case a manual QA pass against a live NFL slate surfaced: several
// games sharing one exact kickoff instant (a full Sunday 1:00 PM ET slate)
// have no natural "most recent" order among themselves. The streak must
// be deterministic and must not depend on the order sort.Slice leaves
// equal keys in. The block rule gives both: a slate that holds a loss
// contributes nothing, whichever game the loss sits on.
func TestPickemStreakDeterministicOnSimultaneousKickoffs(t *testing.T) {
	kickoff := time.Now().Add(-48 * time.Hour)
	games := []GameInfo{
		{ID: "2025_18_AAA_BBB", Week: 18, Kickoff: kickoff, Away: "AAA", Home: "BBB", AwayScore: 10, HomeScore: 20, Final: true, ScoresPresent: true}, // winner BBB
		{ID: "2025_18_CCC_DDD", Week: 18, Kickoff: kickoff, Away: "CCC", Home: "DDD", AwayScore: 10, HomeScore: 20, Final: true, ScoresPresent: true}, // winner DDD
		{ID: "2025_18_EEE_FFF", Week: 18, Kickoff: kickoff, Away: "EEE", Home: "FFF", AwayScore: 10, HomeScore: 20, Final: true, ScoresPresent: true}, // winner FFF
	}
	picks := map[string]string{
		"2025_18_AAA_BBB": "BBB", // correct
		"2025_18_CCC_DDD": "DDD", // correct
		"2025_18_EEE_FFF": "EEE", // wrong — winner is FFF
	}
	// The three games form one block. The wrong pick (EEE_FFF) sits in
	// it, so the block adds nothing and the walk ends there — the same
	// answer whichever ID the loss had.
	for i := 0; i < 20; i++ {
		if got := pickemStreak(games, frozenPickemMarkets(games), picks, kickoff.Add(-time.Hour), time.Now()); got != 0 {
			t.Fatalf("streak on run %d = %d, want 0 (deterministic, not flaky)", i, got)
		}
	}
}

// TestPickemStreakSkipsUnpickedFinalGame verifies the season-entry rule: once
// entered, an unpicked gradeable kickoff is a missed loss and breaks the
// streak before the latest correct pick, leaving only that latest run counted.
func TestPickemStreakSkipsUnpickedFinalGame(t *testing.T) {
	now := time.Now()
	games := []GameInfo{
		{ID: "g1", Week: 1, Kickoff: now.Add(-48 * time.Hour), Away: "AAA", Home: "BBB", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true}, // winner AAA
		{ID: "g2", Week: 1, Kickoff: now.Add(-24 * time.Hour), Away: "CCC", Home: "DDD", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true}, // winner CCC, unpicked
		{ID: "g3", Week: 1, Kickoff: now.Add(-1 * time.Hour), Away: "EEE", Home: "FFF", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true},  // winner EEE
	}
	picks := map[string]string{"g1": "AAA", "g3": "EEE"} // g2 never picked
	if got := pickemStreak(games, frozenPickemMarkets(games), picks, games[0].Kickoff.Add(-time.Hour), now); got != 1 {
		t.Fatalf("streak after a missed game = %d, want 1 latest win after missed_loss break", got)
	}
}

// ---------------------------------------------------------------------
// Streak: games at one kickoff instant grade as one block
// ---------------------------------------------------------------------

// A full Sunday slate shares one kickoff instant, so its games have no
// order among themselves. A loss anywhere in that block ends the streak
// at the block boundary: none of the block's own wins count, whatever
// their IDs. Here the loss sits on the lowest ID (ATL_PIT), which an
// ID-descending walk reaches last — such a walk counts the two wins
// first and reports 2, a number that depends on team abbreviations.
func TestPickemStreakSlateWithLossCountsNoneOfItsWins(t *testing.T) {
	now := time.Now()
	kickoff := now.Add(-48 * time.Hour)
	games := []GameInfo{
		{ID: "2026_01_ATL_PIT", Week: 1, Kickoff: kickoff, Away: "ATL", Home: "PIT", AwayScore: 13, HomeScore: 20, Final: true, ScoresPresent: true},
		{ID: "2026_01_NO_DET", Week: 1, Kickoff: kickoff, Away: "NO", Home: "DET", AwayScore: 30, HomeScore: 31, Final: true, ScoresPresent: true},
		{ID: "2026_01_TB_CIN", Week: 1, Kickoff: kickoff, Away: "TB", Home: "CIN", AwayScore: 27, HomeScore: 33, Final: true, ScoresPresent: true},
	}
	picks := map[string]string{
		"2026_01_ATL_PIT": "ATL", // wrong — PIT covers
		"2026_01_NO_DET":  "DET", // correct
		"2026_01_TB_CIN":  "CIN", // correct
	}
	if got := pickemStreak(games, frozenPickemMarkets(games), picks, kickoff.Add(-time.Hour), now); got != 0 {
		t.Fatalf("streak = %d, want 0 (a loss inside a simultaneous slate voids that slate's wins)", got)
	}
}

// A loss-free block counts every one of its wins, and the walk continues
// into the block before it.
func TestPickemStreakLossFreeSlateCountsEveryWinAndKeepsWalking(t *testing.T) {
	now := time.Now()
	early := now.Add(-72 * time.Hour)
	slate := now.Add(-48 * time.Hour)
	late := now.Add(-24 * time.Hour)
	games := []GameInfo{
		{ID: "thu", Week: 1, Kickoff: early, Away: "AAA", Home: "BBB", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true},
		{ID: "sun-a", Week: 1, Kickoff: slate, Away: "CCC", Home: "DDD", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true},
		{ID: "sun-b", Week: 1, Kickoff: slate, Away: "EEE", Home: "FFF", AwayScore: 10, HomeScore: 20, Final: true, ScoresPresent: true},
		{ID: "sun-c", Week: 1, Kickoff: slate, Away: "GGG", Home: "HHH", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true},
		{ID: "mon", Week: 1, Kickoff: late, Away: "III", Home: "JJJ", AwayScore: 10, HomeScore: 20, Final: true, ScoresPresent: true},
	}
	picks := map[string]string{"thu": "AAA", "sun-a": "CCC", "sun-b": "FFF", "sun-c": "GGG", "mon": "JJJ"}
	if got := pickemStreak(games, frozenPickemMarkets(games), picks, early.Add(-time.Hour), now); got != 5 {
		t.Fatalf("streak = %d, want 5 (mon, the whole loss-free slate, then thu)", got)
	}
}

// A block that holds a loss ends the walk. The streak is the wins after
// that block only: never the block's own wins, never anything before it.
func TestPickemStreakSlateLossEndsWalkAtSlateBoundary(t *testing.T) {
	now := time.Now()
	early := now.Add(-72 * time.Hour)
	slate := now.Add(-48 * time.Hour)
	late := now.Add(-24 * time.Hour)
	games := []GameInfo{
		{ID: "thu", Week: 1, Kickoff: early, Away: "AAA", Home: "BBB", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true},
		{ID: "sun-a", Week: 1, Kickoff: slate, Away: "CCC", Home: "DDD", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true}, // lowest ID: walked last by ID order
		{ID: "sun-b", Week: 1, Kickoff: slate, Away: "EEE", Home: "FFF", AwayScore: 10, HomeScore: 20, Final: true, ScoresPresent: true},
		{ID: "sun-c", Week: 1, Kickoff: slate, Away: "GGG", Home: "HHH", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true},
		{ID: "mon", Week: 1, Kickoff: late, Away: "III", Home: "JJJ", AwayScore: 10, HomeScore: 20, Final: true, ScoresPresent: true},
	}
	picks := map[string]string{
		"thu":   "AAA", // correct
		"sun-a": "DDD", // wrong — CCC covers
		"sun-b": "FFF", // correct
		"sun-c": "GGG", // correct
		"mon":   "JJJ", // correct
	}
	if got := pickemStreak(games, frozenPickemMarkets(games), picks, early.Add(-time.Hour), now); got != 1 {
		t.Fatalf("streak = %d, want 1 (mon only; the slate holds a loss, and thu sits behind it)", got)
	}
}

// A void inside a block is neutral: it neither counts nor ends the walk.
func TestPickemStreakVoidInsideSlateIsNeutral(t *testing.T) {
	now := time.Now()
	slate := now.Add(-48 * time.Hour)
	games := []GameInfo{
		{ID: "sun-a", Week: 1, Kickoff: slate, Away: "AAA", Home: "BBB", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true},
		{ID: "sun-b", Week: 1, Kickoff: slate, Away: "CCC", Home: "DDD", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true},
		{ID: "sun-c", Week: 1, Kickoff: slate, Away: "EEE", Home: "FFF", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true},
	}
	markets := frozenPickemMarkets(games)
	void := markets["sun-b"]
	void.Void, void.Frozen, void.LinePresent = true, false, false
	markets["sun-b"] = void
	picks := map[string]string{"sun-a": "AAA", "sun-b": "DDD", "sun-c": "EEE"}
	if got := pickemStreak(games, markets, picks, slate.Add(-time.Hour), now); got != 2 {
		t.Fatalf("streak = %d, want 2 (two wins around a void)", got)
	}
}

// A game still in progress inside a block does not hold back the block's
// graded wins: the streak reads what is known now, and a later loss in
// the same block resets it when that result lands.
func TestPickemStreakPendingInsideSlateDoesNotHoldGradedWins(t *testing.T) {
	now := time.Now()
	slate := now.Add(-2 * time.Hour)
	games := []GameInfo{
		{ID: "sun-a", Week: 1, Kickoff: slate, Away: "AAA", Home: "BBB", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true},
		{ID: "sun-b", Week: 1, Kickoff: slate, Away: "CCC", Home: "DDD"}, // picked, no result yet
		{ID: "sun-c", Week: 1, Kickoff: slate, Away: "EEE", Home: "FFF", AwayScore: 20, HomeScore: 10, Final: true, ScoresPresent: true},
	}
	picks := map[string]string{"sun-a": "AAA", "sun-b": "CCC", "sun-c": "EEE"}
	if got := pickemStreak(games, frozenPickemMarkets(games), picks, slate.Add(-time.Hour), now); got != 2 {
		t.Fatalf("streak = %d, want 2 (two graded wins; the pending game is neutral for now)", got)
	}
}

// ---------------------------------------------------------------------
// Weekly leaderboard and shared-rank ties (build item 2)
// ---------------------------------------------------------------------

func TestPickemWeeklyLeaderboardScopedToViewedWeek(t *testing.T) {
	service := newTestService(t, true)
	now := time.Now()
	games := pickemFixture(now)
	service.SetScheduleSource(func() []GameInfo { return games })

	if _, _, err := service.store.AssignMember("a@example.com", "Alice"); err != nil {
		t.Fatal(err)
	}
	if err := service.store.SetPickem("a@example.com", "g-final", "BUF", games[0].Kickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	week2, _ := http.NewRequest(http.MethodGet, "/pickem?week=2", nil)
	data2 := service.PickemData(week2)
	if data2["week"] != 2 {
		t.Fatalf("week = %v, want 2 (from the query param)", data2["week"])
	}
	weekBoard2, _ := data2["week_leaderboard"].([]PickemLeaderboardEntry)
	if len(weekBoard2) != 1 || weekBoard2[0].Name != "Alice" {
		t.Fatalf("week-2 leaderboard must retain an established season entrant: %+v", weekBoard2)
	}
	if weekBoard2[0].Losses != 0 || weekBoard2[0].Total != 0 {
		t.Fatalf("future week must not manufacture losses before kickoff: %+v", weekBoard2[0])
	}
	if data2["week_leaderboard_empty"] != false {
		t.Error("week_leaderboard_empty should be false for an established entrant")
	}

	week1, _ := http.NewRequest(http.MethodGet, "/pickem?week=1", nil)
	data1 := service.PickemData(week1)
	weekBoard1, _ := data1["week_leaderboard"].([]PickemLeaderboardEntry)
	if len(weekBoard1) != 1 || weekBoard1[0].Name != "Alice" {
		t.Fatalf("week-1 leaderboard = %+v, want Alice's one entry", weekBoard1)
	}
	// The season leaderboard must still carry Alice regardless of the
	// viewed week — it is never scoped to it.
	seasonBoard, _ := data2["leaderboard"].([]PickemLeaderboardEntry)
	if len(seasonBoard) != 1 {
		t.Fatalf("season leaderboard while viewing week 2 = %+v, want Alice's entry still present", seasonBoard)
	}
}

func TestPickemLeaderboardSharedRankOnTie(t *testing.T) {
	service := newTestService(t, true)
	now := time.Now()
	games := pickemFixture(now)
	service.SetScheduleSource(func() []GameInfo { return games })
	// PickemData no longer reconciles inline on GET (audit item 10); see
	// TestPickemDataShape's identical comment.
	if err := service.pickemMarketTick(now); err != nil {
		t.Fatal(err)
	}

	if _, _, err := service.store.AssignMember("a@example.com", "Alice"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.store.AssignMember("b@example.com", "Bob"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.store.AssignMember("c@example.com", "Cara"); err != nil {
		t.Fatal(err)
	}

	if err := service.store.SetPickem("a@example.com", "g-final", "BUF", games[0].Kickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := service.store.SetPickem("b@example.com", "g-final", "BUF", games[0].Kickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := service.store.SetPickem("c@example.com", "g-final", "MIA", games[0].Kickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	request, _ := http.NewRequest(http.MethodGet, "/pickem", nil)
	data := service.PickemData(request)
	board, _ := data["leaderboard"].([]PickemLeaderboardEntry)
	if len(board) != 3 {
		t.Fatalf("leaderboard = %+v, want 3 entries", board)
	}
	if board[0].Name != "Alice" || board[0].Rank != "01" {
		t.Fatalf("board[0] = %+v, want Alice at rank 01", board[0])
	}
	if board[1].Name != "Bob" || board[1].Rank != "01" {
		t.Fatalf("board[1] = %+v, want Bob sharing rank 01", board[1])
	}
	if board[2].Name != "Cara" || board[2].Rank != "03" {
		t.Fatalf("board[2] = %+v, want Cara at rank 03 (competition ranking skips 02)", board[2])
	}
}

// ---------------------------------------------------------------------
// Week navigation and honest empty states (build item 2)
// ---------------------------------------------------------------------

func TestPickemDataWeekNavigationAcrossSchedule(t *testing.T) {
	service := newTestService(t, true)
	now := time.Now()
	games := pickemFixture(now)
	service.SetScheduleSource(func() []GameInfo { return games })

	request, _ := http.NewRequest(http.MethodGet, "/pickem?week=2", nil)
	data := service.PickemData(request)
	if data["week"] != 2 || data["current_week"] != 1 || data["is_current_week"] != false {
		t.Fatalf("week nav shape wrong: week=%v current_week=%v is_current_week=%v",
			data["week"], data["current_week"], data["is_current_week"])
	}
	gamesOut, _ := data["games"].([]PickemGameRow)
	if len(gamesOut) != 1 || gamesOut[0].ID != "g-nextweek" {
		t.Fatalf("week-2 games = %+v, want just g-nextweek", gamesOut)
	}
	if data["has_next_week"] != false {
		t.Error("has_next_week should be false at the schedule's last week")
	}
	if data["has_prev_week"] != true {
		t.Error("has_prev_week should be true")
	}
}

func TestPickemDataEmptyScheduleRecordAndWeekLeaderboardHonestState(t *testing.T) {
	service := newTestService(t, true)
	request, _ := http.NewRequest(http.MethodGet, "/pickem", nil)
	data := service.PickemData(request)

	record, ok := data["record"].(map[string]any)
	if !ok {
		t.Fatalf("record missing from an empty-schedule response: %+v", data)
	}
	if record["has_record"] != false || record["has_streak"] != false || record["season_total"] != 0 {
		t.Fatalf("empty-schedule record must be honestly empty: %+v", record)
	}
	if data["week_leaderboard_empty"] != true {
		t.Error("week_leaderboard_empty should be true with no games")
	}
	if got := len(data["week_options"].([]map[string]any)); got != 0 {
		t.Errorf("week_options with no schedule = %d entries, want 0", got)
	}
}

func TestGradePickemAgainstFrozenSpread(t *testing.T) {
	now := time.Date(2026, 9, 14, 12, 0, 0, 0, time.UTC)
	base := GameInfo{ID: "ats", Week: 1, Kickoff: now.Add(-time.Hour), Away: "BUF", Home: "MIA", AwayScore: 21, HomeScore: 24, Final: true, ScoresPresent: true}
	tests := []struct {
		name      string
		line      int
		pick      string
		want      PickemOutcome
		wantLabel string
	}{
		{name: "home favorite covers", line: 25, pick: "MIA", want: pickemWin},
		{name: "home favorite fails", line: 35, pick: "BUF", want: pickemWin},
		{name: "away favorite home covers", line: -25, pick: "MIA", want: pickemWin},
		{name: "pick em home wins", line: 0, pick: "MIA", want: pickemWin},
		{name: "home push winning side", line: 30, pick: "MIA", want: pickemWin, wantLabel: "WIN · MIA WON ON PUSH"},
		{name: "home push losing side", line: 30, pick: "BUF", want: pickemLoss, wantLabel: "LOSS · MIA WON ON PUSH"},
		{name: "wrong side", line: 25, pick: "BUF", want: pickemLoss},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			market := PickemMarket{Frozen: true, LinePresent: true, LineTenths: tt.line}
			grade := gradePickemAt(base, market, tt.pick, base.Kickoff.Add(-time.Hour), now)
			if grade.Outcome != tt.want {
				t.Fatalf("outcome = %s, want %s", grade.Outcome, tt.want)
			}
			if tt.wantLabel != "" {
				if got := pickemResultLabel(grade, true, false, true); got != tt.wantLabel {
					t.Errorf("result label = %q, want %q", got, tt.wantLabel)
				}
			}
		})
	}
	withoutScores := base
	withoutScores.ScoresPresent = false
	if got := gradePickemAt(withoutScores, PickemMarket{Frozen: true, LinePresent: true}, "MIA", base.Kickoff.Add(-time.Hour), now).Outcome; got != pickemPending {
		t.Fatalf("result without scores = %s, want pending", got)
	}
}

func TestLegacyPickemPushUsesGameWinnerAcrossProjections(t *testing.T) {
	for _, tc := range []struct {
		name      string
		line      int
		awayScore int
		homeScore int
		winner    string
		loser     string
	}{
		{name: "home favorite wins by three", line: 30, awayScore: 24, homeScore: 27, winner: "DET", loser: "GB"},
		{name: "away favorite wins by three", line: -30, awayScore: 27, homeScore: 24, winner: "GB", loser: "DET"},
	} {
		for _, source := range []string{"schedule", "live final"} {
			t.Run(tc.name+"/"+source, func(t *testing.T) {
				service := newTestService(t, true)
				now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
				service.now = func() time.Time { return now }
				game := GameInfo{
					ID: "gb-det-push", Week: 8, Kickoff: now.Add(-24 * time.Hour), Away: "GB", Home: "DET",
					AwayScore: tc.awayScore, HomeScore: tc.homeScore, Final: true, ScoresPresent: true,
					SpreadLineTenths: tc.line, SpreadLinePresent: true, SourceObservedAt: now.Add(-14 * 24 * time.Hour),
				}
				if source == "live final" {
					final := game
					final.SpreadLinePresent, final.SpreadLineTenths = false, 0
					service.SetPickemFinalSource(func() []GameInfo { return []GameInfo{final} })
					game.Final, game.ScoresPresent = false, false
					game.AwayScore, game.HomeScore = 0, 0
				}
				service.SetScheduleSource(func() []GameInfo { return []GameInfo{game} })
				// This market froze before new lines started using half-points.
				service.store.mu.Lock()
				service.store.state.PickemMarkets[game.ID] = PickemMarket{
					LineTenths: tc.line, LinePresent: true, Frozen: true, LockAt: game.Kickoff,
				}
				err := service.store.persistLocked(colPickemMarkets)
				service.store.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
				if err := service.pickemMarketTick(now); err != nil {
					t.Fatal(err)
				}
				for owner, pick := range map[string]string{"demo-guest": tc.winner, "loser@example.com": tc.loser} {
					if err := service.store.SetPickem(owner, game.ID, pick, game.Kickoff.Add(-time.Hour)); err != nil {
						t.Fatal(err)
					}
				}
				before := service.store.Snapshot()
				request := httptest.NewRequest(http.MethodGet, "/pickem?week=8", nil)
				data := service.PickemDataReadOnly(request)
				rows := data["games"].([]PickemGameRow)
				if len(rows) != 1 {
					t.Fatalf("game rows = %+v, want the GB-DET fixture", rows)
				}
				row := rows[0]
				if !row.Final || !row.Correct || row.Wrong || row.Winner != tc.winner || row.Outcome != string(pickemWin) {
					t.Fatalf("push game row = %+v, want a win for %s", row, tc.winner)
				}
				if want := "WIN · " + tc.winner + " WON ON PUSH"; row.ResultLabel != want {
					t.Errorf("push result label = %q, want %q", row.ResultLabel, want)
				}
				if len(row.LeaguePicks) != 2 {
					t.Fatalf("push ledger = %+v, want both entrants", row.LeaguePicks)
				}
				for _, entry := range row.LeaguePicks {
					won := entry.PickLabel == tc.winner
					wantOutcome := string(pickemLoss)
					if won {
						wantOutcome = string(pickemWin)
					}
					if entry.Correct != won || entry.Wrong == won || entry.Outcome != wantOutcome {
						t.Errorf("push ledger entry = %+v, want %s", entry, wantOutcome)
					}
				}
				record := data["record"].(map[string]any)
				for key, want := range map[string]int{"week_wins": 1, "week_losses": 0, "season_wins": 1, "season_losses": 0, "streak": 1} {
					if record[key] != want {
						t.Errorf("record[%s] = %v, want %d", key, record[key], want)
					}
				}
				for _, key := range []string{"leaderboard", "week_leaderboard"} {
					board := data[key].([]PickemLeaderboardEntry)
					if len(board) != 2 || board[0].Name != "demo-guest" || board[0].Wins != 1 || board[0].Losses != 0 || board[1].Wins != 0 || board[1].Losses != 1 {
						t.Errorf("%s = %+v, want winner 1-0 and loser 0-1", key, board)
					}
				}
				home := service.pickemHomeSummary(request, now)
				if home["season_wins"] != 1 || home["season_losses"] != 0 || home["streak"] != 1 {
					t.Errorf("home summary = %+v, want a 1-0 record and one-game streak", home)
				}
				if after := service.store.Snapshot(); !reflect.DeepEqual(before, after) {
					t.Error("regrading the saved push changed persisted state")
				}
				t.Logf("GB %d, DET %d at frozen home line %+.1f: %s pick=%s; weekly %v-%v, season %v-%v, streak %v",
					tc.awayScore, tc.homeScore, float64(tc.line)/10, row.Pick, row.Outcome,
					record["week_wins"], record["week_losses"], record["season_wins"], record["season_losses"], record["streak"])
			})
		}
	}
}

func TestPickemFirstThursdaySubmissionForMondayMakesSundayAnObligation(t *testing.T) {
	service := newTestService(t, true)
	enteredAt := time.Date(2026, 9, 17, 16, 0, 0, 0, time.UTC) // Thursday
	now := enteredAt
	service.now = func() time.Time { return now }
	games := []GameInfo{
		{ID: "before-entry", Week: 1, Kickoff: enteredAt.Add(-24 * time.Hour), Away: "A", Home: "B", SpreadLinePresent: true, SourceObservedAt: enteredAt.Add(-48 * time.Hour)},
		{ID: "sunday", Week: 2, Kickoff: time.Date(2026, 9, 20, 17, 0, 0, 0, time.UTC), Away: "C", Home: "D", SpreadLinePresent: true, SourceObservedAt: enteredAt.Add(-48 * time.Hour)},
		{ID: "monday", Week: 2, Kickoff: time.Date(2026, 9, 22, 0, 15, 0, 0, time.UTC), Away: "E", Home: "F", SpreadLinePresent: true, SourceObservedAt: enteredAt.Add(-48 * time.Hour)},
	}
	service.SetScheduleSource(func() []GameInfo { return games })
	request, _ := http.NewRequest(http.MethodGet, "/pickem?week=2", nil)

	if _, err := service.PickemSet(request, "monday", "E"); err != nil {
		t.Fatalf("Thursday pick for Monday: %v", err)
	}
	if got := service.store.Snapshot().PickemEnteredAt["demo-guest"]; !got.Equal(enteredAt) {
		t.Fatalf("persisted entry = %v, want first submission %v", got, enteredAt)
	}

	now = games[1].Kickoff.Add(time.Hour)
	// PickemData no longer reconciles inline on GET (audit item 10); see
	// TestPickemDataShape's identical comment. now just advanced past
	// "sunday"'s kickoff, so this reconcile is what actually turns its
	// market into the missed_loss the assertions below expect.
	if err := service.pickemMarketTick(now); err != nil {
		t.Fatal(err)
	}
	data := service.PickemData(request)
	rows := data["games"].([]PickemGameRow)
	byID := make(map[string]PickemGameRow, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	if byID["sunday"].Outcome != string(pickemMissedLoss) {
		t.Fatalf("unpicked Sunday outcome = %s, want missed_loss", byID["sunday"].Outcome)
	}
	if byID["monday"].Outcome != string(pickemPending) || byID["monday"].Pick != "E" || byID["monday"].Locked {
		t.Fatalf("later Monday pick must remain open and pending: %+v", byID["monday"])
	}
	record := data["record"].(map[string]any)
	if record["week_losses"] != 1 || record["season_losses"] != 1 || record["season_total"] != 1 {
		t.Fatalf("record after Sunday kickoff = %+v, want one missed loss", record)
	}
}

func TestPickemDataKeepsLegacyScoringTruthWhenEntryBackfillCannotPersist(t *testing.T) {
	service := newTestService(t, true)
	now := time.Date(2026, 9, 20, 20, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	games := []GameInfo{
		{ID: "legacy-entry", Week: 2, Kickoff: now.Add(-2 * time.Hour), Away: "A", Home: "B", AwayScore: 24, HomeScore: 17, Final: true, ScoresPresent: true, SpreadLinePresent: true, SourceObservedAt: now.Add(-14 * 24 * time.Hour)},
		{ID: "legacy-missed", Week: 2, Kickoff: now.Add(-time.Hour), Away: "C", Home: "D", SpreadLinePresent: true, SourceObservedAt: now.Add(-14 * 24 * time.Hour)},
	}
	service.SetScheduleSource(func() []GameInfo { return games })
	if err := service.store.ReconcilePickemMarkets(now, games, nil); err != nil {
		t.Fatal(err)
	}
	if err := service.store.SetPickem("demo-guest", "legacy-entry", "A", games[0].Kickoff); err != nil {
		t.Fatal(err)
	}

	// Reproduce an imported pre-v6 owner: picks exist, the timestamp does not.
	service.store.mu.Lock()
	delete(service.store.state.PickemEnteredAt, "demo-guest")
	service.store.mu.Unlock()
	failThisStorePersist(service.store)

	request, _ := http.NewRequest(http.MethodGet, "/pickem?week=2", nil)
	data := service.PickemData(request)
	if got := service.store.Snapshot().PickemEnteredAt["demo-guest"]; !got.IsZero() {
		t.Fatalf("failed backfill unexpectedly remained in memory at %v", got)
	}
	record := data["record"].(map[string]any)
	if record["season_wins"] != 1 || record["season_losses"] != 1 || record["season_total"] != 2 || record["streak"] != 0 {
		t.Fatalf("legacy fallback record = %+v, want one win, one missed loss, streak zero", record)
	}
	weekBoard := data["week_leaderboard"].([]PickemLeaderboardEntry)
	if len(weekBoard) != 1 || weekBoard[0].Wins != 1 || weekBoard[0].Losses != 1 {
		t.Fatalf("legacy fallback weekly leaderboard = %+v", weekBoard)
	}
}

func TestPickemSeasonEntryPenalizesEveryLaterStartedGameAndPreservesFuture(t *testing.T) {
	now := time.Date(2026, 9, 20, 18, 0, 0, 0, time.UTC)
	enteredAt := now.Add(-3 * time.Hour)
	games := []GameInfo{
		{ID: "prior-week", Week: 1, Kickoff: now.Add(-72 * time.Hour), Away: "A", Home: "B", Final: true, ScoresPresent: true},
		{ID: "same-week-before-entry", Week: 2, Kickoff: now.Add(-4 * time.Hour), Away: "C", Home: "D", Final: true, ScoresPresent: true},
		{ID: "entry", Week: 2, Kickoff: enteredAt, Away: "E", Home: "F"},
		{ID: "later-week-picked", Week: 3, Kickoff: now.Add(-2 * time.Hour), Away: "G", Home: "H", HomeScore: 24, AwayScore: 17, Final: true, ScoresPresent: true},
		{ID: "later-week-missed", Week: 3, Kickoff: now.Add(-time.Hour), Away: "I", Home: "J", Final: true, ScoresPresent: true},
		{ID: "later-week-void", Week: 3, Kickoff: now.Add(-30 * time.Minute), Away: "K", Home: "L", Final: true, ScoresPresent: true},
		{ID: "future", Week: 4, Kickoff: now.Add(2 * time.Hour), Away: "M", Home: "N"},
	}
	markets := frozenPickemMarkets(games)
	voidMarket := markets["later-week-void"]
	voidMarket.Frozen = false
	voidMarket.LinePresent = false
	voidMarket.Void = true
	markets["later-week-void"] = voidMarket
	picks := map[string]string{
		"entry":             "E",
		"later-week-picked": "H",
	}

	record := tallyPicks(games, markets, picks, enteredAt, now)
	if record.Wins != 1 || record.Losses != 1 || !record.Participated {
		t.Fatalf("season record = %+v, want one later win and one missed loss", record)
	}

	if got := gradePickemAt(games[0], markets[games[0].ID], "", enteredAt, now).Outcome; got != pickemPending {
		t.Fatalf("pre-entry week outcome = %s, want pending/no retroactive loss", got)
	}
	if got := gradePickemAt(games[1], markets[games[1].ID], "", enteredAt, now).Outcome; got != pickemPending {
		t.Fatalf("pre-entry same-week outcome = %s, want pending/no retroactive loss", got)
	}
	if got := gradePickemAt(games[4], markets[games[4].ID], "", enteredAt, now).Outcome; got != pickemMissedLoss {
		t.Fatalf("later skipped game outcome = %s, want missed_loss", got)
	}
	if got := gradePickemAt(games[5], markets[games[5].ID], "", enteredAt, now).Outcome; got != pickemVoid {
		t.Fatalf("void later game outcome = %s, want void", got)
	}
	if got := gradePickemAt(games[6], markets[games[6].ID], "", enteredAt, now).Outcome; got != pickemPending {
		t.Fatalf("future game outcome = %s, want pending/pickable", got)
	}
	if got := gradePickemAt(GameInfo{ID: "equal", Kickoff: enteredAt, Away: "O", Home: "P"}, PickemMarket{Frozen: true, LinePresent: true}, "", enteredAt, now).Outcome; got != pickemMissedLoss {
		t.Fatalf("kickoff exactly at entry = %s, want deterministic missed_loss", got)
	}
	nonParticipant := tallyPicks(games, markets, nil, time.Time{}, now)
	if nonParticipant.Participated || nonParticipant.Losses != 0 {
		t.Fatalf("never-participant record = %+v, want no artificial losses", nonParticipant)
	}
}

func TestPickemWeeklyLeaderboardKeepsEntrantForSkippedLaterWeek(t *testing.T) {
	service := newTestService(t, true)
	now := time.Date(2026, 9, 20, 18, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	games := []GameInfo{
		{ID: "entry", Week: 1, Kickoff: now.Add(-3 * time.Hour), Away: "A", Home: "B", SpreadLinePresent: true, SourceObservedAt: now.Add(-14 * 24 * time.Hour)},
		{ID: "week2-a", Week: 2, Kickoff: now.Add(-2 * time.Hour), Away: "C", Home: "D", SpreadLinePresent: true, SourceObservedAt: now.Add(-14 * 24 * time.Hour)},
		{ID: "week2-b", Week: 2, Kickoff: now.Add(-time.Hour), Away: "E", Home: "F", SpreadLinePresent: true, SourceObservedAt: now.Add(-14 * 24 * time.Hour)},
	}
	service.SetScheduleSource(func() []GameInfo { return games })
	// PickemData no longer reconciles inline on GET (audit item 10); see
	// TestPickemDataShape's identical comment.
	if err := service.pickemMarketTick(now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.store.AssignMember("entrant@example.com", "Entrant"); err != nil {
		t.Fatal(err)
	}
	if err := service.store.SetPickem("entrant@example.com", "entry", "A", games[0].Kickoff.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	request, _ := http.NewRequest(http.MethodGet, "/pickem?week=2", nil)
	data := service.PickemData(request)
	board, ok := data["week_leaderboard"].([]PickemLeaderboardEntry)
	if !ok || len(board) != 1 {
		t.Fatalf("week leaderboard = %+v, want established entrant", data["week_leaderboard"])
	}
	if board[0].Name != "Entrant" || board[0].Wins != 0 || board[0].Losses != 2 || board[0].Total != 2 {
		t.Fatalf("skipped week leaderboard entry = %+v, want two missed losses", board[0])
	}
}

func TestPickemSetAndDataUseInjectedPerGameClock(t *testing.T) {
	svc := newTestService(t, true)
	kickoff := time.Date(2026, 9, 20, 20, 0, 0, 0, time.UTC)
	now := kickoff.Add(-time.Second)
	svc.now = func() time.Time { return now }
	preLockObservation := kickoff.Add(-14 * 24 * time.Hour)
	games := []GameInfo{{ID: "early", Week: 2, Kickoff: kickoff, Away: "AAA", Home: "BBB", SpreadLinePresent: true, SourceObservedAt: preLockObservation}, {ID: "late", Week: 2, Kickoff: kickoff.Add(time.Hour), Away: "CCC", Home: "DDD", SpreadLinePresent: true, SourceObservedAt: preLockObservation}}
	svc.SetScheduleSource(func() []GameInfo { return games })
	req, _ := http.NewRequest(http.MethodGet, "/pickem", nil)
	if _, err := svc.PickemSet(req, "early", "AAA"); err != nil {
		t.Fatalf("pick one second before kickoff: %v", err)
	}
	now = kickoff
	if _, err := svc.PickemSet(req, "early", "BBB"); err == nil {
		t.Fatal("pick at exact kickoff was accepted")
	}
	if _, err := svc.PickemSet(req, "late", "CCC"); err != nil {
		t.Fatalf("later game should remain pickable: %v", err)
	}
	data := svc.PickemData(req)
	rows := data["games"].([]PickemGameRow)
	if !rows[0].Locked || rows[1].Locked {
		t.Fatalf("per-game locks = early:%v late:%v", rows[0].Locked, rows[1].Locked)
	}
}

func TestPickemStreakPushUsesGameWinnerAndMissBreaksWhileVoidIsNeutral(t *testing.T) {
	now := time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC)
	games := []GameInfo{
		{ID: "win-old", Week: 1, Kickoff: now.Add(-4 * time.Hour), Away: "A", Home: "B", AwayScore: 10, HomeScore: 20, Final: true, ScoresPresent: true},
		{ID: "miss", Week: 1, Kickoff: now.Add(-3 * time.Hour), Away: "C", Home: "D"},
		{ID: "push", Week: 1, Kickoff: now.Add(-2 * time.Hour), Away: "E", Home: "F", AwayScore: 17, HomeScore: 20, Final: true, ScoresPresent: true},
		{ID: "win-new", Week: 1, Kickoff: now.Add(-time.Hour), Away: "G", Home: "H", AwayScore: 10, HomeScore: 20, Final: true, ScoresPresent: true},
	}
	markets := frozenPickemMarkets(games)
	push := markets["push"]
	push.LineTenths = 30
	markets["push"] = push
	picks := map[string]string{"win-old": "B", "push": "E", "win-new": "H"}
	if got := pickemStreak(games, markets, picks, games[0].Kickoff.Add(-time.Hour), now); got != 1 {
		t.Fatalf("streak = %d, want latest win then losing push pick to break the streak", got)
	}
	picks["push"] = "F"
	if got := pickemStreak(games, markets, picks, games[0].Kickoff.Add(-time.Hour), now); got != 2 {
		t.Fatalf("streak = %d, want latest win and winning push pick before the missed loss", got)
	}
	void := markets["miss"]
	void.Void, void.Frozen, void.LinePresent = true, false, false
	markets["miss"] = void
	if got := pickemStreak(games, markets, picks, games[0].Kickoff.Add(-time.Hour), now); got != 3 {
		t.Fatalf("streak with void miss = %d, want the winning push pick to continue the streak", got)
	}
}

// TestPickemGamePickLedgerRecordsEveryObligation is the permanent-record
// rule at the source: a locked game's ledger names every entrant who owed
// that game a pick, the ones who made one and the one who did not, and
// leaves out anyone whose season entry started after that game kicked off.
// It grades from the same gradePickemAt authority the leaderboard uses, so
// the record and the standings can never disagree.
func TestPickemGamePickLedgerRecordsEveryObligation(t *testing.T) {
	service := newTestService(t, true)
	now := time.Now()
	games := pickemFixture(now)
	final := games[0] // g-final: BUF 24, MIA 17, a pick'em line of zero.

	state := PersistedState{
		Members: map[string]Member{
			"hit@example.com":  {Email: "hit@example.com", Name: "Hit Taker", TeamID: "team-1"},
			"miss@example.com": {Email: "miss@example.com", Name: "Miss Taker", TeamID: "team-2"},
			"late@example.com": {Email: "late@example.com", Name: "Late Arrival", TeamID: "team-3"},
			"none@example.com": {Email: "none@example.com", Name: "No Show", TeamID: "team-4"},
		},
		Pickems: map[string]map[string]string{
			"hit@example.com":  {"g-final": "BUF"},
			"miss@example.com": {"g-final": "MIA"},
			"late@example.com": {"g-open": "KC"},
			"none@example.com": {"g-open": "DEN"},
		},
		PickemEnteredAt: map[string]time.Time{
			"hit@example.com":  now.Add(-96 * time.Hour),
			"miss@example.com": now.Add(-96 * time.Hour),
			// Entered after g-final kicked off, so g-final was never this
			// entrant's obligation and must not appear against them.
			"late@example.com": now.Add(-time.Hour),
			// Entered before g-final but never picked it: a missed loss,
			// and the record must show the miss rather than hide it.
			"none@example.com": now.Add(-96 * time.Hour),
		},
		PickemMarkets: frozenPickemMarkets(games),
	}

	ledger := service.pickemGamePickLedger(state, final, state.PickemMarkets["g-final"], games, "hit@example.com", now)

	got := make(map[string]PickemGamePickView, len(ledger))
	for _, entry := range ledger {
		got[entry.Name] = entry
	}
	if len(ledger) != 3 {
		t.Fatalf("ledger listed %d entrants, want 3 (the late entrant owed this game nothing): %+v", len(ledger), ledger)
	}
	if _, listed := got["Late Arrival"]; listed {
		t.Fatal("an entrant who entered after kickoff must not appear on that game's record")
	}

	hit := got["Hit Taker"]
	if !hit.Correct || hit.StateLabel != "WIN" || hit.PickLabel != "BUF" || !hit.HasPick {
		t.Fatalf("covering pick recorded as %+v, want a WIN on the away side", hit)
	}
	if !hit.IsViewer {
		t.Fatal("the viewer's own line must be marked so the record can highlight it")
	}

	miss := got["Miss Taker"]
	if !miss.Wrong || miss.StateLabel != "LOSS" || miss.PickLabel != "MIA" || !miss.HasPick {
		t.Fatalf("losing pick recorded as %+v, want a LOSS on the home side", miss)
	}
	if miss.IsViewer {
		t.Fatal("another entrant's line must not be marked as the viewer's")
	}

	none := got["No Show"]
	if !none.Wrong || none.StateLabel != "MISSED LOSS" || none.PickLabel != "NO PICK" || none.HasPick {
		t.Fatalf("missed obligation recorded as %+v, want an explicit NO PICK missed loss", none)
	}

	// Ordering is by name so two renders of the same settled week produce
	// the same record, not a map-iteration shuffle.
	for index := 1; index < len(ledger); index++ {
		if ledger[index-1].Name > ledger[index].Name {
			t.Fatalf("ledger must be stably ordered by name, got %+v", ledger)
		}
	}
}

// TestPickemDataOpensTheRecordOnlyAfterKickoff pins the no-leak boundary:
// PickemData is the single place that decides a ledger may exist at all,
// and it must not build one for a game that has not kicked off.
func TestPickemDataOpensTheRecordOnlyAfterKickoff(t *testing.T) {
	service := newTestService(t, true)
	now := time.Now()
	games := pickemFixture(now)
	service.now = func() time.Time { return now }
	service.SetScheduleSource(func() []GameInfo { return games })
	if err := service.store.ReconcilePickemMarkets(now, games, nil); err != nil {
		t.Fatalf("reconcile markets: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/pickem?week=1", nil)
	if _, err := service.PickemSet(request, "g-open", "KC"); err != nil {
		t.Fatalf("seed open pick: %v", err)
	}
	if _, err := service.PickemSet(request, "g-locked", "DAL"); err == nil {
		t.Log("g-locked already kicked off, as the fixture intends")
	}

	data := service.PickemData(request)
	rows, ok := data["games"].([]PickemGameRow)
	if !ok {
		t.Fatalf("games = %T, want []PickemGameRow", data["games"])
	}
	for _, row := range rows {
		if row.Locked {
			continue
		}
		if row.HasLeaguePicks || len(row.LeaguePicks) > 0 {
			t.Fatalf("game %q has not kicked off and must ship no league record: %+v", row.ID, row.LeaguePicks)
		}
	}
}

// TestPickemDataNamesMembersWhoNeverEntered pins the season board's own
// answer to "why is X not on the board?": a member with no pick rows has
// never entered, so the board omits them by design — and now says so.
// not_entered_names lists those members by display name, sorted, and
// has_not_entered guards the line. A first valid pick removes the name.
func TestPickemDataNamesMembersWhoNeverEntered(t *testing.T) {
	service := newTestService(t, true)
	now := time.Now()
	games := pickemFixture(now)
	service.SetScheduleSource(func() []GameInfo { return games })
	if _, _, err := service.store.AssignMember("zoe@example.com", "Zoe Picks"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.store.AssignMember("ash@example.com", "Ash Quiet"); err != nil {
		t.Fatal(err)
	}
	if err := service.store.SetPickem("zoe@example.com", "g-open", "BUF", now); err != nil {
		t.Fatal(err)
	}

	request, _ := http.NewRequest(http.MethodGet, "/pickem", nil)
	data := service.PickemData(request)
	if data["has_not_entered"] != true {
		t.Fatalf("has_not_entered = %v, want true while Ash has no picks", data["has_not_entered"])
	}
	if got := data["not_entered_names"]; got != "Ash Quiet" {
		t.Fatalf("not_entered_names = %q, want %q (Zoe has a pick, Ash has none)", got, "Ash Quiet")
	}

	if err := service.store.SetPickem("ash@example.com", "g-open", "MIA", now); err != nil {
		t.Fatal(err)
	}
	data = service.PickemData(request)
	if data["has_not_entered"] != false || data["not_entered_names"] != "" {
		t.Fatalf("after Ash's first pick: has_not_entered = %v, names = %q, want false and empty", data["has_not_entered"], data["not_entered_names"])
	}
}

// TestPickemDataCarriesTheCanonicalPublicEntryProjection pins the passive
// "why can't I pick" state: a signed-in Google account that admission does
// not recognise used to read the same "sign in required" line a signed-out
// visitor reads, with no way to learn that the account itself is the
// problem. PickemData now carries the canonical public_entry projection
// (public_entry.go), the same one /board and /blitz render, so the sheet
// names the real state: anonymous, membership not recorded, or a pending
// co-manager invite.
func TestPickemDataCarriesTheCanonicalPublicEntryProjection(t *testing.T) {
	service := newTestService(t, false)
	now := time.Now()
	games := pickemFixture(now)
	service.SetScheduleSource(func() []GameInfo { return games })

	withPublicEntryRequest(t, service, "stranger@example.com", func(r *http.Request) {
		data := service.PickemData(r)
		if data["can_pick"] != false {
			t.Fatalf("can_pick = %v, want false for an unrecorded account", data["can_pick"])
		}
		entry, _ := data["public_entry"].(map[string]any)
		if entry["state"] != string(PublicEntryAuthenticatedPending) {
			t.Fatalf("public_entry.state = %v, want %q", entry["state"], PublicEntryAuthenticatedPending)
		}
		if detail, _ := entry["detail"].(string); !strings.Contains(detail, "no persisted membership") {
			t.Fatalf("public_entry.detail = %q, want the membership-not-recorded copy", detail)
		}
	})

	anonymous, _ := http.NewRequest(http.MethodGet, "/pickem", nil)
	data := service.PickemData(anonymous)
	entry, _ := data["public_entry"].(map[string]any)
	if data["can_pick"] != false || entry["state"] != string(PublicEntryAnonymous) {
		t.Fatalf("signed-out viewer: can_pick = %v, public_entry.state = %v, want false and %q", data["can_pick"], entry["state"], PublicEntryAnonymous)
	}
}
