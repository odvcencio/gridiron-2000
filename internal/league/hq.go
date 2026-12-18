package league

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// ActionCenterStage is the finite manager-season journey shown above the
// dashboard's unchanged matchup/announcement/standings/activity overview.
type ActionCenterStage string

const (
	ActionCenterEntry              ActionCenterStage = "entry"
	ActionCenterPreDraft           ActionCenterStage = "predraft"
	ActionCenterDraftLive          ActionCenterStage = "draft_live"
	ActionCenterPostDraftPreseason ActionCenterStage = "postdraft_preseason"
	ActionCenterRegularSeason      ActionCenterStage = "regular_season"
	ActionCenterPlayoffs           ActionCenterStage = "playoffs"
	ActionCenterSeasonComplete     ActionCenterStage = "season_complete"
	ActionCenterUnknown            ActionCenterStage = "unknown"
)

type ActionCenterPriority string

const (
	ActionCenterPriorityEntry       ActionCenterPriority = "entry"
	ActionCenterPriorityOnClock     ActionCenterPriority = "on_clock"
	ActionCenterPriorityDeadline    ActionCenterPriority = "deadline"
	ActionCenterPriorityStable      ActionCenterPriority = "stable"
	ActionCenterPriorityPreparation ActionCenterPriority = "preparation"
	ActionCenterPriorityInfo        ActionCenterPriority = "informational"
)

// actionCenterLabelOnTrack/actionCenterLabelNeedsYou (wave-8 audit item
// 7) are the two plain-word PriorityLabel chips every ActionCenterPriorityStable
// action now carries, replacing the shouted "STABLE TASK" jargon. Both
// share the same Priority (ordering is unaffected); the wording only
// distinguishes whether the task sits beside the chip needing the
// viewer's own decision (a trade offer waiting in their inbox: "Needs
// you") from one that is simply available to look over, nothing
// pending (a lineup with no problems, a Pick'em week with nothing open
// or missed, a waiver claim already filed and waiting on the league's
// own schedule: "On track").
const (
	actionCenterLabelOnTrack  = "On track"
	actionCenterLabelNeedsYou = "Needs you"
)

func actionCenterPriorityRank(p ActionCenterPriority) int {
	switch p {
	case ActionCenterPriorityEntry:
		return 0
	case ActionCenterPriorityOnClock:
		return 1
	case ActionCenterPriorityDeadline:
		return 2
	case ActionCenterPriorityStable:
		return 3
	case ActionCenterPriorityPreparation:
		return 4
	default:
		return 5
	}
}

// These facts intentionally retain exact Pick'em buckets; one unpicked count
// cannot distinguish a future lock from a game missed after kickoff.
type ActionCenterPickemFacts struct {
	Week            int
	GameCount       int
	PickedCount     int
	OpenUnpicked    int
	LockedUnpicked  int
	NextOpenLock    time.Time
	HasNextOpenLock bool
}

type ActionCenterLineupFacts struct {
	Week            int
	Problems        int
	FirstKickoff    time.Time
	HasFirstKickoff bool
}

// ActionCenterIRFacts counts the viewer's IR occupants that no longer
// qualify (irHealedAlerts): the roster is out of compliance until each is
// activated, or the league drops him at Deadline.
type ActionCenterIRFacts struct {
	Healed      int
	FirstName   string
	Deadline    time.Time
	HasDeadline bool
}

type ActionCenterTradeFacts struct {
	IncomingOpen       int
	AcceptedReview     int
	OutgoingOpen       int
	NextReviewDeadline time.Time
	HasReviewDeadline  bool
	TradeDeadline      time.Time
	HasTradeDeadline   bool
	// RecentlyExecuted names the most recently executed trade involving
	// the viewer's team, resolved within tradeRecentExecutionWindow of
	// now (J3 F32, 2026-09-04 audit): a trade could execute — moving the
	// viewer's own roster — while the review window closed with nobody
	// watching, and nothing in the app said so afterward. There is no
	// "last visit" timestamp anywhere in this app to compare against, so
	// this bounded window is the owner call standing in for it.
	// RecentlyExecutedAtLabel is pre-formatted in service.go (league
	// time, zone, and relative phrase, s.leagueTimeStamp) since hq.go's
	// pure fact-to-card builders carry no *Service to format with.
	RecentlyExecuted        bool
	RecentlyExecutedOther   string
	RecentlyExecutedAtLabel string
}

type ActionCenterWaiverFacts struct {
	OpenClaims int
	NextRun    time.Time
	HasNextRun bool
	// DeskNextRun/HasDeskNextRun (J3 F9) is the waiver desk's own next
	// scheduled processing instant, populated whenever waivers are open
	// (draft complete) whether or not the viewer has a claim filed, so the
	// home page can name the run even for a manager with nothing pending.
	DeskNextRun    time.Time
	HasDeskNextRun bool
}

type ActionCenterPlayoffDFSFacts struct {
	Enabled     bool
	Active      bool
	SlateCode   string
	SlateLabel  string
	FilledSlots int
	TotalSlots  int
	NextLock    time.Time
	HasNextLock bool
}

type ActionCenterPlayoffFacts struct {
	InBestOfWorst    bool
	BestOfWorstRank  int
	BestOfWorstTotal string
	BestOfWorstWeeks string
	HasPlayoffHub    bool
	AdvanceReady     bool
	AdvanceWeek      int
}

