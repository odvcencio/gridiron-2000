package fantasy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gridiron-2000/internal/loopguard"
)

// Service owns the normalized draft pool. With a Tank01 key it syncs on an
// interval and serves the last good pool from disk between syncs. Without a
// key it serves the embedded offline pool so the draft always has players.
type Service struct {
	config    Config
	client    *tank01Client
	now       func() time.Time
	startOnce sync.Once

	mu           sync.RWMutex
	players      []Player
	version      int64
	mode         string
	lastSync     time.Time
	lastErr      string
	projectionWk int
	// currentWeek resolves the NFL week SyncNow requests Tank01 projections
	// for (GC-1 fix 1): a closure over the mirrored nflverse schedule
	// (internal/openstats), wired once by main.go's app wiring — see
	// SetCurrentWeek. This package must not import openstats directly (an
	// inverted dependency: fantasy is a lower-level package openstats-aware
	// code sits above), so main.go supplies the resolved week through this
	// func, the same injection pattern SetPunterProjections already uses
	// for league.PunterProjection. Nil until wired; projectionWeek() then
	// falls back to week 1, matching the pre-fix behavior and the spec's
	// own rule ("before NFL week 1, keep week 1").
	currentWeek func() int
	// punterProjections resolves a Position "P" player's per-game
	// projection from the league's own embedded 2025 punter rescoring
	// (internal/league.PunterProjection) — the live Tank01 feed carries no
	// punter projections at all. requireTeam, computed by the enrichment
	// walk itself (see enrichPunters), forces an exact team match whenever
	// more than one live "P" player shares a last name — the live-pool
	// surname-collision guard. Nil until SetPunterProjections wires it
	// (app_build.go, right after Default()). See normalizePool.
	punterProjections func(name, team string, requireTeam bool) (float64, bool)
	// positionFloors is mergePool's per-position minimum kept count for its
	// post-truncation backfill (draft-blocking punter-pool fix, see
	// mergePool's own doc comment): app_build.go derives it from the active
	// league's roster shape (teams x slots[pos] + 4) and wires it via
	// SetPositionFloors, right after fantasy.Default(), the same order
	// SetPunterProjections already follows. Nil (the pre-fix default) means
	// no floor on any position — mergePool's truncation behaves exactly as
	// before. Unlike punterProjections, wiring this does NOT retroactively
	// re-normalize the pool already installed by NewService's loadCache:
	// see SetPositionFloors' own doc comment for why.
	positionFloors map[string]int
	// keepIDs returns the IDs every sync must keep past the pool limit (the
	// league's rostered players); see SetKeepIDs.
	keepIDs func() map[string]bool
	// scoringValues resolves the league's live scoring point values, keyed
	// by internal/league/scoring.go's defaultScoringRules keys (passYards,
	// passTD, twoPt, fgMade, ...) — league.Service.CurrentScoringValues,
	// wired once by app_build.go the same way SetPunterProjections wires
	// PunterProjection. SyncNow consults it to send getNFLProjections the
	// league's actual point values explicitly (rules-audit item 4) instead
	// of riding Tank01's own generic defaults, which cover neither
	// two-point conversions nor kicking at all. Nil until wired (a test
	// that never calls SetScoringValues, or a build with no league
	// wiring) sends no scoring params beyond the pre-existing
	// pointsPerReception — byte-identical to the pre-fix request.
	scoringValues func() map[string]float64
}

var (
	defaultOnce sync.Once
	defaultSvc  *Service
	defaultErr  error
)

// Default builds (once) the process-wide fantasy pool service.
// defaultPoolLimit is FANTASY_POOL_LIMIT's default when the env var is
// unset — main.go computes it from the active league's shape via
// ScaledPoolLimit before calling this; pass <= 0 for the flat
// DefaultPoolLimitFallback (tests).
func Default(defaultPoolLimit int) (*Service, error) {
	return DefaultForSeason(defaultPoolLimit, 0)
}

// DefaultForSeason builds (once) the process-wide fantasy pool service with
// an optional league-supplied fallback season when NFL_SEASON is unset.
func DefaultForSeason(defaultPoolLimit, defaultSeason int) (*Service, error) {
	defaultOnce.Do(func() {
		defaultSvc, defaultErr = NewService(ConfigFromEnvWithSeason(defaultPoolLimit, defaultSeason))
	})
	return defaultSvc, defaultErr
}

