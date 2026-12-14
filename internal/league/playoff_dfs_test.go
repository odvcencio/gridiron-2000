package league

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gridiron-2000/internal/identity"
)

func playoffDFSFixturePool() []Player {
	return []Player{
		// KC players (for testing cap 3..6 across rounds + all offensive/K/DST positions)
		{ID: "dfs-kc-qb", Name: "KC Quarterback", Position: "QB", NFLTeam: "KC", Projection: 22.4, ADPRank: 12},
		{ID: "dfs-kc-rb1", Name: "KC Runner One", Position: "RB", NFLTeam: "KC", Projection: 15.2, ADPRank: 28},
		{ID: "dfs-kc-rb2", Name: "KC Runner Two", Position: "RB", NFLTeam: "KC", Projection: 9.8, ADPRank: 64},
		{ID: "dfs-kc-wr1", Name: "KC Receiver One", Position: "WR", NFLTeam: "KC", Projection: 16.5, ADPRank: 21},
		{ID: "dfs-kc-wr2", Name: "KC Receiver Two", Position: "WR", NFLTeam: "KC", Projection: 11.1, ADPRank: 71},
		{ID: "dfs-kc-te", Name: "KC Tight End", Position: "TE", NFLTeam: "KC", Projection: 14.3, ADPRank: 18},
		{ID: "dfs-kc-k", Name: "KC Kicker", Position: "K", NFLTeam: "KC", Projection: 8.9, ADPRank: 110},
		{ID: "DST-KC", Name: "Kansas City", Position: "DST", NFLTeam: "KC", Projection: 8.2, ADPRank: 120},
		// BUF players
		{ID: "dfs-buf-qb", Name: "BUF Quarterback", Position: "QB", NFLTeam: "BUF", Projection: 23.8, ADPRank: 5},
		{ID: "dfs-buf-rb1", Name: "BUF Runner One", Position: "RB", NFLTeam: "BUF", Projection: 14.9, ADPRank: 31},
		{ID: "dfs-buf-wr1", Name: "BUF Receiver One", Position: "WR", NFLTeam: "BUF", Projection: 15.6, ADPRank: 24},
		{ID: "dfs-buf-te", Name: "BUF Tight End", Position: "TE", NFLTeam: "BUF", Projection: 10.4, ADPRank: 67},
		// PHI & DET players
		{ID: "dfs-phi-rb", Name: "PHI Runner", Position: "RB", NFLTeam: "PHI", Projection: 18.1, ADPRank: 9},
		{ID: "dfs-phi-wr", Name: "PHI Receiver", Position: "WR", NFLTeam: "PHI", Projection: 17.4, ADPRank: 14},
		{ID: "dfs-phi-k", Name: "PHI Kicker", Position: "K", NFLTeam: "PHI", Projection: 9.2, ADPRank: 105},
		{ID: "DST-PHI", Name: "Philadelphia", Position: "DST", NFLTeam: "PHI", Projection: 9.1, ADPRank: 115},
		{ID: "dfs-det-wr", Name: "DET Receiver", Position: "WR", NFLTeam: "DET", Projection: 16.9, ADPRank: 16},
		{ID: "dfs-det-te", Name: "DET Tight End", Position: "TE", NFLTeam: "DET", Projection: 13.7, ADPRank: 33},
		// Locked/early game team (BAL) and final team (CIN) and non-playoff team (CLE)
		{ID: "dfs-bal-qb", Name: "BAL Quarterback", Position: "QB", NFLTeam: "BAL", Projection: 21.0, ADPRank: 8},
		{ID: "dfs-bal-rb", Name: "BAL Runner", Position: "RB", NFLTeam: "BAL", Projection: 16.0, ADPRank: 19},
		{ID: "dfs-cin-wr", Name: "CIN Receiver", Position: "WR", NFLTeam: "CIN", Projection: 15.0, ADPRank: 22},
		{ID: "dfs-cle-wr", Name: "CLE NonPlayoff WR", Position: "WR", NFLTeam: "CLE", Projection: 10.0, ADPRank: 90},
	}
}