type ActionCenterSuperBowlFacts struct {
	Open      bool
	Remaining int
	Allocated int
	BoardFull bool
}

// ActionCenterFacts is the service-to-pure-model boundary. BuildActionCenter
// performs no store, clock, or request access.
type ActionCenterFacts struct {
	Now              time.Time
	Location         *time.Location
	EntryState       PublicEntryState
	EntryStateLabel  string
	EntryHeadline    string
	EntryActionHref  string
	EntryActionLabel string
	EntryDetail      string
	Admitted         bool
	HasSeat          bool
	TeamID           string
	TeamName         string
	// TeamNameIsSeedPlaceholder (F9) reports whether TeamName still equals
	// teamID's configured seed name (Service.TeamNameIsSeedPlaceholder) —
	// nothing previously prompted a manager to personalize a franchise
	// still named, for example, "Placeholder go here."
	TeamNameIsSeedPlaceholder bool
	Commissioner              bool
	DraftStarted              bool
	DraftComplete             bool
	DraftAt                   time.Time
	ViewerOnClock             bool
	OnClockTeamName           string
	ClockDeadline             time.Time
	ClockPaused               bool
	Ready                     bool
	BoardCount                int
	SeatCapacity              int
	ClaimedSeats              int
	ReadySeats                int
	DraftOrderSet             bool
	DraftPoolCount            int
	DraftPoolTarget           int
	SeasonPhase               string
	ScheduleExists            bool
	WeekCloseWeek             int
	WeekCloseFinal            bool
	WeekCloseReady            bool
	WeekCloseGamesFinal       int
	WeekCloseGamesTotal       int
	WeekCloseStatsFresh       bool
	WeekCloseReason           string
	Pickem                    ActionCenterPickemFacts
	Lineup                    ActionCenterLineupFacts
	IR                        ActionCenterIRFacts
	Trades                    ActionCenterTradeFacts
	Waivers                   ActionCenterWaiverFacts
	PlayoffDFS                ActionCenterPlayoffDFSFacts
	PlayoffMode               ActionCenterPlayoffFacts
	SuperBowl                 ActionCenterSuperBowlFacts
}

type ActionCenterAction struct {
	ID            string
	Priority      ActionCenterPriority
	PriorityLabel string
	Label         string
	Detail        string
	Href          string
	DueAt         time.Time
	HasDueAt      bool
	DueLabel      string
	Urgent        bool
	Primary       bool
	// NativeNavigation keeps OAuth and other browser hand-off endpoints out
	// of GoSX's managed-link fetch/prefetch path.
	NativeNavigation bool
}

// ActionCenterActionCard is the render-time shape used by the typed home
// adapter. Its name intentionally mirrors the strict GSX card declaration;
// GoSX proves the nested slice by shape and stable type name at render time.
type ActionCenterActionCard struct {
	ID               string
	Priority         string
	PriorityLabel    string
	Label            string
	Detail           string
	Href             string
	DueAt            string
	HasDueAt         bool
	DueLabel         string
	Urgent           bool
	Primary          bool
	NativeNavigation bool
}

type ActionCenter struct {
	Stage               ActionCenterStage
	StageLabel          string
	Heading             string
	Summary             string
	HasActions          bool
	ActionCount         int
	Actions             []ActionCenterAction
	HasCommissioner     bool
	CommissionerActions []ActionCenterAction
}

// BuildActionCenter is pure and deterministic for a fixed facts instant.
func BuildActionCenter(f ActionCenterFacts) ActionCenter {
	c := ActionCenter{Stage: resolveActionCenterStage(f)}
	c.StageLabel, c.Heading, c.Summary = actionCenterCopy(c.Stage, f)
	var actions []ActionCenterAction
	if a := entryAction(f); a != nil {
		actions = append(actions, *a)
	}
	if f.Admitted && f.PlayoffDFS.Active && f.PlayoffDFS.TotalSlots > 0 {
		actions = append(actions, playoffDFSAction(f))
	}
	if f.Admitted {
		actions = append(actions, superBowlActions(f)...)
	}
	if f.HasSeat {
		if a := draftAction(f); a.ID != "" {
			actions = append(actions, a)
		}
		if c.Stage != ActionCenterSeasonComplete {
			if a := lineupAction(f); a != nil {
				actions = append(actions, *a)
			}
			if a := irAction(f); a != nil {
				actions = append(actions, *a)
			}
			actions = append(actions, pickemActions(f)...)
			actions = append(actions, tradeActions(f)...)
			if a := waiverAction(f); a != nil {
				actions = append(actions, *a)
			}
		} else {
			actions = append(actions, pickemActions(f)...)
		}
		if c.Stage == ActionCenterPlayoffs {
			actions = append(actions, playoffHubActions(f)...)
		}
		actions = append(actions, preparationActions(f)...)
	}
	// F11 (gap-audit J2): two days out, the commissioner's real job is
	// seat readiness and starting the draft, but the home page ranked a
	// manager's pick'em review first and carried the commissioner's own
	// task only in the always-secondary "COMMISSIONER OVERLAY" aside
	// below. This promotes it into the SAME sorted list every manager
	// task shares — DueAt is the draft's own start time, so it sorts
	// first under sortActionCenterActions' own unchanged time-remaining
	// rule, exactly like any other deadline-priority task.
	if f.Commissioner && resolveActionCenterStage(f) == ActionCenterPreDraft {
		actions = append(actions, commissionerPreDraftAction(f))
	}
	sortActionCenterActions(actions)
	if len(actions) == 0 {
		actions = append(actions, informationalAction(f))
	}
	c.Actions, c.HasActions, c.ActionCount = actions, true, len(actions)
	if f.Commissioner {
		c.CommissionerActions = commissionerActions(f)
		c.HasCommissioner = len(c.CommissionerActions) > 0
	}
	return c
}