func NewService(config Config) (*Service, error) {
	if strings.TrimSpace(config.Root) == "" {
		return nil, fmt.Errorf("fantasy cache root is required")
	}
	if config.Host == "" {
		config.Host = DefaultHost
	}
	if config.SyncInterval <= 0 {
		config.SyncInterval = 6 * time.Hour
	}
	if config.PoolLimit <= 0 {
		config.PoolLimit = 400
	}
	if config.MaxBodyBytes <= 0 {
		config.MaxBodyBytes = 32 << 20
	}
	if config.HTTPClient == nil {
		config.HTTPClient = &http.Client{Timeout: 60 * time.Second}
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	config.ScoringFormat = normalizeScoring(config.ScoringFormat)
	if err := os.MkdirAll(config.Root, 0o700); err != nil {
		return nil, fmt.Errorf("create fantasy cache: %w", err)
	}
	service := &Service{
		config: config,
		client: &tank01Client{
			host:    config.Host,
			apiKey:  config.APIKey,
			baseURL: config.BaseURL,
			client:  config.HTTPClient,
			maxBody: config.MaxBodyBytes,
		},
		now:     config.Now,
		mode:    "offline",
		players: OfflinePool(),
		version: 1,
	}
	service.loadCache()
	return service, nil
}

// Enabled reports whether this service can reach Tank01: either directly
// with a key, or through a shared relay (TANK01_BASE_URL) that holds the
// key on its own side. A relay-mode instance carries no key of its own
// (statrelay-topology deviation, tank01.go get()), so BaseURL alone must
// also count as "can sync" — otherwise a relay-only league instance would
// stay stuck in offline mode forever despite a reachable, working relay.
func (s *Service) Enabled() bool { return s.config.APIKey != "" || s.config.BaseURL != "" }

// SetPunterProjections installs the league's own punter-projection lookup
// (internal/league.PunterProjection — the embedded 2025 rescoring; the
// live Tank01 feed carries no punter projections at all). Every future
// sync (SyncNow) consults it. It also immediately re-normalizes whatever
// pool is already installed: NewService loads a cached pool from disk
// (loadCache) before this setter can possibly run, so without this
// re-normalize a cache-loaded punter would stay rankless until the next
// sync, hours later. Callers wire this once, right after Default()/
// NewService, before Start(ctx) — see app_build.go.
func (s *Service) SetPunterProjections(fn func(name, team string, requireTeam bool) (float64, bool)) {
	s.mu.Lock()
	s.punterProjections = fn
	// normalizePool mutates its argument's Player elements in place
	// (enrichPunters, the rank-assignment pass). s.players may already be
	// the exact backing array a concurrent Players() call handed to a
	// reader that is still ranging over it outside this lock, so this
	// copies before normalizing rather than mutating the shared array —
	// otherwise that reader would race with this write (finding 1; a
	// -race regression test pins this in punters_test.go).
	next := append([]Player(nil), s.players...)
	s.players = normalizePool(next, fn)
	s.version++
	s.mu.Unlock()
}

// SetPositionFloors installs mergePool's per-position minimum kept counts
// (draft-blocking fix: a deep enough ADP list can fill the whole pool
// limit before the rest tier — where every zero-ADP position, punters
// included, actually lives — ever gets truncated into it; see mergePool's
// own doc comment). Callers wire this once, right after fantasy.Default(),
// before Start(ctx) — the same order SetPunterProjections already follows
// (app_build.go).
//
// Unlike SetPunterProjections, this deliberately does NOT re-normalize
// whatever pool NewService's loadCache already installed: a cached pool
// was already truncated to its final, persisted shape before floors ever
// existed, so any position-floor backfill candidate mergePool would have
// kept is already gone from that snapshot — floors have nothing left to
// recover it from without the full pre-truncation ADP+rest merge, which
// only a real SyncNow rebuilds. Floors take effect starting with the next
// completed sync; a cache-only boot (no Tank01 key, or the first sync
// still pending) keeps serving its pre-floors snapshot until then, same
// as any other stale-cache tradeoff this service already makes.
func (s *Service) SetPositionFloors(floors map[string]int) {
	s.mu.Lock()
	s.positionFloors = floors
	s.mu.Unlock()
}

// SetCurrentWeek installs the callback SyncNow consults for the NFL week
// to request Tank01 projections for (GC-1 fix 1; see the currentWeek
// field's doc comment). Call once, before Start(ctx) — the same wiring
// order SetPunterProjections already follows (app_build.go).
func (s *Service) SetCurrentWeek(fn func() int) {
	s.mu.Lock()
	s.currentWeek = fn
	s.mu.Unlock()
}

// SetScoringValues installs the callback SyncNow consults for the
// league's live scoring point values (rules-audit item 4; see the
// scoringValues field's doc comment). Call once, before Start(ctx) — the
// same wiring order SetPunterProjections and SetCurrentWeek already
// follow (app_build.go).
func (s *Service) SetScoringValues(fn func() map[string]float64) {
	s.mu.Lock()
	s.scoringValues = fn
	s.mu.Unlock()
}

// projectionWeek resolves the week SyncNow requests Tank01 projections
// for: currentWeek() when wired and it reports a real (>= 1) week, or
// week 1 otherwise — the pre-fix default, and also the spec's own rule
// for before the season's first week is published.
func (s *Service) projectionWeek() int {
	s.mu.RLock()
	fn := s.currentWeek
	s.mu.RUnlock()
	if fn == nil {
		return 1
	}
	if week := fn(); week >= 1 {
		return week
	}
	return 1
}

// Start launches the background sync loop when a key is configured.
func (s *Service) Start(ctx context.Context) {
	s.startOnce.Do(func() {
		if !s.Enabled() {
			return
		}
		go s.syncLoop(ctx)
	})
}

func (s *Service) syncLoop(ctx context.Context) {
	s.mu.RLock()
	mode, lastSync := s.mode, s.lastSync
	s.mu.RUnlock()

	// A cache that is five hours old on a six-hour interval is fresh for only
	// one more hour. Waiting a full interval here would let it age to eleven
	// hours after a restart, so schedule the first refresh at the remaining
	// freshness TTL. An already-old or non-cache service keeps the historical
	// immediate-sync behavior.
	delay := cacheRefreshDelay(mode, lastSync, s.now(), s.config.SyncInterval)
	if delay > 0 {
		cached, _ := s.Players()
		if keptPlayersMissing(cached, s.keepSet()) {
			delay = 0
		}
	}
	if delay > 0 {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return
		case <-timer.C:
		}
	}
	var syncErr error
	loopguard.Tick(ctx, "fantasy.syncLoop", 0, func() { syncErr = s.SyncNow(ctx) })
	if syncErr != nil {
		// The retry below covers startup races; the last good cache keeps serving.
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Minute):
			loopguard.Tick(ctx, "fantasy.syncLoop", 0, func() { _ = s.SyncNow(ctx) })
		}
	}
	ticker := time.NewTicker(s.config.SyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// loopguard.Tick: a panic in one sync pass must not end pool
			// syncing for the rest of the process's life (audit item 12);
			// the next tick still runs.
			loopguard.Tick(ctx, "fantasy.syncLoop", 0, func() { _ = s.SyncNow(ctx) })
		}
	}
}

