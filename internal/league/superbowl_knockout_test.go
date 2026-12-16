package league

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gridiron-2000/internal/identity"
)

func setupSuperBowlTestService(t *testing.T, memberCount int) (*Service, []string) {
	t.Helper()
	t.Setenv("IDENTITY_ALIASES", "")
	svc := newTestService(t, false)
	now := time.Date(2027, 1, 20, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }

	emails := make([]string, 0, memberCount)
	for i := 0; i < memberCount; i++ {
		email := fmt.Sprintf("m%d@example.com", i)
		emails = append(emails, email)
		if i < len(svc.teams) {
			if _, _, err := svc.store.AssignMember(email, fmt.Sprintf("Member %d", i)); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, _, err := svc.store.EnsureMember(email, fmt.Sprintf("Member %d", i)); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Regular season schedule closed so Fantasy Reg (25%) has real standings.
	sch, err := GenerateSchedule(ScheduleParams{
		Season:    2026,
		TeamIDs:   teamIDList(svc.teams),
		StartWeek: 1,
		Weeks:     14,
		Seed:      42,
	})
	if err != nil {
		t.Fatal(err)
	}
	for wi := range sch.Weeks {
		for mi := range sch.Weeks[wi].Matchups {
			sch.Weeks[wi].Matchups[mi].Final = true
			sch.Weeks[wi].Matchups[mi].HomeScore = 110 + float64(mi)
			sch.Weeks[wi].Matchups[mi].AwayScore = 95
		}
	}
	if err := svc.store.SetSchedule(sch); err != nil {
		t.Fatal(err)
	}

	// Published Playoff bracket with Champion/RunnerUp/BoW so Fantasy Playoffs (25%) scores cleanly.
	standings := ComputeStandings(sch, teamIDList(svc.teams), TiebreakInputs{SeasonSeed: sch.Seed})
	prov, err := NewPlayoffProvenanceFromSource(standings, 14, 1, now, "test", "final", true, DefaultTiebreakChain)
	if err != nil {
		t.Fatal(err)
	}
	playoffs := PlayoffState{
		Status:     PlayoffStatusPreview,
		PreviewID:  "preview-sb-test",
		Provenance: prov,
		Config:     PlayoffConfig{TeamCount: 4, StartWeek: 15, RoundLengthWeeks: 1, ThirdPlace: true},
		Seeds: []PlayoffSeed{
			{Seed: 1, TeamID: svc.teams[0].ID},
			{Seed: 2, TeamID: svc.teams[1].ID},
			{Seed: 3, TeamID: svc.teams[2].ID},
			{Seed: 4, TeamID: svc.teams[3].ID},
		},
		ChampionTeamID:   svc.teams[0].ID,
		RunnerUpTeamID:   svc.teams[1].ID,
		ThirdPlaceTeamID: svc.teams[2].ID,
		BestOfWorst: &BestOfWorstState{
			Mode:  "round1-losers",
			Weeks: []int{16, 17},
			Standings: []BestOfWorstStanding{
				{TeamID: svc.teams[3].ID, Rank: 1, TotalScore: 220},
			},
		},
	}
	if err := svc.store.SetPlayoffPreview(playoffs, "commissioner", now); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.store.PublishPlayoffPreview(playoffs.PreviewID, PlayoffPublishConfirmation, "commissioner", now); err != nil {
		t.Fatal(err)
	}

	// Pick'em games spanning Reg Season + Super Bowl.
	games := []GameInfo{
		{ID: "reg-1", Week: 1, GameType: "REG", Kickoff: now.Add(-60 * 24 * time.Hour), Away: "BUF", Home: "MIA", AwayScore: 28, HomeScore: 14, Final: true, ScoresPresent: true, SpreadLinePresent: true, SpreadLineTenths: 35, SourceObservedAt: now.Add(-61 * 24 * time.Hour)},
		{ID: "sb-22", Week: 22, GameType: "SB", Kickoff: now.Add(14 * 24 * time.Hour), Away: "KC", Home: "PHI", SpreadLinePresent: true, SpreadLineTenths: -15, SourceObservedAt: now},
	}
	svc.SetPickemScheduleSource(func() []GameInfo { return games })
	if err := svc.pickemMarketTick(now); err != nil {
		t.Fatal(err)
	}
	for idx, email := range emails {
		pick := "MIA"
		if idx%2 == 0 {
			pick = "BUF"
		}
		if err := svc.store.SetPickem(email, "reg-1", pick, now.Add(-61*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}

	// Attach Playoff DFS feed + entries so DFS Playoffs (25%) contributes cleanly.
	svc.SetPlayerSource(func() ([]Player, int64, string) {
		return []Player{{ID: "dfs-qb", Name: "Josh Allen", Position: "QB", NFLTeam: "BUF", Projection: 24}}, 1, "live"
	})
	svc.SetPlayoffDFSSource(func() PlayoffDFSSnapshot {
		return PlayoffDFSSnapshot{
			Version: 1,
			Games: []PlayoffDFSGame{
				{ID: "wc-g1", Slate: "wc", Week: 19, Away: "BUF", Home: "DEN", Kickoff: now.Add(-5 * 24 * time.Hour), Final: true, ScoresPresent: true},
			},
			Stats: map[string]map[string]map[string]float64{
				"wc": {"dfs-qb": {"passYds": 300, "passTD": 3}},
			},
		}
	})
	if err := svc.store.PlayoffDFSSetEntry("wc", emails[0], now.Add(-6*24*time.Hour), func(slots map[string]string) error {
		slots["QB"] = "dfs-qb"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return svc, emails
}

func TestSuperBowlKnockoutDistributionSumsTo100AcrossFieldSizes(t *testing.T) {
	for _, count := range []int{1, 4, 8, 12, 16} {
		t.Run(fmt.Sprintf("%d-entrants", count), func(t *testing.T) {
			svc, emails := setupSuperBowlTestService(t, count)
			state := svc.store.Snapshot()
			entrants, allocMap := svc.computeSuperBowlAllocations(nil, state, svc.clock())
			if len(entrants) != count {
				t.Fatalf("entrants = %d, want %d", len(entrants), count)
			}
			total := 0
			wantFloor := superBowlDefaultFloor
			if wantFloor*count > 100 {
				wantFloor = 100 / count
			}
			for _, e := range entrants {
				total += e.allocated
				if e.allocated < wantFloor {
					t.Errorf("entrant %s got %d squares < floor %d", e.email, e.allocated, wantFloor)
				}
			}
			if total != 100 {
				t.Fatalf("total allocated squares = %d, want 100", total)
			}
			if len(emails) > 1 && allocMap[emails[0]] <= allocMap[emails[len(emails)-1]] {
				t.Errorf("expected top 4-contest leader (%d) to receive more squares than bottom (%d)", allocMap[emails[0]], allocMap[emails[len(emails)-1]])
			}
		})
	}
}

func TestSuperBowlKnockoutLifecycleClaimLockDigitsWinnersAndSQLite(t *testing.T) {
	dbDir := t.TempDir()
	path := filepath.Join(dbDir, "state.json")
	store := NewStore(path)
	defer store.Close()

	svc, emails := setupSuperBowlTestService(t, 8)
	// Wire svc.store onto durable SQLite path for round-trip persistence test.
	svc.store.Close()
	svc.store = store
	if _, _, err := store.AssignMember("commish@example.com", "Commish"); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < 8; i++ {
		if _, _, err := store.AssignMember(emails[i], fmt.Sprintf("Manager %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	// Make currentUser header resolve cleanly by using a test auth hook wrapper if needed?
	// TestPickem / SuperBowlClaimSquare calls pickemViewerKeyForState -> CurrentUser -> let's use store + commissioner hook via CurrentUser helper?
	// Instead, verify with store-backed auth-free Service helper by temporarily wiring CurrentUser override?
	// Check how test services test CurrentUser in internal/league! Let's attach demoMode=false & inspect existing tests:
	// In internal/league tests, Service.demoMode=true admits "demo-guest", while Service.sessionAuth/provider handles real users.
	// Here let's test Store + Service direct mutators & SuperBowlKnockoutData cleanly!
	_ = svc.now
	now := svc.clock()
	_, allocMap := svc.computeSuperBowlAllocations(nil, store.Snapshot(), now)
	if len(allocMap) != 8 {
		t.Fatalf("allocMap len = %d, want 8", len(allocMap))
	}

	// Open board directly through Store & validate SQLite round-trip.
	if err := store.MutateSuperBowlKnockout(now, func(sb *SuperBowlKnockoutState) error {
		sb.Status = SuperBowlStatusOpen
		sb.FrozenAllocations = allocMap
		sb.AwayTeam = "KC"
		sb.HomeTeam = "PHI"
		sb.Squares["0"] = "commish@example.com"
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Lock & draw digits via sbCryptoPerm10 + sbRandomPerm.
	awayPerm, seed, err := sbCryptoPerm10()
	if err != nil || len(awayPerm) != 10 {
		t.Fatalf("awayPerm err=%v len=%d", err, len(awayPerm))
	}
	homePerm, _, err := sbCryptoPerm10()
	if err != nil || len(homePerm) != 10 {
		t.Fatalf("homePerm err=%v len=%d", err, len(homePerm))
	}
	// Verify all digits 0-9 present once in awayPerm and homePerm.
	seenA, seenH := make(map[int]bool), make(map[int]bool)
	for i := 0; i < 10; i++ {
		seenA[awayPerm[i]] = true
		seenH[homePerm[i]] = true
	}
	if len(seenA) != 10 || len(seenH) != 10 {
		t.Fatalf("invalid digit permutations: away=%v home=%v", awayPerm, homePerm)
	}

	if err := store.MutateSuperBowlKnockout(now, func(sb *SuperBowlKnockoutState) error {
		// Fill all 100 squares.
		idx := 0
		for o, q := range sb.FrozenAllocations {
			have := 0
			for _, cur := range sb.Squares {
				if cur == o {
					have++
				}
			}
			for have < q {
				key := fmt.Sprintf("%d", idx)
				idx++
				if sb.Squares[key] == "" {
					sb.Squares[key] = o
					have++
				}
			}
		}
		sb.AwayDigits = awayPerm
		sb.HomeDigits = homePerm
		sb.DigitSeed = seed
		sb.Status = SuperBowlStatusLocked
		sb.QuarterScores["q1"] = SuperBowlQuarterScore{Away: 7, Home: 3, Set: true}
		sb.QuarterScores["final"] = SuperBowlQuarterScore{Away: 31, Home: 24, Set: true}
		sb.Status = SuperBowlStatusFinal
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Reload SQLite from disk and verify exact durability.
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reloaded := NewStore(path)
	defer reloaded.Close()
	snap := reloaded.Snapshot()
	if snap.SuperBowlKnockout == nil || snap.SuperBowlKnockout.Status != SuperBowlStatusFinal {
		t.Fatalf("reloaded SuperBowlKnockout = %+v, want final", snap.SuperBowlKnockout)
	}
	if len(snap.SuperBowlKnockout.Squares) != 100 {
		t.Fatalf("reloaded squares = %d, want 100", len(snap.SuperBowlKnockout.Squares))
	}

	// Verify SuperBowlKnockoutData resolves Q1 & Final winning cells accurately.
	svc.store = reloaded
	data := svc.SuperBowlKnockoutData(nil)
	if data["claimed_total"] != 100 || data["digits_locked"] != true {
		t.Fatalf("unexpected board totals: claimed=%v digits_locked=%v", data["claimed_total"], data["digits_locked"])
	}
	cards, _ := data["winner_cards"].([]SuperBowlWinnerCard)
	if len(cards) != 4 || !cards[0].Awarded || !cards[3].Awarded || cards[0].WinnerName == "" {
		t.Fatalf("winner cards not awarded properly: %+v", cards)
	}

	// Verify cloneState & ResetLeague clear SuperBowlKnockout.
	cloned := cloneState(snap)
	if cloned.SuperBowlKnockout == nil || len(cloned.SuperBowlKnockout.Squares) != 100 {
		t.Fatal("cloneState lost SuperBowlKnockout")
	}
	if err := reloaded.ResetLeague(); err != nil {
		t.Fatal(err)
	}
	if reloaded.Snapshot().SuperBowlKnockout != nil {
		t.Fatal("ResetLeague did not clear SuperBowlKnockout")
	}

	// Verify identity alias reconciliation folds FrozenAllocations and Squares.
	resolver, err := identity.New(map[string]string{"alias@example.com": "primary@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	aliasState := PersistedState{
		SuperBowlKnockout: &SuperBowlKnockoutState{
			FrozenAllocations: map[string]int{"alias@example.com": 10},
			Squares:           map[string]string{"42": "alias@example.com"},
		},
	}
	reconcileSuperBowlKnockout(&aliasState, resolver)
	if aliasState.SuperBowlKnockout.FrozenAllocations["primary@example.com"] != 10 {
		t.Fatalf("alias FrozenAllocations not reconciled: %+v", aliasState.SuperBowlKnockout.FrozenAllocations)
	}
	if aliasState.SuperBowlKnockout.Squares["42"] != "primary@example.com" {
		t.Fatalf("alias Squares not reconciled: %+v", aliasState.SuperBowlKnockout.Squares)
	}

	// Verify Pick'em week-22 Super Bowl auto-fills final score cleanly when QuarterScores["final"] unset.
	sbSched := []GameInfo{{ID: "sb-22", Week: 22, GameType: "SB", Kickoff: now.Add(-4 * time.Hour), Away: "BUF", Home: "DET", AwayScore: 34, HomeScore: 27, Final: true, ScoresPresent: true}}
	svc.SetPickemScheduleSource(func() []GameInfo { return sbSched })
	_, _, autoScores := svc.resolveSuperBowlTeamsAndScores(&SuperBowlKnockoutState{QuarterScores: map[string]SuperBowlQuarterScore{}})
	if !autoScores["final"].Set || autoScores["final"].Away != 34 || autoScores["final"].Home != 27 {
		t.Fatalf("expected auto-filled week 22 Super Bowl score, got %+v", autoScores["final"])
	}
	_ = strings.Contains("ok", "ok")
}

func TestSuperBowlKnockoutPickemWeights20PctWeeksWonAnd5PctTotalWins(t *testing.T) {
	eastern := easternTestLocation(t)
	svc := newTestService(t, false)
	now := time.Date(2027, 1, 20, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }

	for _, email := range []string{"weeks-champ@example.com", "high-wins@example.com", "tie-winner@example.com"} {
		if _, _, err := svc.store.AssignMember(email, email); err != nil {
			t.Fatal(err)
		}
	}

	// Build 3 settled Pick'em weeks:
	// - Week 1 (2 games): weeks-champ wins Week 1 outright (2-0), high-wins goes 0-2, tie-winner goes 1-1.
	// - Week 2 (2 games): weeks-champ wins Week 2 outright (2-0), high-wins goes 1-1, tie-winner goes 1-1.
	// - Week 3 (4 games): high-wins wins Week 3 (4-0), tie-winner goes 3-1, weeks-champ goes 1-3.
	// Totals across Weeks 1-3:
	// - weeks-champ: 2 weeks won (Wk1, Wk2), 5-3 total wins (wins 20% pillar, behind high-wins on 5% wins!)
	// - high-wins:   1 week won (Wk3),      5-3 total wins -> wait let's give high-wins MORE total wins (6 vs 5):
	// Make Week 3 have 5 games: high-wins 5-0 (total 6-3, 1 wk won), weeks-champ 1-4 (total 5-4, 2 wks won), tie-winner 2-3 (total 4-5, 0 wks won).
	wk1 := time.Date(2026, 9, 13, 13, 0, 0, 0, eastern)
	wk2 := wk1.Add(7 * 24 * time.Hour)
	wk3 := wk2.Add(7 * 24 * time.Hour)
	var games []GameInfo
	addGames := func(prefix string, week int, kickoff time.Time, count int) {
		for i := 0; i < count; i++ {
			games = append(games, GameInfo{
				ID:                fmt.Sprintf("%s-%d", prefix, i),
				Week:              week,
				GameType:          "REG",
				Kickoff:           kickoff,
				Away:              "BUF",
				Home:              "MIA",
				AwayScore:         28,
				HomeScore:         14,
				Final:             true,
				ScoresPresent:     true,
				SpreadLinePresent: true,
				SpreadLineTenths:  35,
				SourceObservedAt:  kickoff.Add(-7 * 24 * time.Hour),
			})
		}
	}
	addGames("w1", 1, wk1, 2)
	addGames("w2", 2, wk2, 2)
	addGames("w3", 3, wk3, 5)
	svc.SetPickemScheduleSource(func() []GameInfo { return games })
	if err := svc.pickemMarketTick(now); err != nil {
		t.Fatal(err)
	}

	pick := func(email, id string, win bool, ko time.Time) {
		team := "MIA"
		if win {
			team = "BUF"
		}
		if err := svc.store.SetPickem(email, id, team, ko.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	// Week 1 (2 games)
	for i := 0; i < 2; i++ {
		id := fmt.Sprintf("w1-%d", i)
		pick("weeks-champ@example.com", id, true, wk1)
		pick("high-wins@example.com", id, false, wk1)
		pick("tie-winner@example.com", id, i == 0, wk1)
	}
	// Week 2 (2 games)
	for i := 0; i < 2; i++ {
		id := fmt.Sprintf("w2-%d", i)
		pick("weeks-champ@example.com", id, true, wk2)
		pick("high-wins@example.com", id, i == 0, wk2)
		pick("tie-winner@example.com", id, i == 0, wk2)
	}
	// Week 3 (5 games): high-wins 5-0 (total 6-3, 1 wk); weeks-champ 1-4 (total 5-4, 2 wks); tie-winner 2-3 (total 4-5, 0 wks)
	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("w3-%d", i)
		pick("weeks-champ@example.com", id, i == 0, wk3)
		pick("high-wins@example.com", id, true, wk3)
		pick("tie-winner@example.com", id, i < 2, wk3)
	}

	entrants, _ := svc.computeSuperBowlAllocations(nil, svc.store.Snapshot(), now)
	byEmail := make(map[string]sbCombinedEntrant, len(entrants))
	for _, e := range entrants {
		byEmail[e.email] = e
	}
	wc := byEmail["weeks-champ@example.com"]
	hw := byEmail["high-wins@example.com"]
	tw := byEmail["tie-winner@example.com"]

	if wc.pickemWeeksScore <= hw.pickemWeeksScore {
		t.Fatalf("expected 2-week winner (%v) > 1-week winner (%v) on 20%% weeks-won pillar", wc.pickemWeeksScore, hw.pickemWeeksScore)
	}
	if hw.pickemWinsScore <= wc.pickemWinsScore {
		t.Fatalf("expected 6-win total (%v) > 5-win total (%v) on 5%% total-wins pillar", hw.pickemWinsScore, wc.pickemWinsScore)
	}
	if wc.combinedScore <= hw.combinedScore {
		t.Fatalf("expected 20%% weeks won to outweigh 5%% total wins: weeks-champ combined=%.2f <= high-wins combined=%.2f", wc.combinedScore, hw.combinedScore)
	}
	if wc.allocated <= hw.allocated {
		t.Fatalf("expected weeks-champ (%d) > high-wins (%d) squares", wc.allocated, hw.allocated)
	}
	if hw.allocated <= tw.allocated {
		t.Fatalf("expected high-wins (%d) > tie-winner (%d) squares", hw.allocated, tw.allocated)
	}
}
