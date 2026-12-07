package app

import (
	"fmt"
	"log"
	"strings"

	matchupspage "gridiron-2000/app/matchups"
	"gridiron-2000/internal/league"
	"m31labs.dev/gosx/route"
	"m31labs.dev/gosx/server"
	"m31labs.dev/gosx/session"
)

// MatchupTeamCard is the typed spread source for TeamMark's strict props
// (Tone, Abbreviation, Name, HasAvatarImage, AvatarImageURL), plus the
// extra fields MiniMatchup's own legacy body reads (Manager, ID, Score).
// The strict call-site boundary (gosx#184) proves struct values field by
// field, so this only needs to structurally cover TeamMarkProps, not share
// its name or identity.
type MatchupTeamCard struct {
	ID             string
	Name           string
	Manager        string
	Score          string
	Tone           string
	Abbreviation   string
	HasAvatarImage bool
	AvatarImageURL string
}

// MatchupCard is the typed data.featured entry MiniMatchup's legacy body
// reads (ID, Status, Clock) and spreads (Away, Home) into TeamMark.
// LiveState is the A5 truthful state (LIVE/PAUSED/FINAL/LEDGER,
// matchupMaps' own "live_state") MiniMatchup renders as plain text next
// to its existing live-dot (Task 11b): Home keeps its own two-live-dot
// allowlist count unchanged, so this is text, never a new dot.
type MatchupCard struct {
	ID                string
	Href              string
	IsViewer          bool
	State             string
	ShowLiveIndicator bool
	LiveIndicator     string
	LiveState         string
	Status            string
	Clock             string
	Away              MatchupTeamCard
	Home              MatchupTeamCard
}

// StandingTeamCard is the typed data.divisions[].teams entry StandingRow
// reads (Rank, Name, Manager, Record, PointsFor, Streak) and bare-spreads
// into TeamMark (Tone, Abbreviation, Name, HasAvatarImage, AvatarImageURL).
type StandingTeamCard struct {
	Rank           string
	Name           string
	Manager        string
	Record         string
	PointsFor      string
	Streak         string
	Tone           string
	Abbreviation   string
	HasAvatarImage bool
	AvatarImageURL string
	IsViewer       bool
}

// coManagerWelcomePanel decodes the "co_manager_bound" flash main.go's
// sign-in callback sets the instant BindCoManagerOnSignIn consumes a
// co-manager invite (F11a). The generic "notice" flash (F6) tells the
// invitee who the primary is; it never says what a shared seat actually
// grants, and it renders on whatever page "next" happens to be rather
// than reliably on /. This panel is deliberately a plain flash read, not
// new persisted state: pop-once flash semantics already make it a
// first-session-only surface with no extra schema to keep truthful.
func coManagerWelcomePanel(store *session.Store) (shown bool, teamName, primaryFirstName string) {
	if store == nil {
		return false, "", ""
	}
	flashes := store.Flashes("co_manager_bound")
	if len(flashes) == 0 {
		return false, "", ""
	}
	payload, ok := flashes[0].(map[string]any)
	if !ok {
		return false, "", ""
	}
	return true, stringField(payload, "team_name"), stringField(payload, "primary_first_name")
}

func stringField(m map[string]any, key string) string {
	value, _ := m[key].(string)
	return value
}

// arrivalStripShown resolves J5 F37's own gate: a seated, non-demo member
// whose team has no explicitly saved lineup for the current week, and who
// has not already dismissed the strip on an earlier visit. A seatless
// viewer (no team_id) or a demo request (DismissArrivalStrip always
// unauthenticated there) never sees it.
func arrivalStripShown(ctx *route.RouteContext, viewer map[string]any, signedIn, hasSeat bool) bool {
	if !signedIn || !hasSeat {
		return false
	}
	if boolField(viewer, "demo") {
		return false
	}
	teamID := stringField(viewer, "team_id")
	if teamID == "" {
		return false
	}
	svc := league.Default()
	if svc.TeamHasSavedLineupThisWeek(teamID) {
		return false
	}
	return !svc.ArrivalStripDismissed(ctx.Request)
}

func boolField(m map[string]any, key string) bool {
	value, _ := m[key].(bool)
	return value
}