// cacheRefreshDelay returns the remaining freshness TTL for a cache loaded at
// startup. A zero result means the first sync should happen immediately. A
// future-dated cache timestamp is treated conservatively as age zero, so clock
// skew cannot postpone the first refresh beyond one normal interval.
func cacheRefreshDelay(mode string, lastSync, now time.Time, interval time.Duration) time.Duration {
	if mode != "cache" || lastSync.IsZero() || interval <= 0 {
		return 0
	}
	age := now.Sub(lastSync)
	if age < 0 {
		age = 0
	}
	if age >= interval {
		return 0
	}
	return interval - age
}

// SyncNow fetches the player list, ADP, projections, news, and byes, merges
// them into one pool, and persists it. Partial upstream failures keep the
// fields that did arrive; a failed player list aborts the swap.
func (s *Service) SyncNow(ctx context.Context) error {
	if !s.Enabled() {
		return fmt.Errorf("fantasy sync requires TANK01_API_KEY")
	}
	var problems []error

	listRaw, err := s.client.get(ctx, "getNFLPlayerList", nil)
	if err != nil {
		return s.recordError(fmt.Errorf("player list: %w", err))
	}
	base := parsePlayerList(listRaw)
	if len(base) == 0 {
		return s.recordError(fmt.Errorf("player list: no fantasy players parsed"))
	}

	var adp []adpEntry
	if raw, err := s.client.get(ctx, "getNFLADP", map[string]string{
		"adpType": adpType(s.config.ScoringFormat),
		"adpDate": s.now().UTC().Format("20060102"),
	}); err != nil {
		problems = append(problems, fmt.Errorf("adp: %w", err))
	} else {
		adp = parseADP(raw)
	}

	// week (GC-1 fix 1) is the current NFL week, resolved from the mirrored
	// nflverse schedule (see the currentWeek field's doc comment) rather
	// than the old hard-coded "1" — a week-N sync now requests week-N
	// projections. Week 1 stays the request before the season's first
	// week is published (projectionWeek's own fallback rule).
	week := s.projectionWeek()
	// scoringParams (rules-audit item 4) sends the league's own scoring
	// values for every rule Tank01's getNFLProjections accepts explicitly
	// instead of riding Tank01's own generic per-format defaults, which
	// happen to match this league's offense rules only by coincidence and
	// cover two-point conversions, kicking, and defense not at all. See
	// scoringValues' and tank01ScoringParams' own doc comments.
	s.mu.RLock()
	scoringValuesFn := s.scoringValues
	s.mu.RUnlock()
	var scoringValues map[string]float64
	if scoringValuesFn != nil {
		scoringValues = scoringValuesFn()
	}
	projectionParams := map[string]string{
		"week":               strconv.Itoa(week),
		"archiveSeason":      strconv.Itoa(s.config.Season),
		"pointsPerReception": pointsPerReception(s.config.ScoringFormat),
	}
	for key, value := range tank01ScoringParams(scoringValues) {
		projectionParams[key] = value
	}
	projections := map[string]projEntry{}
	if raw, err := s.client.get(ctx, "getNFLProjections", projectionParams); err != nil {
		problems = append(problems, fmt.Errorf("projections: %w", err))
	} else {
		projections = parseProjections(raw, s.config.ScoringFormat)
	}

	news := map[string]string{}
	if raw, err := s.client.get(ctx, "getNFLNews", map[string]string{
		"fantasyNews": "true", "maxItems": "60",
	}); err != nil {
		problems = append(problems, fmt.Errorf("news: %w", err))
	} else {
		news = parseNews(raw)
	}

	byes := map[string]int{}
	if raw, err := s.client.get(ctx, "getNFLTeams", nil); err != nil {
		problems = append(problems, fmt.Errorf("teams: %w", err))
	} else {
		byes = parseTeamByes(raw, s.config.Season)
	}

	s.mu.RLock()
	punterProjection := s.punterProjections
	floors := s.positionFloors
	s.mu.RUnlock()
	pool := mergePoolKeeping(base, adp, projections, news, byes, s.config.PoolLimit, punterProjection, floors, s.keepSet())
	if len(pool) == 0 {
		return s.recordError(fmt.Errorf("merged pool is empty"))
	}

	now := s.now().UTC()
	s.mu.Lock()
	s.players = pool
	s.version++
	s.mode = "live"
	s.lastSync = now
	s.lastErr = joinedErrors(problems)
	s.projectionWk = week
	version := s.version
	s.mu.Unlock()

	if err := s.persist(pool, now, version, week); err != nil {
		problems = append(problems, fmt.Errorf("persist: %w", err))
		s.mu.Lock()
		s.lastErr = joinedErrors(problems)
		s.mu.Unlock()
	}
	return errors.Join(problems...)
}

