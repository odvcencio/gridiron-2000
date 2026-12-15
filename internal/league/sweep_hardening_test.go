package league

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gridiron-2000/internal/identity"
)

func TestSweepBlitzGameForTeamCaseInsensitive(t *testing.T) {
	games := []BlitzGame{
		{ID: "g1", Slate: "pre2", Away: "kc", Home: "Den"},
		{ID: "g2", Slate: "pre2", Away: " buf ", Home: "mia"},
	}
	for _, team := range []string{"KC", " kc ", "DEN", "den", "BUF", "MIA"} {
		if _, ok := blitzGameForTeam(games, team); !ok {
			t.Fatalf("blitzGameForTeam(%q) not found, want a match", team)
		}
	}
	if game, ok := blitzGameForTeam(games, "kc"); !ok || game.ID != "g1" {
		t.Fatalf("blitzGameForTeam(kc) = %+v, %v, want g1", game, ok)
	}
	if _, ok := blitzGameForTeam(games, "NYJ"); ok {
		t.Fatal("blitzGameForTeam(NYJ) found, want no match")
	}
}

func TestSweepBlitzRemoveFailsClosedWhenMissing(t *testing.T) {
	now := time.Now()
	service := blitzTestService(t, now, blitzFixtureGames(now))
	request, _ := http.NewRequest(http.MethodGet, "/blitz", nil)
	if err := service.BlitzAdd(request, "pre2", "p-kc-1"); err != nil {
		t.Fatalf("setup add failed: %v", err)
	}
	state := service.store.Snapshot()
	owner := ""
	for key, bySlate := range state.BlitzEntries {
		if _, ok := bySlate["pre2"]; ok {
			owner = key
			break
		}
	}
	if owner == "" {
		t.Fatal("setup add did not create a pre2 entry")
	}
	// Seed an entry holding a player who is no longer in the pool: the
	// fail-closed lock check must refuse the removal rather than letting
	// the missing player slip past the kickoff gate.
	if err := service.store.BlitzSetEntry(owner, "pre2", []string{"ghost-player"}, now); err != nil {
		t.Fatalf("seed ghost entry failed: %v", err)
	}
	err := service.BlitzRemove(request, "pre2", "ghost-player")
	if err == nil || !strings.Contains(err.Error(), "kicked off") {
		t.Fatalf("BlitzRemove(ghost) error = %v, want the kicked-off message", err)
	}
	players := service.store.Snapshot().BlitzEntries[owner]["pre2"].Players
	if len(players) != 1 || players[0] != "ghost-player" {
		t.Fatalf("entry after refused remove = %v, want [ghost-player]", players)
	}
}

func TestSweepPlayoffDFSTeamCountsCanonicalizesAliases(t *testing.T) {
	service := newTestService(t, true)
	pool := service.buildPool([]Player{
		{ID: "p-wsh", Name: "WSH Player", Position: "QB", NFLTeam: "WSH"},
		{ID: "p-was", Name: "WAS Player", Position: "RB", NFLTeam: "WAS"},
		{ID: "p-den", Name: "DEN Player", Position: "WR", NFLTeam: "DEN"},
	}, 1, "fixture")
	ctx := playoffDFSContext{pool: pool}
	counts := playoffDFSTeamCounts(ctx, map[string]string{
		"QB":  "p-wsh",
		"RB1": "p-was",
		"RB2": "p-den",
	})
	if counts["WAS"] != 2 {
		t.Fatalf("counts[WAS] = %d, want 2 (WSH and WAS must share one stack count): %v", counts["WAS"], counts)
	}
	if counts["WSH"] != 0 {
		t.Fatalf("counts[WSH] = %d, want 0 (alias must canonicalize to WAS): %v", counts["WSH"], counts)
	}
	if counts["DEN"] != 1 || len(counts) != 2 {
		t.Fatalf("counts = %v, want exactly WAS=2 and DEN=1", counts)
	}
	if got := playoffDFSCanonicalTeam("wsh"); got != "WAS" {
		t.Fatalf("playoffDFSCanonicalTeam(wsh) = %q, want WAS", got)
	}
}