func matchupTeamCardFromMap(raw map[string]any) MatchupTeamCard {
	return MatchupTeamCard{
		ID:             stringField(raw, "id"),
		Name:           stringField(raw, "name"),
		Manager:        stringField(raw, "manager"),
		Score:          stringField(raw, "score"),
		Tone:           stringField(raw, "tone"),
		Abbreviation:   stringField(raw, "abbreviation"),
		HasAvatarImage: boolField(raw, "has_avatar_image"),
		AvatarImageURL: stringField(raw, "avatar_image_url"),
	}
}

// dashboardMatchupCards converts DashboardData's map[string]any "featured"
// slice into typed MatchupCard values so MiniMatchup's {...props.Away} /
// {...props.Home} spread into strict TeamMark proves clean: the tier-2
// spread boundary rejects a map[string]any source outright (it "cannot
// prove field coverage").
func dashboardMatchupCards(raw []map[string]any) []MatchupCard {
	out := make([]MatchupCard, 0, len(raw))
	for _, entry := range raw {
		away, _ := entry["away"].(map[string]any)
		home, _ := entry["home"].(map[string]any)
		id := stringField(entry, "id")
		href := "/matchups"
		if id != "" {
			href = "/matchups?m=" + id
		}
		out = append(out, MatchupCard{
			ID:                id,
			Href:              href,
			IsViewer:          boolField(entry, "is_viewer"),
			State:             stringField(entry, "state"),
			ShowLiveIndicator: boolField(entry, "show_live_indicator"),
			LiveIndicator:     stringField(entry, "live_indicator"),
			LiveState:         stringField(entry, "live_state"),
			Status:            stringField(entry, "status"),
			Clock:             stringField(entry, "clock"),
			Away:              matchupTeamCardFromMap(away),
			Home:              matchupTeamCardFromMap(home),
		})
	}
	return out
}

// DivisionCard is the typed data.divisions entry (fix, registration
// wave): Teams must be a concrete typed slice at the top level, not
// nested inside a map[string]any wrapper. A []StandingTeamCard nested
// inside a plain map value loses its concrete Go type by the time
// <Each of={division.teams}> reaches StandingRow's {...props} spread
// into strict TeamMark — the render pipeline only preserves a value's
// real struct type through a directly, statically typed field, the same
// reason dashboardMatchupCards returns []MatchupCard at the top level
// rather than wrapping it in another map. Before this fix, any signed-in
// seated visit to the dashboard hit a hard render error at this spread
// ("spread source has type map[string]interface {}") — unreachable in
// this repo's test suite (which only asserts DashboardData's map shape,
// never renders the .gsx template) and in demo mode (Viewer never
// reports signed_in for an anonymous demo visitor), so nothing had
// exercised this render path until the registration wave's manual
// browser verification.
type DivisionCard struct {
	Name  string
	Teams []StandingTeamCard
}

// dashboardDivisions rebuilds DashboardData's "divisions" slice, converting
// each division's "teams" entries into typed StandingTeamCard values for
// StandingRow's {...props} spread into strict TeamMark.
func dashboardDivisions(raw []map[string]any) []DivisionCard {
	out := make([]DivisionCard, 0, len(raw))
	for _, division := range raw {
		rawTeams, _ := division["teams"].([]map[string]any)
		teams := make([]StandingTeamCard, 0, len(rawTeams))
		for _, team := range rawTeams {
			teams = append(teams, StandingTeamCard{
				Rank:           stringField(team, "rank"),
				Name:           stringField(team, "name"),
				Manager:        stringField(team, "manager"),
				Record:         stringField(team, "record"),
				PointsFor:      stringField(team, "points_for"),
				Streak:         stringField(team, "streak"),
				Tone:           stringField(team, "tone"),
				Abbreviation:   stringField(team, "abbreviation"),
				HasAvatarImage: boolField(team, "has_avatar_image"),
				AvatarImageURL: stringField(team, "avatar_image_url"),
				IsViewer:       boolField(team, "is_viewer"),
			})
		}
		out = append(out, DivisionCard{
			Name:  stringField(division, "name"),
			Teams: teams,
		})
	}
	return out
}