func resolveActionCenterStage(f ActionCenterFacts) ActionCenterStage {
	if !f.HasSeat || !f.Admitted ||
		f.EntryState == PublicEntryAuthenticatedPending ||
		f.EntryState == PublicEntryCoManagerPending ||
		f.EntryState == PublicEntryAdmittedSeatlessOpen ||
		f.EntryState == PublicEntryAdmittedSeatlessFull {
		return ActionCenterEntry
	}
	if f.DraftStarted && !f.DraftComplete {
		return ActionCenterDraftLive
	}
	if f.DraftComplete {
		switch f.SeasonPhase {
		case PhaseRegularSeason:
			return ActionCenterRegularSeason
		case PhasePlayoffs:
			return ActionCenterPlayoffs
		case PhaseSeasonComplete:
			return ActionCenterSeasonComplete
		case "", "preseason":
			return ActionCenterPostDraftPreseason
		default:
			return ActionCenterUnknown
		}
	}
	return ActionCenterPreDraft
}

func actionCenterCopy(stage ActionCenterStage, f ActionCenterFacts) (string, string, string) {
	switch stage {
	case ActionCenterEntry:
		stageLabel := "ENTRY // NEXT STEP"
		headline := "GET INTO THE LEAGUE."
		if strings.TrimSpace(f.EntryStateLabel) != "" {
			stageLabel = strings.TrimSpace(f.EntryStateLabel)
		}
		if strings.TrimSpace(f.EntryHeadline) != "" {
			headline = strings.TrimSpace(f.EntryHeadline)
		}
		// summary (F8, J4 console gap-audit): "before setting up the
		// season" is a draft-era phrase — false once the draft is
		// complete and the season is already under way, exactly the
		// state a released manager (or any other post-draft entry
		// stage viewer) reads it in.
		summary := "Complete admission or claim a franchise before setting up the season."
		if f.DraftComplete {
			summary = "Complete admission or claim a franchise to join the season already under way."
		}
		return stageLabel, headline, summary
	case ActionCenterPreDraft:
		return "PRE-DRAFT // GET READY", "BUILD YOUR SEASON.", "Finish the manager decisions that make draft night and Week 1 count."
	case ActionCenterDraftLive:
		if f.ViewerOnClock {
			return "DRAFT LIVE // YOUR TURN", "YOU ARE ON THE CLOCK.", "The draft is live. Open the room before the clock moves."
		}
		return "DRAFT LIVE // FOLLOW THE ROOM", "THE ROOM IS LIVE.", "The commissioner opened the draft. Follow the room for your turn."
	case ActionCenterPostDraftPreseason:
		return "POST-DRAFT // PRESEASON", "TURN PICKS INTO A SEASON.", "Set the lineup, make open Pick'em calls, and get ready for kickoff."
	case ActionCenterUnknown:
		return "SEASON PHASE UNAVAILABLE", "CHECK LEAGUE STATUS.", "The season phase is not recognized. Ask your commissioner to confirm the league state."
	case ActionCenterRegularSeason:
		return "REGULAR SEASON // TODAY", "KEEP THE SEASON MOVING.", "Deadlines and manager decisions stay visible in the order they matter."
	case ActionCenterPlayoffs:
		return "PLAYOFFS // POSTSEASON MODE", "POSTSEASON MODE IS LIVE.", "Follow the commissioner's published postseason plan, set the right lineup, and finish open picks."
	case ActionCenterSeasonComplete:
		return "SEASON COMPLETE // RECORD", "THE SEASON IS IN THE BOOKS.", "Review the final record, standings, and league wire."
	default:
		return "LEAGUE HQ", "YOUR NEXT MOVE.", "Open a surface below to continue."
	}
}

func entryAction(f ActionCenterFacts) *ActionCenterAction {
	if f.HasSeat || f.EntryState == PublicEntryPrimary || f.EntryState == PublicEntryCoManager {
		return nil
	}
	href, label, detail := strings.TrimSpace(f.EntryActionHref), strings.TrimSpace(f.EntryActionLabel), strings.TrimSpace(f.EntryDetail)
	if href == "" {
		href = "/guide#identity"
	}
	if label == "" {
		label = "Complete league entry"
	}
	if detail == "" {
		detail = "Your account needs one deliberate entry step before league controls unlock."
	}
	return &ActionCenterAction{
		ID: "entry", Priority: ActionCenterPriorityEntry, PriorityLabel: "NEXT STEP",
		Label: label, Detail: detail, Href: href, Primary: true,
		NativeNavigation: strings.HasPrefix(href, "/auth/"),
	}
}