func TestSweepValidatePlayoffConfigChecksByesAndQualification(t *testing.T) {
	base := func() PlayoffConfig {
		return PlayoffConfig{TeamCount: 6, StartWeek: 15, RoundLengthWeeks: 1}
	}
	valid := base()
	valid.Byes = 2 // 6 teams in an 8-team bracket: exactly 2 byes.
	valid.Qualification = "top-record"
	valid.TiebreakOrder = append([]string(nil), DefaultTiebreakChain...)
	if err := ValidatePlayoffConfig(valid, 12, 2, 1, 18); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}

	cases := []struct {
		name          string
		mutate        func(*PlayoffConfig)
		divisionCount int
	}{
		{"negative byes", func(cfg *PlayoffConfig) { cfg.Byes = -1 }, 2},
		{"byes exceed team count", func(cfg *PlayoffConfig) { cfg.Byes = 7 }, 2},
		{"byes mismatch bracket size", func(cfg *PlayoffConfig) { cfg.Byes = 1 }, 2},
		{"unknown qualification", func(cfg *PlayoffConfig) { cfg.Qualification = "lottery" }, 2},
		{"division qualification without divisions", func(cfg *PlayoffConfig) {
			cfg.Qualification = "division-winners-wildcards"
		}, 0},
		{"invalid tiebreak order", func(cfg *PlayoffConfig) { cfg.TiebreakOrder = []string{"not-a-criterion"} }, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base()
			cfg.Qualification = "top-record"
			tc.mutate(&cfg)
			if err := ValidatePlayoffConfig(cfg, 12, tc.divisionCount, 1, 18); err == nil {
				t.Fatalf("config with %s accepted, want an error", tc.name)
			}
		})
	}
}

