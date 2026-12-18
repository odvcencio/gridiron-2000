package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gridiron-2000/internal/fantasy"
	"gridiron-2000/internal/league"
	"gridiron-2000/internal/livescore"
	"gridiron-2000/internal/loopguard"
	"gridiron-2000/internal/openstats"
)

const playoffDFSCacheDir = "data/fantasy/playoff_dfs"

var playoffDFSWeekSlates = []struct {
	week  int
	slate string
}{
	{week: 19, slate: league.PlayoffDFSSlateWC},
	{week: 20, slate: league.PlayoffDFSSlateDivisional},
	{week: 21, slate: league.PlayoffDFSSlateConference},
	{week: 22, slate: league.PlayoffDFSSlateSuperBowl},
}

var playoffDFSSlateWeeks = map[string]int{
	league.PlayoffDFSSlateWC:         19,
	league.PlayoffDFSSlateDivisional: 20,
	league.PlayoffDFSSlateConference: 21,
	league.PlayoffDFSSlateSuperBowl:  22,
}

type playoffDFSBoxScoreCache struct {
	GameID    string                        `json:"gameId"`
	Slate     string                        `json:"slate"`
	Final     bool                          `json:"final"`
	Players   map[string]map[string]float64 `json:"players"`
	FetchedAt time.Time                     `json:"fetchedAt"`
}

// playoffDFSPoolIndex resolves nflverse player/team stats and Tank01 live boxes
// back onto the canonical fantasy.Player.ID that PlayoffDFSData keys by.
type playoffDFSPoolIndex struct {
	byID          map[string]fantasy.Player
	byNamePosTeam map[string]string
	byNamePos     map[string]string
	byNameTeam    map[string]string
	dstByTeam     map[string]string
}

func canonicalDFSTeam(abbr string) string {
	switch strings.ToUpper(strings.TrimSpace(abbr)) {
	case "LAR":
		return "LA"
	case "WSH":
		return "WAS"
	case "JAC":
		return "JAX"
	case "OAK":
		return "LV"
	case "SD":
		return "LAC"
	case "STL":
		return "LA"
	default:
		return strings.ToUpper(strings.TrimSpace(abbr))
	}
}

func normalizeDFSPos(pos string) string {
	switch strings.ToUpper(strings.TrimSpace(pos)) {
	case "DEF", "D/ST", "DST":
		return "DST"
	case "PK":
		return "K"
	default:
		return strings.ToUpper(strings.TrimSpace(pos))
	}
}

func normalizeDFSName(name string) string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(name)))
	return strings.Join(fields, " ")
}

func newPlayoffDFSPoolIndex(players []fantasy.Player) playoffDFSPoolIndex {
	idx := playoffDFSPoolIndex{
		byID:          make(map[string]fantasy.Player, len(players)),
		byNamePosTeam: make(map[string]string, len(players)),
		byNamePos:     make(map[string]string, len(players)),
		byNameTeam:    make(map[string]string, len(players)),
		dstByTeam:     make(map[string]string, 32),
	}
	for _, p := range players {
		if strings.TrimSpace(p.ID) == "" {
			continue
		}
		idx.byID[p.ID] = p
		pos := normalizeDFSPos(p.Position)
		team := canonicalDFSTeam(p.NFLTeam)
		if pos == "DST" && team != "" {
			if _, exists := idx.dstByTeam[team]; !exists {
				idx.dstByTeam[team] = p.ID
			}
			continue
		}
		name := normalizeDFSName(p.Name)
		if name == "" {
			continue
		}
		if team != "" {
			teamKey := name + "|" + team
			if _, exists := idx.byNameTeam[teamKey]; !exists {
				idx.byNameTeam[teamKey] = p.ID
			}
		}
		if pos == "" {
			continue
		}
		if team != "" {
			key := name + "|" + pos + "|" + team
			if _, exists := idx.byNamePosTeam[key]; !exists {
				idx.byNamePosTeam[key] = p.ID
			}
		}
		key := name + "|" + pos
		if _, exists := idx.byNamePos[key]; !exists {
			idx.byNamePos[key] = p.ID
		}
	}
	return idx
}