func draftAction(f ActionCenterFacts) ActionCenterAction {
	if f.DraftStarted && !f.DraftComplete && f.ViewerOnClock {
		detail := "Open the draft room to make your pick."
		if f.OnClockTeamName != "" {
			detail = fmt.Sprintf("%s is on the clock. Open the draft room to make your pick.", f.OnClockTeamName)
		}
		if f.ClockPaused {
			detail = "The commissioner paused the clock. Open the room to follow the state."
		}
		return ActionCenterAction{ID: "draft-on-clock", Priority: ActionCenterPriorityOnClock, PriorityLabel: "ON THE CLOCK", Label: "Open draft room", Detail: detail, Href: "/draft", DueAt: f.ClockDeadline, HasDueAt: !f.ClockDeadline.IsZero(), DueLabel: "CLOCK DEADLINE", Urgent: !f.ClockPaused, Primary: true}
	}
	if f.DraftStarted && !f.DraftComplete {
		return ActionCenterAction{ID: "draft-live", Priority: ActionCenterPriorityInfo, PriorityLabel: "LIVE", Label: "Follow draft room", Detail: "The commissioner opened the draft. Follow the room for your turn.", Href: "/draft"}
	}
	return ActionCenterAction{}
}

func lineupAction(f ActionCenterFacts) *ActionCenterAction {
	if !f.DraftComplete || resolveActionCenterStage(f) == ActionCenterSeasonComplete {
		return nil
	}
	week := f.Lineup.Week
	if week <= 0 {
		week = 1
	}
	href := fmt.Sprintf("/team?week=%d", week)
	if f.Lineup.Problems > 0 {
		detail := fmt.Sprintf("%d lineup slot", f.Lineup.Problems) + pluralSuffix(f.Lineup.Problems) + " need attention. Check each player's game lock."
		return &ActionCenterAction{ID: "lineup", Priority: ActionCenterPriorityDeadline, PriorityLabel: "BEFORE KICKOFF", Label: "Fix your lineup", Detail: detail, Href: href, DueAt: f.Lineup.FirstKickoff, HasDueAt: f.Lineup.HasFirstKickoff, DueLabel: "PLAYER LOCK", Urgent: true, Primary: true}
	}
	return &ActionCenterAction{ID: "lineup-review", Priority: ActionCenterPriorityStable, PriorityLabel: actionCenterLabelOnTrack, Label: "Review your lineup", Detail: fmt.Sprintf("Week %d starters and bench are ready to review.", week), Href: href}
}

func playoffDFSAction(f ActionCenterFacts) ActionCenterAction {
	href := "/dfs"
	if strings.TrimSpace(f.PlayoffDFS.SlateCode) != "" {
		href += "?slate=" + f.PlayoffDFS.SlateCode
	}
	label := f.PlayoffDFS.SlateLabel
	if label == "" {
		label = "Playoff Blitz"
	}
	if f.PlayoffDFS.FilledSlots < f.PlayoffDFS.TotalSlots {
		return ActionCenterAction{
			ID: "playoff-dfs-entry", Priority: ActionCenterPriorityDeadline, PriorityLabel: "PLAYOFF BLITZ",
			Label: fmt.Sprintf("Set %s DFS lineup", label),
			Detail: fmt.Sprintf("%d of %d seats filled for %s. Open to all signed-in league members.", f.PlayoffDFS.FilledSlots, f.PlayoffDFS.TotalSlots, label),
			Href: href, DueAt: f.PlayoffDFS.NextLock, HasDueAt: f.PlayoffDFS.HasNextLock, DueLabel: "NEXT KICKOFF", Urgent: true,
		}
	}
	return ActionCenterAction{
		ID: "playoff-dfs-review", Priority: ActionCenterPriorityStable, PriorityLabel: actionCenterLabelOnTrack,
		Label: fmt.Sprintf("Review %s DFS lineup", label),
		Detail: fmt.Sprintf("All %d Playoff Blitz seats are filled for %s.", f.PlayoffDFS.TotalSlots, label),
		Href: href, DueAt: f.PlayoffDFS.NextLock, HasDueAt: f.PlayoffDFS.HasNextLock, DueLabel: "NEXT KICKOFF",
	}
}

func playoffHubActions(f ActionCenterFacts) []ActionCenterAction {
	out := make([]ActionCenterAction, 0, 2)
	if f.PlayoffMode.InBestOfWorst {
		out = append(out, ActionCenterAction{
			ID: "playoffs-best-of-worst", Priority: ActionCenterPriorityInfo, PriorityLabel: "BEST OF THE WORST",
			Label: "Follow Best of the Worst race",
			Detail: fmt.Sprintf("Rank #%d (%s pts) in %s cumulative points.", f.PlayoffMode.BestOfWorstRank, f.PlayoffMode.BestOfWorstTotal, f.PlayoffMode.BestOfWorstWeeks),
			Href: "/playoffs#best-of-worst",
		})
	}
	out = append(out, ActionCenterAction{
		ID: "playoffs-hub", Priority: ActionCenterPriorityInfo, PriorityLabel: "PLAYOFFS",
		Label: "Open Playoff Hub",
		Detail: "View the Championship bracket, 3rd place matchup, and Best of the Worst standings.",
		Href: "/playoffs",
	})
	return out
}