func playoffDFSFixtureGames(now time.Time) []PlayoffDFSGame {
	return []PlayoffDFSGame{
		// Wild Card (wc, week 19)
		{ID: "wc-kc-buf", Slate: "wc", Week: 19, Away: "KC", Home: "BUF", Kickoff: now.Add(3 * time.Hour)},
		{ID: "wc-phi-det", Slate: "wc", Week: 19, Away: "PHI", Home: "DET", Kickoff: now.Add(4 * time.Hour)},
		{ID: "wc-bal-cin", Slate: "wc", Week: 19, Away: "BAL", Home: "CIN", Kickoff: now.Add(-30 * time.Minute)},
		// Divisional (div, week 20)
		{ID: "div-kc-phi", Slate: "div", Week: 20, Away: "KC", Home: "PHI", Kickoff: now.Add(7 * 24 * time.Hour)},
		{ID: "div-buf-det", Slate: "div", Week: 20, Away: "BUF", Home: "DET", Kickoff: now.Add(7*24*time.Hour + time.Hour)},
		// Conference (conf, week 21)
		{ID: "conf-kc-buf", Slate: "conf", Week: 21, Away: "KC", Home: "BUF", Kickoff: now.Add(14 * 24 * time.Hour)},
		{ID: "conf-phi-det", Slate: "conf", Week: 21, Away: "PHI", Home: "DET", Kickoff: now.Add(14*24*time.Hour + time.Hour)},
		// Super Bowl (sb, week 22)
		{ID: "sb-kc-phi", Slate: "sb", Week: 22, Away: "KC", Home: "PHI", Kickoff: now.Add(21 * 24 * time.Hour)},
	}
}

func playoffDFSTestService(t *testing.T, now time.Time, games []PlayoffDFSGame, stats map[string]map[string]map[string]float64) *Service {
	t.Helper()
	svc := newTestService(t, false)
	svc.now = func() time.Time { return now }
	svc.SetPlayerSource(func() ([]Player, int64, string) { return playoffDFSFixturePool(), 1, "live" })
	if stats == nil {
		stats = map[string]map[string]map[string]float64{}
	}
	svc.SetPlayoffDFSSource(func() PlayoffDFSSnapshot {
		return PlayoffDFSSnapshot{
			Version: 1,
			Season:  2026,
			Games:   games,
			Stats:   stats,
			Health:  PlayoffDFSHealth{Enabled: true, State: "live"},
		}
	})
	return svc
}

func addTestMember(t *testing.T, svc *Service, email, name, teamID, role string) {
	t.Helper()
	svc.store.mu.Lock()
	defer svc.store.mu.Unlock()
	if svc.store.state.Members == nil {
		svc.store.state.Members = map[string]Member{}
	}
	canonical := normalizeEmail(email)
	svc.store.state.Members[canonical] = Member{
		Email:  canonical,
		Name:   name,
		TeamID: teamID,
		Role:   role,
	}
	if err := svc.store.persistLocked(colMembers); err != nil {
		t.Fatal(err)
	}
}

