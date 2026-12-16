package league

import (
	"sync"
	"time"
)

// DraftRounds, DefaultDraftAt, DefaultDraftTZ, and DefaultSeasonStartAt are
// config-derived (productization spec section 3.4). Each starts at
// DefaultConfig()'s neutral value and is mutated exactly once, at boot, by
// applyActiveConfig — the same "package var set once from config" shape
// lineup.go's ActiveRosterPreset already uses. Every existing bare-name
// call site (DraftRounds, DefaultDraftAt, ...) keeps compiling unchanged;
// only the value now tracks the active league.json (or the neutral
// default when none loads). Tests that never call Default() never trigger
// the mutation, so they keep seeing the neutral defaults these vars start
// at, package-wide, for the whole test binary.
var (
	// DraftRounds caps the snake draft; the room completes when every team
	// holds this many picks. It must equal the active roster shape's total
	// (roster-ops spec section 10's slot-count/draft-round equality rule);
	// LoadConfig's validator enforces that at boot. The neutral default
	// (15) matches the standard preset; the reference deployment's
	// league.json sets 17 to match gridiron-house.
	DraftRounds = DefaultConfig().Rounds

	DefaultDraftAt       = placeholderDraftAt
	DefaultDraftTZ       = defaultConfigTimezone
	DefaultRefreshPeriod = 10 * time.Second
	DefaultSeasonStartAt = placeholderSeasonStartAt
)

// DefaultMatchupClockLabel is the honest fallback every matchup card uses
// when its provider has not supplied a per-game clock. The score feed carries
// scores and status, not a play clock, so an em dash keeps the column aligned
// without presenting an unexplained duration as if it were game time.
const DefaultMatchupClockLabel = "—"

// Team is one franchise in the private league.
type Team struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Abbreviation string  `json:"abbreviation"`
	Division     string  `json:"division"`
	Manager      string  `json:"manager"`
	Record       string  `json:"record"`
	PointsFor    float64 `json:"pointsFor"`
	Rank         int     `json:"rank"`
	Streak       string  `json:"streak"`
	Tone         string  `json:"tone"`
}

// Player is the compact player shape shared by the roster and draft room.
type Player struct {
	ID       string  `json:"id"`
	GSISID   string  `json:"gsisId,omitempty"`
	Name     string  `json:"name"`
	Position string  `json:"position"`
	NFLTeam  string  `json:"nflTeam"`
	Jersey   string  `json:"jersey,omitempty"`
	Opponent string  `json:"opponent"`
	ADP      float64 `json:"adp,omitempty"`
	ADPRank  int     `json:"adpRank,omitempty"`
	ByeWeek  int     `json:"byeWeek,omitempty"`
	// Injury is the player's CANONICAL designation, resolved from every
	// feed that reports one (Service.resolveInjury, zones.go). The pool
	// source fills it with its own raw value; buildPool then overwrites it
	// with the resolved answer, so every surface that reads this field is
	// reading the same fact. InjurySource names the feed the surviving
	// value came from, for the tip.
	Injury       string  `json:"injury,omitempty"`
	InjurySource string  `json:"injurySource,omitempty"`
	Projection   float64 `json:"projection"`
	// ProjStats holds the projected-stat line behind Projection, keyed by
	// stat name (for example "passYds", "rushTD"). scoreBreakdown resolves
	// it against the league's live scoring settings; see breakdown.go.
	ProjStats map[string]float64 `json:"projStats,omitempty"`
	Points    float64            `json:"points"`
	Status    string             `json:"status"`
	News      string             `json:"news"`
	Headshot  string             `json:"headshot,omitempty"`
	// Hist is a prebuilt, legible previous-season line (for example
	// "2025 · 17 G · 1,206 rush yds · 12 TD · 4.8 FPts"). An empty string
	// means no historical line is available. main.go builds the text; the
	// league package only carries and serves it. See HistoricalSource.
	Hist string `json:"hist,omitempty"`
	// Rookie marks a player Tank01's raw player list flags as a rookie
	// (fantasy.Player.Exp == "R", verified live 2026-08-16). main.go's
	// fantasyPlayerSource sets it; Preseason Blitz uses it to keep
	// first-year players near the top of its zero-pre1 group instead of
	// buried behind established names (owner directive, 2026-08-16 —
	// blitz.go's blitzEligiblePlayers).
	Rookie bool `json:"rookie,omitempty"`
	// DraftCapital is the rookie's real NFL draft slot, pre-rendered as the
	// compact chip text a pool row shows (for example "R1 · P8") —
	// main.go's fantasyPlayerSource sets it from
	// fantasy.Player.DraftCapitalLabel(). Empty for anyone who is not this
	// year's rookie class, or for an undrafted rookie Tank01 reports no
	// draft slot for. Display-only: the default pool ORDER a rookie with
	// draft capital receives is decided upstream, in internal/fantasy's
	// mergePool, before this field is ever read — this field never
	// reorders a row on its own (owner directive, 2026-08-18 — "show the
	// reasoning," the same principle Preseason Blitz's pre1 evidence line
	// already follows).
	DraftCapital string `json:"draftCapital,omitempty"`
	// PunterRank is a Position "P" player's positional rank, 1..N, assigned
	// by internal/fantasy's pool build from the league's own embedded 2025
	// punter rescoring (main.go's fantasyPlayerSource carries it through
	// from fantasy.Player.PunterRank untouched). Zero for every non-punter,
	// and for a punter the embedded projection lookup missed. playerMap
	// (service.go) renders it as the "P##" rank label whenever ADPRank is
	// zero — market ADP never covers punters (blitz.go reads ADPRank>0 as
	// a market-ADP signal, so PunterRank must never feed it).
	PunterRank int `json:"punterRank,omitempty"`
	// HouseRank is the player's replacement-value (VORP) rank under the
	// league's ACTIVE roster preset and team count — a format-aware
	// ranking computed alongside market ADP, not a replacement for it
	// (houserank.go). It is 1..N over every player with a positive
	// Projection, ordered by VORP (Projection minus the position's
	// replacement level) descending; zero for a zero-Projection player, who
	// carries no house rank at all. Computed once per pool version
	// (buildPool, service.go) and never mutates ADPRank, PunterRank, or
	// pool order — the board stays market-ADP-ordered; only the autopick
	// selection order (draftclock.go's autopickChoice) and the "H##"
	// display label (playerMap) read it. See docs/season-operations.md's
	// "House rank" section for the full model.
	HouseRank int `json:"houseRank,omitempty"`
}