func (idx playoffDFSPoolIndex) resolvePlayerID(name, pos, team string) string {
	normPos := normalizeDFSPos(pos)
	normTeam := canonicalDFSTeam(team)
	if normPos == "DST" {
		return idx.dstByTeam[normTeam]
	}
	normName := normalizeDFSName(name)
	if normName == "" {
		return ""
	}
	if normPos != "" && normTeam != "" {
		if id := idx.byNamePosTeam[normName+"|"+normPos+"|"+normTeam]; id != "" {
			return id
		}
	}
	if normPos != "" {
		if id := idx.byNamePos[normName+"|"+normPos]; id != "" {
			return id
		}
	}
	if normTeam != "" {
		if id := idx.byNameTeam[normName+"|"+normTeam]; id != "" {
			return id
		}
	}
	return ""
}

// buildPlayoffDFSFromOpenStats builds the Layer-1 postseason games and stat
// lines for NFL weeks 19-22 (Wild Card through Super Bowl) from openstats.
// Network I/O never runs here; stats come solely from openstats snapshots.
func buildPlayoffDFSFromOpenStats(stats *openstats.Service, poolPlayers []fantasy.Player, now time.Time) ([]league.PlayoffDFSGame, map[string]map[string]map[string]float64, int) {
	bySlate := map[string]map[string]map[string]float64{
		league.PlayoffDFSSlateWC:         {},
		league.PlayoffDFSSlateDivisional: {},
		league.PlayoffDFSSlateConference: {},
		league.PlayoffDFSSlateSuperBowl:  {},
	}
	if stats == nil {
		return nil, bySlate, 0
	}
	eastern := openStatsEastern()
	idx := newPlayoffDFSPoolIndex(poolPlayers)
	games := make([]league.PlayoffDFSGame, 0, 14)
	season := 0

	for _, entry := range playoffDFSWeekSlates {
		weekGames := stats.Games(entry.week)
		postGames := make([]openstats.ScheduleGame, 0, len(weekGames))
		for _, g := range weekGames {
			if strings.EqualFold(strings.TrimSpace(g.GameType), "REG") || g.Week != entry.week {
				continue
			}
			postGames = append(postGames, g)
			if season == 0 && g.Season > 0 {
				season = g.Season
			}
			kickoff, _ := openStatsKickoff(g, eastern)
			final := openStatsGameFinal(g, eastern, now)
			games = append(games, league.PlayoffDFSGame{
				ID:            g.GameID,
				Slate:         entry.slate,
				Week:          entry.week,
				Away:          canonicalDFSTeam(g.AwayTeam),
				Home:          canonicalDFSTeam(g.HomeTeam),
				AwayScore:     int(g.AwayScore),
				HomeScore:     int(g.HomeScore),
				Kickoff:       kickoff,
				Final:         final,
				ScoresPresent: g.HasFinalScore(),
			})
		}
		if len(postGames) == 0 {
			continue
		}

		// Player offense/kicking stats for the postseason slate.
		playerRows := stats.PlayerStats(openstats.PlayerQuery{Week: entry.week, Limit: 1000})
		for _, row := range playerRows {
			if strings.EqualFold(strings.TrimSpace(row.SeasonType), "REG") {
				continue
			}
			playerID := idx.resolvePlayerID(row.PlayerName, row.Position, row.Team)
			if playerID == "" {
				continue
			}
			bySlate[entry.slate][playerID] = offenseStatLine(row)
		}

		// Postseason DST stats gated on non-REG final scores and team stats.
		for team, statLine := range postseasonDSTStatLines(stats, postGames, entry.week, eastern, now) {
			playerID := idx.dstByTeam[canonicalDFSTeam(team)]
			if playerID == "" {
				continue
			}
			bySlate[entry.slate][playerID] = statLine
		}
	}

	sort.SliceStable(games, func(i, j int) bool {
		if games[i].Week != games[j].Week {
			return games[i].Week < games[j].Week
		}
		if !games[i].Kickoff.Equal(games[j].Kickoff) {
			return games[i].Kickoff.Before(games[j].Kickoff)
		}
		return games[i].ID < games[j].ID
	})
	return games, bySlate, season
}