// irAction asks the manager to activate an IR player who no longer
// qualifies before the league drops him at his next kickoff.
func irAction(f ActionCenterFacts) *ActionCenterAction {
	if f.IR.Healed == 0 {
		return nil
	}
	detail := fmt.Sprintf("%s no longer qualifies for IR. Activate him, dropping someone if your roster is full, or the league drops him at kickoff.", f.IR.FirstName)
	if f.IR.Healed > 1 {
		detail = fmt.Sprintf("%d IR players no longer qualify. Activate them, dropping players if your roster is full, or the league drops them at kickoff.", f.IR.Healed)
	}
	return &ActionCenterAction{ID: "ir-healed", Priority: ActionCenterPriorityDeadline, PriorityLabel: "ROSTER RULE", Label: "Activate your IR player", Detail: detail, Href: "/team#team-ir", DueAt: f.IR.Deadline, HasDueAt: f.IR.HasDeadline, DueLabel: "DROP DEADLINE", Urgent: true, Primary: true}
}

func superBowlActions(f ActionCenterFacts) []ActionCenterAction {
	if !f.SuperBowl.Open || f.SuperBowl.Remaining <= 0 {
		return nil
	}
	detail := fmt.Sprintf("Claim %d remaining square%s (%d allocated) before the Super Bowl board locks.",
		f.SuperBowl.Remaining, pluralSuffix(f.SuperBowl.Remaining), f.SuperBowl.Allocated)
	return []ActionCenterAction{{
		ID:            "superbowl-claim",
		Priority:      ActionCenterPriorityDeadline,
		PriorityLabel: "SUPER BOWL KNOCKOUT",
		Label:         "Claim your Super Bowl squares",
		Detail:        detail,
		Href:          "/superbowl",
		Urgent:        true,
	}}
}

func pickemActions(f ActionCenterFacts) []ActionCenterAction {
	if f.Pickem.GameCount == 0 {
		return nil
	}
	if resolveActionCenterStage(f) == ActionCenterSeasonComplete && f.Pickem.Week < 18 {
		return nil
	}
	href := "/pickem"
	if f.Pickem.Week > 0 {
		href = fmt.Sprintf("/pickem?week=%d", f.Pickem.Week)
	}
	var out []ActionCenterAction
	if f.Pickem.OpenUnpicked > 0 {
		detail := fmt.Sprintf("%d open game", f.Pickem.OpenUnpicked) + pluralSuffix(f.Pickem.OpenUnpicked) + " still need a pick."
		out = append(out, ActionCenterAction{ID: "pickem-open", Priority: ActionCenterPriorityDeadline, PriorityLabel: "BEFORE LOCK", Label: "Make open Pick'em picks", Detail: detail, Href: href, DueAt: f.Pickem.NextOpenLock, HasDueAt: f.Pickem.HasNextOpenLock, DueLabel: "NEXT GAME LOCK", Urgent: true})
	}
	if f.Pickem.LockedUnpicked > 0 {
		out = append(out, ActionCenterAction{ID: "pickem-missed", Priority: ActionCenterPriorityDeadline, PriorityLabel: "LOCKED", Label: "Review Pick'em results", Detail: fmt.Sprintf("%d game", f.Pickem.LockedUnpicked) + pluralSuffix(f.Pickem.LockedUnpicked) + " locked without a pick; review the slate.", Href: href, Urgent: true})
	}
	if len(out) == 0 {
		slateName := fmt.Sprintf("Week %d", f.Pickem.Week)
		switch f.Pickem.Week {
		case 19:
			slateName = "Wild Card"
		case 20:
			slateName = "Divisional"
		case 21:
			slateName = "Conference"
		case 22:
			slateName = "Super Bowl"
		}
		out = append(out, ActionCenterAction{ID: "pickem-review", Priority: ActionCenterPriorityStable, PriorityLabel: actionCenterLabelOnTrack, Label: "Review Pick'em HQ", Detail: fmt.Sprintf("%s has %d game", slateName, f.Pickem.GameCount) + pluralSuffix(f.Pickem.GameCount) + " on the slate.", Href: href})
	}
	return out
}