func TestPlayoffDFSNineSlotsAndFlexEligibility(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	svc := playoffDFSTestService(t, now, playoffDFSFixtureGames(now), nil)
	addTestMember(t, svc, "owner@example.com", "Owner", "team-1", "")

	withPublicEntryRequest(t, nil, "owner@example.com", func(r *http.Request) {
		// FLEX rejects QB, K, DST
		if err := svc.PlayoffDFSSetSlot(r, "wc", "FLEX", "dfs-kc-qb"); err == nil {
			t.Fatal("FLEX accepted QB; want error")
		}
		if err := svc.PlayoffDFSSetSlot(r, "wc", "FLEX", "dfs-kc-k"); err == nil {
			t.Fatal("FLEX accepted K; want error")
		}
		if err := svc.PlayoffDFSSetSlot(r, "wc", "FLEX", "DST-KC"); err == nil {
			t.Fatal("FLEX accepted DST; want error")
		}

		// Fill all 9 positional slots including FLEX, K, and DST
		picks := [][2]string{
			{"QB", "dfs-buf-qb"},
			{"RB1", "dfs-kc-rb1"},
			{"RB2", "dfs-phi-rb"},
			{"WR1", "dfs-buf-wr1"},
			{"WR2", "dfs-phi-wr"},
			{"TE", "dfs-det-te"},
			{"", "dfs-kc-wr1"}, // auto-slot WR into open FLEX since WR1 & WR2 are filled
			{"K", "dfs-phi-k"},
			{"DST", "DST-KC"},
		}
		for _, pick := range picks {
			if err := svc.PlayoffDFSSetSlot(r, "wc", pick[0], pick[1]); err != nil {
				t.Fatalf("PlayoffDFSSetSlot(%q, %q): %v", pick[0], pick[1], err)
			}
		}

		// Duplicate player across slots blocked within same round
		if err := svc.PlayoffDFSSetSlot(r, "wc", "WR1", "dfs-kc-wr1"); err == nil {
			t.Fatal("allowed duplicate player in same slate")
		}

		data := svc.PlayoffDFSData(r)
		if got, _ := data["filled_count"].(int); got != 9 {
			t.Fatalf("filled_count = %v, want 9", data["filled_count"])
		}
		if full, _ := data["slots_full"].(bool); !full {
			t.Fatalf("slots_full = %v, want true", data["slots_full"])
		}

		// Same player can be reused fresh in Divisional round
		if err := svc.PlayoffDFSSetSlot(r, "div", "QB", "dfs-buf-qb"); err != nil {
			t.Fatalf("fresh div entry rejected: %v", err)
		}
	})
}

func TestPlayoffDFSMoreSeatsAllowsSeatlessAndCoManager(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	svc := playoffDFSTestService(t, now, playoffDFSFixtureGames(now), nil)
	addTestMember(t, svc, "primary@example.com", "Primary", "team-1", "")
	addTestMember(t, svc, "co@example.com", "CoMgr", "team-1", "co")
	addTestMember(t, svc, "seatless@example.com", "BenchFan", "", "")

	// Outsider still rejected
	withPublicEntryRequest(t, nil, "outsider@example.com", func(r *http.Request) {
		if err := svc.PlayoffDFSSetSlot(r, "wc", "QB", "dfs-kc-qb"); err == nil {
			t.Fatal("unadmitted user should not be allowed to submit Playoff DFS")
		}
	})

	for _, tc := range []struct {
		email string
		qbID  string
	}{
		{"primary@example.com", "dfs-kc-qb"},
		{"co@example.com", "dfs-buf-qb"},
		{"seatless@example.com", "dfs-kc-qb"},
	} {
		withPublicEntryRequest(t, nil, tc.email, func(r *http.Request) {
			if err := svc.PlayoffDFSSetSlot(r, "wc", "QB", tc.qbID); err != nil {
				t.Fatalf("PlayoffDFSSetSlot(%s): %v", tc.email, err)
			}
		})
	}

	state := svc.store.Snapshot()
	if got := len(state.PlayoffDFSEntries["wc"]); got != 3 {
		t.Fatalf("wc entrant count = %d, want 3 independent seats (primary + co + seatless)", got)
	}
	if state.PlayoffDFSEntries["wc"]["co@example.com"].Slots["QB"] != "dfs-buf-qb" {
		t.Fatalf("co-manager entry overwritten or wrong: %+v", state.PlayoffDFSEntries["wc"]["co@example.com"])
	}
	if state.PlayoffDFSEntries["wc"]["seatless@example.com"].Slots["QB"] != "dfs-kc-qb" {
		t.Fatalf("seatless entry missing or wrong: %+v", state.PlayoffDFSEntries["wc"]["seatless@example.com"])
	}
}

