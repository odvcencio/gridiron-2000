package league

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newOptimizationBenchService(b *testing.B) (*Service, *Store) {
	b.Helper()
	sqlitePersistVerify = false
	b.Cleanup(func() { sqlitePersistVerify = true })

	dir := b.TempDir()
	statePath := filepath.Join(dir, "league-state.json")
	fixture := realisticFixture()

	now := time.Date(2026, 10, 18, 18, 0, 0, 0, time.UTC)
	weeks := make([]ScheduleWeek, 0, 6)
	for w := 1; w <= 6; w++ {
		closedAt := now.Add(-time.Duration(7-w) * 7 * 24 * time.Hour)
		if w == 6 {
			closedAt = time.Time{}
		}
		weeks = append(weeks, ScheduleWeek{
			Week:     w,
			ClosedAt: closedAt,
			Matchups: []LeagueMatchup{
				{ID: fmt.Sprintf("m-%d-1", w), Week: w, HomeTeamID: "team-1", AwayTeamID: "team-2", HomeScore: 112.4, AwayScore: 104.8, Final: w < 6},
				{ID: fmt.Sprintf("m-%d-2", w), Week: w, HomeTeamID: "team-3", AwayTeamID: "team-4", HomeScore: 98.2, AwayScore: 118.6, Final: w < 6},
			},
		})
	}
	fixture.Schedule = &SeasonSchedule{Season: 2026, StartWeek: 1, Weeks: weeks}

	positions := []string{"QB", "RB", "WR", "TE", "K", "DST"}
	nflTeams := []string{"BUF", "MIA", "KC", "BAL", "DET", "SF", "PHI", "DAL"}
	pool := make([]Player, 0, 400)
	fixture.Picks = nil
	for i := 1; i <= 400; i++ {
		pid := fmt.Sprintf("p-%d", i)
		pos := positions[i%len(positions)]
		nfl := nflTeams[i%len(nflTeams)]
		pool = append(pool, Player{
			ID:         pid,
			Name:       fmt.Sprintf("Player %d", i),
			Position:   pos,
			NFLTeam:    nfl,
			ADP:        float64(i),
			ADPRank:    i,
			ByeWeek:    (i % 10) + 5,
			Projection: 12.5,
			Status:     "Available",
		})
		if i <= 112 {
			teamIdx := (i-1)%8 + 1
			fixture.Picks = append(fixture.Picks, DraftPick{
				Number:   i,
				Round:    (i-1)/8 + 1,
				TeamID:   fmt.Sprintf("team-%d", teamIdx),
				PlayerID: pid,
				MadeAt:   now.Add(-30 * 24 * time.Hour),
				MadeBy:   "manager",
			})
		}
	}

	if fixture.FinalGameStats == nil {
		fixture.FinalGameStats = map[string]FinalGameStats{}
	}
	for g := 0; g < 64; g++ {
		lines := make([]WeekStatLine, 0, 40)
		for p := 0; p < 40; p++ {
			pl := pool[(g*7+p)%len(pool)]
			lines = append(lines, WeekStatLine{
				Key:   playerStatKey(pl),
				Stats: map[string]float64{"passYards": 240, "passTD": 2, "rushYards": 35, "reception": 4, "recYards": 52},
			})
		}
		gameID := fmt.Sprintf("2026_%02d_G%d", g/16+1, g)
		fixture.FinalGameStats[finalGameStatsKey(2026, g/16+1, gameID)] = FinalGameStats{
			Season:     2026,
			Week:       g/16 + 1,
			GameID:     gameID,
			CapturedAt: now.Add(-24 * time.Hour),
			Complete:   true,
			Lines:      lines,
		}
	}
	if fixture.BadgeClaims == nil {
		fixture.BadgeClaims = map[string]string{}
	}
	motifs := []string{"wolf", "shark", "eagle", "bull", "ram", "bolt", "crown", "phoenix"}
	for i := 1; i <= 8; i++ {
		teamID := fmt.Sprintf("team-%d", i)
		email := fmt.Sprintf("mgr-%d@example.com", i)
		fixture.Members[email] = Member{Email: email, Name: fmt.Sprintf("Manager %d", i), TeamID: teamID}
		fixture.BadgeClaims[teamID] = motifs[i-1]
	}
	fixture.DraftStarted = true
	for d := 0; d < 25; d++ {
		pid := fmt.Sprintf("p-%d", 200+d)
		fixture.Transactions = append(fixture.Transactions, Transaction{
			ID:     fmt.Sprintf("tx-drop-%d", d),
			Type:   "drop",
			TeamID: "team-1",
			At:     now.Add(-time.Duration(d*6+1) * time.Hour),
			Drops:  []TransactionPlayer{{PlayerID: pid, Name: "Dropped"}},
		})
	}
	fixture.TradeOffers = []TradeOffer{
		{
			ID: "trd-00000001", Status: TradeStatusOpen, FromTeamID: "team-2", ToTeamID: "team-1",
			Give: []string{"p-2"}, Get: []string{"p-1"}, CreatedAt: now.Add(-2 * time.Hour),
		},
		{
			ID: "trd-00000002", Status: TradeStatusOpen, FromTeamID: "team-3", ToTeamID: "team-1",
			Give: []string{"p-3"}, Get: []string{"p-9"}, CreatedAt: now.Add(-1 * time.Hour),
		},
	}

	raw, err := json.Marshal(fixture)
	if err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(statePath, raw, 0o600); err != nil {
		b.Fatal(err)
	}
	store := NewStore(statePath)
	if err := store.StartupError(); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = store.Close() })

	cfg := DefaultConfig()
	loc, _ := time.LoadLocation(DefaultDraftTZ)
	svc := &Service{
		store:            store,
		cfg:              cfg,
		teams:            teamsFromSeeds(cfg.Teams),
		draftTZ:          loc,
		demoMode:         true,
		now:              func() time.Time { return now },
		motifRoot:        filepath.Join("..", "..", "public", "avatars", "motifs"),
		defaultBadgeRoot: filepath.Join("..", "..", "public", "avatars", "defaults"),
	}
	svc.SetPlayerSource(func() ([]Player, int64, string) { return pool, 1, "live" })
	games := make([]GameInfo, 0, 272)
	for w := 1; w <= 17; w++ {
		for g := 0; g < 16; g++ {
			kick := now.Add(time.Duration(w-6)*7*24*time.Hour + time.Duration(g)*time.Hour)
			games = append(games, GameInfo{
				ID:            fmt.Sprintf("2026_%02d_G%d", w, g),
				Week:          w,
				Away:          nflTeams[g%len(nflTeams)],
				Home:          nflTeams[(g+1)%len(nflTeams)],
				Kickoff:       kick,
				Final:         w < 6,
				ScoresPresent: w < 6,
				AwayScore:     21,
				HomeScore:     24,
			})
		}
	}
	svc.SetScheduleSource(func() []GameInfo { return games })
	weekLines := make([]WeekStatLine, 0, 300)
	for i := 0; i < 300; i++ {
		weekLines = append(weekLines, WeekStatLine{
			Key:   playerStatKey(pool[i]),
			Stats: map[string]float64{"passYards": 220, "passTD": 2, "rushYards": 45, "reception": 5, "recYards": 62},
		})
	}
	svc.SetWeekStatsSource(func(week int) []WeekStatLine {
		return svc.ApplyFinalGameStats(week, weekLines)
	})
	_ = svc.pool()
	return svc, store
}