// mergePool builds the final ADP-ordered pool. Players with ADP sort first in
// ADP order — market consensus, never overridden here — and the rest sort by
// projection descending. Within that rest tier, a true zero/zero player (no
// ADP, no projection) is no longer ordered by name alone: a rookie carrying
// real NFL draft capital (round/overall pick, from Tank01's own draftInfo —
// see Player.DraftCapital) sorts ahead of the alphabetical tail by pick, so a
// highly drafted rookie is not indistinguishable from an anonymous camp body
// just because neither has produced a stat line yet (owner directive
// 2026-08-18 — "rookie presumed usage," ESPN-style big-board nuance). Any
// player, rookie or not, who already carries a real projection is placed by
// the branch above and can never be displaced by a rookie's draft slot. ADP
// entries missing from the player list (defenses, kickers on some feeds) are
// synthesized when they carry enough identity to draft.
//
// punterProjection (nil-safe) enriches every Position "P" candidate — via
// the shared enrichPunters helper, see its doc comment — BEFORE the
// rest-tier sort and the pool-limit truncation below, not after (finding
// 2 of the punter-rankings review): enriching only the already-truncated,
// already-sorted final slice let ScaledPoolLimit's 200-entry floor
// truncate away every live punter on a deep enough ADP/rest list before
// any of them ever got a projection, leaving zero punters in the pool and
// pausing the draft clock for any roster with a P slot. Enriching first
// means an enriched punter's real projection decides whether it survives
// the cut, exactly like every other position.
//
// floors (nil-safe) is the second, independent half of the same
// draft-blocking fix: enriching a punter's projection only decides its
// place WITHIN the rest tier, but a deep enough ADP list (Tank01's real
// feed runs 767 entries deep on the flagship, well past a 340 pool limit)
// fills the entire limit from the ranked ADP head alone — no punter ever
// carries real ADP, so the rest tier, and every punter in it, never
// enters the cut at all regardless of its enriched projection. floors
// keys a position ("P", ...) to its minimum kept count; after the normal
// pool[:limit] cut below, any floored position short of its minimum is
// backfilled from the next-best candidates of that position beyond the
// cut, in their existing order (an untouched ADP-order run through the
// ranked head, an untouched projection-descending run through the rest
// tier) — so the pool may end up longer than limit by at most the sum of
// each floor's shortfall, never shorter, and never reordered. A nil or
// zero-valued floors leaves every position's truncation exactly as it was
// before this parameter existed (app_build.go derives real floors from
// the active league's roster shape; every other existing caller, and
// every test that predates this fix, passes nil).
// mergePool is mergePoolKeeping with no keep set: the pool limit and
// position floors alone decide who stays.
func mergePool(base map[string]Player, adp []adpEntry, projections map[string]projEntry, news map[string]string, byes map[string]int, limit int, punterProjection func(name, team string, requireTeam bool) (float64, bool), floors map[string]int) []Player {
	return mergePoolKeeping(base, adp, projections, news, byes, limit, punterProjection, floors, nil)
}