func TestPlayoffDFSTeamStackCapsByRound(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	svc := playoffDFSTestService(t, now, playoffDFSFixtureGames(now), nil)
	addTestMember(t, svc, "stack@example.com", "Stacker", "team-1", "")

	withPublicEntryRequest(t, nil, "stack@example.com", func(r *http.Request) {
		// Wild Card: max 3 per NFL team
		for _, pair := range [][2]string{{"QB", "dfs-kc-qb"}, {"RB1", "dfs-kc-rb1"}, {"WR1", "dfs-kc-wr1"}} {
			if err := svc.PlayoffDFSSetSlot(r, "wc", pair[0], pair[1]); err != nil {
				t.Fatalf("wc fill %v: %v", pair, err)
			}
		}
		if err := svc.PlayoffDFSSetSlot(r, "wc", "TE", "dfs-kc-te"); err == nil {
			t.Fatal("wc allowed 4th KC player past cap 3")
		}
		// Replacing a KC player with another KC player stays at cap 3 -> allowed!
		if err := svc.PlayoffDFSSetSlot(r, "wc", "WR1", "dfs-kc-wr2"); err != nil {
			t.Fatalf("replacing KC player with KC player at cap failed: %v", err)
		}

		// Divisional: max 4 per team; Conference: max 5; Super Bowl: max 6
		kcDiv := [][2]string{{"QB", "dfs-kc-qb"}, {"RB1", "dfs-kc-rb1"}, {"WR1", "dfs-kc-wr1"}, {"TE", "dfs-kc-te"}}
		for _, pair := range kcDiv {
			if err := svc.PlayoffDFSSetSlot(r, "div", pair[0], pair[1]); err != nil {
				t.Fatalf("div fill %v: %v", pair, err)
			}
		}
		if err := svc.PlayoffDFSSetSlot(r, "div", "K", "dfs-kc-k"); err == nil {
			t.Fatal("div allowed 5th KC player past cap 4")
		}

		for _, pair := range append(kcDiv, [2]string{"K", "dfs-kc-k"}) {
			if err := svc.PlayoffDFSSetSlot(r, "conf", pair[0], pair[1]); err != nil {
				t.Fatalf("conf fill %v: %v", pair, err)
			}
		}
		if err := svc.PlayoffDFSSetSlot(r, "conf", "DST", "DST-KC"); err == nil {
			t.Fatal("conf allowed 6th KC player past cap 5")
		}

		for _, pair := range append(kcDiv, [2]string{"K", "dfs-kc-k"}, [2]string{"DST", "DST-KC"}) {
			if err := svc.PlayoffDFSSetSlot(r, "sb", pair[0], pair[1]); err != nil {
				t.Fatalf("sb fill %v: %v", pair, err)
			}
		}
		if err := svc.PlayoffDFSSetSlot(r, "sb", "WR2", "dfs-kc-wr2"); err == nil {
			t.Fatal("sb allowed 7th KC player past cap 6")
		}
	})
}

