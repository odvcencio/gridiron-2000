package league

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Playoff DFS slate IDs, one per NFL postseason round.
const (
	PlayoffDFSSlateWC            = "wc"
	PlayoffDFSSlateDivisional    = "div"
	PlayoffDFSSlateConference    = "conf"
	PlayoffDFSSlateSuperBowl     = "sb"
	playoffDFSSlateWildCard      = "wc"
	playoffDFSSlateDivisionalID  = "div"
	playoffDFSSlateConferenceID  = "conf"
	playoffDFSSlateSuperBowlID   = "sb"
	playoffDFSStateOffline       = "offline"
	playoffDFSStateLoading       = "loading"
	playoffDFSStateReady         = "ready"
	playoffDFSArchivedAfterHours = 48
)

// PlayoffDFSSlate is one postseason round a Playoff DFS entry can be built
// for. MaxPerTeam caps how many slots in that round may come from a single
// NFL team (the team-stack rule), widening as fewer teams remain each week.
type PlayoffDFSSlate struct {
	ID         string
	Label      string
	Week       int
	MaxPerTeam int
}

// PlayoffDFSSlotDef is one positional slot in a Playoff DFS lineup. Positions
// lists every pool position eligible for the slot; Position is the display
// form (a single position, or "RB/WR/TE" for the flex).
type PlayoffDFSSlotDef struct {
	ID        string
	Label     string
	Position  string
	Positions []string
}

// PlayoffDFSSlotDefinition is an alias for PlayoffDFSSlotDef.
type PlayoffDFSSlotDefinition = PlayoffDFSSlotDef

// PlayoffDFSSlot is an alias for PlayoffDFSSlotDef.
type PlayoffDFSSlot = PlayoffDFSSlotDef

// PlayoffDFSSlates is the four-round postseason slate table, in order.
var PlayoffDFSSlates = []PlayoffDFSSlate{
	{ID: "wc", Label: "Wild Card", Week: 19, MaxPerTeam: 3},
	{ID: "div", Label: "Divisional", Week: 20, MaxPerTeam: 4},
	{ID: "conf", Label: "Conference", Week: 21, MaxPerTeam: 5},
	{ID: "sb", Label: "Super Bowl", Week: 22, MaxPerTeam: 6},
}

var playoffDFSSlates = PlayoffDFSSlates

// PlayoffDFSSlotDefs is the nine-slot lineup shape, in display order. All
// six fantasy positions — including K and DST — are eligible somewhere.
var PlayoffDFSSlotDefs = []PlayoffDFSSlotDef{
	{ID: "QB", Label: "QB", Position: "QB", Positions: []string{"QB"}},
	{ID: "RB1", Label: "RB1", Position: "RB", Positions: []string{"RB"}},
	{ID: "RB2", Label: "RB2", Position: "RB", Positions: []string{"RB"}},
	{ID: "WR1", Label: "WR1", Position: "WR", Positions: []string{"WR"}},
	{ID: "WR2", Label: "WR2", Position: "WR", Positions: []string{"WR"}},
	{ID: "TE", Label: "TE", Position: "TE", Positions: []string{"TE"}},
	{ID: "FLEX", Label: "FLEX", Position: "RB/WR/TE", Positions: []string{"RB", "WR", "TE"}},
	{ID: "K", Label: "K", Position: "K", Positions: []string{"K"}},
	{ID: "DST", Label: "DST", Position: "DST", Positions: []string{"DST"}},
}

var playoffDFSSlotDefs = PlayoffDFSSlotDefs

// playoffDFSEligiblePositions is the set of pool positions that can play in
// any Playoff DFS slot.
var playoffDFSEligiblePositions = map[string]bool{
	"QB": true, "RB": true, "WR": true, "TE": true, "K": true, "DST": true,
}

// SetPlayoffDFSSource attaches the Playoff DFS feed. Call it once during
// startup, before the server accepts requests, beside SetBlitzSource. Never
// calling it leaves the playoff DFS surfaces in their honest offline state.
func (s *Service) SetPlayoffDFSSource(source PlayoffDFSSource) {
	s.poolMu.Lock()
	s.playoffDFSFn = source
	s.poolMu.Unlock()
}

// playoffDFSSnapshot returns the current snapshot, or the zero value when no
// source is attached.
func (s *Service) playoffDFSSnapshot() (PlayoffDFSSnapshot, bool) {
	s.poolMu.Lock()
	source := s.playoffDFSFn
	s.poolMu.Unlock()
	if source == nil {
		return PlayoffDFSSnapshot{}, false
	}
	return source(), true
}

// PlayoffDFSHealth returns the current source health. With no source
// attached it reports the honest offline state rather than inventing a feed.
func (s *Service) PlayoffDFSHealth() PlayoffDFSHealth {
	snapshot, attached := s.playoffDFSSnapshot()
	return playoffDFSHealthFromSnapshot(snapshot, attached, s.clock())
}

// playoffDFSHealthFromSnapshot normalizes a snapshot's health the way
// BlitzHealthFromSnapshot normalizes Blitz's: explicit source-provided
// fields win, and anything the source left zero is inferred from the games
// and stats it actually shipped, so a bare fixture snapshot still reads as
// ready instead of loading forever.
func playoffDFSHealthFromSnapshot(snapshot PlayoffDFSSnapshot, attached bool, now time.Time) PlayoffDFSHealth {
	if !attached {
		return PlayoffDFSHealth{
			Enabled:    false,
			State:      playoffDFSStateOffline,
			SourceNote: "playoff dfs source not configured",
		}
	}
	health := snapshot.Health
	if health.GameCount == 0 {
		health.GameCount = len(snapshot.Games)
	}
	if health.FinalGames == 0 {
		for _, game := range snapshot.Games {
			if game.Final {
				health.FinalGames++
			}
		}
	}
	if _, ok := playoffDFSSlateByID(health.ActiveSlate); !ok {
		health.ActiveSlate = playoffDFSActiveSlate(snapshot.Games, now)
	}
	if health.State == "" {
		if len(snapshot.Games) > 0 || len(snapshot.Stats) > 0 {
			health.State = playoffDFSStateReady
		} else {
			health.State = playoffDFSStateLoading
		}
	}
	if health.State != playoffDFSStateOffline && health.State != "disabled" {
		// An attached source is an enabled source; only an explicit
		// offline/disabled state turns it off.
		health.Enabled = true
	}
	return health
}

func playoffDFSHealthMap(health PlayoffDFSHealth) map[string]any {
	return map[string]any{
		"enabled":      health.Enabled,
		"state":        health.State,
		"active_slate": health.ActiveSlate,
		"last_attempt": formatBlitzHealthTime(health.LastAttempt),
		"last_success": formatBlitzHealthTime(health.LastSuccess),
		"error":        health.SafeError,
		"safe_error":   health.SafeError,
		"source_note":  health.SourceNote,
		"game_count":   health.GameCount,
		"final_games":  health.FinalGames,
	}
}

// playoffDFSSlateByID resolves a slate ID (case-insensitively) to its
// definition.
func playoffDFSSlateByID(id string) (PlayoffDFSSlate, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, slate := range PlayoffDFSSlates {
		if slate.ID == id {
			return slate, true
		}
	}
	return PlayoffDFSSlate{}, false
}

func validPlayoffDFSSlate(id string) bool {
	_, ok := playoffDFSSlateByID(id)
	return ok
}

func playoffDFSSlateLabel(id string) string {
	if slate, ok := playoffDFSSlateByID(id); ok {
		return slate.Label
	}
	return ""
}

// playoffDFSSlotByID resolves a slot ID to its definition, accepting any
// case ("rb1" names the RB1 slot).
func playoffDFSSlotByID(id string) (PlayoffDFSSlotDef, bool) {
	id = strings.ToUpper(strings.TrimSpace(id))
	for _, def := range PlayoffDFSSlotDefs {
		if def.ID == id {
			return def, true
		}
	}
	return PlayoffDFSSlotDef{}, false
}