// postseasonDSTStatLines computes DST rule-keyed stats for a postseason week,
// gating PointsAllowedRuleKey and YardsAllowedRuleKey on finalized non-REG games.
func postseasonDSTStatLines(stats *openstats.Service, postGames []openstats.ScheduleGame, week int, eastern *time.Location, now time.Time) map[string]map[string]float64 {
	out := map[string]map[string]float64{}
	if stats == nil {
		return out
	}
	allowed := make(map[string]float64, len(postGames)*2)
	for _, g := range postGames {
		if strings.EqualFold(strings.TrimSpace(g.GameType), "REG") || !openStatsGameFinal(g, eastern, now) {
			continue
		}
		allowed[canonicalDFSTeam(g.HomeTeam)] = g.AwayScore
		allowed[canonicalDFSTeam(g.AwayTeam)] = g.HomeScore
	}

	rows := stats.TeamStats(openstats.TeamStatsQuery{Week: week, Limit: 64})
	offenseYards := make(map[string]float64, len(rows))
	for _, row := range rows {
		if row.SeasonType != "" && strings.EqualFold(strings.TrimSpace(row.SeasonType), "REG") {
			continue
		}
		offenseYards[canonicalDFSTeam(row.Team)] = row.PassingYards + row.RushingYards + row.SackYardsLost
	}

	for _, row := range rows {
		if row.SeasonType != "" && strings.EqualFold(strings.TrimSpace(row.SeasonType), "REG") {
			continue
		}
		team := canonicalDFSTeam(row.Team)
		if _, ok := livescore.DSTName(team); !ok {
			if _, okRaw := livescore.DSTName(strings.ToUpper(strings.TrimSpace(row.Team))); !okRaw {
				continue
			}
		}
		statLine := map[string]float64{
			"dstSack":           row.DefSacks,
			"dstInt":            row.DefInterceptions,
			"dstFumbleRec":      row.FumbleRecoveryOpp,
			"dstForcedFumble":   row.DefFumblesForced,
			"dstTD":             row.DefTDs + row.FumbleRecoveryTDs,
			"dstSafety":         row.DefSafeties,
			"dstBlockedKick":    row.DefPuntBlocks + row.DefPATBlocks + row.DefFGBlocks,
			"dstTwoPtReturn":    row.Def2ptMade,
			"dstSpecialTeamsTD": row.SpecialTeamsTDs,
		}
		if pointsAllowed, ok := allowed[team]; ok {
			if key := league.PointsAllowedRuleKey(pointsAllowed); key != "" {
				statLine[key] = 1
			}
			if yards, known := offenseYards[canonicalDFSTeam(row.OpponentTeam)]; known {
				if key := league.YardsAllowedRuleKey(yards); key != "" {
					statLine[key] = 1
				}
			}
		}
		out[team] = statLine
	}
	return out
}

type playoffDFSPoller struct {
	openStats *openstats.Service
	pool      *fantasy.Service
	lg        *league.Service

	dailyBudget int
	cacheDir    string

	mu          sync.Mutex
	season      int
	games       []league.PlayoffDFSGame
	stats       map[string]map[string]map[string]float64
	liveOverlay map[string]map[string]map[string]float64
	finalCached map[string]bool
	lastFetch   map[string]time.Time
	budgetDate  string
	budgetUsed  int
	version     int64
	health      league.PlayoffDFSHealth
}

func resolvePlayoffDFSCacheDir(lg *league.Service) string {
	if lg != nil {
		if dataDir := strings.TrimSpace(lg.DataDir()); dataDir != "" {
			return filepath.Join(dataDir, "playoff_dfs")
		}
	}
	return playoffDFSCacheDir
}

func newPlayoffDFSPoller(openStats *openstats.Service, pool *fantasy.Service, lg *league.Service) *playoffDFSPoller {
	return &playoffDFSPoller{
		openStats:   openStats,
		pool:        pool,
		lg:          lg,
		dailyBudget: blitzEnvInt("PLAYOFF_DFS_DAILY_BUDGET", 200),
		cacheDir:    resolvePlayoffDFSCacheDir(lg),
		stats: map[string]map[string]map[string]float64{
			league.PlayoffDFSSlateWC:         {},
			league.PlayoffDFSSlateDivisional: {},
			league.PlayoffDFSSlateConference: {},
			league.PlayoffDFSSlateSuperBowl:  {},
		},
		liveOverlay: map[string]map[string]map[string]float64{
			league.PlayoffDFSSlateWC:         {},
			league.PlayoffDFSSlateDivisional: {},
			league.PlayoffDFSSlateConference: {},
			league.PlayoffDFSSlateSuperBowl:  {},
		},
		finalCached: map[string]bool{},
		lastFetch:   map[string]time.Time{},
		health: league.PlayoffDFSHealth{
			Enabled:     openStats != nil || (pool != nil && pool.Enabled()),
			State:       "ready",
			ActiveSlate: league.PlayoffDFSSlateWC,
		},
	}
}