func TestSweepSetPlayoffPreviewRejectsMismatchedContentForSameID(t *testing.T) {
	service := newTestService(t, true)
	store := service.store
	standings := []Standing{
		{TeamID: "t1", Rank: 1},
		{TeamID: "t2", Rank: 2},
		{TeamID: "t3", Rank: 3},
		{TeamID: "t4", Rank: 4},
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	provenance, err := NewPlayoffProvenance(standings, 18, now, DefaultTiebreakChain)
	if err != nil {
		t.Fatalf("provenance: %v", err)
	}
	preview := PlayoffState{
		Status:     PlayoffStatusPreview,
		PreviewID:  "preview-sweep-1",
		Provenance: provenance,
		Config:     PlayoffConfig{TeamCount: 4, StartWeek: 15, RoundLengthWeeks: 1},
		Seeds: []PlayoffSeed{
			{Seed: 1, TeamID: "t1", Source: "field"},
			{Seed: 2, TeamID: "t2", Source: "field"},
		},
		Matchups: []PlayoffMatchup{
			{ID: "m1", Bracket: "championship", Round: 1, Week: 15, HomeSeed: 1, AwaySeed: 2, HomeTeamID: "t1", AwayTeamID: "t2"},
		},
	}
	if err := store.SetPlayoffPreview(preview, "commissioner", now); err != nil {
		t.Fatalf("first SetPlayoffPreview failed: %v", err)
	}
	if err := store.SetPlayoffPreview(preview, "commissioner", now); err != nil {
		t.Fatalf("identical SetPlayoffPreview must be idempotent, got: %v", err)
	}
	mismatched := preview
	mismatched.Seeds = []PlayoffSeed{
		{Seed: 1, TeamID: "tX", Source: "field"},
		{Seed: 2, TeamID: "t2", Source: "field"},
	}
	err = store.SetPlayoffPreview(mismatched, "commissioner", now)
	if err == nil || !strings.Contains(err.Error(), "different bracket content") {
		t.Fatalf("mismatched SetPlayoffPreview error = %v, want different-bracket-content error", err)
	}
}

func TestSweepPushURLForPlayoffNotification(t *testing.T) {
	if got := pushURLForNotification(categoryLeagueNews, "playoff:publish:r1:a@b"); got != "/playoffs" {
		t.Fatalf("pushURLForNotification(playoff) = %q, want /playoffs", got)
	}
	if got := pushURLForNotification(categoryLeagueNews, "announcement:1"); got != "/" {
		t.Fatalf("pushURLForNotification(non-playoff league news) = %q, want /", got)
	}
	if got := pushURLForNotification(categoryPickem, "pickem:1"); got != "/pickem" {
		t.Fatalf("pushURLForNotification(pickem) = %q, want /pickem", got)
	}
}

func TestSweepCompareImportedStateRedactsPII(t *testing.T) {
	const secret = "sweep-secret@example.com"
	decoded := PersistedState{Members: map[string]Member{
		secret: {Name: "Secret Member", Email: secret},
	}}
	stored := PersistedState{Members: map[string]Member{
		secret: {Name: "Changed Member", Email: secret},
	}}
	err := compareImportedState(decoded, stored)
	if err == nil {
		t.Fatal("compareImportedState accepted divergent states, want an error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("compareImportedState error leaks member email: %v", err)
	}
	if strings.Contains(err.Error(), "Secret Member") {
		t.Fatalf("compareImportedState error leaks member name: %v", err)
	}
	if !strings.Contains(err.Error(), "sha256=") {
		t.Fatalf("compareImportedState error = %v, want sha256 fingerprints instead of raw state", err)
	}
}

func TestSweepDatabaseHasStateRowsIncludesCommissionerEvents(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "league.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	defer db.Close()
	if err := migrateDB(db); err != nil {
		t.Fatalf("migrateDB: %v", err)
	}
	has, err := databaseHasStateRows(db)
	if err != nil {
		t.Fatalf("databaseHasStateRows (empty): %v", err)
	}
	if has {
		t.Fatal("schema-only database reported as having state rows")
	}
	if _, err := db.Exec(`INSERT INTO commissioner_events (ord, id, actor_email, actor_name, kind, summary, team_id, player_id, week, at)
		VALUES (1, 'evt-sweep', 'actor@example.com', 'Actor', 'test', 'summary', '', '', 1, '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert commissioner event: %v", err)
	}
	has, err = databaseHasStateRows(db)
	if err != nil {
		t.Fatalf("databaseHasStateRows (commissioner row): %v", err)
	}
	if !has {
		t.Fatal("database with only a commissioner_events row reported as empty")
	}
}

func TestSweepOpenDBEscapesSpecialPathChars(t *testing.T) {
	dir := t.TempDir()
	weird := filepath.Join(dir, "weird#%dir")
	if err := os.MkdirAll(weird, 0o750); err != nil {
		t.Fatalf("mkdir weird dir: %v", err)
	}
	path := filepath.Join(weird, "league#%.db")
	db, err := openDB(path)
	if err != nil {
		t.Fatalf("openDB(%q): %v", path, err)
	}
	var mode string
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Fatalf("journal_mode = %q, want wal (DSN query must survive URL encoding)", mode)
	}
	if _, err := db.Exec(`CREATE TABLE sweep (id INTEGER PRIMARY KEY, v TEXT NOT NULL)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO sweep (id, v) VALUES (1, 'ok')`); err != nil {
		t.Fatalf("insert sweep row: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database file %q not created at the literal path: %v", path, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "weird")); err == nil {
		t.Fatal("database leaked to the #-truncated path; the # in the path corrupted the DSN")
	}
}

func TestSweepSQLiteFileURIAndRelativePaths(t *testing.T) {
	if got, want := sqliteFileURI("data/league.db", "mode=ro"), "file:data/league.db?mode=ro"; got != want {
		t.Fatalf("sqliteFileURI(relative) = %q, want %q", got, want)
	}
	if got, want := sqliteFileURI("/app/data/league.db", "mode=ro"), "file:///app/data/league.db?mode=ro"; got != want {
		t.Fatalf("sqliteFileURI(absolute) = %q, want %q", got, want)
	}

	root := t.TempDir()
	t.Chdir(root)
	if err := os.MkdirAll("data", 0o750); err != nil {
		t.Fatalf("mkdir data: %v", err)
	}

	relDB, err := openDB("data/league.db")
	if err != nil {
		t.Fatalf("openDB(data/league.db): %v", err)
	}
	var mode string
	if err := relDB.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		_ = relDB.Close()
		t.Fatalf("PRAGMA journal_mode on relative path: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		_ = relDB.Close()
		t.Fatalf("journal_mode = %q, want wal", mode)
	}
	if err := migrateDB(relDB); err != nil {
		_ = relDB.Close()
		t.Fatalf("migrateDB(data/league.db): %v", err)
	}
	if err := relDB.Close(); err != nil {
		t.Fatalf("close relative db: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "data", "league.db")); err != nil {
		t.Fatalf("relative data/league.db missing on disk: %v", err)
	}

	report := PreflightIdentityAliasesFromSQLiteSnapshot("data/league.db", identity.Resolver{})
	if report.ConflictCategory != "" {
		t.Fatalf("PreflightIdentityAliasesFromSQLiteSnapshot(data/league.db) = %+v, want empty ConflictCategory", report)
	}

	weirdRelDir := filepath.Join("rel#%?dir")
	if err := os.MkdirAll(weirdRelDir, 0o750); err != nil {
		t.Fatalf("mkdir %q: %v", weirdRelDir, err)
	}
	weirdRelPath := filepath.Join(weirdRelDir, "league#%.db")
	weirdDB, err := openDB(weirdRelPath)
	if err != nil {
		t.Fatalf("openDB(%q): %v", weirdRelPath, err)
	}
	if err := weirdDB.Close(); err != nil {
		t.Fatalf("close %q: %v", weirdRelPath, err)
	}
	if _, err := os.Stat(filepath.Join(root, weirdRelPath)); err != nil {
		t.Fatalf("relative special-char db missing on disk: %v", err)
	}
}