// normalizePlayoffDFSPosition folds a pool position onto the canonical
// six-position vocabulary, so feed spellings like "DEF" still land in the
// DST slot.
func normalizePlayoffDFSPosition(position string) string {
	switch strings.ToUpper(strings.TrimSpace(position)) {
	case "DEF", "D/ST", "DST":
		return "DST"
	case "PK":
		return "K"
	default:
		return strings.ToUpper(strings.TrimSpace(position))
	}
}

// playoffDFSSlotEligible reports whether a player at playerPosition may
// occupy def.
func playoffDFSSlotEligible(def PlayoffDFSSlotDef, playerPosition string) bool {
	pos := normalizePlayoffDFSPosition(playerPosition)
	for _, eligible := range def.Positions {
		if pos == eligible {
			return true
		}
	}
	return false
}

// playoffDFSCanonicalTeam folds common abbreviation aliases (the feed and
// the pool do not always spell relocated franchises alike) onto one form
// for game lookup.
func playoffDFSCanonicalTeam(team string) string {
	switch strings.ToUpper(strings.TrimSpace(team)) {
	case "WSH":
		return "WAS"
	case "LA", "STL":
		return "LAR"
	case "OAK":
		return "LV"
	case "SD":
		return "LAC"
	default:
		return strings.ToUpper(strings.TrimSpace(team))
	}
}

// playoffDFSGamesForSlate filters games to one slate, sorted by kickoff
// then ID for deterministic display.
func playoffDFSGamesForSlate(games []PlayoffDFSGame, slate string) []PlayoffDFSGame {
	slate = strings.ToLower(strings.TrimSpace(slate))
	out := make([]PlayoffDFSGame, 0, len(games))
	for _, game := range games {
		if strings.ToLower(strings.TrimSpace(game.Slate)) == slate {
			out = append(out, game)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kickoff.Equal(out[j].Kickoff) {
			return out[i].ID < out[j].ID
		}
		return out[i].Kickoff.Before(out[j].Kickoff)
	})
	return out
}

// playoffDFSGameForTeam finds the slate game team plays in, home or away.
func playoffDFSGameForTeam(games []PlayoffDFSGame, team string) (PlayoffDFSGame, bool) {
	team = playoffDFSCanonicalTeam(team)
	for _, game := range games {
		if playoffDFSCanonicalTeam(game.Away) == team || playoffDFSCanonicalTeam(game.Home) == team {
			return game, true
		}
	}
	return PlayoffDFSGame{}, false
}

// playoffDFSGameLocked reports whether game's players are locked: kickoff
// has passed or the game is final. This is the one lock definition every
// Playoff DFS surface shares.
func playoffDFSGameLocked(game PlayoffDFSGame, now time.Time) bool {
	return game.Final || !now.Before(game.Kickoff)
}

func playoffDFSPlayerLocked(games []PlayoffDFSGame, player Player, now time.Time) bool {
	game, ok := playoffDFSGameForTeam(games, player.NFLTeam)
	if !ok {
		return true
	}
	return playoffDFSGameLocked(game, now)
}

// playoffDFSPlayerIDLocked is playoffDFSPlayerLocked by pool ID. An unknown
// player (a stale entry left over after a pool change) locks by default —
// the fail-safe side, matching blitzPlayerLocked.
func playoffDFSPlayerIDLocked(games []PlayoffDFSGame, pool playerPool, playerID string, now time.Time) bool {
	player, ok := pool.byID[playerID]
	if !ok {
		return true
	}
	return playoffDFSPlayerLocked(games, player, now)
}

// playoffDFSSlateClosed reports whether every game in the slate is final. An
// empty slate is never closed.
func playoffDFSSlateClosed(games []PlayoffDFSGame, slate string) bool {
	slateGames := playoffDFSGamesForSlate(games, slate)
	if len(slateGames) == 0 {
		return false
	}
	for _, game := range slateGames {
		if !game.Final {
			return false
		}
	}
	return true
}

func playoffDFSSuperBowlFinal(games []PlayoffDFSGame) bool {
	return playoffDFSSlateClosed(games, "sb")
}

// playoffDFSArchivedAt resolves the archive cutoff: 48 hours after the last
// Super Bowl kickoff. With no Super Bowl games loaded the cutoff is unknown
// and the contest never archives on missing data.
func playoffDFSArchivedAt(games []PlayoffDFSGame, now time.Time) time.Time {
	var last time.Time
	for _, game := range games {
		if strings.ToLower(strings.TrimSpace(game.Slate)) == "sb" && game.Kickoff.After(last) {
			last = game.Kickoff
		}
	}
	if last.IsZero() {
		return time.Time{}
	}
	return last.Add(playoffDFSArchivedAfterHours * time.Hour)
}

func playoffDFSArchived(games []PlayoffDFSGame, now time.Time) bool {
	cutoff := playoffDFSArchivedAt(games, now)
	return !cutoff.IsZero() && !now.Before(cutoff)
}

// playoffDFSActiveSlate resolves the default slate to show: the earliest
// slate with a game kicking off within the last four hours or later, else
// the latest slate with games, else the Wild Card slate.
func playoffDFSActiveSlate(games []PlayoffDFSGame, now time.Time) string {
	rank := map[string]int{"wc": 1, "div": 2, "conf": 3, "sb": 4}
	cutoff := now.Add(-4 * time.Hour)
	largest := ""
	upcoming := ""
	haveUpcoming := false
	for _, game := range games {
		slate := strings.ToLower(strings.TrimSpace(game.Slate))
		gameRank, ok := rank[slate]
		if !ok {
			continue
		}
		if largest == "" || gameRank > rank[largest] {
			largest = slate
		}
		if game.Kickoff.After(cutoff) && (!haveUpcoming || gameRank < rank[upcoming]) {
			upcoming = slate
			haveUpcoming = true
		}
	}
	if haveUpcoming {
		return upcoming
	}
	if largest != "" {
		return largest
	}
	return "wc"
}