func tradeActions(f ActionCenterFacts) []ActionCenterAction {
	var out []ActionCenterAction
	if f.Trades.AcceptedReview > 0 {
		out = append(out, ActionCenterAction{ID: "trade-review", Priority: ActionCenterPriorityDeadline, PriorityLabel: "TRADE REVIEW", Label: "Review accepted trade", Detail: fmt.Sprintf("%d accepted trade", f.Trades.AcceptedReview) + pluralSuffix(f.Trades.AcceptedReview) + " still in the review window.", Href: "/trades", DueAt: f.Trades.NextReviewDeadline, HasDueAt: f.Trades.HasReviewDeadline, DueLabel: "REVIEW DEADLINE", Urgent: true})
	}
	if f.Trades.IncomingOpen > 0 {
		// Urgent: true (J3 F7) makes the card carry the same URGENT badge
		// the attention chip already counts an open incoming offer toward;
		// Priority stays ActionCenterPriorityStable so card order is
		// unaffected here.
		out = append(out, ActionCenterAction{ID: "trade-inbox", Priority: ActionCenterPriorityStable, PriorityLabel: actionCenterLabelNeedsYou, Label: "Review incoming trade", Detail: fmt.Sprintf("%d trade offer", f.Trades.IncomingOpen) + pluralSuffix(f.Trades.IncomingOpen) + " waiting in your inbox.", Href: "/trades", Urgent: true, Primary: true})
	}
	if f.DraftComplete && f.Trades.HasTradeDeadline && f.Now.Before(f.Trades.TradeDeadline) {
		out = append(out, ActionCenterAction{ID: "trade-deadline", Priority: ActionCenterPriorityDeadline, PriorityLabel: "DEADLINE", Label: "Review trade desk", Detail: "Trades remain available until the configured league deadline.", Href: "/trades", DueAt: f.Trades.TradeDeadline, HasDueAt: true, DueLabel: "TRADE DEADLINE"})
	}
	if f.Trades.OutgoingOpen > 0 {
		out = append(out, ActionCenterAction{ID: "trade-outbox", Priority: ActionCenterPriorityInfo, PriorityLabel: "IN PROGRESS", Label: "Check trade outbox", Detail: fmt.Sprintf("%d outgoing trade", f.Trades.OutgoingOpen) + pluralSuffix(f.Trades.OutgoingOpen) + " in progress.", Href: "/trades"})
	}
	// trade-executed (J3 F32, 2026-09-04 audit): the review window can
	// close and move the viewer's own roster with nobody watching, and
	// the app had no in-product record that it happened. Informational,
	// not urgent — the trade already resolved; there is nothing left to
	// decide.
	if f.Trades.RecentlyExecuted {
		out = append(out, ActionCenterAction{ID: "trade-executed", Priority: ActionCenterPriorityInfo, PriorityLabel: "TRADE EXECUTED", Label: "Trade executed with " + f.Trades.RecentlyExecutedOther, Detail: fmt.Sprintf("Your trade with %s executed %s.", f.Trades.RecentlyExecutedOther, f.Trades.RecentlyExecutedAtLabel), Href: "/trades"})
	}
	return out
}

func waiverAction(f ActionCenterFacts) *ActionCenterAction {
	if f.Waivers.OpenClaims <= 0 {
		return waiverOpenAction(f)
	}
	detail := fmt.Sprintf("%d open waiver claim", f.Waivers.OpenClaims) + pluralSuffix(f.Waivers.OpenClaims) + " are filed for your team."
	priority, priorityLabel := ActionCenterPriorityStable, actionCenterLabelOnTrack
	urgent := false
	location := f.Location
	if location == nil {
		location = time.UTC
	}
	if f.Waivers.HasNextRun {
		priority, priorityLabel = ActionCenterPriorityDeadline, "WAIVER PROCESSING"
		urgent = !f.Now.Before(f.Waivers.NextRun)
		if urgent {
			detail += " Waiver processing is due now; review the claim resolution."
		} else {
			detail += fmt.Sprintf(" Processing is scheduled for %s; review the claim resolution.", f.Waivers.NextRun.In(location).Format("Mon Jan 2 · 3:04 PM MST"))
		}
	}
	return &ActionCenterAction{ID: "waiver-claims", Priority: priority, PriorityLabel: priorityLabel, Label: "Review waiver claims", Detail: detail, Href: "/players", DueAt: f.Waivers.NextRun, HasDueAt: f.Waivers.HasNextRun, DueLabel: "WAIVER PROCESSING", Urgent: urgent}
}

// waiverOpenAction (J3 F9) tells a manager with no claim filed that the
// waiver desk is open and names the next run — before this fix the home
// page never mentioned waivers until a claim already existed.
func waiverOpenAction(f ActionCenterFacts) *ActionCenterAction {
	if !f.DraftComplete || !f.Waivers.HasDeskNextRun || resolveActionCenterStage(f) == ActionCenterSeasonComplete {
		return nil
	}
	location := f.Location
	if location == nil {
		location = time.UTC
	}
	when := f.Waivers.DeskNextRun.In(location).Format("Mon Jan 2 · 3:04 PM MST")
	detail := fmt.Sprintf("Waivers run %s · %s. File a claim from the Player Pool.", when, relativeTime(f.Now, f.Waivers.DeskNextRun))
	return &ActionCenterAction{ID: "waiver-open", Priority: ActionCenterPriorityInfo, PriorityLabel: "WAIVERS OPEN", Label: "Waivers are open", Detail: detail, Href: "/players", DueAt: f.Waivers.DeskNextRun, HasDueAt: true, DueLabel: "WAIVER PROCESSING"}
}

func preparationActions(f ActionCenterFacts) []ActionCenterAction {
	if f.DraftComplete || f.DraftStarted {
		return nil
	}
	var out []ActionCenterAction
	if f.BoardCount == 0 {
		out = append(out, ActionCenterAction{ID: "draft-board", Priority: ActionCenterPriorityPreparation, PriorityLabel: "PREPARATION", Label: "Build your Draft Board", Detail: "Save a shared player order before draft night. " + draftMeetingDetail(f), Href: "/board", DueAt: f.DraftAt, HasDueAt: !f.DraftAt.IsZero(), DueLabel: "DRAFT MEETING"})
	}
	if !f.Ready {
		out = append(out, ActionCenterAction{ID: "draft-ready", Priority: ActionCenterPriorityPreparation, PriorityLabel: "PREPARATION", Label: "Check in for the draft", Detail: "Mark this seat ready from the draft room when your board is set. " + draftMeetingDetail(f), Href: "/draft", DueAt: f.DraftAt, HasDueAt: !f.DraftAt.IsZero(), DueLabel: "DRAFT MEETING"})
	}
	if f.TeamNameIsSeedPlaceholder {
		out = append(out, ActionCenterAction{ID: "rename-placeholder", Priority: ActionCenterPriorityPreparation, PriorityLabel: "PREPARATION", Label: "Name your franchise", Detail: fmt.Sprintf("Your team is still called %q.", f.TeamName), Href: "/team?identity=edit#team-identity"})
	}
	return out
}