func startPlayoffDFSPoller(ctx context.Context, openStats *openstats.Service, pool *fantasy.Service, lg *league.Service) {
	if lg == nil {
		return
	}
	poller := newPlayoffDFSPoller(openStats, pool, lg)
	if openStats == nil && (pool == nil || !pool.Enabled()) {
		poller.mu.Lock()
		poller.health.Enabled = false
		poller.health.State = "offline"
		poller.health.SourceNote = "Postseason stat feeds are not configured."
		poller.mu.Unlock()
		lg.SetPlayoffDFSSource(poller.Snapshot)
		return
	}
	poller.loadCachedFinals()
	poller.refreshFromOpenStats(time.Now())
	lg.SetPlayoffDFSSource(poller.Snapshot)
	go poller.run(ctx)
}

func (p *playoffDFSPoller) Snapshot() league.PlayoffDFSSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()

	games := append([]league.PlayoffDFSGame(nil), p.games...)
	stats := make(map[string]map[string]map[string]float64, len(p.stats))
	for slate, byPlayer := range p.stats {
		merged := make(map[string]map[string]float64, len(byPlayer))
		for playerID, line := range byPlayer {
			merged[playerID] = copyFloatMap(line)
		}
		for playerID, line := range p.liveOverlay[slate] {
			if _, exists := merged[playerID]; !exists {
				merged[playerID] = copyFloatMap(line)
			}
		}
		stats[slate] = merged
	}
	return league.PlayoffDFSSnapshot{
		Version: p.version,
		Season:  p.season,
		Games:   games,
		Stats:   stats,
		Health:  p.health,
	}
}

func copyFloatMap(src map[string]float64) map[string]float64 {
	dst := make(map[string]float64, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func (p *playoffDFSPoller) run(ctx context.Context) {
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now()
			loopguard.Tick(ctx, "playoffDFSPoller", 0, func() {
				p.refreshFromOpenStats(now)
				p.tickLiveOverlay(ctx, now)
			})
			if p.archived(now) {
				return
			}
		}
	}
}

func (p *playoffDFSPoller) archived(now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	var last time.Time
	for _, g := range p.games {
		if g.Slate == league.PlayoffDFSSlateSuperBowl && g.Kickoff.After(last) {
			last = g.Kickoff
		}
	}
	return !last.IsZero() && !now.Before(last.Add(48*time.Hour))
}

func (p *playoffDFSPoller) refreshFromOpenStats(now time.Time) {
	var poolPlayers []fantasy.Player
	if p.pool != nil {
		poolPlayers, _ = p.pool.Players()
	}
	games, bySlate, season := buildPlayoffDFSFromOpenStats(p.openStats, poolPlayers, now)

	p.mu.Lock()
	defer p.mu.Unlock()
	p.games = games
	if season > 0 {
		p.season = season
	}
	for slate, rows := range bySlate {
		if p.stats[slate] == nil {
			p.stats[slate] = map[string]map[string]float64{}
		}
		for playerID, line := range rows {
			p.stats[slate][playerID] = line
		}
	}
	finalCount := 0
	for _, g := range games {
		if g.Final {
			finalCount++
		}
	}
	p.health.Enabled = true
	p.health.State = "ready"
	p.health.LastAttempt = now.UTC()
	p.health.LastSuccess = now.UTC()
	p.health.SafeError = ""
	p.health.GameCount = len(games)
	p.health.FinalGames = finalCount
	p.health.ActiveSlate = resolveActiveDFSSlate(games, now)
	if len(games) == 0 {
		p.health.SourceNote = "Postseason feed connected; Wild Card games appear once the NFL bracket locks."
	} else {
		p.health.SourceNote = "nflverse postseason ledger active."
	}
	p.version++
}

func resolveActiveDFSSlate(games []league.PlayoffDFSGame, now time.Time) string {
	cutoff := now.Add(-4 * time.Hour)
	for _, entry := range playoffDFSWeekSlates {
		for _, g := range games {
			if g.Slate == entry.slate && (!g.Final || g.Kickoff.After(cutoff)) {
				return entry.slate
			}
		}
	}
	if len(games) > 0 {
		return league.PlayoffDFSSlateSuperBowl
	}
	return league.PlayoffDFSSlateWC
}