// playoffDFSSameEmail compares two entry/viewer identities the way the
// store canonicalizes them.
func playoffDFSSameEmail(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// playoffDFSEntryFor returns the entry stored under slate for email, trying
// the exact key, its normalized form, and finally the entry's own Email
// field, so a canonicalization difference never hides a member's lineup.
func playoffDFSEntryFor(state PersistedState, slate, email string) PlayoffDFSEntry {
	byEmail := state.PlayoffDFSEntries[strings.ToLower(strings.TrimSpace(slate))]
	if entry, ok := byEmail[email]; ok {
		return entry
	}
	if normalized := normalizeEmail(email); normalized != "" {
		if entry, ok := byEmail[normalized]; ok {
			return entry
		}
	}
	for key, entry := range byEmail {
		if playoffDFSSameEmail(key, email) || playoffDFSSameEmail(entry.Email, email) {
			return entry
		}
	}
	return PlayoffDFSEntry{}
}

// normalizePlayoffDFSSlots folds a stored slots map onto canonical slot IDs
// (upper-case, trimmed, blanks dropped), so every reader agrees about which
// slot a pick occupies regardless of how it was seeded.
func normalizePlayoffDFSSlots(slots map[string]string) map[string]string {
	out := make(map[string]string, len(slots))
	for slot, playerID := range slots {
		playerID = strings.TrimSpace(playerID)
		if playerID == "" {
			continue
		}
		out[strings.ToUpper(strings.TrimSpace(slot))] = playerID
	}
	return out
}

// playoffDFSOrderedSlotIDs returns a slots map's slot IDs in lineup order
// (any non-standard IDs a legacy entry might carry sort last, by name).
func playoffDFSOrderedSlotIDs(slots map[string]string) []string {
	normalized := normalizePlayoffDFSSlots(slots)
	ordered := make([]string, 0, len(normalized))
	for _, def := range PlayoffDFSSlotDefs {
		if _, ok := normalized[def.ID]; ok {
			ordered = append(ordered, def.ID)
		}
	}
	extras := make([]string, 0)
	for slot := range normalized {
		if _, ok := playoffDFSSlotByID(slot); !ok {
			extras = append(extras, slot)
		}
	}
	sort.Strings(extras)
	return append(ordered, extras...)
}

func playoffDFSStateSnapshot(s *Service) PersistedState {
	if s.store == nil {
		return PersistedState{
			Members:           map[string]Member{},
			PlayoffDFSEntries: map[string]map[string]PlayoffDFSEntry{},
		}
	}
	return s.store.Snapshot()
}

// playoffDFSContext bundles everything a Playoff DFS surface needs, resolved
// once so the data, leaderboard, and summary builders cannot disagree about
// the viewer, the feed, or the scoring values.
type playoffDFSContext struct {
	now       time.Time
	state     PersistedState
	snapshot  PlayoffDFSSnapshot
	attached  bool
	health    PlayoffDFSHealth
	pool      playerPool
	values    map[string]float64
	viewerKey string
	admitted  bool
}

func (s *Service) playoffDFSContextFor(r *http.Request, state PersistedState) playoffDFSContext {
	if r == nil {
		r = &http.Request{URL: &url.URL{}}
	}
	now := s.clock()
	viewerKey, admitted := s.pickemViewerKeyForState(r, state)
	snapshot, attached := s.playoffDFSSnapshot()
	return playoffDFSContext{
		now:       now,
		state:     state,
		snapshot:  snapshot,
		attached:  attached,
		health:    playoffDFSHealthFromSnapshot(snapshot, attached, now),
		pool:      s.pool(),
		values:    s.currentScoringValues(),
		viewerKey: viewerKey,
		admitted:  admitted,
	}
}

func (s *Service) playoffDFSViewer(r *http.Request, state PersistedState) map[string]any {
	if r == nil {
		r = &http.Request{URL: &url.URL{}}
	}
	if _, signedIn := s.CurrentUser(r); !signedIn && len(s.Teams()) == 0 {
		// viewerForSnapshot reads Teams()[0] for a guest; with no teams
		// configured there is nothing to read, so render the same guest
		// shape with empty team fields instead of panicking.
		return map[string]any{
			"signed_in":           false,
			"demo":                s.demoMode,
			"name":                "Guest Coach",
			"email":               "",
			"initials":            "GC",
			"team_id":             "",
			"team_name":           "",
			"has_seat":            s.demoMode,
			"seat_claim_eligible": false,
			"is_commissioner":     s.demoMode,
			"is_co_manager":       false,
			"has_active_awards":   false,
			"active_awards":       []WeeklyAwardView{},
		}
	}
	return s.viewerForSnapshot(r, state)
}

// playoffDFSPlayerPoints scores one locked player's live/final stat line for
// a slate through the same scoring call every other surface uses. An
// unlocked player has no points yet — his game has not started.
func playoffDFSPlayerPoints(ctx playoffDFSContext, slate, playerID string, locked bool) (float64, []map[string]any, string) {
	if !locked {
		return 0, nil, ""
	}
	statLine := ctx.snapshot.Stats[slate][playerID]
	points := scoreStatsWithValues(statLine, ctx.values)
	rows, total := scoreBreakdownWithValues(statLine, ctx.values)
	return points, rows, total
}

func playoffDFSTeamCounts(ctx playoffDFSContext, slots map[string]string) map[string]int {
	counts := map[string]int{}
	for _, playerID := range normalizePlayoffDFSSlots(slots) {
		if player, ok := ctx.pool.byID[playerID]; ok && player.NFLTeam != "" {
			counts[strings.ToUpper(strings.TrimSpace(player.NFLTeam))]++
		}
	}
	return counts
}

func playoffDFSPlayerDetail(player Player) string {
	detail := player.NFLTeam
	if player.Injury != "" {
		detail += " · " + player.Injury
	}
	return detail
}

func playoffDFSJersey(player Player) string {
	if player.Jersey != "" {
		return "#" + player.Jersey
	}
	return ""
}

// playoffDFSSlotMaps renders the viewer's own entry as all nine lineup
// slots in order, empty ones included. The viewer's own picks are never
// hidden — only another entrant's unlocked pick is (see
// playoffDFSLeaderboardMaps).
func (s *Service) playoffDFSSlotMaps(ctx playoffDFSContext, slate string, slateGames []PlayoffDFSGame, entry PlayoffDFSEntry, canEdit bool) []map[string]any {
	slots := normalizePlayoffDFSSlots(entry.Slots)
	counts := playoffDFSTeamCounts(ctx, slots)
	out := make([]map[string]any, 0, len(PlayoffDFSSlotDefs))
	for _, def := range PlayoffDFSSlotDefs {
		playerID := slots[def.ID]
		player, known := ctx.pool.byID[playerID]
		locked := playerID != "" && playoffDFSPlayerIDLocked(slateGames, ctx.pool, playerID, ctx.now)
		points := 0.0
		var rows []map[string]any
		var breakdownTotal string
		if locked {
			points, rows, breakdownTotal = playoffDFSPlayerPoints(ctx, slate, playerID, true)
		}
		position := def.Position
		if known {
			position = player.Position
		}
		name := ""
		nflTeam := ""
		detail := ""
		jersey := ""
		headshot := ""
		injury := ""
		if known {
			name = player.Name
			nflTeam = player.NFLTeam
			detail = playoffDFSPlayerDetail(player)
			jersey = playoffDFSJersey(player)
			headshot = player.Headshot
			injury = player.Injury
		}
		var playerMapAny any
		if playerID != "" && known {
			playerMapAny = map[string]any{
				"id":              player.ID,
				"name":            player.Name,
				"position":        player.Position,
				"nfl_team":        player.NFLTeam,
				"team":            player.NFLTeam,
				"detail":          detail,
				"jersey":          jersey,
				"headshot":        headshot,
				"has_headshot":    headshot != "",
				"injury":          injury,
				"locked":          locked,
				"points":          fmt.Sprintf("%.1f", points),
				"points_value":    points,
				"has_breakdown":   len(rows) > 0,
				"breakdown":       rows,
				"breakdown_total": breakdownTotal,
			}
		}
		out = append(out, map[string]any{
			"slot":               def.ID,
			"slot_id":            def.ID,
			"id":                 playerID,
			"label":              def.Label,
			"position":           position,
			"player_position":    playerPositionOrEmpty(known, player),
			"slot_position":      def.Position,
			"positions":          def.Positions,
			"eligible_positions": def.Positions,
			"player_id":          playerID,
			"player":             playerMapAny,
			"name":               name,
			"player_name":        name,
			"nfl_team":           nflTeam,
			"team":               nflTeam,
			"detail":             detail,
			"jersey":             jersey,
			"headshot":           headshot,
			"has_headshot":       known && headshot != "",
			"injury":             injury,
			"has_injury":         known && injury != "",
			"empty":              playerID == "",
			"filled":             playerID != "",
			"has_player":         playerID != "",
			"locked":             locked,
			"can_edit":           canEdit && !locked,
			"can_clear":          canEdit && playerID != "" && !locked,
			"points":             fmt.Sprintf("%.1f", points),
			"points_value":       points,
			"has_breakdown":      len(rows) > 0,
			"breakdown":          rows,
			"breakdown_total":    breakdownTotal,
			"team_count":         counts[strings.ToUpper(strings.TrimSpace(nflTeam))],
		})
	}
	return out
}

func playerPositionOrEmpty(known bool, player Player) string {
	if known {
		return player.Position
	}
	return ""
}

// playoffDFSFirstOpenSlot returns the first slot (in lineup order) that is
// empty, is not locked by a kicked-off occupant, and accepts a player at
// playerPosition. Empty slots are never locked, so in practice this is the
// first empty eligible slot; the lock check keeps the rule honest if a
// future slot shape carries a pre-filled occupant.
func playoffDFSFirstOpenSlot(slateGames []PlayoffDFSGame, pool playerPool, slots map[string]string, playerPosition string, now time.Time) (string, bool) {
	normalized := normalizePlayoffDFSSlots(slots)
	for _, def := range PlayoffDFSSlotDefs {
		if !playoffDFSSlotEligible(def, playerPosition) {
			continue
		}
		occupant := normalized[def.ID]
		if occupant == "" {
			return def.ID, true
		}
		if !playoffDFSPlayerIDLocked(slateGames, pool, occupant, now) {
			// Occupied but editable: not an "empty" slot, so keep
			// looking rather than displacing the occupant.
			continue
		}
	}
	return "", false
}

// playoffDFSSlotLocked reports whether the player currently occupying slot
// (if any) is locked. An empty slot is never locked.
func playoffDFSSlotLocked(slateGames []PlayoffDFSGame, pool playerPool, slots map[string]string, slot string, now time.Time) bool {
	occupant := normalizePlayoffDFSSlots(slots)[strings.ToUpper(strings.TrimSpace(slot))]
	if occupant == "" {
		return false
	}
	return playoffDFSPlayerIDLocked(slateGames, pool, occupant, now)
}

// playoffDFSSetSlotTarget resolves (and validates) the slot a pick lands
// in, against a slots map: an explicit slot must exist, accept the player's
// position, and not be locked by its occupant; an empty slot argument
// auto-picks the first empty unlocked eligible slot.
func playoffDFSSetSlotTarget(slateGames []PlayoffDFSGame, pool playerPool, slots map[string]string, slot, playerID, playerPosition string, now time.Time) (string, error) {
	slot = strings.ToUpper(strings.TrimSpace(slot))
	if slot != "" {
		def, ok := playoffDFSSlotByID(slot)
		if !ok {
			return "", fmt.Errorf("unknown slot")
		}
		if !playoffDFSSlotEligible(def, playerPosition) {
			return "", fmt.Errorf("that player is not eligible for that slot")
		}
		occupant := normalizePlayoffDFSSlots(slots)[def.ID]
		if occupant != "" && occupant != playerID && playoffDFSPlayerIDLocked(slateGames, pool, occupant, now) {
			return "", fmt.Errorf("that slot is locked")
		}
		return def.ID, nil
	}
	target, ok := playoffDFSFirstOpenSlot(slateGames, pool, slots, playerPosition, now)
	if !ok {
		return "", fmt.Errorf("no open slot for that position")
	}
	return target, nil
}

// playoffDFSCheckStack enforces the duplicate and team-cap rules for putting
// playerID (of NFL team playerTeam) into target, over an existing slots map.
func playoffDFSCheckStack(pool playerPool, slots map[string]string, target, playerID, playerTeam string, slate PlayoffDFSSlate) error {
	normalized := normalizePlayoffDFSSlots(slots)
	for slotID, existingID := range normalized {
		if existingID == playerID && slotID != target {
			return fmt.Errorf("that player is already in your entry (duplicate)")
		}
	}
	count := 0
	for slotID, existingID := range normalized {
		if slotID == target {
			continue
		}
		if existing, ok := pool.byID[existingID]; ok && strings.EqualFold(existing.NFLTeam, playerTeam) {
			count++
		}
	}
	if count >= slate.MaxPerTeam {
		return fmt.Errorf("at most %d players from one NFL team", slate.MaxPerTeam)
	}
	return nil
}

// PlayoffDFSSetSlot puts playerID into the viewer's slate lineup at slot
// (or, when slot is empty, the first empty unlocked eligible slot),
// enforcing in order: sign-in/admission, a known slate, the archive cutoff,
// pool membership, the player's team playing in the slate, kickoff lock,
// slot eligibility, no duplicate player across the round's slots, and the
// per-team stack cap.
func (s *Service) PlayoffDFSSetSlot(r *http.Request, slate, slot, playerID string) error {
	if r == nil {
		r = &http.Request{URL: &url.URL{}}
	}
	now := s.clock()
	state := playoffDFSStateSnapshot(s)
	viewerKey, admitted := s.pickemViewerKeyForState(r, state)
	if !admitted {
		return fmt.Errorf("sign in to enter playoff dfs")
	}
	slateDef, ok := playoffDFSSlateByID(slate)
	if !ok {
		return fmt.Errorf("unknown slate")
	}
	slate = slateDef.ID
	snapshot, _ := s.playoffDFSSnapshot()
	if playoffDFSArchived(snapshot.Games, now) {
		return fmt.Errorf("playoff dfs is archived")
	}
	playerID = strings.TrimSpace(playerID)
	if playerID == "" {
		return fmt.Errorf("choose a player from the pool")
	}
	pool := s.pool()
	player, ok := pool.byID[playerID]
	if !ok {
		return fmt.Errorf("choose a player from the pool")
	}
	slateGames := playoffDFSGamesForSlate(snapshot.Games, slate)
	game, hasGame := playoffDFSGameForTeam(slateGames, player.NFLTeam)
	if !hasGame {
		return fmt.Errorf("that player's team does not play in this slate")
	}
	if playoffDFSGameLocked(game, now) {
		return fmt.Errorf("that player's game has already kicked off")
	}
	existing := normalizePlayoffDFSSlots(playoffDFSEntryFor(state, slate, viewerKey).Slots)
	target, err := playoffDFSSetSlotTarget(slateGames, pool, existing, slot, playerID, player.Position, now)
	if err != nil {
		return err
	}
	if err := playoffDFSCheckStack(pool, existing, target, playerID, player.NFLTeam, slateDef); err != nil {
		return err
	}
	if s.store == nil {
		return fmt.Errorf("playoff dfs entries are unavailable")
	}
	return s.store.PlayoffDFSSetEntry(slate, viewerKey, now, func(slots map[string]string) error {
		// Re-resolve against the authoritative copy the store hands us:
		// a concurrent write between the checks above and this mutate
		// must not be able to duplicate a player, bust the stack cap,
		// or land in a slot that has since locked.
		current := normalizePlayoffDFSSlots(slots)
		resolved, err := playoffDFSSetSlotTarget(slateGames, pool, current, slot, playerID, player.Position, now)
		if err != nil {
			return err
		}
		if err := playoffDFSCheckStack(pool, current, resolved, playerID, player.NFLTeam, slateDef); err != nil {
			return err
		}
		for key := range slots {
			delete(slots, key)
		}
		for slotID, id := range current {
			slots[slotID] = id
		}
		slots[resolved] = playerID
		return nil
	})
}

// PlayoffDFSClearSlot removes the pick in slot from the viewer's slate
// lineup, enforcing sign-in/admission, a known slate, the archive cutoff,
// a known slot, a filled slot, and that the slot's occupant is not locked.
func (s *Service) PlayoffDFSClearSlot(r *http.Request, slate, slot string) error {
	if r == nil {
		r = &http.Request{URL: &url.URL{}}
	}
	now := s.clock()
	state := playoffDFSStateSnapshot(s)
	viewerKey, admitted := s.pickemViewerKeyForState(r, state)
	if !admitted {
		return fmt.Errorf("sign in to enter playoff dfs")
	}
	slateDef, ok := playoffDFSSlateByID(slate)
	if !ok {
		return fmt.Errorf("unknown slate")
	}
	slate = slateDef.ID
	snapshot, _ := s.playoffDFSSnapshot()
	if playoffDFSArchived(snapshot.Games, now) {
		return fmt.Errorf("playoff dfs is archived")
	}
	slotDef, ok := playoffDFSSlotByID(slot)
	if !ok {
		return fmt.Errorf("unknown slot")
	}
	pool := s.pool()
	slateGames := playoffDFSGamesForSlate(snapshot.Games, slate)
	existing := normalizePlayoffDFSSlots(playoffDFSEntryFor(state, slate, viewerKey).Slots)
	occupant := existing[slotDef.ID]
	if occupant == "" {
		return fmt.Errorf("that slot is empty")
	}
	if playoffDFSPlayerIDLocked(slateGames, pool, occupant, now) {
		return fmt.Errorf("that slot is locked")
	}
	if s.store == nil {
		return fmt.Errorf("playoff dfs entries are unavailable")
	}
	return s.store.PlayoffDFSSetEntry(slate, viewerKey, now, func(slots map[string]string) error {
		current := normalizePlayoffDFSSlots(slots)
		if current[slotDef.ID] == "" {
			return fmt.Errorf("that slot is empty")
		}
		if playoffDFSPlayerIDLocked(slateGames, pool, current[slotDef.ID], now) {
			return fmt.Errorf("that slot is locked")
		}
		for key := range slots {
			delete(slots, key)
		}
		for slotID, id := range current {
			slots[slotID] = id
		}
		delete(slots, slotDef.ID)
		return nil
	})
}

// playoffDFSStanding is one entrant's computed standing over one slate (or
// every slate, for the overall table).
type playoffDFSStanding struct {
	email       string
	total       float64
	slateTotals map[string]float64
	updatedAt   time.Time
	filled      int
}

// playoffDFSComputeStandings sums locked scoring for every entrant. When
// onlySlate is empty it sums across all four slates (the overall table);
// otherwise it sums just that slate (the per-slate leaderboard). Entrants
// with no filled slot anywhere in scope are excluded.
func (s *Service) playoffDFSComputeStandings(ctx playoffDFSContext, onlySlate string) []playoffDFSStanding {
	slateIDs := make([]string, 0, len(PlayoffDFSSlates))
	for _, slate := range PlayoffDFSSlates {
		if onlySlate == "" || slate.ID == onlySlate {
			slateIDs = append(slateIDs, slate.ID)
		}
	}
	byEmail := map[string]*playoffDFSStanding{}
	for _, slateID := range slateIDs {
		slateGames := playoffDFSGamesForSlate(ctx.snapshot.Games, slateID)
		for key, entry := range ctx.state.PlayoffDFSEntries[slateID] {
			email := strings.TrimSpace(entry.Email)
			if email == "" {
				email = strings.TrimSpace(key)
			}
			if email == "" {
				continue
			}
			standing, ok := byEmail[email]
			if !ok {
				standing = &playoffDFSStanding{email: email, slateTotals: map[string]float64{}}
				byEmail[email] = standing
			}
			if entry.UpdatedAt.After(standing.updatedAt) {
				standing.updatedAt = entry.UpdatedAt
			}
			normalized := normalizePlayoffDFSSlots(entry.Slots)
			for _, slotID := range playoffDFSOrderedSlotIDs(normalized) {
				playerID := normalized[slotID]
				standing.filled++
				if playoffDFSPlayerIDLocked(slateGames, ctx.pool, playerID, ctx.now) {
					points, _, _ := playoffDFSPlayerPoints(ctx, slateID, playerID, true)
					standing.total += points
					standing.slateTotals[slateID] += points
				}
			}
		}
	}
	standings := make([]playoffDFSStanding, 0, len(byEmail))
	for _, standing := range byEmail {
		if standing.filled > 0 {
			standings = append(standings, *standing)
		}
	}
	sort.Slice(standings, func(i, j int) bool {
		if standings[i].total != standings[j].total {
			return standings[i].total > standings[j].total
		}
		if !standings[i].updatedAt.Equal(standings[j].updatedAt) {
			return standings[i].updatedAt.Before(standings[j].updatedAt)
		}
		return standings[i].email < standings[j].email
	})
	return standings
}

// playoffDFSSharedRanks assigns competition ("1224") ranks to a sorted
// standings slice.
func playoffDFSSharedRanks(standings []playoffDFSStanding) []int {
	ranks := make([]int, len(standings))
	rank := 0
	for index, standing := range standings {
		if index == 0 || standing.total != standings[index-1].total {
			rank = index + 1
		}
		ranks[index] = rank
	}
	return ranks
}

func playoffDFSRankOf(standings []playoffDFSStanding, email string) int {
	ranks := playoffDFSSharedRanks(standings)
	for index, standing := range standings {
		if playoffDFSSameEmail(standing.email, email) {
			return ranks[index]
		}
	}
	return 0
}

func (s *Service) playoffDFSDisplay(state PersistedState, email string) (name, teamAbbr, teamID, teamName string) {
	member, _ := memberByEmail(state.Members, email)
	name = s.pickemDisplayName(member, email)
	teamID = member.TeamID
	if teamID != "" {
		teamAbbr = s.teamAbbreviation(teamID)
		for _, team := range s.Teams() {
			if team.ID == teamID {
				teamName = team.Name
				break
			}
		}
	}
	return name, teamAbbr, teamID, teamName
}

// playoffDFSLeaderboardMaps renders one slate's leaderboard. Another
// entrant's unlocked pick is hidden behind "Hidden until kickoff" — its
// player, position, and team never leave the server — while the viewer's
// own picks and every locked pick are revealed with their scoring
// breakdown.
func (s *Service) playoffDFSLeaderboardMaps(ctx playoffDFSContext, slate string, slateGames []PlayoffDFSGame) []map[string]any {
	standings := s.playoffDFSComputeStandings(ctx, slate)
	ranks := playoffDFSSharedRanks(standings)
	out := make([]map[string]any, 0, len(standings))
	for index, standing := range standings {
		entry := playoffDFSEntryFor(ctx.state, slate, standing.email)
		normalized := normalizePlayoffDFSSlots(entry.Slots)
		isViewer := ctx.admitted && playoffDFSSameEmail(standing.email, ctx.viewerKey)
		players := make([]map[string]any, 0, len(normalized))
		for _, slotID := range playoffDFSOrderedSlotIDs(normalized) {
			playerID := normalized[slotID]
			locked := playoffDFSPlayerIDLocked(slateGames, ctx.pool, playerID, ctx.now)
			if !isViewer && !locked {
				players = append(players, map[string]any{
					"slot":            slotID,
					"slot_id":         slotID,
					"id":              "",
					"player_id":       "",
					"name":            "Hidden until kickoff",
					"player_name":     "Hidden until kickoff",
					"position":        "",
					"player_position": "",
					"nfl_team":        "",
					"team":            "",
					"detail":          "Hidden until kickoff",
					"jersey":          "",
					"headshot":        "",
					"has_headshot":    false,
					"injury":          "",
					"locked":          false,
					"hidden":          true,
					"revealed":        false,
					"points":          "0.0",
					"points_value":    0.0,
					"has_breakdown":   false,
					"breakdown":       []map[string]any(nil),
					"breakdown_total": "",
				})
				continue
			}
			player, known := ctx.pool.byID[playerID]
			points := 0.0
			var rows []map[string]any
			var breakdownTotal string
			if locked {
				points, rows, breakdownTotal = playoffDFSPlayerPoints(ctx, slate, playerID, true)
			}
			name, position, nflTeam, detail, jersey, headshot, injury := "", "", "", "", "", "", ""
			if known {
				name = player.Name
				position = player.Position
				nflTeam = player.NFLTeam
				detail = playoffDFSPlayerDetail(player)
				jersey = playoffDFSJersey(player)
				headshot = player.Headshot
				injury = player.Injury
			}
			players = append(players, map[string]any{
				"slot":            slotID,
				"slot_id":         slotID,
				"id":              playerID,
				"player_id":       playerID,
				"name":            name,
				"player_name":     name,
				"position":        position,
				"player_position": position,
				"nfl_team":        nflTeam,
				"team":            nflTeam,
				"detail":          detail,
				"jersey":          jersey,
				"headshot":        headshot,
				"has_headshot":    known && headshot != "",
				"injury":          injury,
				"locked":          locked,
				"hidden":          false,
				"revealed":        true,
				"points":          fmt.Sprintf("%.1f", points),
				"points_value":    points,
				"has_breakdown":   len(rows) > 0,
				"breakdown":       rows,
				"breakdown_total": breakdownTotal,
			})
		}
		name, teamAbbr, teamID, teamName := s.playoffDFSDisplay(ctx.state, standing.email)
		updatedAt := ""
		if !standing.updatedAt.IsZero() {
			updatedAt = standing.updatedAt.UTC().Format(time.RFC3339)
		}
		out = append(out, map[string]any{
			"rank":          fmt.Sprintf("%02d", ranks[index]),
			"rank_number":   ranks[index],
			"name":          name,
			"display_name":  name,
			"email":         standing.email,
			"owner":         standing.email,
			"entrant":       standing.email,
			"team":          teamAbbr,
			"team_id":       teamID,
			"team_name":     teamName,
			"total":         fmt.Sprintf("%.1f", standing.total),
			"points":        fmt.Sprintf("%.1f", standing.total),
			"total_value":   standing.total,
			"points_value":  standing.total,
			"is_viewer":     isViewer,
			"is_self":       isViewer,
			"filled_count":  standing.filled,
			"slot_count":    standing.filled,
			"updated_at":    updatedAt,
			"players":       players,
			"slots":         players,
		})
	}
	return out
}

// playoffDFSOverallMaps renders the season standings summed across all four
// slates. The leader is flagged is_champion once every Super Bowl game is
// final — and not a moment sooner, since the Super Bowl slate can still
// move the total.
func (s *Service) playoffDFSOverallMaps(ctx playoffDFSContext) (standings []map[string]any, championEmail string, viewerIsChampion bool) {
	computed := s.playoffDFSComputeStandings(ctx, "")
	ranks := playoffDFSSharedRanks(computed)
	sbFinal := playoffDFSSuperBowlFinal(ctx.snapshot.Games)
	standings = make([]map[string]any, 0, len(computed))
	for index, standing := range computed {
		isChampion := sbFinal && ranks[index] == 1
		if isChampion && championEmail == "" {
			championEmail = standing.email
		}
		isViewer := ctx.admitted && playoffDFSSameEmail(standing.email, ctx.viewerKey)
		if isChampion && isViewer {
			viewerIsChampion = true
		}
		name, teamAbbr, teamID, teamName := s.playoffDFSDisplay(ctx.state, standing.email)
		slateTotals := map[string]any{}
		slatePointValues := map[string]float64{}
		row := map[string]any{
			"rank":         fmt.Sprintf("%02d", ranks[index]),
			"rank_number":  ranks[index],
			"name":         name,
			"display_name": name,
			"email":        standing.email,
			"owner":        standing.email,
			"entrant":      standing.email,
			"team":         teamAbbr,
			"team_id":      teamID,
			"team_name":    teamName,
			"total":        fmt.Sprintf("%.1f", standing.total),
			"points":       fmt.Sprintf("%.1f", standing.total),
			"total_value":  standing.total,
			"points_value": standing.total,
			"is_viewer":    isViewer,
			"is_self":      isViewer,
			"is_champion":  isChampion,
			"champion":     isChampion,
			"filled_count": standing.filled,
		}
		roundsEntered := 0
		for _, slate := range PlayoffDFSSlates {
			value := standing.slateTotals[slate.ID]
			slateTotals[slate.ID] = fmt.Sprintf("%.1f", value)
			slatePointValues[slate.ID] = value
			row[slate.ID+"_total"] = fmt.Sprintf("%.1f", value)
			row[slate.ID+"_points_value"] = value
			if len(normalizePlayoffDFSSlots(playoffDFSEntryFor(ctx.state, slate.ID, standing.email).Slots)) > 0 {
				roundsEntered++
			}
		}
		row["rounds_entered"] = roundsEntered
		row["slate_totals"] = slateTotals
		row["totals_by_slate"] = slateTotals
		row["slate_points"] = slatePointValues
		row["slate_points_value"] = slatePointValues
		standings = append(standings, row)
	}
	return standings, championEmail, viewerIsChampion
}

// playoffDFSPositionMatchesFilter reports whether a normalized player
// position passes a ?pos= filter, which may name a position, the FLEX
// group, a slash group, or a specific slot.
func playoffDFSPositionMatchesFilter(playerPosition, filter string) bool {
	filter = strings.ToUpper(strings.TrimSpace(filter))
	if filter == "" {
		return true
	}
	if filter == "FLEX" {
		return playerPosition == "RB" || playerPosition == "WR" || playerPosition == "TE"
	}
	if def, ok := playoffDFSSlotByID(filter); ok {
		return playoffDFSSlotEligible(def, playerPosition)
	}
	for _, part := range strings.FieldsFunc(filter, func(r rune) bool {
		return r == '/' || r == ',' || r == ' '
	}) {
		if normalizePlayoffDFSPosition(part) == playerPosition {
			return true
		}
	}
	return false
}

// PlayoffDFSData renders the /playoff-dfs page: the selected slate's slots,
// pool, games, and leaderboard, the overall four-slate standings, feed
// health, and the viewer's edit state. It reads ?slate=, ?pos=, ?slot=, and
// ?q= from the request.
func (s *Service) PlayoffDFSData(r *http.Request) map[string]any {
	if r == nil {
		r = &http.Request{URL: &url.URL{}}
	}
	now := s.clock()
	state := playoffDFSStateSnapshot(s)
	ctx := s.playoffDFSContextFor(r, state)
	query := r.URL.Query()

	selected := strings.ToLower(strings.TrimSpace(query.Get("slate")))
	if _, ok := playoffDFSSlateByID(selected); !ok {
		selected = ctx.health.ActiveSlate
		if _, ok := playoffDFSSlateByID(selected); !ok {
			selected = playoffDFSActiveSlate(ctx.snapshot.Games, now)
		}
	}
	selectedDef, _ := playoffDFSSlateByID(selected)

	targetSlot := ""
	var targetDef PlayoffDFSSlotDef
	hasTarget := false
	if def, ok := playoffDFSSlotByID(query.Get("slot")); ok {
		targetSlot = def.ID
		targetDef = def
		hasTarget = true
	}
	posParam := strings.ToUpper(strings.TrimSpace(query.Get("pos")))
	posFilter := posParam
	if posFilter == "" && hasTarget {
		if len(targetDef.Positions) == 1 {
			posFilter = targetDef.Positions[0]
		} else {
			posFilter = targetDef.ID
		}
	}
	searchQuery := strings.TrimSpace(query.Get("q"))
	if searchQuery == "" {
		searchQuery = strings.TrimSpace(query.Get("search"))
	}

	slateGames := playoffDFSGamesForSlate(ctx.snapshot.Games, selected)
	archived := playoffDFSArchived(ctx.snapshot.Games, now)
	closed := playoffDFSSlateClosed(ctx.snapshot.Games, selected)
	canEdit := ctx.admitted && !archived && !closed

	statusReason := ""
	switch {
	case archived:
		statusReason = "Archived: playoff DFS closed 48 hours after the Super Bowl kicked off."
	case !ctx.admitted:
		statusReason = "Sign in to play playoff DFS."
	case closed:
		statusReason = "This slate is closed."
	}

	entry := playoffDFSEntryFor(state, selected, ctx.viewerKey)
	ownSlots := normalizePlayoffDFSSlots(entry.Slots)
	teamCounts := playoffDFSTeamCounts(ctx, ownSlots)
	slots := s.playoffDFSSlotMaps(ctx, selected, slateGames, entry, canEdit)

	filledCount := len(ownSlots)
	myTotal := 0.0
	for _, slotMap := range slots {
		if value, ok := slotMap["points_value"].(float64); ok {
			myTotal += value
		}
	}

	// Pool: every eligible-position player whose NFL team plays in the
	// selected slate, narrowed by the target slot / position filter and the
	// search text. Pool order is preserved.
	gameByTeam := map[string]PlayoffDFSGame{}
	for _, game := range slateGames {
		gameByTeam[playoffDFSCanonicalTeam(game.Away)] = game
		gameByTeam[playoffDFSCanonicalTeam(game.Home)] = game
	}
	usedSlotByPlayer := map[string]string{}
	for slotID, playerID := range ownSlots {
		usedSlotByPlayer[playerID] = slotID
	}
	targetOccupant := ""
	targetLocked := false
	if hasTarget {
		targetOccupant = ownSlots[targetSlot]
		if targetOccupant != "" {
			targetLocked = playoffDFSPlayerIDLocked(slateGames, ctx.pool, targetOccupant, ctx.now)
		}
	}
	searchLower := strings.ToLower(searchQuery)
	poolRows := make([]map[string]any, 0)
	for _, player := range ctx.pool.players {
		playerPos := normalizePlayoffDFSPosition(player.Position)
		if !playoffDFSEligiblePositions[playerPos] {
			continue
		}
		game, plays := gameByTeam[playoffDFSCanonicalTeam(player.NFLTeam)]
		if !plays {
			continue
		}
		if hasTarget && !playoffDFSSlotEligible(targetDef, player.Position) {
			continue
		}
		if posParam != "" && !playoffDFSPositionMatchesFilter(playerPos, posParam) {
			continue
		}
		if searchLower != "" {
			haystack := strings.ToLower(player.Name + " " + player.NFLTeam + " " + player.Position)
			if !strings.Contains(haystack, searchLower) {
				continue
			}
		}
		locked := playoffDFSGameLocked(game, ctx.now)
		usedSlot, used := usedSlotByPlayer[player.ID]
		exceedsCap := false
		teamCount := 0
		for slotID, otherID := range ownSlots {
			if hasTarget && slotID == targetSlot {
				continue
			}
			if otherPlayer, ok := ctx.pool.byID[otherID]; ok && strings.EqualFold(otherPlayer.NFLTeam, player.NFLTeam) {
				teamCount++
			}
		}
		if teamCount >= selectedDef.MaxPerTeam {
			exceedsCap = true
		}
		canAdd := canEdit && !locked && !used && !exceedsCap
		if hasTarget && targetLocked && targetOccupant != player.ID {
			canAdd = false
		}
		opponent := game.Home
		if playoffDFSCanonicalTeam(player.NFLTeam) == playoffDFSCanonicalTeam(game.Away) {
			opponent = game.Home
		} else {
			opponent = game.Away
		}
		kickoff := ""
		if !game.Kickoff.IsZero() {
			kickoff = game.Kickoff.UTC().Format(time.RFC3339)
		}
		var projRows []map[string]any
		var projTotal string
		if len(player.ProjStats) > 0 {
			projRows, projTotal = scoreBreakdownWithValues(player.ProjStats, ctx.values)
		}
		rowSlot := ""
		if used {
			rowSlot = usedSlot
		} else if hasTarget {
			rowSlot = targetSlot
		}
		poolRows = append(poolRows, map[string]any{
			"id":                       player.ID,
			"player_id":                player.ID,
			"name":                     player.Name,
			"player_name":              player.Name,
			"position":                 player.Position,
			"player_position":          player.Position,
			"normalized_position":      playerPos,
			"nfl_team":                 player.NFLTeam,
			"team":                     player.NFLTeam,
			"opponent":                 opponent,
			"detail":                   playoffDFSPlayerDetail(player),
			"jersey":                   playoffDFSJersey(player),
			"headshot":                 player.Headshot,
			"has_headshot":             player.Headshot != "",
			"injury":                   player.Injury,
			"has_injury":               player.Injury != "",
			"projection":               fmt.Sprintf("%.1f", player.Projection),
			"projection_value":         player.Projection,
			"projected_points":         player.Projection,
			"projected_points_value":   player.Projection,
			"points_projection":        player.Projection,
			"points":                   fmt.Sprintf("%.1f", player.Projection),
			"points_value":             player.Projection,
			"status":                   player.Status,
			"news":                     player.News,
			"has_news":                 player.News != "",
			"adp_rank":                 player.ADPRank,
			"rank":                     playoffDFSRankLabel(player),
			"house_rank_number":        player.HouseRank,
			"locked":                   locked,
			"final":                    game.Final,
			"game_id":                  game.ID,
			"kickoff":                  kickoff,
			"matchup":                  game.Away + " @ " + game.Home,
			"can_add":                  canAdd,
			"can_select":               canAdd,
			"selectable":               canAdd,
			"eligible":                 true,
			"used":                     used,
			"selected":                 used,
			"in_entry":                 used,
			"already_selected":         used,
			"used_slot":                usedSlot,
			"slot":                     rowSlot,
			"target_slot":              targetSlot,
			"team_count":               teamCount,
			"current_team_count":       teamCounts[strings.ToUpper(strings.TrimSpace(player.NFLTeam))],
			"max_per_team":             selectedDef.MaxPerTeam,
			"exceeds_team_cap":         exceedsCap,
			"would_exceed_team_cap":    exceedsCap,
			"has_breakdown":            len(projRows) > 0,
			"breakdown":                projRows,
			"breakdown_total":          projTotal,
			"projection_breakdown":     projRows,
			"projection_breakdown_total": projTotal,
		})
	}

	// Slate table, annotated with each slate's loaded game counts and
	// whether it is the selected one.
	slates := make([]map[string]any, 0, len(PlayoffDFSSlates))
	for _, slate := range PlayoffDFSSlates {
		games := playoffDFSGamesForSlate(ctx.snapshot.Games, slate.ID)
		finalGames := 0
		for _, game := range games {
			if game.Final {
				finalGames++
			}
		}
		slates = append(slates, map[string]any{
			"id":           slate.ID,
			"label":        slate.Label,
			"name":         slate.Label,
			"week":         slate.Week,
			"max_per_team": slate.MaxPerTeam,
			"selected":     slate.ID == selected,
			"active":       slate.ID == selected,
			"is_selected":  slate.ID == selected,
			"game_count":   len(games),
			"final_games":  finalGames,
			"closed":       playoffDFSSlateClosed(ctx.snapshot.Games, slate.ID),
			"archived":     archived,
		})
	}

	location := s.LeagueLocation()
	games := make([]map[string]any, 0, len(slateGames))
	for _, game := range slateGames {
		locked := playoffDFSGameLocked(game, now)
		status := "UPCOMING"
		stateName := "open"
		switch {
		case game.Final:
			status = "FINAL"
			stateName = "final"
		case locked:
			status = "LIVE"
			stateName = "live"
		}
		kickoffDisplay := ""
		kickoff := ""
		if !game.Kickoff.IsZero() {
			kickoffDisplay = game.Kickoff.In(location).Format("Mon Jan 2 · 3:04 PM MST")
			kickoff = game.Kickoff.UTC().Format(time.RFC3339)
		}
		games = append(games, map[string]any{
			"id":              game.ID,
			"slate":           strings.ToLower(strings.TrimSpace(game.Slate)),
			"week":            game.Week,
			"label":           game.Away + " @ " + game.Home,
			"matchup":         game.Away + " @ " + game.Home,
			"away":            game.Away,
			"away_team":       game.Away,
			"home":            game.Home,
			"home_team":       game.Home,
			"away_score":      game.AwayScore,
			"home_score":      game.HomeScore,
			"scores_present":  game.ScoresPresent,
			"kickoff":         kickoff,
			"kickoff_display": kickoffDisplay,
			"locked":          locked,
			"final":           game.Final,
			"status":          status,
			"state":           stateName,
		})
	}

	leaderboard := s.playoffDFSLeaderboardMaps(ctx, selected, slateGames)
	overallStandings, championEmail, viewerIsChampion := s.playoffDFSOverallMaps(ctx)
	overallTotal := 0.0
	for _, standing := range overallStandings {
		if value, ok := standing["total_value"].(float64); ok && ctx.admitted && playoffDFSSameEmail(fmt.Sprint(standing["email"]), ctx.viewerKey) {
			overallTotal = value
		}
	}

	data := map[string]any{
		"viewer":                 s.playoffDFSViewer(r, state),
		"league":                 s.leagueMapForSnapshot(r, state),
		"health":                 playoffDFSHealthMap(ctx.health),
		"feed_offline":           !ctx.attached || ctx.health.State == playoffDFSStateOffline || ctx.health.State == "disabled",
		"enabled":                ctx.health.Enabled,
		"slates":                 slates,
		"selected_slate":         selected,
		"slate":                  selected,
		"slate_label":            selectedDef.Label,
		"selected_slate_label":   selectedDef.Label,
		"selected_week":          selectedDef.Week,
		"max_per_team":           selectedDef.MaxPerTeam,
		"active_slate":           ctx.health.ActiveSlate,
		"can_edit":               canEdit,
		"can_enter":              canEdit,
		"entry_open":             canEdit,
		"editable":               canEdit,
		"admitted":               ctx.admitted,
		"signed_in":              ctx.admitted,
		"status_reason":          statusReason,
		"can_edit_reason":        statusReason,
		"status":                 statusReason,
		"archived":               archived,
		"slate_closed":           closed,
		"slots":                  slots,
		"slots_count":            len(slots),
		"slots_empty":            filledCount == 0,
		"slots_full":             filledCount >= len(PlayoffDFSSlotDefs),
		"filled_count":           filledCount,
		"has_entry":              filledCount > 0,
		"team_counts":            teamCounts,
		"target_slot":            targetSlot,
		"pos_filter":             posFilter,
		"position_filter":        posFilter,
		"search_query":           searchQuery,
		"pool":                   poolRows,
		"pool_empty":             len(poolRows) == 0,
		"games":                  games,
		"games_empty":            len(games) == 0,
		"leaderboard":            leaderboard,
		"leaderboard_empty":      len(leaderboard) == 0,
		"overall_standings":      overallStandings,
		"overall_standings_empty": len(overallStandings) == 0,
		"my_entry_total":         fmt.Sprintf("%.1f", myTotal),
		"my_total":               fmt.Sprintf("%.1f", myTotal),
		"my_overall_total":       fmt.Sprintf("%.1f", overallTotal),
		"overall_total":          fmt.Sprintf("%.1f", overallTotal),
		"entry_count":            len(leaderboard),
		"champion_email":         championEmail,
		"is_champion":            viewerIsChampion,
		"viewer_is_champion":     viewerIsChampion,
		"viewer_email":           ctx.viewerKey,
		"email":                  ctx.viewerKey,
	}
	return data
}

func playoffDFSRankLabel(player Player) string {
	if player.ADPRank > 0 {
		return fmt.Sprintf("%03d", player.ADPRank)
	}
	if player.PunterRank > 0 {
		return fmt.Sprintf("P%02d", player.PunterRank)
	}
	return ""
}

// PlayoffDFSActiveSummary summarizes the viewer's active-slate Playoff DFS
// position for surfaces that carry a compact summary (the home page idiom):
// which slate is active, how full the viewer's lineup is, what it has
// scored, where the viewer stands overall, and whether the viewer can
// still edit.
func (s *Service) PlayoffDFSActiveSummary(r *http.Request, state PersistedState) map[string]any {
	if r == nil {
		r = &http.Request{URL: &url.URL{}}
	}
	ctx := s.playoffDFSContextFor(r, state)
	now := ctx.now

	active := ctx.health.ActiveSlate
	if _, ok := playoffDFSSlateByID(active); !ok {
		active = playoffDFSActiveSlate(ctx.snapshot.Games, now)
	}
	activeDef, _ := playoffDFSSlateByID(active)
	activeGames := playoffDFSGamesForSlate(ctx.snapshot.Games, active)
	archived := playoffDFSArchived(ctx.snapshot.Games, now)
	closed := playoffDFSSlateClosed(ctx.snapshot.Games, active)
	canEdit := ctx.admitted && !archived && !closed

	statusReason := ""
	switch {
	case archived:
		statusReason = "Archived: playoff DFS closed 48 hours after the Super Bowl kicked off."
	case !ctx.admitted:
		statusReason = "Sign in to play playoff DFS."
	case closed:
		statusReason = "This slate is closed."
	}

	entry := playoffDFSEntryFor(state, active, ctx.viewerKey)
	ownSlots := normalizePlayoffDFSSlots(entry.Slots)
	filled := len(ownSlots)
	lockedFilled := 0
	activeTotal := 0.0
	for _, playerID := range ownSlots {
		if playoffDFSPlayerIDLocked(activeGames, ctx.pool, playerID, now) {
			lockedFilled++
			points, _, _ := playoffDFSPlayerPoints(ctx, active, playerID, true)
			activeTotal += points
		}
	}

	activeStandings := s.playoffDFSComputeStandings(ctx, active)
	overallStandings := s.playoffDFSComputeStandings(ctx, "")
	overallTotal := 0.0
	activeRank := playoffDFSRankOf(activeStandings, ctx.viewerKey)
	overallRank := playoffDFSRankOf(overallStandings, ctx.viewerKey)
	sbFinal := playoffDFSSuperBowlFinal(ctx.snapshot.Games)
	isChampion := false
	if sbFinal && overallRank == 1 && len(overallStandings) > 0 && playoffDFSSameEmail(overallStandings[0].email, ctx.viewerKey) {
		isChampion = true
	}
	for _, standing := range overallStandings {
		if playoffDFSSameEmail(standing.email, ctx.viewerKey) {
			overallTotal = standing.total
		}
	}
	if activeRank == 0 {
		for _, standing := range activeStandings {
			if playoffDFSSameEmail(standing.email, ctx.viewerKey) {
				activeTotal = standing.total
			}
		}
	}

	finalGames := 0
	var nextKickoff time.Time
	for _, game := range activeGames {
		if game.Final {
			finalGames++
			continue
		}
		if game.Kickoff.After(now) && (nextKickoff.IsZero() || game.Kickoff.Before(nextKickoff)) {
			nextKickoff = game.Kickoff
		}
	}
	nextKickoffAt := ""
	if !nextKickoff.IsZero() {
		nextKickoffAt = nextKickoff.UTC().Format(time.RFC3339)
	}

	return map[string]any{
		"active_slate":            active,
		"slate":                   active,
		"selected_slate":          active,
		"slate_label":             activeDef.Label,
		"week":                    activeDef.Week,
		"max_per_team":            activeDef.MaxPerTeam,
		"enabled":                 ctx.health.Enabled,
		"feed_offline":            !ctx.attached || ctx.health.State == playoffDFSStateOffline || ctx.health.State == "disabled",
		"health":                  playoffDFSHealthMap(ctx.health),
		"state":                   ctx.health.State,
		"archived":                archived,
		"slate_closed":            closed,
		"closed":                  closed,
		"can_edit":                canEdit,
		"can_enter":               canEdit,
		"entry_open":              canEdit,
		"editable":                canEdit,
		"admitted":                ctx.admitted,
		"signed_in":               ctx.admitted,
		"status_reason":           statusReason,
		"can_edit_reason":         statusReason,
		"has_entry":               filled > 0,
		"filled_count":            filled,
		"slots_filled":            filled,
		"filled_slots":            filled,
		"slot_count":              filled,
		"slots_count":             filled,
		"empty_count":             len(PlayoffDFSSlotDefs) - filled,
		"open_slot_count":         len(PlayoffDFSSlotDefs) - lockedFilled,
		"open_slots":              len(PlayoffDFSSlotDefs) - filled,
		"locked_count":            lockedFilled,
		"locked_filled_count":     lockedFilled,
		"points":                  fmt.Sprintf("%.1f", activeTotal),
		"total":                   fmt.Sprintf("%.1f", activeTotal),
		"points_value":            activeTotal,
		"total_value":             activeTotal,
		"active_points":           fmt.Sprintf("%.1f", activeTotal),
		"active_total":            fmt.Sprintf("%.1f", activeTotal),
		"active_points_value":     activeTotal,
		"overall_points":          fmt.Sprintf("%.1f", overallTotal),
		"overall_total":           fmt.Sprintf("%.1f", overallTotal),
		"overall_points_value":    overallTotal,
		"overall_total_value":     overallTotal,
		"my_entry_total":          fmt.Sprintf("%.1f", activeTotal),
		"my_overall_total":        fmt.Sprintf("%.1f", overallTotal),
		"active_rank":             activeRank,
		"slate_rank":              activeRank,
		"overall_rank":            overallRank,
		"rank":                    overallRank,
		"rank_number":             overallRank,
		"entry_count":             len(activeStandings),
		"entrant_count":           len(activeStandings),
		"overall_entrant_count":   len(overallStandings),
		"is_champion":             isChampion,
		"champion":                isChampion,
		"game_count":              len(activeGames),
		"final_games":             finalGames,
		"has_next_kickoff":        !nextKickoff.IsZero(),
		"next_kickoff_at":         nextKickoffAt,
		"next_open_lock_at":       nextKickoffAt,
		"team_counts":             playoffDFSTeamCounts(ctx, ownSlots),
		"viewer_email":            ctx.viewerKey,
		"email":                   ctx.viewerKey,
	}
}