func draftMeetingDetail(f ActionCenterFacts) string {
	location := f.Location
	if location == nil {
		location = time.UTC
	}
	if f.DraftAt.IsZero() {
		return "The scheduled time is the meeting point; the commissioner starts the room intentionally."
	}
	return fmt.Sprintf("Draft meeting: %s. The scheduled time is the meeting point; the commissioner starts the room intentionally.", f.DraftAt.In(location).Format("Monday, January 2 · 3:04 PM MST"))
}

func informationalAction(f ActionCenterFacts) ActionCenterAction {
	switch resolveActionCenterStage(f) {
	case ActionCenterPreDraft:
		return ActionCenterAction{ID: "draft-info", Priority: ActionCenterPriorityInfo, PriorityLabel: "INFORMATION", Label: "Open draft room", Detail: "Review the schedule, order, and room protocol. " + draftMeetingDetail(f), Href: "/draft", DueAt: f.DraftAt, HasDueAt: !f.DraftAt.IsZero(), DueLabel: "DRAFT MEETING"}
	case ActionCenterPostDraftPreseason:
		return ActionCenterAction{ID: "matchups-info", Priority: ActionCenterPriorityInfo, PriorityLabel: "INFORMATION", Label: "Open matchup center", Detail: "The regular season begins when the published schedule opens.", Href: "/matchups"}
	case ActionCenterSeasonComplete:
		return ActionCenterAction{ID: "record-info", Priority: ActionCenterPriorityInfo, PriorityLabel: "INFORMATION", Label: "Review final record", Detail: "Open the matchup center for the completed season record.", Href: "/matchups"}
	default:
		return ActionCenterAction{ID: "matchups-info", Priority: ActionCenterPriorityInfo, PriorityLabel: "INFORMATION", Label: "Open matchup center", Detail: "Follow the league's current matchups and standings.", Href: "/matchups"}
	}
}

func playoffAdvanceAction(f ActionCenterFacts) *ActionCenterAction {
	if !f.PlayoffMode.AdvanceReady || f.PlayoffMode.AdvanceWeek <= 0 {
		return nil
	}
	detail := fmt.Sprintf("Playoff Week %d final NFL scores and starter ledgers are settled. Advance the published bracket to score and seed the next round.", f.PlayoffMode.AdvanceWeek)
	return &ActionCenterAction{
		ID: "commissioner-playoff-advance", Priority: ActionCenterPriorityDeadline, PriorityLabel: "READY TO ADVANCE",
		Label: "Advance playoff bracket", Detail: detail, Href: "/admin?section=playoffs#admin-playoffs",
		Urgent: true, Primary: true,
	}
}

// commissionerPreDraftAction (F11, gap-audit J2) is the commissioner's own
// pre-draft task, promoted into BuildActionCenter's main sorted list (see
// that function's own doc comment). Label names the draft's own weekday
// ("Start the draft Sunday") rather than a fixed day name, since the
// scheduled meeting can fall on any day; Detail states plain readiness
// counts and points at the runbook that walks the rest of the sequence.
func commissionerPreDraftAction(f ActionCenterFacts) ActionCenterAction {
	capacity := f.SeatCapacity
	if capacity <= 0 {
		capacity = f.ClaimedSeats
	}
	location := f.Location
	if location == nil {
		location = time.UTC
	}
	weekday := "the scheduled meeting"
	if !f.DraftAt.IsZero() {
		weekday = f.DraftAt.In(location).Format("Monday")
	}
	return ActionCenterAction{
		ID: "commissioner-start-draft", Priority: ActionCenterPriorityDeadline, PriorityLabel: "COMMISSIONER",
		Label:  "Start the draft " + weekday,
		Detail: fmt.Sprintf("%d of %d checked in · open the runbook.", f.ReadySeats, capacity),
		Href:   "/admin?section=draft-control#admin-draft-control",
		DueAt:  f.DraftAt, HasDueAt: !f.DraftAt.IsZero(), DueLabel: "DRAFT MEETING",
		Primary: true,
	}
}