func BenchmarkOptimizationHotPaths(b *testing.B) {
	svc, store := newOptimizationBenchService(b)

	b.Run("PageFingerprint", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_ = svc.PageFingerprint(1)
		}
	})

	b.Run("BadgeTeamsView", func(b *testing.B) {
		state := store.Snapshot()
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			for i := 1; i <= 8; i++ {
				_ = svc.teamView(state, fmt.Sprintf("team-%d", i))
			}
			for _, m := range BadgeMotifs {
				_ = svc.MotifMaskHref(m.Slug)
			}
		}
	})

	b.Run("TradesData", func(b *testing.B) {
		req := httptest.NewRequest("GET", "/trades?counterparty=team-4", nil)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			_ = svc.TradesData(req)
		}
	})

	b.Run("PlayersData", func(b *testing.B) {
		req := httptest.NewRequest("GET", "/players?avail=free", nil)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			_ = svc.PlayersData(req)
		}
	})

	b.Run("PlayersWaiverDataReadOnly", func(b *testing.B) {
		req := httptest.NewRequest("GET", "/players/fragment/waivers?avail=free&page=2", nil)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			_ = svc.PlayersWaiverDataReadOnly(req)
		}
	})

	b.Run("PersistPickemOnly", func(b *testing.B) {
		now := svc.clock()
		b.ReportAllocs()
		b.ResetTimer()
		var i int
		for b.Loop() {
			i++
			team := "BUF"
			if i%2 == 0 {
				team = "MIA"
			}
			if err := store.SetPickem("mgr-1@example.com", "2026_07_G0", team, now); err != nil {
				b.Fatal(err)
			}
		}
	})
}