func (p *playoffDFSPoller) tickLiveOverlay(ctx context.Context, now time.Time) {
	if p.pool == nil || !p.pool.Enabled() {
		return
	}
	client := p.pool.BoxScoreClient()
	if client == nil {
		return
	}
	p.mu.Lock()
	var targets []league.PlayoffDFSGame
	for _, g := range p.games {
		if g.Final || p.finalCached[g.ID] || g.Kickoff.IsZero() || now.Before(g.Kickoff) {
			continue
		}
		if last := p.lastFetch[g.ID]; !last.IsZero() && now.Sub(last) < 120*time.Second {
			continue
		}
		targets = append(targets, g)
	}
	p.mu.Unlock()
	if len(targets) == 0 {
		return
	}

	// Map schedule games by away@home so Tank01 gameIDs match openstats games.
	for _, target := range targets {
		if !p.chargeBudget(now) {
			return
		}
		week := playoffDFSSlateWeeks[target.Slate]
		if week <= 0 {
			continue
		}
		listings, err := client.FetchGamesForWeek(ctx, "post", strconv.Itoa(week-18))
		if err != nil {
			continue
		}
		var tankID string
		for _, listing := range listings {
			if canonicalDFSTeam(listing.Away) == target.Away && canonicalDFSTeam(listing.Home) == target.Home {
				tankID = listing.ID
				break
			}
		}
		if tankID == "" {
			continue
		}
		if !p.chargeBudget(now) {
			return
		}
		box, err := client.FetchBoxScore(ctx, tankID)
		p.mu.Lock()
		p.lastFetch[target.ID] = now
		p.mu.Unlock()
		if err != nil {
			continue
		}
		poolPlayers, _ := p.pool.Players()
		idx := newPlayoffDFSPoolIndex(poolPlayers)
		overlay := map[string]map[string]float64{}
		for pid, line := range box.Players {
			resolvedID := pid
			if _, ok := idx.byID[resolvedID]; !ok {
				resolvedID = idx.resolvePlayerID(line.Name, "", line.Team)
			}
			if resolvedID != "" {
				overlay[resolvedID] = league.RuleStatsFromTank01(line.Stats, box.Final)
			}
		}
		for team, dstStats := range box.DST {
			if pid := idx.dstByTeam[canonicalDFSTeam(team)]; pid != "" {
				overlay[pid] = league.RuleStatsFromTank01(dstStats, box.Final)
			}
		}

		p.mu.Lock()
		if p.liveOverlay[target.Slate] == nil {
			p.liveOverlay[target.Slate] = map[string]map[string]float64{}
		}
		for pid, line := range overlay {
			p.liveOverlay[target.Slate][pid] = line
		}
		if box.Final {
			p.finalCached[target.ID] = true
		}
		p.version++
		p.mu.Unlock()

		if box.Final {
			p.persistFinal(target.ID, target.Slate, overlay)
		}
	}
}

func (p *playoffDFSPoller) chargeBudget(now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	today := now.UTC().Format("20060102")
	if p.budgetDate != today {
		p.budgetDate = today
		p.budgetUsed = 0
	}
	if p.budgetUsed >= p.dailyBudget {
		return false
	}
	p.budgetUsed++
	return true
}

func (p *playoffDFSPoller) persistFinal(gameID, slate string, players map[string]map[string]float64) {
	if err := os.MkdirAll(p.cacheDir, 0o750); err != nil {
		log.Printf("playoff_dfs: cache dir: %v", err)
		return
	}
	cache := playoffDFSBoxScoreCache{
		GameID: gameID, Slate: slate, Final: true, Players: players, FetchedAt: time.Now().UTC(),
	}
	encoded, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(p.cacheDir, ".box-*.json")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return
	}
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	_ = os.Rename(tmpPath, filepath.Join(p.cacheDir, filepath.Base(gameID)+".json"))
}

func (p *playoffDFSPoller) loadCachedFinals() {
	entries, err := os.ReadDir(p.cacheDir)
	if err != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(p.cacheDir, entry.Name()))
		if err != nil {
			continue
		}
		var cache playoffDFSBoxScoreCache
		if err := json.Unmarshal(raw, &cache); err != nil || !cache.Final || cache.GameID == "" || cache.Slate == "" {
			continue
		}
		if p.liveOverlay[cache.Slate] == nil {
			p.liveOverlay[cache.Slate] = map[string]map[string]float64{}
		}
		for pid, line := range cache.Players {
			p.liveOverlay[cache.Slate][pid] = line
		}
		p.finalCached[cache.GameID] = true
	}
}