func commissionerActions(f ActionCenterFacts) []ActionCenterAction {
	if f.DraftComplete {
		if action := weekCloseAction(f); action != nil {
			return []ActionCenterAction{*action}
		}
		if action := playoffAdvanceAction(f); action != nil {
			return []ActionCenterAction{*action}
		}
		return nil
	}
	if f.DraftStarted {
		return []ActionCenterAction{{ID: "commissioner-clock", Priority: ActionCenterPriorityInfo, PriorityLabel: "COMMISSIONER", Label: "Operate live draft clock", Detail: "Open the existing commissioner clock controls.", Href: "/admin?section=clock#admin-clock"}}
	}
	seats := f.ClaimedSeats
	capacity := f.SeatCapacity
	if capacity <= 0 {
		capacity = seats
	}
	poolDetail := fmt.Sprintf("%d players in pool", f.DraftPoolCount)
	if f.DraftPoolTarget > 0 {
		poolDetail = fmt.Sprintf("%d/%d players in pool", f.DraftPoolCount, f.DraftPoolTarget)
	}
	order := "draft order is not set"
	if f.DraftOrderSet {
		order = "draft order is set"
	}
	readyDenom := seats
	if readyDenom <= 0 {
		readyDenom = capacity
	}
	detail := fmt.Sprintf("%d/%d seats claimed · %d/%d managers ready · %s · %s.", seats, capacity, f.ReadySeats, readyDenom, order, poolDetail)
	return []ActionCenterAction{{ID: "commissioner-start", Priority: ActionCenterPriorityInfo, PriorityLabel: "COMMISSIONER", Label: "Start and monitor draft", Detail: detail + " Open the existing draft controls when the room is ready.", Href: "/admin?section=draft-control#admin-draft-control"}}
}

func weekCloseAction(f ActionCenterFacts) *ActionCenterAction {
	if !f.ScheduleExists || f.WeekCloseWeek <= 0 || f.WeekCloseFinal || !f.WeekCloseReady {
		return nil
	}
	detail := fmt.Sprintf("Week %d is ready: %d/%d games are final and player stats are fresh. Use the normal close; forced close remains a separate override for a data stall.", f.WeekCloseWeek, f.WeekCloseGamesFinal, f.WeekCloseGamesTotal)
	return &ActionCenterAction{
		ID: "commissioner-week-close", Priority: ActionCenterPriorityDeadline, PriorityLabel: "READY TO CLOSE",
		Label: "Close scoring week", Detail: detail, Href: "/admin?section=week-close#admin-week-close",
		Urgent: true, Primary: true,
	}
}

// actionCenterSortBucket groups actions for sortActionCenterActions (comb —
// maple, F12, 2026-09-04). Entry/on-clock actions describe something the
// viewer must resolve right now, unrelated to a calendar deadline, so they
// always lead. Every other action with a real due date sorts by how much
// time is actually left before it (bucket 1): a Sunday draft meeting reads
// before a Wednesday Pick'em lock even though "deadline" outranked
// "preparation" as a fixed label before this fix — the priority word stays
// as a chip, not a sort key. Actions with no due date at all (a reviewed
// lineup, an open trade inbox) have no clock to compare, so they fall back
// to the old fixed priority order, last.
func actionCenterSortBucket(a ActionCenterAction) int {
	switch a.Priority {
	case ActionCenterPriorityEntry, ActionCenterPriorityOnClock:
		return 0
	}
	if a.HasDueAt {
		return 1
	}
	return 2
}

func sortActionCenterActions(actions []ActionCenterAction) {
	sort.SliceStable(actions, func(i, j int) bool {
		bi, bj := actionCenterSortBucket(actions[i]), actionCenterSortBucket(actions[j])
		if bi != bj {
			return bi < bj
		}
		if bi == 1 && !actions[i].DueAt.Equal(actions[j].DueAt) {
			return actions[i].DueAt.Before(actions[j].DueAt)
		}
		ri, rj := actionCenterPriorityRank(actions[i].Priority), actionCenterPriorityRank(actions[j].Priority)
		if ri != rj {
			return ri < rj
		}
		return actions[i].ID < actions[j].ID
	})
}

func pluralSuffix(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// Data renders a stable map boundary; every key exists on every stage.
func (c ActionCenter) Data(location *time.Location) map[string]any {
	if location == nil {
		location = time.UTC
	}
	return map[string]any{
		"stage": string(c.Stage), "stage_label": c.StageLabel, "heading": c.Heading, "summary": c.Summary,
		"has_actions": c.HasActions, "action_count": c.ActionCount,
		"actions":                  actionCenterActionMaps(c.Actions, location),
		"has_commissioner_actions": c.HasCommissioner,
		"commissioner_actions":     actionCenterActionMaps(c.CommissionerActions, location),
	}
}

func actionCenterActionMaps(actions []ActionCenterAction, location *time.Location) []map[string]any {
	out := make([]map[string]any, 0, len(actions))
	for _, a := range actions {
		priority, label, due := string(a.Priority), a.PriorityLabel, ""
		if label == "" {
			label = strings.ToUpper(strings.ReplaceAll(priority, "_", " "))
		}
		dueLabel := a.DueLabel
		if a.HasDueAt {
			due = a.DueAt.Format(time.RFC3339)
			if dueLabel == "" {
				dueLabel = "DUE"
			}
			dueLabel += " · " + a.DueAt.In(location).Format("Mon Jan 2 · 3:04 PM MST")
		}
		out = append(out, map[string]any{
			"id": a.ID, "priority": priority, "priority_label": label, "label": a.Label,
			"detail": a.Detail, "href": a.Href, "due_at": due, "has_due_at": a.HasDueAt,
			"due_label": dueLabel, "urgent": a.Urgent, "primary": a.Primary,
			"native_navigation": a.NativeNavigation,
		})
	}
	return out
}