func init() {
	if err := route.RegisterFileModuleHere(route.FileModuleOptions{
		Load: func(ctx *route.RouteContext, page route.FilePage) (any, error) {
			ctx.NoStore()
			data := league.Default().DashboardData(ctx.Request.Context(), ctx.Request)
			// The achievement highlight renders for signed-in viewers only,
			// so an anonymous landing visit skips the trophy evaluation.
			highlights := map[string]any{"rows": []league.TrophyRowView{}, "special_rows": []league.TrophyRowView{}, "has_rows": false, "has_special": false, "special_more": 0, "has_special_more": false, "week": 0}
			if viewer, _ := data["viewer"].(map[string]any); viewer["signed_in"] == true {
				highlights = league.Default().LeagueTrophyHighlights(ctx.Request)
			}
			data["trophy_highlights"] = highlights["rows"]
			data["special_trophy_highlights"] = highlights["special_rows"]
			data["has_trophy_highlights"] = highlights["has_rows"]
			data["has_special_trophy_highlights"] = highlights["has_special"]
			data["special_trophy_more"] = highlights["special_more"]
			data["has_special_trophy_more"] = highlights["has_special_more"]
			data["trophy_highlight_week"] = highlights["week"]
			// Bootstrap and the scores-live socket are gated exactly like
			// page.gsx's own live element (data.viewer.signed_in &&
			// data.has_seat, ~line 386): a signed-out landing visitor must
			// load no runtime and open no socket (round-2 review of commit
			// 917cf4f, finding 1).
			viewer, _ := data["viewer"].(map[string]any)
			signedIn, _ := viewer["signed_in"].(bool)
			hasSeat, _ := data["has_seat"].(bool)
			if signedIn && hasSeat {
				ctx.Runtime().EnableBootstrap()
				ctx.Runtime().BindHub(matchupspage.ScoresLiveHubName, matchupspage.RosterLiveBindingPath(league.Default().RosterCommitVersion()), nil)
			}
			if featured, ok := data["featured"].([]map[string]any); ok {
				data["featured"] = dashboardMatchupCards(featured)
			}
			if divisions, ok := data["divisions"].([]map[string]any); ok {
				data["divisions"] = dashboardDivisions(divisions)
			}
			// Wave 7 item 3: the post-draft "Draft results" card's own
			// teaser — the viewer's own opening pick, when they held a
			// seat that made one. Always computed (cheap: one snapshot
			// read, an early false return before the draft has any
			// picks — ViewerFirstPickTeaser's own doc comment), never
			// gated on data["draft"]["complete"] here, so the card's own
			// <If cond={data.draft.complete}> in page.gsx is the ONE
			// place that decision lives.
			firstPickName, firstPickLabel, hasFirstPick := league.Default().ViewerFirstPickTeaser(ctx.Request)
			data["draft_first_pick_name"] = firstPickName
			data["draft_first_pick_label"] = firstPickLabel
			data["draft_first_pick_has"] = hasFirstPick
			comgrShown, comgrTeamName, comgrPrimaryFirstName := coManagerWelcomePanel(session.Current(ctx.Request))
			data["co_manager_welcome_shown"] = comgrShown
			data["co_manager_welcome_team_name"] = comgrTeamName
			data["co_manager_welcome_primary_first_name"] = comgrPrimaryFirstName
			stripShown := arrivalStripShown(ctx, viewer, signedIn, hasSeat)
			data["arrival_strip_shown"] = stripShown
			if actionCenter, ok := data["action_center"].(map[string]any); ok {
				card := dashboardActionCenter(actionCenter)
				card.ArrivalStripShown = stripShown
				live, _ := data["live"].(map[string]any)
				card.WeekLabel = homeMastheadWeekLabel(live)
				demo := boolField(viewer, "demo")
				if hasSeat && !demo {
					leagueData, _ := data["league"].(map[string]any)
					card.UrgentCount, card.HasUrgent, card.UrgentChipLabel = homeMastheadUrgent(leagueData)
				}
				isCommissioner, _ := viewer["is_commissioner"].(bool)
				// A seatless commissioner is a first-class viewer, not a
				// stalled applicant: internal/league/public_entry.go's
				// PublicEntryAdmittedSeatlessFull/Open headlines ("ADMITTED
				// · WAITING FOR A SEAT.", "CHOOSE YOUR FRANCHISE.") and the
				// entry action's "ask the commissioner" Detail are correct
				// for every other seatless member, but nonsensical when
				// the viewer IS the commissioner (2026-09-01 audit).
				// public_entry.go and hq.go are not this package's files
				// to edit, so the override happens here, after both have
				// already run. Gated on public_entry's own admitted-
				// seatless states (never a bare !hasSeat) so a co-manager-
				// invite-pending or membership-not-recorded commissioner —
				// in demo mode IsCommissioner is true for every viewer —
				// still sees that state's own correct, unrelated copy.
				publicEntry, _ := data["public_entry"].(map[string]any)
				entryState := stringField(publicEntry, "state")
				seatlessAdmitted := entryState == "admitted_seatless_full" || entryState == "admitted_seatless_open"
				if isCommissioner && !hasSeat && seatlessAdmitted {
					card = commissionerSeatlessOverlay(card, data)
				}
				data["action_center"] = card
			}
			return data, nil
		},
		Metadata: func(ctx *route.RouteContext, page route.FilePage, data any) (server.Metadata, error) {
			return server.Metadata{
				Title:       server.Title{Default: league.PageTitle("")},
				Description: "The live league headquarters for " + league.SeatCountArticle() + " " + league.SeatCountWord() + "-manager fantasy football season.",
			}, nil
		},
	}); err != nil {
		log.Fatal(err)
	}
}