// BlitzEntry is one member's 5-player slate entry for Preseason Blitz
// (WP-B1). Players is add order, not display order; lock and reveal state
// resolve at read time in the service layer against the live schedule (see
// blitz.go), never stored here.
type BlitzEntry struct {
	Players   []string  `json:"players"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// PlayoffDFSEntry is one member's Playoff DFS lineup for a slate: Slots maps
// a DFS roster slot to a player ID. It is the persisted counterpart to the
// in-memory PlayoffDFSSnapshot feed below.
type PlayoffDFSEntry struct {
	Email     string            `json:"email"`
	Slots     map[string]string `json:"slots"`
	UpdatedAt time.Time         `json:"updated_at"`
}

// SuperBowlQuarterScore holds one recorded Super Bowl box score milestone
// ("q1", "q2", "q3", "final"). Set separates an explicit 0-0 score from unset.
type SuperBowlQuarterScore struct {
	Away int  `json:"away"`
	Home int  `json:"home"`
	Set  bool `json:"set"`
}

// SuperBowlKnockoutState persists the 10x10 Super Bowl Knockout (Squares)
// board whose 100 squares are distributed across all league members from the
// combined four-contest standings (Pick'em, Fantasy Reg, Fantasy Playoffs, DFS).
type SuperBowlKnockoutState struct {
	Status            string                           `json:"status"` // "preview" | "open" | "locked" | "final"
	FrozenAllocations map[string]int                   `json:"frozenAllocations,omitempty"`
	Squares           map[string]string                `json:"squares,omitempty"` // "0".."99" -> canonical owner email
	AwayDigits        []int                            `json:"awayDigits,omitempty"`
	HomeDigits        []int                            `json:"homeDigits,omitempty"`
	AwayTeam          string                           `json:"awayTeam,omitempty"`
	HomeTeam          string                           `json:"homeTeam,omitempty"`
	DigitSeed         int64                            `json:"digitSeed,omitempty"`
	QuarterScores     map[string]SuperBowlQuarterScore `json:"quarterScores,omitempty"`
	OpenedAt          time.Time                        `json:"openedAt,omitzero"`
	LockedAt          time.Time                        `json:"lockedAt,omitzero"`
	UpdatedAt         time.Time                        `json:"updatedAt,omitzero"`
}

// PlayoffDFSGame is one real NFL game in a Playoff DFS slate, supplied by
// the Playoff DFS source (the BlitzGame precedent in blitz.go).
type PlayoffDFSGame struct {
	ID            string
	Slate         string
	Week          int
	Away          string
	Home          string
	AwayScore     int
	HomeScore     int
	Kickoff       time.Time
	Final         bool
	ScoresPresent bool
}

// PlayoffDFSHealth is the Playoff DFS source's provenance and freshness
// summary, mirroring BlitzHealth (blitz_health.go).
type PlayoffDFSHealth struct {
	Enabled     bool      `json:"enabled"`
	State       string    `json:"state"`
	ActiveSlate string    `json:"activeSlate"`
	LastAttempt time.Time `json:"lastAttempt,omitzero"`
	LastSuccess time.Time `json:"lastSuccess,omitzero"`
	SafeError   string    `json:"safeError,omitempty"`
	SourceNote  string    `json:"sourceNote,omitempty"`
	GameCount   int       `json:"gameCount"`
	FinalGames  int       `json:"finalGames"`
}

// PlayoffDFSSnapshot is the Playoff DFS feed's current state: the known
// slate games and every tracked player's normalized stat line. Stats is
// keyed slate ID -> player ID -> stat key -> value, the same shape
// BlitzSnapshot uses.
type PlayoffDFSSnapshot struct {
	Version int64
	Season  int
	Games   []PlayoffDFSGame
	Stats   map[string]map[string]map[string]float64
	Health  PlayoffDFSHealth
}

// PlayoffDFSSource returns the current Playoff DFS snapshot from memory;
// like BlitzSource, it must not perform network work.
type PlayoffDFSSource func() PlayoffDFSSnapshot

// GameInfo is one real NFL game supplied by the schedule source.
type GameInfo struct {
	ID                string
	Week              int
	GameType          string // "REG", "WC", "DIV", "CON", "SB"
	Kickoff           time.Time
	Away              string // team abbreviation
	Home              string
	AwayScore         int
	HomeScore         int
	Final             bool
	ScoresPresent     bool      // both authoritative scores exist; ATS never grades placeholder zeroes
	SpreadLineTenths  int       // nflverse/PFR convention: positive means home favored
	SpreadLinePresent bool      // distinguishes a true pick'em line of 0 from no line
	SourceObservedAt  time.Time // when this source snapshot was checked
	SourceUpdatedAt   time.Time // when the cached snapshot last changed
	SourceURL         string
	SourceProvenance  string // provider plus immutable content identity when available
}

// PickemMarket is the durable contest line for one NFL game. Before LockAt,
// LineTenths tracks the newest eligible market observation. Once Frozen or
// Void is set the record is immutable, so a restart or a late feed refresh
// cannot reprice a contest that has already locked.
type PickemMarket struct {
	Week             int       `json:"week"`
	Kickoff          time.Time `json:"kickoff"`
	Away             string    `json:"away"`
	Home             string    `json:"home"`
	LockAt           time.Time `json:"lockAt"`
	LineTenths       int       `json:"lineTenths"`
	LinePresent      bool      `json:"linePresent"`
	ObservedAt       time.Time `json:"observedAt"`
	SourceUpdatedAt  time.Time `json:"sourceUpdatedAt"`
	SourceURL        string    `json:"sourceUrl,omitempty"`
	SourceProvenance string    `json:"sourceProvenance,omitempty"`
	Frozen           bool      `json:"frozen,omitempty"`
	FrozenAt         time.Time `json:"frozenAt,omitempty"`
	Void             bool      `json:"void,omitempty"`
	VoidReason       string    `json:"voidReason,omitempty"`
}

// DraftPick is persisted when a mock or live pick is made.
type DraftPick struct {
	Number   int       `json:"number"`
	Round    int       `json:"round"`
	TeamID   string    `json:"teamId"`
	PlayerID string    `json:"playerId"`
	MadeAt   time.Time `json:"madeAt"`
	// MadeBy is the pick's provenance: "manager", "auto", or "commissioner".
	// Old state files decode with MadeBy == ""; pickMaps normalizes the
	// empty value to "manager" for display, leaving stored data untouched.
	MadeBy string `json:"madeBy,omitempty"`
}

// Member binds a Google identity to a league seat.
type Member struct {
	TeamID string `json:"teamId"`
	Name   string `json:"name"`
	Email  string `json:"email"`
	// Role marks a co-manager: "" (the zero value) means the seat's
	// primary manager, "co" means a co-manager sharing the same TeamID
	// (registration wave, build item 4). A seat holds at most one primary
	// and one co Member at a time — Store.InviteCoManager enforces the
	// one-co-per-seat limit. Every place that reads "the" manager of a
	// team (teamView's Manager display, memberForTeam) prefers Role == ""
	// so a co-manager never displaces the primary's name; teamMembers
	// (service.go) is the one place that reads both.
	Role string `json:"role,omitempty"`
}

// SeatTenure records the first award-eligible week of a seat claim. Legacy
// members have no entry; their existing franchise attribution is preserved.
type SeatTenure struct {
	TeamID    string `json:"teamId"`
	Season    int    `json:"season"`
	FirstWeek int    `json:"firstWeek"`
}

// PersistedState is intentionally small and can later be replaced by a DB adapter.
type PersistedState struct {
	// persistenceAuthority is a SQLite-only boot handoff marker. It is kept
	// out of the legacy JSON representation deliberately: the marker is
	// committed with an imported state in the database, and its presence is
	// what lets a restart distinguish an authoritative import from a database
	// that was only created before the import transaction committed.
	persistenceAuthority string
	// SchemaVersion is the state file's schema generation (section 6.3 of
	// the competition-formats spec). A missing field decodes as 0 and means
	// "version 1" (every file written before this field existed). This
	// spec's additions — Schedule, Playoffs, and the persisted PS-1 bracket
	// lifecycle/provenance fields — are additive and migrate forward here.
	// Store.load migrates forward only: new fields fill with their zero
	// value (nil maps and pointers included), exactly the existing
	// nil-map-guard pattern below, and the version is stamped current on
	// load. A file whose version exceeds currentSchemaVersion refuses to
	// load rather than silently drop data; see Store.load.
	SchemaVersion int `json:"schemaVersion"`
	// FinalGameStats holds the first accepted final box for each NFL game.
	// Its stat lines remain authoritative through later ledger imports and
	// process restarts until the already immutable fantasy week is posted.
	FinalGameStats map[string]FinalGameStats `json:"finalGameStats,omitempty"`
	Ready          map[string]bool           `json:"ready"`
	Picks          []DraftPick               `json:"picks"`
	SeatTenures    map[string]SeatTenure     `json:"seatTenures,omitempty"`
	Members        map[string]Member         `json:"members"`
	Invites        []string                  `json:"invites"`
	Boards         map[string][]string       `json:"boards"`
	TeamNames      map[string]string         `json:"teamNames"`
	DraftOrder     []string                  `json:"draftOrder"`
	Scoring        map[string]float64        `json:"scoring"`
	// DraftStarted is the authoritative lifecycle gate. DraftAt is only the
	// announced window; no pick or clock transition is legal until the
	// commissioner explicitly opens the room.
	DraftStarted   bool      `json:"draftStarted,omitempty"`
	DraftStartedAt time.Time `json:"draftStartedAt,omitempty"`
	// DraftAtOverride is the commissioner-chosen pre-draft meeting time. A
	// zero value means the effective meeting remains the league.json fallback
	// (Config.DraftAt). It is intentionally separate from DraftStarted: the
	// meeting is informational and never opens the draft by itself.
	DraftAtOverride time.Time `json:"draftAtOverride,omitzero"`
	// Pickems maps owner email to game ID to the picked team abbreviation.
	Pickems map[string]map[string]string `json:"pickems"`
	// PickemEnteredAt is the immutable first successful pick-submission time
	// for each canonical owner. It is the season participation authority:
	// every gradeable kickoff at or after this instant is an obligation.
	PickemEnteredAt map[string]time.Time `json:"pickemEnteredAt,omitempty"`
	// PickemMarkets maps game ID to its moving candidate or immutable frozen
	// against-the-spread line. It is league schedule state, not member state.
	PickemMarkets map[string]PickemMarket `json:"pickemMarkets,omitempty"`
	// BlitzEntries maps owner email to slate ID ("pre2" | "pre3") to that
	// owner's Preseason Blitz entry (WP-B1). Additive under schema version
	// 2 — the Pickems precedent (F10): a nil map decodes safely on an old
	// file, and the store normalizes it in load/NewStore/cloneState.
	BlitzEntries map[string]map[string]BlitzEntry `json:"blitzEntries,omitempty"`
	// PlayoffDFSEntries maps slate ID to owner email to that owner's
	// Playoff DFS entry. It persists through colScalars' kv-backed set
	// (sqlstore.go), like TradeBlock/Watchlists: a plain additive map, so
	// old state files and databases simply have no entries and no
	// schema-version or SQL migration change is needed. The store
	// normalizes it in load/NewStore/cloneState.
	PlayoffDFSEntries map[string]map[string]PlayoffDFSEntry `json:"playoff_dfs_entries,omitempty"`
	SuperBowlKnockout *SuperBowlKnockoutState               `json:"superbowlKnockout,omitempty"`

	// Clock state. Zero values mean: no clock armed, not paused, env
	// default duration. Old state files decode to exactly that, so the
	// change is additive and needs no migration.
	ClockDeadline time.Time `json:"clockDeadline"` // zero = unarmed
	ClockPaused   bool      `json:"clockPaused,omitempty"`
	// ClockRemainingSec holds the frozen countdown while paused.
	ClockRemainingSec int `json:"clockRemainingSec,omitempty"`
	// ClockDurationSec overrides PICK_CLOCK when nonzero; the commissioner
	// sets it mid-draft. It applies from the next arm.
	ClockDurationSec int `json:"clockDurationSec,omitempty"`
	// Autopick maps team ID to its away-mode auto-pick toggle.
	Autopick map[string]bool `json:"autopick"`

	// SentLog maps a notification idempotency key (see the notification
	// catalog) to the UTC instant the send was committed. It is written
	// before the transport call, so a restart never double-sends. Old
	// state files decode with a nil map; the store normalizes it to an
	// empty one, matching the clock-field precedent above.
	SentLog map[string]time.Time `json:"sentLog,omitempty"`
	// NotificationOutbox persists rendered mail and transport outcomes so a
	// restart or full in-memory queue cannot silently lose an accepted event.
	NotificationOutbox map[string]NotificationDelivery `json:"notificationOutbox,omitempty"`
	// NotifyPrefs maps member email to category to enabled. An absent
	// entry means the category default applies (league.json, then the
	// catalog default); only overrides are stored.
	NotifyPrefs map[string]map[string]bool `json:"notifyPrefs,omitempty"`
	// ScoringChangedAt is the instant of the last scoring edit. The
	// notifier ticker coalesces edits into one rules-change email 15
	// minutes after the edits go quiet. Zero means no edit is pending.
	// finding nit 5: "omitempty" never omits a time.Time (it is a struct,
	// never the empty value omitempty checks for), so every state file
	// carried a zero ScoringChangedAt regardless. go.mod's Go directive is
	// 1.26 (>= 1.24), so "omitzero" — which calls time.Time's IsZero()
	// method — actually omits it.
	ScoringChangedAt time.Time `json:"scoringChangedAt,omitzero"`

	// Schedule is the persisted regular-season plan plus results (see
	// schedule.go). nil means no schedule has been generated yet; the live
	// feed falls back to the honest preseason snapshot until it exists
	// (feed.go's scheduleProvider).
	Schedule *SeasonSchedule `json:"schedule,omitempty"`
	// Playoffs is the persisted bracket state (see playoffs.go). nil means
	// the bracket has not been seeded yet.
	Playoffs *PlayoffState `json:"playoffs,omitempty"`
	// Phase is the season lifecycle marker (see season.go). Empty means
	// "before the regular season" — no schedule yet, or the schedule
	// exists but SEASON_START_AT has not passed. Section 5.2 of the
	// competition-formats spec defines the full multi-season lifecycle;
	// this field only carries the phases season.go actually drives in this
	// work package: PhaseRegularSeason, PhasePlayoffs, PhaseSeasonComplete.
	Phase string `json:"phase,omitempty"`

	// BadgeClaims maps team ID to the badge motif slug it currently holds
	// (see badge.go's BadgeMotifs catalog). A motif claimed by one team is
	// blocked for every other team; an absent entry means the team shows
	// its tone default badge (or the text mark) instead. Additive under
	// schema version 2 — the BlitzEntries precedent above: a nil map
	// decodes safely on an old file, and the store normalizes it in
	// load/NewStore/cloneState.
	BadgeClaims map[string]string `json:"badgeClaims,omitempty"`

	// AvatarRefs maps team IDs to immutable content-addressed PNG references.
	// The map is the only authoritative custom-image identity: the serving
	// route resolves a team to this reference and never trusts a team-named
	// file on disk. A missing entry means the team uses its badge/default/text
	// fallback. Additive under schema version 3; old state files decode with a
	// nil map and normalize to an empty map on load.
	AvatarRefs map[string]string `json:"avatarRefs,omitempty"`

	// RosterOverride is the commissioner's runtime roster-shape override
	// (roster-shape-editor spec), or nil when the league runs the
	// config-resolved default (ActiveRosterPreset/DraftRounds) unmodified.
	// Additive under schema version 2 — the BadgeClaims precedent above: a
	// nil pointer decodes safely on an old file and needs no migration.
	// Store.SetRosterOverride/ClearRosterOverride are the only writers, and
	// both reject once len(Picks) > 0 (mirrors SetDraftOrder's lock).
	RosterOverride *RosterOverride `json:"rosterOverride,omitempty"`

	// Announcements is the league's commissioner-posted announcement feed,
	// newest first, capped at 20 entries (Store.PostAnnouncement drops the
	// oldest past the cap). Additive under schema version 2 — the
	// BadgeClaims precedent above: a nil slice decodes safely on an old
	// file, and the store normalizes it in load/NewStore/cloneState.
	Announcements []Announcement `json:"announcements,omitempty"`

	// Lineups maps team ID -> NFL week -> slot ID -> player ID (roster-ops
	// spec section 3.1). Only explicit starter assignments are stored; the
	// bench is the roster remainder, and an unassigned slot derives at read
	// time (lineup.go's effectiveLineup — see that function's doc comment
	// for how this work package reconciles the spec's per-week base with
	// its own worked example). Additive under schema version 2 — the
	// BadgeClaims precedent above: a nil map decodes safely on an old file,
	// and the store normalizes it in load/NewStore/cloneState.
	Lineups map[string]map[int]map[string]string `json:"lineups,omitempty"`
	// LineupAutoFilled records the slots that were auto-filled but had to be
	// pinned alongside a native edit because their resolved occupant was
	// already locked. It is kept separate from Lineups so those pins retain
	// their AutoFilled presentation/provenance when the week is rendered.
	// The map is additive and round-trips through the kv-backed scalar store;
	// old state files and databases simply have no entries.
	LineupAutoFilled map[string]map[int]map[string]bool `json:"lineupAutoFilled,omitempty"`

	// Transactions is the append-only roster-mutation log (roster-ops spec
	// section 7.1): one entry per add/drop move (WP-R3), with claim
	// (WP-R4) and trade (WP-R5) entry types slotting into the same slice
	// later. Rosters derive by replaying Picks then Transactions in order
	// (see roster.go's currentRosters) — the log is the only roster-effect
	// write; there is no separate stored roster to fall out of sync
	// (section 3's derive-never-store rule). Additive under schema version
	// 2 — the BadgeClaims precedent above: a nil slice decodes safely on
	// an old file, and the store normalizes it in load/NewStore/cloneState.
	Transactions []Transaction `json:"transactions,omitempty"`

	// WaiverClaims holds every open, unprocessed waiver claim (roster-ops
	// spec section 3.1, 5.3). Store.ProcessWaivers removes a claim the
	// instant it resolves — won, beaten, or failed — so this slice only
	// ever names claims still waiting on a future run. Additive under
	// schema version 2 — the Transactions precedent above: a nil slice
	// decodes safely on an old file, and the store normalizes it in
	// load/NewStore/cloneState.
	WaiverClaims []WaiverClaim `json:"waiverClaims,omitempty"`

	// WaiverReceipts is the durable, season-scoped resolution history for
	// waiver claims. Every receipt is private to its TeamID and is written in
	// the same transaction that removes the corresponding open claim. Player
	// snapshots keep the ledger intelligible after pool changes.
	WaiverReceipts []WaiverReceipt `json:"waiverReceipts,omitempty"`

	// WaiversProcessedThrough is the instant of the last completed waiver
	// run (roster-ops spec section 3.1, 5.4). Zero means no run has ever
	// completed; Service.rosterOpsTick's first tick sets it to now without
	// processing anything, so a fresh or migrated state never replays the
	// past. Additive under schema version 2, "omitzero" (not
	// "omitempty" — see ScoringChangedAt's doc comment above for why
	// omitempty never omits a time.Time).
	WaiversProcessedThrough time.Time `json:"waiversProcessedThrough,omitzero"`

	// TradeOffers holds every trade offer ever proposed, with its section
	// 6.1 lifecycle status — open, terminal (declined/withdrawn/countered/
	// vetoed/expired/failed), or executed. Nothing is removed: a resolved
	// offer stays for the /trades INBOX/OUTBOX history and, for an
	// executed offer, as the OfferID a Transaction's provenance points
	// back to. Additive under schema version 2 — the WaiverClaims
	// precedent above: a nil slice decodes safely on an old file, and the
	// store normalizes it in load/NewStore/cloneState.
	TradeOffers []TradeOffer `json:"tradeOffers,omitempty"`

	// RosterZones maps team ID to player ID to that player's roster-zone
	// placement (RESERVE or IR — roster-ops instance B spec, zones.go). It is an
	// overlay atop the derived roster (currentRosters/Picks+Transactions):
	// placing or activating a zone occupant never touches ownership, only
	// where the player sits. Additive under schema version 2 — the
	// WaiverClaims precedent above: a nil map decodes safely on an old
	// file, and the store normalizes it in load/NewStore/cloneState.
	RosterZones map[string]map[string]ZoneAssignment `json:"rosterZones,omitempty"`
	// CoInvites maps a pending co-manager's email to the team seat they
	// will bind to on their first sign-in (registration wave, build item
	// 4): Store.InviteCoManager records the entry, and the sign-in path
	// (BindCoManager) consumes it, exactly once, into a Role "co" Member.
	// Additive under schema version 2 — the WaiverClaims precedent above:
	// a nil map decodes safely on an old file, and the store normalizes
	// it in load/NewStore/cloneState.
	CoInvites map[string]string `json:"coInvites,omitempty"`

	// SeatRevisions is a monotonic generation per franchise seat. Destructive
	// commissioner confirmations bind to this durable generation and the
	// current occupant, so a form rendered for an earlier claim can never
	// release a later occupant after release/reclaim or a league reset.
	// Missing entries from older state decode as generation zero.
	SeatRevisions map[string]uint64 `json:"seatRevisions,omitempty"`

	// TrimmedTeamIDs holds the team IDs a commissioner's seat trim (instance B
	// unclaimed-seat spec, Store.TrimUnclaimedSeats) removed as unclaimed.
	// Empty means no trim has run: defaultTeams() returns the full
	// config-seeded list. Once set, Default()'s boot restore recomputes the
	// kept list from activeTeams minus this set and calls applySeatTrim, so
	// a redeploy never un-trims the league — but a *kept* team's own
	// cosmetic fields (name, tone) still track a league.json edit, since
	// only team-ID membership is durable here, not a frozen team snapshot.
	// Additive under schema version 2 — the WaiverClaims precedent above: a
	// nil slice decodes safely on an old file, and the store normalizes it
	// in load/NewStore/cloneState.
	TrimmedTeamIDs []string `json:"trimmedTeamIds,omitempty"`

	// LockerPosts is the Locker Room league message board (GC-4): every
	// top-level post and one-level-flat reply, oldest first. A removed
	// post stays in the slice as a tombstone (Body cleared, RemovedAt/
	// RemovedByRole set) rather than being deleted, so a reply already
	// nested under it keeps its context. Additive under schema version 2
	// — the WaiverClaims precedent above: a nil slice decodes safely on an
	// old file, and the store normalizes it in load/NewStore/cloneState.
	LockerPosts []LockerPost `json:"lockerPosts,omitempty"`

	// CommissionerEvents is the append-only, person-attributed audit trail
	// for commissioner-only actions (wave-2 commissioner console): posting
	// or deleting an announcement, a playoff preview/publish/correction, a
	// forced week close, a seat release, a reset — every commissioner
	// mutation /admin and /help already promise a league-log record for,
	// but that until now had no durable storage (the only prior audit type,
	// PlayoffAuditEntry, is PII-free by design and has no page). Oldest
	// first, the same convention LockerPosts and Announcements use — see
	// CommissionerEvent's own doc comment for the attribution rule.
	// Additive under schema version 11 — the LockerPosts precedent above:
	// a nil slice decodes safely on an old file, and the store normalizes
	// it in load/NewStore/cloneState.
	CommissionerEvents []CommissionerEvent `json:"commissionerEvents,omitempty"`

	// SeatReleaseNotices maps a released member's canonical, lowercased
	// email to the most recent seat.release event that named them (F8, J4
	// console gap-audit): a member who held a seat and lost it can be
	// told what happened — which team, and when — instead of reading a
	// fresh first-time-arrival welcome. Follows RosterCorrectionNotices'
	// own precedent (admin_roster_correction.go): a plain map on
	// PersistedState, round-tripped through the existing kv-backed
	// scalar columns (colScalars, sqlstore.go), so no SQL migration or
	// user_version change is needed. Additive under schema version 11 —
	// a nil map decodes safely on an old file, and the store normalizes
	// it in load/NewStore/cloneState.
	SeatReleaseNotices map[string]SeatReleaseNotice `json:"seatReleaseNotices,omitempty"`

	// RosterCorrectionNotices maps team ID to the one pending, one-time
	// flash a commissioner roster correction (AdminRosterCorrection,
	// admin_roster_correction.go) leaves for that team's own manager. The
	// affected team's /team page shows it on the manager's next visit and
	// consumes (pops) it in the same read, so it never has to reappear —
	// the durable mailbox the CommissionerEvents audit row itself is not,
	// since that row is permanent history, not a one-time flash. Additive
	// under schema version 11 — the CommissionerEvents precedent above: a
	// nil map decodes safely on an old file, and the store normalizes it
	// in load/NewStore/cloneState.
	RosterCorrectionNotices map[string]RosterCorrectionNotice `json:"rosterCorrectionNotices,omitempty"`

	// LockerCommissionerNotes marks which Locker Room post IDs the
	// commissioner posted as an official note (J6 F19, 2026-09-04 audit;
	// reworked the same day so the schema marker never has to move — the
	// release rule requires the previous binary to still open the
	// database for a same-season rollback). A plain set, keyed by post
	// ID, round-tripped through the existing kv-backed scalar columns
	// (colScalars, sqlstore.go) — the SeatReleaseNotices/
	// RosterCorrectionNotices precedent above — so no SQL migration or
	// currentSchemaVersion change is needed. A nil map decodes safely on
	// an old file, and the store normalizes it in load/NewStore/
	// cloneState. LockerPost.CommissionerNote is joined from this set at
	// SQLite load time (loadStateFromDBMode) and set directly at write
	// time (Store.PostLocker); it is not itself a persisted column.
	LockerCommissionerNotes map[string]bool `json:"lockerCommissionerNotes,omitempty"`
	// TradeBlock lists the players each team has put on the league trade
	// block, keyed by player ID (a player is on exactly one roster at a
	// time). It persists through colScalars' kv-backed set (sqlstore.go),
	// the same additive-under-11 precedent LockerCommissionerNotes uses,
	// so an older binary can still open the database. Read it through
	// tradeBlockEntries (trade_block.go), which drops any listing whose
	// player has since left that roster.
	TradeBlock map[string]TradeBlockEntry `json:"tradeBlock,omitempty"`
	// Watchlists is each member's private set of pool players to keep an
	// eye on, keyed by the member's canonical email, then player ID, to
	// the instant it was starred. Persisted through colScalars' kv-backed
	// set like TradeBlock above; a watch is a bookmark, never a roster
	// fact, so nothing else reads it.
	Watchlists map[string]map[string]time.Time `json:"watchlists,omitempty"`
	// LockerReactions is the Locker Room's reaction ledger: post ID, then
	// emoji from the fixed lockerReactionEmojis set, then the reacting
	// member's canonical email, to the instant. One mark per member per
	// emoji per post. Persisted through colScalars' kv-backed set like
	// TradeBlock and Watchlists above.
	LockerReactions map[string]map[string]map[string]time.Time `json:"lockerReactions,omitempty"`
	// PushSubscriptions maps a member's canonical email to their browser
	// push subscriptions keyed by endpoint (push.go). One row per device
	// that opted in from /settings; persisted through colScalars' kv-backed
	// set like the sets above. Keys are the browser's own public material,
	// never a secret the league minted.
	PushSubscriptions map[string]map[string]PushSubscription `json:"pushSubscriptions,omitempty"`
}

// SeatReleaseNotice is one durable record of a seat release, keyed by the
// released member's email in PersistedState.SeatReleaseNotices: which
// team was released, and when, so that member's own next visit to / can
// name the release instead of denying it happened.
type SeatReleaseNotice struct {
	TeamID string    `json:"teamId"`
	At     time.Time `json:"at"`
}

// RosterCorrectionNotice is one pending one-time flash for a team whose
// roster the commissioner corrected on its behalf. Summary is the plain-
// language sentence the team's own manager reads ("The commissioner
// corrected your roster: adds ... — reason: ..."); At is the correction's
// own instant, carried through in case a future surface wants it.
type RosterCorrectionNotice struct {
	TeamID  string    `json:"teamId"`
	Summary string    `json:"summary"`
	At      time.Time `json:"at"`
}

// CommissionerEventRefs names the entities one commissioner action
// touched. Every field is optional; a field left empty (or zero, for
// Week) is simply omitted from persistence and from the rendered row —
// there is no sentinel "unset" value distinct from the type's zero.
type CommissionerEventRefs struct {
	// TeamID is the affected franchise, when the action targets one team
	// (a seat release, a lineup intervention, a targeted roster fix).
	TeamID string `json:"teamId,omitempty"`
	// PlayerID is the affected player, when the action targets a roster
	// slot (a commissioner-forced add/drop).
	PlayerID string `json:"playerId,omitempty"`
	// Week is the affected fantasy week, when the action is week-scoped
	// (a forced week close, a playoff-round action). Zero means unscoped.
	Week int `json:"week,omitempty"`
}

// CommissionerEvent is one durable, person-attributed commissioner audit
// entry (wave-2 commissioner console). Unlike PlayoffAuditEntry — whose
// Actor is a PII-free role label by design, because a public bracket may
// show it — a CommissionerEvent attributes the PERSON who acted:
// ActorEmail is their canonical, resolved identity (the same identity
// Member/DraftPick.MadeBy ownership already keys on), and ActorName is
// the display name captured at action time, the same "freeze the actor's
// own identity now" idiom LockerPost.AuthorEmail/AuthorName and
// DraftPick.MadeBy already use — a later name change or roster departure
// never rewrites history. Never a seat code: /activity and /admin must
// read "Alex posted an announcement," not "E1 posted an announcement."
//
// Kind is a short machine tag ("announcement.post", "playoff.publish",
// "week.force-close", ...) for future filtering/grouping; Summary is the
// plain-language action phrase /activity and /admin render next to the
// actor's name ("posted an announcement") — Kind and Summary are
// deliberately separate so a future page can group by Kind without
// parsing Summary's prose. Refs names the entities the action touched.
type CommissionerEvent struct {
	ID         string                `json:"id"`
	ActorEmail string                `json:"actorEmail"`
	ActorName  string                `json:"actorName"`
	Kind       string                `json:"kind"`
	Summary    string                `json:"summary"`
	Refs       CommissionerEventRefs `json:"refs,omitempty"`
	At         time.Time             `json:"at"`
}

// Announcement is one commissioner-posted league announcement (league-
// announcements spec). ID is a short content hash, stable for delete and
// for the N11 email's idempotency key (keyBroadcast, notifications.go).
type Announcement struct {
	ID       string    `json:"id"`
	Body     string    `json:"body"`
	PostedAt time.Time `json:"postedAt"`
	PostedBy string    `json:"postedBy"`
}

// LockerPost is one Locker Room league-board post or reply (GC-4). ParentID
// is empty for a top-level post; a non-empty ParentID names the top-level
// post this reply nests under — one level flat, never a reply to a reply
// (Store.PostLocker enforces this). AuthorEmail is the canonical identity a
// removal-authority check and the per-minute rate limit key on; AuthorName
// and AuthorTeamID are a display snapshot taken at post time, the same
// "freeze the actor's own identity at the moment of the action" shape
// DraftPick.MadeBy/TeamID already use. RemovedAt zero means the post is
// still live; once removed, Body is cleared and RemovedByRole ("author" or
// "commissioner") is the whole metadata-only audit trail — no separate
// audit log retains the removed text.
type LockerPost struct {
	ID            string    `json:"id"`
	ParentID      string    `json:"parentId,omitempty"`
	Body          string    `json:"body"`
	AuthorEmail   string    `json:"authorEmail"`
	AuthorName    string    `json:"authorName"`
	AuthorTeamID  string    `json:"authorTeamId,omitempty"`
	PostedAt      time.Time `json:"postedAt"`
	RemovedAt     time.Time `json:"removedAt,omitzero"`
	RemovedByRole string    `json:"removedByRole,omitempty"`
	// CommissionerNote (J6 F19, 2026-09-04 audit): set only when the
	// posting identity held commissioner capability at post time
	// (PostLocker re-checks server-side; a client-submitted flag from a
	// non-commissioner is never trusted). The board renders this post
	// with the same "COMMISSIONER NOTE" label and style the layout
	// banner already uses, so a ruling reads differently from trash
	// talk. Not a persisted locker_posts column: PostLocker sets it
	// directly on the in-memory value it returns, and the SQLite loader
	// (loadStateFromDBMode, sqlstore.go) joins it from
	// PersistedState.LockerCommissionerNotes at read time. The JSON tag
	// still round-trips it for free on the JSON-file store.
	CommissionerNote bool `json:"commissionerNote,omitempty"`
}

// ScoreTeam is the live score representation returned to browsers.
type ScoreTeam struct {
	ID              string             `json:"id"`
	Name            string             `json:"name"`
	Abbreviation    string             `json:"abbreviation"`
	Score           float64            `json:"score"`
	ScoreText       string             `json:"scoreText,omitempty"`
	ScoreKnown      bool               `json:"scoreKnown"`
	LedgerTotal     float64            `json:"ledgerTotal"`
	LedgerTotalText string             `json:"ledgerTotalText,omitempty"`
	LedgerKnown     bool               `json:"ledgerKnown"`
	ScoreBasis      string             `json:"scoreBasis,omitempty"`
	ScoreNote       string             `json:"scoreNote,omitempty"`
	StarterLedger   []StarterLedgerRow `json:"starterLedger,omitempty"`
}

// StarterLedgerRow is one configured starting slot's scoring explanation.
// Rows deliberately include empty slots: a manager can distinguish an empty
// slot from a player whose stat join is missing, and from a known zero-point
// line. Bench, reserve, and IR players never appear here.
type StarterLedgerRow struct {
	LiveKey    string  `json:"liveKey"`
	Slot       string  `json:"slot"`
	PlayerID   string  `json:"playerId,omitempty"`
	PlayerName string  `json:"playerName"`
	Position   string  `json:"position"`
	NFLTeam    string  `json:"nflTeam"`
	Points     float64 `json:"points"`
	PointsText string  `json:"pointsText"`
	Provenance string  `json:"provenance"`
	JoinState  string  `json:"joinState"`
	Source     string  `json:"source,omitempty"`    // StatSource* of the matched line
	GameScore  string  `json:"gameScore,omitempty"` // live NFL score line, separate from fantasy points
	GameState  string  `json:"gameState,omitempty"` // "Q3 8:12", "W 27-20", "FINAL", "SUN 4:25 PM", "BYE", ""
	// ZeroSoFarKnown carries the ledger's affirmative bye/pre-kickoff/healthy
	// live-game fallback. It is not a matched stat row or a final actual.
	ZeroSoFarKnown bool `json:"zeroSoFarKnown,omitempty"`
	// Injury is this starter's canonical designation, compacted to the
	// chip code the row has room for ("O", "D", "Q", "IR"); InjuryLabel is
	// the plain word behind it. Both empty for a player with no reported
	// designation. Resolved once in the pool (Service.resolveInjury), so
	// the matchups cell, the team lineup chip, and the pool row cannot
	// disagree about whether a player is hurt.
	Injury      string `json:"injury,omitempty"`
	InjuryLabel string `json:"injuryLabel,omitempty"`
	// GameFinal is whether this starter's NFL game is over, resolved from
	// the live poller AND the loaded schedule (starterGameFinal). The
	// projection math needs it: a finished game has nothing left to
	// project, and the poller alone cannot be trusted to say so — its
	// entry for a game ages out once that game's window closes.
	GameFinal bool `json:"gameFinal,omitempty"`
	// Breakdown explains Points rule by rule (ScoreBreakdownText,
	// breakdown.go): "Interception x3 6.0 · Sack x2 2.0". Empty when the
	// row has no matched stat line, so a reader is never shown an
	// explanation for a score that does not exist yet.
	Breakdown string `json:"breakdown,omitempty"`
	// ProjectionBreakdown explains the starter's projection the same way
	// Breakdown explains his points: the source's projected stat line
	// priced by this league's scoring (starterProjectionBreakdown). Empty
	// when the source carries no projected stat line for him.
	ProjectionBreakdown string `json:"projectionBreakdown,omitempty"`
	// BreakdownLabel and BreakdownTotal name and total whatever Breakdown
	// is currently explaining. Normally that is the scored line, so they
	// read "TOTAL" and PointsText. Before a starter's game has produced a
	// stat line there is nothing scored to explain, and the panel used to
	// open empty over a bare "TOTAL 0.0" — the owner's report was that it
	// "doesn't explain anything" (2026-09-16). In that window Breakdown
	// carries the projection instead, and these two say so, so the rows
	// and the total below them always describe the same number.
	BreakdownLabel string `json:"breakdownLabel,omitempty"`
	BreakdownTotal string `json:"breakdownTotal,omitempty"`
	// Possession is GC-2b's possession chip text ("ON OFFENSE", "DEFENSE
	// ON FIELD", or "" — starterPossessionLabel's own doc comment). Empty
	// renders no chip at all: possession only appears when known.
	Possession string `json:"possession,omitempty"`
	Detail     string `json:"detail"`
}

// TeamWeekLedger is the one scoring calculation shared by the live matchup
// totals and the starter rows rendered on a matchup card. Known is false
// when the week-stats source is absent or empty, or when a configured
// starter's join is missing and that starter's game state cannot itself be
// affirmatively read as pre-kickoff or in progress under a healthy live
// poller (starterGameKnownZeroSoFar) — a genuine gap, not a partial join
// presented as a complete authoritative zero. A starter whose game is
// known pre-kickoff or in progress contributes an honest 0.0 to a KNOWN
// total instead (rider on the review of ae1a525, item 1). TotalText remains
// numeric even when Known is false; callers use Known and row detail for
// provenance rather than turning the score itself into an error glyph.
type TeamWeekLedger struct {
	TeamID      string             `json:"teamId"`
	Week        int                `json:"week"`
	Total       float64            `json:"total"`
	TotalText   string             `json:"totalText"`
	Known       bool               `json:"known"`
	Final       bool               `json:"final"`
	SourceState string             `json:"sourceState"`
	Rows        []StarterLedgerRow `json:"rows"`
}

// ScoreMatchup is a paired fantasy matchup.
type ScoreMatchup struct {
	ID        string    `json:"id"`
	Away      ScoreTeam `json:"away"`
	Home      ScoreTeam `json:"home"`
	State     string    `json:"state"`
	Status    string    `json:"status"`
	Clock     string    `json:"clock"`
	LiveState string    `json:"liveState"` // one of LiveState* (A5 truthful state)
}

const (
	MatchupStatePreseason  = "preseason"
	MatchupStateScheduled  = "scheduled"
	MatchupStateInProgress = "in_progress"
	MatchupStateFinal      = "final"
	MatchupStateDegraded   = "degraded"
)

// LiveState* resolves the spec's A5 precedence to exactly one value per
// matchup (and, aggregated, per page): a posted final always reads
// LEDGER; an in-progress starter behind a degraded poller reads PAUSED;
// an in-progress starter otherwise reads LIVE; a live-final starter row
// with no ledger row yet reads FINAL; anything else reads LEDGER. See
// matchupLiveState (feed.go).
const (
	LiveStateLive   = "LIVE"
	LiveStateFinal  = "FINAL"
	LiveStateLedger = "LEDGER"
	LiveStatePaused = "PAUSED"
	// LiveStateUnderway is the state between games (owner report,
	// 2026-09-09: "stuff is saying FINAL when the games haven't all
	// completed yet"). Some of this matchup's starters have finished
	// their NFL games and their points are real; others have not kicked
	// off. Nothing is running at this instant, so LIVE would be a false
	// claim — but the week is plainly not over either, so FINAL was a
	// worse one. It presents exactly like LIVE (the big number is the
	// real score, the projection sits under it) because that is the
	// honest reading: these points are banked, the rest are still
	// forecast.
	LiveStateUnderway = "UNDERWAY"
)

// LiveSnapshot is the stable JSON contract consumed by the score enhancer.
type LiveSnapshot struct {
	OK          bool   `json:"ok"`
	Source      string `json:"source"`
	SourceLabel string `json:"sourceLabel"`
	Week        int    `json:"week"`
	WeekLabel   string `json:"weekLabel"`
	State       string `json:"state"`
	Status      string `json:"status"`
	// LastUpdated remains the legacy source-update field. When the player
	// ledger freshness seam is unavailable it falls back to the checked
	// instant for old clients; new consumers should use StatsUpdatedAt and
	// CheckedAt to distinguish those cases explicitly.
	LastUpdated         time.Time      `json:"lastUpdated"`
	CheckedAt           time.Time      `json:"checkedAt,omitzero"`
	StatsUpdatedAt      time.Time      `json:"statsUpdatedAt,omitzero"`
	RefreshAfterSeconds int            `json:"refreshAfterSeconds"`
	Matchups            []ScoreMatchup `json:"matchups"`
	Warning             string         `json:"warning,omitempty"`
	// LiveState is the page-level A5 state: the first of PAUSED, LIVE,
	// FINAL, LEDGER present in any matchup (LiveStateLedger when none
	// is, including an empty Matchups slice).
	LiveState string `json:"liveState,omitempty"`
	// SourceLine is the one status-line sentence A5/A6 render under the
	// header in place of the old provenance table (liveSourceLine).
	SourceLine string `json:"sourceLine,omitempty"`
	// GamesFinal is "<n> of <m> games final" over the week's NFL
	// schedule, or "" when the week has no games.
	GamesFinal string `json:"gamesFinal,omitempty"`
	// SlateLine is the masthead subtitle A6 renders under the week
	// label in place of the old static "LIVE SIGNAL. · Fantasy scoring
	// is in progress" copy (matchupSlateLine): a short date/slate
	// sentence derived from the week's own NFL schedule, distinct from
	// SourceLine's feed-provenance sentence. Empty before any schedule
	// exists (the preseason provider never sets it), in which case the
	// page renders no subtitle at all.
	SlateLine string `json:"slateLine,omitempty"`
	// LiveCheckedAt is the live poller's own last-checked instant
	// (LiveStatus.CheckedAt), distinct from CheckedAt (this snapshot's
	// own render instant) and StatsUpdatedAt (the ledger's freshness).
	LiveCheckedAt time.Time `json:"liveCheckedAt,omitzero"`
	// ClosedEarly (F3, J4 console gap-audit) is true when this week's
	// fantasy matchups are all final (closed) while its real NFL games are
	// not all final — the forced-close-with-a-data-stall case, where every
	// score risks being 0.0 from a missed player-stat join. Results pages
	// use this to show a CLOSED EARLY warning in place of a plain FINAL.
	ClosedEarly bool `json:"closedEarly,omitempty"`
}

// activeTeams backs defaultTeams(): the currently active league's team
// list, seeded from DefaultConfig()'s neutral teams and mutated exactly
// once, at boot, by applyActiveConfig (see model.go's var block doc
// comment). Order matters for the snake draft's default order (see
// defaultTeamIDs) and for divisionMaps' first-seen division order.
var activeTeams = teamsFromSeeds(DefaultConfig().Teams)

// teamRuntimeMu guards the commissioner's seat trim (instance B unclaimed-seat
// spec: "basically whatever seats are filled by an hour before draft
// time"). Mirrors rosterRuntimeMu/runtimeRoster's "config baseline, runtime
// override" shape (lineup.go): activeTeams stays the full config-seeded
// list — the trim never rewrites it — and defaultTeams() prefers the
// trimmed list once one is applied. Set by applySeatTrim (Default()'s
// boot-restore of a persisted trim, and Service.TrimUnclaimedSeats after
// Store.TrimUnclaimedSeats succeeds); no test calls it, so every test
// Service literal keeps seeing the full config-seeded list for the life of
// the test binary — the same guarantee applyActiveConfig's doc comment
// pins for the roster override.
var (
	teamRuntimeMu   sync.RWMutex
	runtimeTeams    []Team
	runtimeTeamsSet bool
)

// applySeatTrim installs kept as the runtime team-list override: every
// defaultTeams() read — package-level call sites (draftclock.go, roster.go,
// store.go, notifications.go) and every Service method, which all read
// defaultTeams() directly rather than a per-instance field — reflects it
// immediately.
func applySeatTrim(kept []Team) {
	teamRuntimeMu.Lock()
	runtimeTeams = append([]Team(nil), kept...)
	runtimeTeamsSet = true
	teamRuntimeMu.Unlock()
}

// clearSeatTrim reverts defaultTeams() to the config baseline (activeTeams).
// Production never calls this — a seat trim is one-way, matching the
// owner's "lock to whatever is filled" model — kept for test cleanup
// symmetry with clearRosterShape (lineup.go).
func clearSeatTrim() {
	teamRuntimeMu.Lock()
	runtimeTeamsSet = false
	teamRuntimeMu.Unlock()
}

// teamsFromSeeds converts config.TeamSeed entries into the runtime Team
// shape: Manager, Record, and Streak stay empty until a real member claims
// the seat and games are played (the UI renders unclaimed seats
// explicitly); Rank is the slice position + 1, exactly as the old literal
// table encoded it (config.go's field-rules doc, spec section 3.2). A seed
// with an empty Tone auto-assigns from the eight-color palette cycle in
// slice order.
func teamsFromSeeds(seeds []TeamSeed) []Team {
	palette := []string{"cyan", "blue", "violet", "lime", "orange", "gold", "magenta", "pink"}
	out := make([]Team, 0, len(seeds))
	for index, seed := range seeds {
		tone := seed.Tone
		if tone == "" {
			tone = palette[index%len(palette)]
		}
		out = append(out, Team{
			ID:           seed.ID,
			Name:         seed.Name,
			Abbreviation: seed.Abbreviation,
			Division:     seed.Division,
			Record:       "0–0",
			Rank:         index + 1,
			Streak:       "—",
			Tone:         tone,
		})
	}
	return out
}

// defaultTeams returns the active league's team list: every subsystem that
// needs "the league's teams" (seat claiming, division split, round math,
// schedule generation) reads a []Team / []string derived from this slice,
// never a bare literal team count or division name (competition-formats
// spec section 1.3). Matchup pairing does NOT index into this slice; it
// reads the persisted SeasonSchedule (schedule.go).
//
// The name is historical (it once returned one hardcoded reference
// league); it now returns whichever config is active — see activeTeams
// and applyActiveConfig in config.go — or, once a commissioner's seat trim
// has run (instance B unclaimed-seat spec, applySeatTrim above), the trimmed list.
func defaultTeams() []Team {
	teamRuntimeMu.RLock()
	defer teamRuntimeMu.RUnlock()
	if runtimeTeamsSet {
		return runtimeTeams
	}
	return activeTeams
}

// defaultTeamIDs returns the active league's team IDs in their configured
// order. It is the fallback draft order and the permutation set that
// Store.SetDraftOrder validates against.
func defaultTeamIDs() []string {
	teams := defaultTeams()
	ids := make([]string, len(teams))
	for index, team := range teams {
		ids[index] = team.ID
	}
	return ids
}

func defaultPlayers() []Player {
	return []Player{
		{ID: "p-01", GSISID: "00-0036900", Name: "Ja'Marr Chase", Position: "WR", NFLTeam: "CIN", Opponent: "vs CLE", Projection: 20.8, Points: 0, Status: "Available", News: "Sample player. Real projections load when the pool arrives."},
		{ID: "p-02", GSISID: "00-0038542", Name: "Bijan Robinson", Position: "RB", NFLTeam: "ATL", Opponent: "vs TB", Projection: 19.7, Points: 0, Status: "Available", News: "Three-down workload profile."},
		{ID: "p-03", GSISID: "00-0036322", Name: "Justin Jefferson", Position: "WR", NFLTeam: "MIN", Opponent: "@ GB", Projection: 19.5, Points: 0, Status: "Available", News: "Elite target-share profile."},
		{ID: "p-04", GSISID: "00-0039139", Name: "Jahmyr Gibbs", Position: "RB", NFLTeam: "DET", Opponent: "vs CHI", Projection: 18.9, Points: 0, Status: "Available", News: "High-value touches in the sample projection."},
		{ID: "p-05", GSISID: "00-0036358", Name: "CeeDee Lamb", Position: "WR", NFLTeam: "DAL", Opponent: "@ PHI", Projection: 18.4, Points: 0, Status: "Available", News: "Volume-driven WR1 profile."},
		{ID: "p-06", GSISID: "00-0034796", Name: "Lamar Jackson", Position: "QB", NFLTeam: "BAL", Opponent: "vs PIT", Projection: 22.6, Points: 0, Status: "Available", News: "Dual-threat ceiling in the sample pool."},
		{ID: "p-07", GSISID: "00-0036963", Name: "Amon-Ra St. Brown", Position: "WR", NFLTeam: "DET", Opponent: "vs CHI", Projection: 17.8, Points: 0, Status: "Available", News: "Reliable interior target profile."},
		{ID: "p-08", GSISID: "00-0039338", Name: "Brock Bowers", Position: "TE", NFLTeam: "LV", Opponent: "@ DEN", Projection: 15.9, Points: 0, Status: "Available", News: "Premium tight-end advantage."},
		{ID: "p-09", GSISID: "00-0034857", Name: "Josh Allen", Position: "QB", NFLTeam: "BUF", Opponent: "vs MIA", Projection: 22.1, Points: 0, Status: "Available", News: "Top-tier weekly scoring ceiling."},
		{ID: "p-10", GSISID: "00-0039075", Name: "Puka Nacua", Position: "WR", NFLTeam: "LAR", Opponent: "@ SF", Projection: 17.2, Points: 0, Status: "Available", News: "High-volume demo projection."},
		{ID: "p-11", GSISID: "00-0034844", Name: "Saquon Barkley", Position: "RB", NFLTeam: "PHI", Opponent: "vs DAL", Projection: 17.0, Points: 0, Status: "Available", News: "Explosive rushing profile."},
		{ID: "p-12", GSISID: "00-0037744", Name: "Trey McBride", Position: "TE", NFLTeam: "ARI", Opponent: "vs SEA", Projection: 14.8, Points: 0, Status: "Available", News: "Target-volume edge at tight end."},
	}
}