// mergePoolKeeping merges the provider feeds into the pool and truncates it
// to the limit, but never drops a player whose ID is in keep: a player a
// league team rosters must always resolve, or the roster that owns him
// silently loses him (2026-09-18: Johnny Hekker, released and so
// unprojected, lost his punter slot and vanished from his roster).
func mergePoolKeeping(base map[string]Player, adp []adpEntry, projections map[string]projEntry, news map[string]string, byes map[string]int, limit int, punterProjection func(name, team string, requireTeam bool) (float64, bool), floors map[string]int, keep map[string]bool) []Player {
	ranked := make([]Player, 0, len(adp))
	seen := map[string]bool{}
	for _, entry := range adp {
		player, ok := base[entry.PlayerID]
		if !ok {
			position, valid := fantasyPositions[entry.Position]
			if !valid || entry.Name == "" {
				continue
			}
			player = Player{ID: entry.PlayerID, Name: entry.Name, Position: position, NFLTeam: entry.Team}
		}
		player.ADP = entry.ADP
		ranked = append(ranked, player)
		seen[player.ID] = true
	}
	// base is a map, and Go map iteration order is unspecified — it can
	// (and does) vary from one call to the next even within the same
	// process, not only across restarts. Collecting and sorting the keys
	// first, before ranging over the map, fixes rest's starting order so
	// the sort.SliceStable call below is fully deterministic even when it
	// hits a tie (identical Points and Name); the ID tiebreak on that call
	// is a second, independent guarantee of the same thing, so this
	// determinism holds regardless of which of the two carries it in a
	// future edit. Without both, two draft-pool page loads straddling a
	// pool sync could render the undrafted tail (defenses, kickers, deep
	// bench players — the ones with no ADP entry) in a different order.
	ids := make([]string, 0, len(base))
	for id := range base {
		if !seen[id] {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	rest := make([]Player, 0, len(ids))
	for _, id := range ids {
		rest = append(rest, base[id])
	}

	// rankedCount marks the boundary inside pool below: [0:rankedCount] is
	// the ADP-ranked head (market order, untouched by the rest-tier sort),
	// [rankedCount:] is the rest tier. Combining into one slice up front —
	// rather than assigning fields and enriching ranked and rest
	// separately — lets enrichPunters see every live "P" candidate in one
	// pass, so its surname-collision guard (finding 3) can never miss a
	// collision split across the two.
	rankedCount := len(ranked)
	pool := append(ranked, rest...)

	// Projection/ProjStats/ByeWeek/News do not depend on final pool
	// position, so every candidate gets them up front, before
	// enrichPunters and the rest-tier sort below — not after the
	// pool-limit truncation, per this function's own doc comment.
	for index := range pool {
		player := &pool[index]
		player.Projection = projections[player.ID].Points
		player.ProjStats = projections[player.ID].Stats
		player.ByeWeek = byes[player.NFLTeam]
		if headline, ok := news[player.ID]; ok {
			player.News = headline
		} else if headline, ok := news[player.Name]; ok {
			player.News = headline
		}
	}
	enrichPunters(pool, punterProjection)

	rest = pool[rankedCount:]
	sort.SliceStable(rest, restLess(rest))

	if len(pool) > limit {
		full := pool
		pool = backfillPositionFloors(pool, limit, floors)
		pool = appendKeptPlayers(pool, full, keep)
	}
	for index := range pool {
		if pool[index].ADP > 0 {
			pool[index].ADPRank = index + 1
		}
	}
	assignPunterRanks(pool)
	return pool
}

// backfillPositionFloors cuts pool to limit, then restores just enough
// beyond-the-cut candidates to bring every floored position back up to its
// minimum — mergePool's own doc comment ("floors") has the full rationale.
// pool arrives here already ordered exactly as mergePool builds it: an
// ADP-order ranked head, then a projection-descending rest tier. kept is
// an explicit copy of pool[:limit], not a re-slice of pool sharing its
// backing array: pool[:limit] and pool[limit:] (below, "beyond") alias the
// same underlying array. A range loop that reads each "beyond" element
// before this function's own append can write to it happens to stay safe
// even against a bare re-slice (each append's write index never outruns
// the read index the same iteration already consumed), but that safety is
// an artifact of today's specific read-then-append shape, not something
// this function's contract promises to preserve. The explicit copy costs
// one allocation per truncating call and removes the dependency on that
// argument entirely, so a future rewrite (an index-based loop, a
// pre-fetched slice, reordered read/write within an iteration) cannot
// silently reopen it.
func backfillPositionFloors(pool []Player, limit int, floors map[string]int) []Player {
	kept := append([]Player(nil), pool[:limit]...)
	if len(floors) == 0 {
		return kept
	}
	counts := make(map[string]int, len(floors))
	for _, player := range kept {
		if floors[player.Position] > 0 {
			counts[player.Position]++
		}
	}
	for _, candidate := range pool[limit:] {
		floor := floors[candidate.Position]
		if floor <= 0 || counts[candidate.Position] >= floor {
			continue
		}
		kept = append(kept, candidate)
		counts[candidate.Position]++
	}
	return kept
}

// enrichPunters applies punterProjection to every Position "P" player in
// pool that does not already carry a nonzero Projection — the ONE
// enrichment pass mergePool (before its own rest-tier sort and pool-limit
// truncation — see its doc comment) and normalizePool (an already-
// installed pool: the cache-load and SetPunterProjections paths) both
// call, so the two paths can never drift apart. requireTeam is computed
// once per call, from the SAME pool slice about to be walked
// (puntersNeedingTeamMatch): true for any last name shared by more than
// one live "P" player already in pool — a live-pool surname collision
// (finding 3 of the punter-rankings review; the embedded asset's own 35
// surnames are unique, but common surnames like Taylor or Martin genuinely
// recur among real live punters) — false for a last name unique in pool,
// so a punter who has since changed teams still resolves by last name
// alone. A nil punterProjection is a no-op: normalizePool's caller-side
// ranking pass still runs over whatever punters already carry a nonzero
// Projection.
//
// mergePool calls this on the wider, pre-truncation merge output;
// normalizePool calls this on an already-final, previously-truncated
// installed pool. Because puntersNeedingTeamMatch, below, is always
// computed from the exact slice its caller hands it — never from a
// separately tracked set — this is the single code path finding 2 of the
// punter-rankings review asks for, not two implementations that could
// drift apart. A punter cut by an earlier truncation cannot be a live
// collision partner for a caller that never sees it again either, so this
// scope difference changes no visible rank.
// clearFreeAgentProjections zeroes any projection a free agent carries: a
// player no club rosters has no game this week, so neither last season's
// punter average nor a stray provider value may stand in for one.
func clearFreeAgentProjections(pool []Player) {
	for index := range pool {
		if pool[index].NFLTeam == FreeAgentTeam {
			pool[index].Projection = 0
			pool[index].ProjStats = nil
		}
	}
}

func enrichPunters(pool []Player, punterProjection func(name, team string, requireTeam bool) (float64, bool)) {
	if punterProjection == nil {
		return
	}
	collisions := puntersNeedingTeamMatch(pool)
	for index := range pool {
		player := &pool[index]
		if player.Position != "P" || player.Projection != 0 || player.NFLTeam == FreeAgentTeam {
			continue
		}
		requireTeam := collisions[punterSurname(player.Name)]
		if perGame, ok := punterProjection(player.Name, player.NFLTeam, requireTeam); ok {
			player.Projection = perGame
		}
	}
}

// puntersNeedingTeamMatch returns the set of last names (upper-cased)
// shared by more than one Position "P" player in pool — enrichPunters'
// live-pool surname-collision guard.
func puntersNeedingTeamMatch(pool []Player) map[string]bool {
	counts := map[string]int{}
	for _, player := range pool {
		if player.Position != "P" {
			continue
		}
		surname := punterSurname(player.Name)
		if surname == "" {
			continue
		}
		counts[surname]++
	}
	collisions := make(map[string]bool, len(counts))
	for surname, count := range counts {
		if count > 1 {
			collisions[surname] = true
		}
	}
	return collisions
}

// punterSuffixes lists the trailing generational/name suffixes
// punterSurname strips before taking the last token, with or without a
// trailing period (for example both "III" and "III."), case-insensitive
// — the EXACT mirror of internal/league/punters_hist.go's own
// punterSuffixes var and lastWord loop. Keep the two lists and loops
// identical by hand: TestPunterSurnameStripsGenerationalSuffix here and
// league's TestLastWordAgreesWithPunterSurnameSuffixTable pin both against
// the same table literal (finding 1 of the punter-rankings review).
var punterSuffixes = map[string]bool{
	"JR": true, "SR": true, "II": true, "III": true, "IV": true,
}

// punterSurname extracts a player's collision key: the last
// space-separated, upper-cased token of name, skipping a trailing
// generational suffix (see punterSuffixes) — enrichPunters' own collision
// key, and the EXACT mirror of internal/league/punters_hist.go's lastWord.
// This package has no dependency on internal/league (app_build.go wires
// the two together at the top), so the live-pool collision check needs
// its own minimal tokenization rather than importing league's lastWord —
// but that tokenization must strip the same suffixes lastWord does.
// Before this suffix strip, "AJ Cole III" tokenized as "III", not "COLE":
// a second live Cole on another team shared no collision key with him at
// all (no collision flagged, so the second Cole silently inherited the
// first Cole's projection and rank), and an unrelated "Bo Taylor III"
// collided with him falsely on "III" (a moved punter lost his own rank) —
// finding 1 of the punter-rankings review. A drift between this loop and
// lastWord's is exactly the bug the two sides' lockstep tests exist to
// catch.
func punterSurname(name string) string {
	fields := strings.Fields(name)
	for len(fields) > 0 {
		last := strings.ToUpper(strings.TrimSuffix(fields[len(fields)-1], "."))
		if !punterSuffixes[last] {
			break
		}
		fields = fields[:len(fields)-1]
	}
	if len(fields) == 0 {
		return ""
	}
	return strings.ToUpper(fields[len(fields)-1])
}

// assignPunterRanks assigns PunterRank 1..N, in final pool order, to every
// Position "P" player carrying a real (nonzero) Projection — shared by
// mergePool and normalizePool so the two paths can never disagree on
// where a punter's rank comes from. A hook-missed punter has nothing to
// rank by, sits in the same anonymous zero/zero tier as any other
// stats-less camp body, and keeps PunterRank at zero so playerMap
// (internal/league) renders "—" for it rather than a falsely precise
// number.
func assignPunterRanks(pool []Player) {
	punterRank := 0
	for index := range pool {
		if pool[index].Position == "P" && pool[index].Projection > 0 {
			punterRank++
			pool[index].PunterRank = punterRank
		}
	}
}

// restLess builds mergePool's (and normalizePool's) rest-tier comparator:
// projection descending, and — on a true zero/zero tie only — a rookie's
// NFL draft capital ahead of the alphabetical fallback (see mergePool's doc
// comment for the full rationale). Both callers assign Player.Projection to
// every rest-tier candidate — including a punter enrichPunters just
// resolved — before this runs, so there is exactly one comparator reading
// exactly one field; the two sorts can never silently drift apart.
func restLess(rest []Player) func(i, j int) bool {
	return func(i, j int) bool {
		left, right := rest[i].Projection, rest[j].Projection
		if left != right {
			return left > right
		}
		if left == 0 {
			leftPick, leftHasCapital := rest[i].DraftCapital()
			rightPick, rightHasCapital := rest[j].DraftCapital()
			if leftHasCapital != rightHasCapital {
				return leftHasCapital
			}
			if leftHasCapital && leftPick != rightPick {
				return leftPick < rightPick
			}
		}
		if rest[i].Name != rest[j].Name {
			return rest[i].Name < rest[j].Name
		}
		return rest[i].ID < rest[j].ID
	}
}

// normalizePool applies the punter-projection hook to any pool about to be
// installed as the live pool — an existing pool re-normalized the moment
// SetPunterProjections wires the hook (covering a cache load, which
// happens before that setter can run — see its doc comment). It shares
// enrichPunters, restLess, and assignPunterRanks with mergePool (finding 2
// of the punter-rankings review) so the sync path and the cache/setter
// path can never drift apart: a Position "P" player carrying no
// projection gets one from punterProjection, on the SAME per-game scale
// every other position's Projection already carries (Tank01's
// getNFLProjections is called with week=1 — see SyncNow — so Projection is
// always one week's worth of points, never a season total; PunterProjection's
// TotalPts/Games division matches that scale). The rest tier is then
// re-sorted so an enriched punter takes its earned place ahead of the true
// zero/zero camp-body tier instead of staying wherever the pre-enrichment
// alphabetical order put it. Finally, PunterRank is assigned 1..N. ADPRank
// — no punter ever carries real ADP — and every other field are left
// untouched. A nil punterProjection still runs the ranking pass (over
// whatever punters already carry a nonzero Projection), so a pool built
// before the hook existed still gets its punters labeled once this runs.
func normalizePool(pool []Player, punterProjection func(name, team string, requireTeam bool) (float64, bool)) []Player {
	clearFreeAgentProjections(pool)
	enrichPunters(pool, punterProjection)

	ranked := make([]Player, 0, len(pool))
	rest := make([]Player, 0, len(pool))
	for _, player := range pool {
		// ADP > 0, not ADPRank > 0: the same predicate mergePool's own
		// ranked head is built from (its rankedCount boundary comes from
		// every ADP entry, and parseADP drops any adp <= 0), so the two
		// splits are equivalent by construction (finding 3 of the
		// punter-rankings review) — and unlike ADPRank, ADP > 0 already
		// holds before a caller has assigned any rank at all.
		if player.ADP > 0 {
			ranked = append(ranked, player)
		} else {
			rest = append(rest, player)
		}
	}
	sort.SliceStable(rest, restLess(rest))
	pool = append(ranked, rest...)

	assignPunterRanks(pool)
	return pool
}

// Players returns the current pool and a version that changes on every swap.
func (s *Service) Players() ([]Player, int64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.players, s.version
}

func (s *Service) Status() Status {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := s.now().UTC()
	age := time.Duration(0)
	if !s.lastSync.IsZero() {
		age = now.Sub(s.lastSync)
		if age < 0 {
			age = 0
		}
	}
	positions := make(map[string]int, 6)
	withADP, withProj, withBye := 0, 0, 0
	for _, player := range s.players {
		positions[player.Position]++
		if player.ADPRank > 0 {
			withADP++
		}
		if player.Projection > 0 {
			withProj++
		}
		if player.ByeWeek > 0 {
			withBye++
		}
	}
	return Status{
		Enabled:        s.Enabled(),
		Provider:       "Tank01 (RapidAPI)",
		Mode:           s.mode,
		State:          playerPoolState(s.mode, len(s.players), s.lastSync, s.lastErr, now, s.config.SyncInterval),
		Scoring:        s.config.ScoringFormat,
		Players:        len(s.players),
		PoolLimit:      s.config.PoolLimit,
		Positions:      positions,
		WithADP:        withADP,
		WithProj:       withProj,
		WithBye:        withBye,
		ProjectionWeek: s.projectionWk,
		Requests:       int(s.client.requests.Load()),
		LastSync:       s.lastSync,
		Age:            age,
		FreshFor:       s.config.SyncInterval,
		LastError:      s.lastErr,
	}
}

// playerPoolState turns transport/cache provenance into the one user-facing
// freshness vocabulary shared by every Gridiron surface. A usable snapshot
// survives source trouble: an error is degraded, an old success is stale,
// and only the embedded fallback is offline. "Live" is reserved for a
// successful source refresh still inside the declared sync interval.
func playerPoolState(mode string, players int, lastSync time.Time, lastErr string, now time.Time, freshFor time.Duration) string {
	if players == 0 {
		return "unavailable"
	}
	if mode == "offline" || mode == "demo" {
		return "offline"
	}
	if lastErr != "" {
		return "degraded"
	}
	if lastSync.IsZero() {
		return "stale"
	}
	age := now.Sub(lastSync)
	if age < 0 {
		age = 0
	}
	if freshFor <= 0 || age > freshFor {
		return "stale"
	}
	switch mode {
	case "live":
		return "live"
	case "cache":
		return "cached"
	case "stale":
		return "stale"
	default:
		return "unavailable"
	}
}

// recordError mirrors internal/openstats/service.go's recordDatasetError:
// every hard failure overwrites lastErr, and, when the pool is currently
// reporting raw mode "live", demotes that provenance to "stale". A pool
// loaded from disk keeps raw mode "cache" so operators can still see where
// it came from; Status.State independently reports both cases as degraded
// while a last-good snapshot remains usable.
func (s *Service) recordError(err error) error {
	s.mu.Lock()
	s.lastErr = err.Error()
	if s.mode == "live" {
		s.mode = "stale"
	}
	s.mu.Unlock()
	return err
}

type poolCache struct {
	SchemaVersion int       `json:"schemaVersion"`
	Provider      string    `json:"provider"`
	Scoring       string    `json:"scoring"`
	SyncedAt      time.Time `json:"syncedAt"`
	Players       []Player  `json:"players"`
	// ProjectionWeek (GC-1 fix 1) is the NFL week this snapshot's
	// projections were requested for. Purely additive: a cache written
	// before this field existed decodes it to zero, which loadCache below
	// treats as honestly unknown rather than guessing week 1.
	ProjectionWeek int `json:"projectionWeek,omitempty"`
}

func (s *Service) cachePath() string {
	return filepath.Join(s.config.Root, "players.json")
}

func (s *Service) loadCache() {
	raw, err := os.ReadFile(s.cachePath())
	if err != nil {
		return
	}
	var cache poolCache
	if err := json.Unmarshal(raw, &cache); err != nil {
		return
	}
	if cache.SchemaVersion != SchemaVersion || cache.Scoring != s.config.ScoringFormat || len(cache.Players) == 0 {
		return
	}
	s.mu.Lock()
	s.players = cache.Players
	s.version++
	s.mode = "cache"
	s.lastSync = cache.SyncedAt
	s.projectionWk = cache.ProjectionWeek
	s.mu.Unlock()
}

func (s *Service) persist(pool []Player, syncedAt time.Time, _ int64, projectionWeek int) error {
	encoded, err := json.MarshalIndent(poolCache{
		SchemaVersion:  SchemaVersion,
		Provider:       "tank01",
		Scoring:        s.config.ScoringFormat,
		SyncedAt:       syncedAt,
		Players:        pool,
		ProjectionWeek: projectionWeek,
	}, "", "  ")
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(s.config.Root, ".players-*.json")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(encoded); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, s.cachePath())
}

func joinedErrors(problems []error) string {
	if len(problems) == 0 {
		return ""
	}
	parts := make([]string, 0, len(problems))
	for _, problem := range problems {
		message := problem.Error()
		if len(message) > 160 {
			message = message[:160]
		}
		parts = append(parts, message)
	}
	return strings.Join(parts, "; ")
}

// appendKeptPlayers adds every player in full whose ID is in keep and who
// did not survive truncation into kept.
func appendKeptPlayers(kept, full []Player, keep map[string]bool) []Player {
	if len(keep) == 0 {
		return kept
	}
	present := make(map[string]bool, len(kept))
	for _, player := range kept {
		present[player.ID] = true
	}
	for _, player := range full {
		if keep[player.ID] && !present[player.ID] {
			kept = append(kept, player)
			present[player.ID] = true
		}
	}
	return kept
}

// keptPlayersMissing reports whether any ID in keep is absent from pool,
// the startup signal that a cached pool predates a roster move (or the
// keep rule itself) and must refresh now rather than an interval later.
func keptPlayersMissing(pool []Player, keep map[string]bool) bool {
	if len(keep) == 0 {
		return false
	}
	present := make(map[string]bool, len(pool))
	for _, player := range pool {
		present[player.ID] = true
	}
	for id := range keep {
		if !present[id] {
			return true
		}
	}
	return false
}

// SetKeepIDs installs the league's rostered-player lookup: every sync keeps
// those players past the pool limit, and a cached pool missing any of them
// refreshes immediately at startup. Wire it before Start (app_build.go).
func (s *Service) SetKeepIDs(fn func() map[string]bool) {
	s.mu.Lock()
	s.keepIDs = fn
	s.mu.Unlock()
}

func (s *Service) keepSet() map[string]bool {
	s.mu.RLock()
	fn := s.keepIDs
	s.mu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
}