func TestPlayoffDFSKickoffLocksAndAntiCopyingLeaderboard(t *testing.T) {
	kickoffBase := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	games := playoffDFSFixtureGames(kickoffBase)
	stats := map[string]map[string]map[string]float64{
		"wc": {
			"dfs-bal-qb": {"passYds": 250, "passTD": 2}, // unlocked before kickoff, scores after kickoff
			"dfs-kc-qb":  {"passYds": 300, "passTD": 3},
		},
	}
	svc := playoffDFSTestService(t, kickoffBase.Add(-time.Hour), games, stats)
	addTestMember(t, svc, "alpha@example.com", "Alpha", "team-1", "")
	addTestMember(t, svc, "beta@example.com", "Beta", "team-2", "")

	// Cannot pick BAL QB after kickoffBase (bal game is kickoffBase - 30m!)
	svc.now = func() time.Time { return kickoffBase }
	withPublicEntryRequest(t, nil, "alpha@example.com", func(r *http.Request) {
		if err := svc.PlayoffDFSSetSlot(r, "wc", "QB", "dfs-bal-qb"); err == nil {
			t.Fatal("allowed adding locked BAL player after kickoff")
		}
	})

	// Before BAL kickoff: both enter; Alpha takes BAL (about to lock), Beta takes KC (still open at kickoffBase)
	svc.now = func() time.Time { return kickoffBase.Add(-time.Hour) }
	withPublicEntryRequest(t, nil, "alpha@example.com", func(r *http.Request) {
		if err := svc.PlayoffDFSSetSlot(r, "wc", "QB", "dfs-bal-qb"); err != nil {
			t.Fatal(err)
		}
		if err := svc.PlayoffDFSSetSlot(r, "wc", "WR1", "dfs-kc-wr1"); err != nil {
			t.Fatal(err)
		}
	})
	withPublicEntryRequest(t, nil, "beta@example.com", func(r *http.Request) {
		if err := svc.PlayoffDFSSetSlot(r, "wc", "QB", "dfs-kc-qb"); err != nil {
			t.Fatal(err)
		}
	})

	// Advance clock to kickoffBase: BAL has kicked off (locked), KC has NOT kicked off yet!
	svc.now = func() time.Time { return kickoffBase }
	withPublicEntryRequest(t, nil, "alpha@example.com", func(r *http.Request) {
		if err := svc.PlayoffDFSClearSlot(r, "wc", "QB"); err == nil {
			t.Fatal("cleared locked QB slot after kickoff")
		}
		if err := svc.PlayoffDFSSetSlot(r, "wc", "QB", "dfs-kc-qb"); err == nil {
			t.Fatal("replaced locked QB slot after kickoff")
		}
		if err := svc.PlayoffDFSClearSlot(r, "wc", "WR1"); err != nil {
			t.Fatalf("clearing unlocked WR1 failed: %v", err)
		}

		// Alpha inspecting leaderboard: Beta's unlocked KC QB MUST say "Hidden until kickoff"
		req := r.Clone(r.Context())
		req.URL.RawQuery = "slate=wc"
		data := svc.PlayoffDFSData(req)
		board, _ := data["leaderboard"].([]map[string]any)
		var foundBeta, foundAlpha bool
		for _, entry := range board {
			email, _ := entry["email"].(string)
			picks, _ := entry["slots"].([]map[string]any)
			if len(picks) == 0 {
				picks, _ = entry["picks"].([]map[string]any)
			}
			switch email {
			case "beta@example.com":
				foundBeta = true
				for _, p := range picks {
					name, _ := p["name"].(string)
					if !strings.Contains(strings.ToLower(name), "hidden until kickoff") {
						t.Fatalf("beta unlocked pick leaked on leaderboard: %+v", p)
					}
				}
			case "alpha@example.com":
				foundAlpha = true
				if len(picks) == 0 || picks[0]["name"] != "BAL Quarterback" {
					t.Fatalf("alpha locked pick = %+v, want BAL Quarterback", picks)
				}
			}
		}
		if !foundAlpha || !foundBeta {
			t.Fatalf("leaderboard missing entrants: alpha=%v beta=%v", foundAlpha, foundBeta)
		}
	})
}