// ActionCenterCard is the typed home action-center view model. The service
// remains the authority for stage/priority truth; this adapter only proves
// render-time field coverage.
type ActionCenterCard struct {
	Stage               string
	IsEntry             bool
	StageLabel          string
	Heading             string
	Summary             string
	HasActions          bool
	ActionCount         int
	Actions             []league.ActionCenterActionCard
	HasCommissioner     bool
	CommissionerActions []league.ActionCenterActionCard
	// ArrivalStripShown (J5 F37, coordinator follow-up) travels through
	// this same strict spread into ActionCenterPanelProps — see that
	// field's own doc comment (page.gsx) for why the strip now renders
	// inside ActionCenterPanel itself, between its header and its task
	// list, instead of as Page()'s own sibling ahead of it.
	ArrivalStripShown bool
	// WeekLabel, HasUrgent, UrgentCount, UrgentChipLabel (Decision 1, J3
	// F21 / J5 F29, wave E): the masthead h1 now names the page and the
	// week ("Home · Week 1" / "Home · Preseason") instead of leading with
	// the stage's own slogan, and the desktop header carries the same
	// urgent-attention chip the rail already shows (app/layout.gsx's
	// rail-attention-chip) so a manager reads "what needs me" without
	// leaving the masthead. WeekLabel reads data.live (homeMastheadWeekLabel)
	// — the one page-wide week answer commissionerSeatlessOverlay already
	// reads above — rather than computing a second one. Urgent* reads
	// data.league.attention, gated the same three ways the rail chip is
	// (has_seat, attention.has_items, !demo).
	WeekLabel       string
	HasUrgent       bool
	UrgentCount     int
	UrgentChipLabel string
}

func actionCenterActionCardFromMap(raw map[string]any) league.ActionCenterActionCard {
	return league.ActionCenterActionCard{
		ID:               stringField(raw, "id"),
		Priority:         stringField(raw, "priority"),
		PriorityLabel:    stringField(raw, "priority_label"),
		Label:            stringField(raw, "label"),
		Detail:           stringField(raw, "detail"),
		Href:             stringField(raw, "href"),
		DueAt:            stringField(raw, "due_at"),
		HasDueAt:         boolField(raw, "has_due_at"),
		DueLabel:         stringField(raw, "due_label"),
		Urgent:           boolField(raw, "urgent"),
		Primary:          boolField(raw, "primary"),
		NativeNavigation: boolField(raw, "native_navigation"),
	}
}

func actionCenterActionCards(raw any) []league.ActionCenterActionCard {
	entries, _ := raw.([]map[string]any)
	out := make([]league.ActionCenterActionCard, 0, len(entries))
	for _, entry := range entries {
		out = append(out, actionCenterActionCardFromMap(entry))
	}
	return out
}

func dashboardActionCenter(raw map[string]any) ActionCenterCard {
	return ActionCenterCard{
		Stage:               stringField(raw, "stage"),
		IsEntry:             stringField(raw, "stage") == string(league.ActionCenterEntry),
		StageLabel:          stringField(raw, "stage_label"),
		Heading:             stringField(raw, "heading"),
		Summary:             stringField(raw, "summary"),
		HasActions:          boolField(raw, "has_actions"),
		ActionCount:         intField(raw, "action_count"),
		Actions:             actionCenterActionCards(raw["actions"]),
		HasCommissioner:     boolField(raw, "has_commissioner_actions"),
		CommissionerActions: actionCenterActionCards(raw["commissioner_actions"]),
	}
}

// homeMastheadWeekLabel is Decision 1's own masthead label (J3 F21, J5
// F29): "Week N" once the schedule has reached game weeks, "Preseason"
// before it. live is data["live"] (Service.liveMap), the one page-wide
// week answer commissionerSeatlessOverlay above already reads — this
// never computes a second one.
func homeMastheadWeekLabel(live map[string]any) string {
	if stringField(live, "state") == league.MatchupStatePreseason {
		return "Preseason"
	}
	week := intField(live, "week")
	if week <= 0 {
		return "Preseason"
	}
	return fmt.Sprintf("Week %d", week)
}

// homeMastheadUrgent reads data["league"]["attention"] (internal/league/
// service.go's attentionMap) for the masthead's own copy of the rail's
// urgent chip. It never recomputes urgency: same map, same count, same
// chip_label, so the rail and the masthead can never disagree.
func homeMastheadUrgent(leagueData map[string]any) (count int, has bool, chipLabel string) {
	attention, _ := leagueData["attention"].(map[string]any)
	if attention == nil {
		return 0, false, ""
	}
	return intField(attention, "urgent_count"), boolField(attention, "has_items"), stringField(attention, "chip_label")
}

// commissionerSeatlessOverlay replaces card's leading heading/summary/
// actions for a signed-in commissioner who holds no team seat. The
// generic seatless-entry copy card already carries (from
// internal/league's public_entry.go by way of hq.go's ActionCenterEntry
// stage) is correct for an ordinary applicant waiting on a franchise, but
// a commissioner's next job is never "wait for the commissioner" — it is
// whatever hq.go's commissionerActions already computed as the real
// state-aware task (start the draft, run the live clock, close the
// week), which this promotes from the secondary "COMMISSIONER OVERLAY"
// aside into the primary lead so the panel never shows both the
// dead-end seatless copy AND the real task at once. Product rule: league
// identity and state before flavor, and a commissioner's next job is
// league operations, not a seat.
func commissionerSeatlessOverlay(card ActionCenterCard, data map[string]any) ActionCenterCard {
	draft, _ := data["draft"].(map[string]any)
	live, _ := data["live"].(map[string]any)
	draftStatus := strings.TrimSpace(stringField(draft, "status_label"))
	weekLabel := strings.TrimSpace(stringField(live, "week_label"))

	card.Stage = "commissioner_seatless"
	card.StageLabel = "COMMISSIONER · LEAGUE STATE"
	card.Heading = "RUN THE LEAGUE."
	switch {
	case draftStatus != "" && weekLabel != "":
		card.Summary = fmt.Sprintf("Draft %s · %s. You hold no team seat; league operations remain your job.", draftStatus, weekLabel)
	case draftStatus != "":
		card.Summary = fmt.Sprintf("Draft %s. You hold no team seat; league operations remain your job.", draftStatus)
	default:
		card.Summary = "You hold no team seat; league operations remain your job."
	}

	if len(card.CommissionerActions) > 0 {
		card.Actions = card.CommissionerActions
	} else {
		card.Actions = []league.ActionCenterActionCard{{
			ID: "commissioner-open-settings", Priority: "commissioner", PriorityLabel: "COMMISSIONER",
			Label: "Open League settings", Detail: "Review admission, draft, and season controls.",
			Href: "/admin", Primary: true,
		}}
	}
	card.HasActions = len(card.Actions) > 0
	card.ActionCount = len(card.Actions)
	// Promoted into Actions above; leaving the aside populated would show
	// the same task twice.
	card.HasCommissioner = false
	card.CommissionerActions = nil
	return card
}

func intField(m map[string]any, key string) int {
	switch value := m[key].(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	default:
		return 0
	}
}