func TestPlayoffDFSFourRoundOverallStandingsAndChampion(t *testing.T) {
	now := time.Date(2027, 2, 10, 12, 0, 0, 0, time.UTC)
	games := playoffDFSFixtureGames(now)
	for i := range games {
		games[i].Kickoff = now.Add(-time.Hour)
		games[i].Final = true
		games[i].ScoresPresent = true
	}
	stats := map[string]map[string]map[string]float64{
		"wc":   {"dfs-kc-qb": {"passTD": 2}, "dfs-buf-qb": {"passTD": 3}}, // buf-qb 12 > kc-qb 8
		"div":  {"dfs-kc-qb": {"passTD": 3}, "dfs-buf-qb": {"passTD": 1}}, // kc-qb 12 > buf-qb 4
		"conf": {"dfs-kc-qb": {"passTD": 2}, "dfs-buf-qb": {"passTD": 1}}, // kc-qb 8 > buf-qb 4
		"sb":   {"dfs-kc-qb": {"passTD": 2}, "dfs-phi-rb": {"rushTD": 1}}, // kc-qb 8 > phi-rb 6
	}
	svc := playoffDFSTestService(t, now.Add(-5*time.Hour), games, stats)
	addTestMember(t, svc, "one@example.com", "One", "team-1", "")
	addTestMember(t, svc, "two@example.com", "Two", "team-2", "")

	// Seed 4-round entries directly so all-final games are scored cleanly across wc+div+conf+sb
	svc.store.mu.Lock()
	svc.store.state.PlayoffDFSEntries = map[string]map[string]PlayoffDFSEntry{
		"wc": {
			"one@example.com": {Email: "one@example.com", Slots: map[string]string{"QB": "dfs-kc-qb"}},
			"two@example.com": {Email: "two@example.com", Slots: map[string]string{"QB": "dfs-buf-qb"}},
		},
		"div": {
			"one@example.com": {Email: "one@example.com", Slots: map[string]string{"QB": "dfs-kc-qb"}},
			"two@example.com": {Email: "two@example.com", Slots: map[string]string{"QB": "dfs-buf-qb"}},
		},
		"conf": {
			"one@example.com": {Email: "one@example.com", Slots: map[string]string{"QB": "dfs-kc-qb"}},
			"two@example.com": {Email: "two@example.com", Slots: map[string]string{"QB": "dfs-buf-qb"}},
		},
		"sb": {
			"one@example.com": {Email: "one@example.com", Slots: map[string]string{"QB": "dfs-kc-qb"}},
			"two@example.com": {Email: "two@example.com", Slots: map[string]string{"RB1": "dfs-phi-rb"}},
		},
	}
	if err := svc.store.persistLocked(colScalars); err != nil {
		svc.store.mu.Unlock()
		t.Fatal(err)
	}
	svc.store.mu.Unlock()

	withPublicEntryRequest(t, nil, "one@example.com", func(r *http.Request) {
		data := svc.PlayoffDFSData(r)
		overall, _ := data["overall_standings"].([]map[string]any)
		if len(overall) != 2 {
			t.Fatalf("overall_standings len = %d, want 2", len(overall))
		}
		if overall[0]["email"] != "one@example.com" {
			t.Fatalf("overall winner = %+v, want one@example.com", overall[0])
		}
		if champ, _ := overall[0]["is_champion"].(bool); !champ {
			t.Fatalf("overall[0].is_champion = false, want true once sb final")
		}
		if champEmail, _ := data["champion_email"].(string); champEmail != "one@example.com" {
			t.Fatalf("champion_email = %q, want one@example.com", champEmail)
		}
		if rounds, _ := overall[0]["rounds_entered"].(int); rounds != 4 {
			t.Fatalf("rounds_entered = %v, want 4", overall[0]["rounds_entered"])
		}
	})
}

func TestPlayoffDFSSQLitePersistenceAndAliasReconciliation(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "state.db")
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)

	store := NewStore(dbPath)
	if err := store.PlayoffDFSSetEntry("wc", "Alias@example.com", now, func(slots map[string]string) error {
		slots["QB"] = "dfs-kc-qb"
		slots["DST"] = "DST-KC"
		return nil
	}); err != nil {
		_ = store.Close()
		t.Fatalf("PlayoffDFSSetEntry: %v", err)
	}
	// Verify schema version stayed pinned at 12
	if got := store.Snapshot().SchemaVersion; got != currentSchemaVersion {
		_ = store.Close()
		t.Fatalf("SchemaVersion = %d, want %d", got, currentSchemaVersion)
	}
	_ = store.Close()

	// Reopen with identity alias mapping Alias@example.com -> primary@example.com
	resolver, err := identity.New(map[string]string{"alias@example.com": "primary@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	reloaded := NewStoreWithIdentity(dbPath, resolver)
	defer func() { _ = reloaded.Close() }()

	snap := reloaded.Snapshot()
	entry, ok := snap.PlayoffDFSEntries["wc"]["primary@example.com"]
	if !ok {
		t.Fatalf("reconciled entry missing for canonical email; got=%+v", snap.PlayoffDFSEntries)
	}
	if entry.Slots["QB"] != "dfs-kc-qb" || entry.Slots["DST"] != "DST-KC" {
		t.Fatalf("reloaded slots = %+v, want QB+DST preserved", entry.Slots)
	}
	cloned := cloneState(snap)
	if !slices.Equal([]string{cloned.PlayoffDFSEntries["wc"]["primary@example.com"].Slots["QB"]}, []string{"dfs-kc-qb"}) {
		t.Fatal("cloneState lost PlayoffDFSEntries")
	}
	if err := reloaded.ResetLeague(); err != nil {
		t.Fatalf("ResetLeague: %v", err)
	}
	if got := len(reloaded.Snapshot().PlayoffDFSEntries); got != 0 {
		t.Fatalf("PlayoffDFSEntries not cleared on ResetLeague: %+v", reloaded.Snapshot().PlayoffDFSEntries)
	}
}
