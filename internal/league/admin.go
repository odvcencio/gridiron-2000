package league

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"html"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gridiron-2000/internal/mailer"
)

// topologyMutationMu is the publication boundary for persisted roster/seat
// topology. ResetLeague must not clear runtime accessors after a concurrent
// roster-shape or seat-trim mutation has already committed; all three service
// operations therefore serialize their store write and runtime publication as
// one linearizable operation.
var topologyMutationMu sync.Mutex

// CountNoun renders "<n> <noun>" with the noun pluralized by Plural
// (gap-audit item 11): commissioner-facing copy printed field names
// literally ("1 occurrence(s)", "2 day(s)") instead of a real
// count-agreement phrase. Plural itself returns the bare noun, which HQ
// composes into its own uppercase readouts; this wrapper is the sentence
// form the console's prose needs.
func CountNoun(n int, singular string) string {
	return fmt.Sprintf("%d %s", n, Plural(n, singular))
}

// pluralVerb picks the verb form agreeing with a count Plural just rendered
// as a noun ("1 unclaimed seat has no manager" vs "3 unclaimed seats have no
// manager"). It is deliberately narrow — a caller with its own verb pair
// passes it directly rather than growing this into a general conjugator.
func pluralVerb(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

// AdminData assembles the commissioner console: seat claims, invites, and
// league state counters. The page itself renders a restricted notice for
// non-commissioners; every action re-checks authority server-side.
func (s *Service) unclaimedSeatIDs(state PersistedState) []string {
	ids := make([]string, 0, len(s.Teams()))
	for _, team := range s.Teams() {
		if memberForTeam(state.Members, team.ID).Email == "" {
			ids = append(ids, team.ID)
		}
	}
	return ids
}

// pendingInviteCount is the one true definition of "pending" (item 4,
// 2026-09-02 audit): an issued invite (LEAGUE_ALLOWED_EMAILS, an
// explicit state.Invites address, or a pending co-manager in
// state.CoInvites) stays pending only until its own email claims a
// seat. CommissionerAttentionDataReadOnly's own "invite_count" and
// commissioner_summary_v1.go's Membership.PendingInvites both used to
// sum every issued address with no seated-member check at all, so a
// league where every seat was already claimed still reported as many
// "PENDING" invites as it had ever sent (8, on the flagship, where the
// truth was 1).
func pendingInviteCount(state PersistedState) int {
	candidates := make(map[string]struct{})
	for _, email := range splitEmails(os.Getenv("LEAGUE_ALLOWED_EMAILS")) {
		email = strings.ToLower(strings.TrimSpace(email))
		if email != "" {
			candidates[email] = struct{}{}
		}
	}
	for _, email := range state.Invites {
		email = strings.ToLower(strings.TrimSpace(email))
		if email != "" {
			candidates[email] = struct{}{}
		}
	}
	for email := range state.CoInvites {
		email = strings.ToLower(strings.TrimSpace(email))
		if email != "" {
			candidates[email] = struct{}{}
		}
	}
	pending := 0
	for email := range candidates {
		if member, ok := memberByEmail(state.Members, email); ok && strings.TrimSpace(member.TeamID) != "" {
			continue
		}
		pending++
	}
	return pending
}

// draftNightRunbookStepStates is item 7's own sequencing (2026-09-02
// audit): a step's own precondition holding already makes it "done";
// the first step whose precondition does NOT hold is "next" — the one
// action the console should actually name; every step after that is
// "later," since a step cannot become the next action before an
// earlier one is settled. Given four preconditions [true, true, false,
// false], the result is ["done", "done", "next", "later"], matching
// what a league that has already trimmed seats and drawn/published the
// order must show: no stale claim that either is still to do.
func draftNightRunbookStepStates(preconditions ...bool) []string {
	states := make([]string, len(preconditions))
	sawNext := false
	for index, met := range preconditions {
		switch {
		case met:
			states[index] = "done"
		case !sawNext:
			states[index] = "next"
			sawNext = true
		default:
			states[index] = "later"
		}
	}
	return states
}

// presenceReadableLabel maps s.teamPresence's own state word into plain
// words for a sighted reader (item 5, 2026-09-02 audit): the seat
// ledger used to print the bare snake_case enum itself ("not_seen")
// straight into the page as if it were prose. The machine-readable enum
// stays available separately (each seat's own "presence" key, and the
// commissioner-hq__attention element's data-presence attribute) for any
// CSS/JS hook that still wants it.
func presenceReadableLabel(state string) string {
	switch state {
	case "here":
		return "In the room"
	case "idle":
		return "Seen, idle"
	case "away":
		return "Seen, stepped away"
	case "unclaimed":
		return "Seat open"
	default:
		return "Not seen yet"
	}
}

// CommissionerAttentionDataReadOnly is the small commissioner-operations
// projection used by the live admin region. It reads one persisted snapshot,
// includes presence/readiness/board-gap facts, and deliberately omits the
// identity, invite-address, CSRF, release-token, and form fields that the full
// AdminData page needs. In particular, this path never calls Viewer or any
// membership-admission helper, so an authenticated polling GET cannot create
// a member as a side effect of observing the console.
func (s *Service) CommissionerAttentionDataReadOnly(_ *http.Request) map[string]any {
	if s == nil || s.store == nil {
		return map[string]any{
			"phase": "unavailable", "draft": map[string]any{}, "schedule": map[string]any{},
			"seats": []map[string]any{}, "invite_count": 0,
		}
	}
	state := s.store.Snapshot()
	now := s.clock()
	seats := make([]map[string]any, 0, len(s.Teams()))
	claimed, ready, boardGaps := 0, 0, 0
	presenceCounts := map[string]int{"here": 0, "idle": 0, "away": 0, "not_seen": 0, "unclaimed": 0}
	for _, configured := range s.Teams() {
		team := s.teamView(state, configured.ID)
		member := memberForTeam(state.Members, configured.ID)
		isClaimed := strings.TrimSpace(member.Email) != ""
		if isClaimed {
			claimed++
		}
		isReady := state.Ready[configured.ID]
		if isReady {
			ready++
		}
		boardCount := len(state.Boards[commissionerV1BoardOwnerKey(state, configured.ID)])
		boardGap := isClaimed && boardCount == 0
		if boardGap {
			boardGaps++
		}
		presence, detail, seenAt := s.teamPresence(state, configured.ID, now)
		presenceCounts[presence]++
		seats = append(seats, map[string]any{
			"id": configured.ID, "name": team.Name, "abbreviation": team.Abbreviation,
			// manager (F19, gap-audit J2): the readiness row named only the
			// seat's own code and team name ("AQ4 · PLACEHOLDER GO HERE"),
			// with nothing to nudge a specific person by — the manager's own
			// display name, empty for an unclaimed seat.
			"manager": member.Name,
			"claimed": isClaimed, "ready": isReady, "presence": presence,
			"presence_label": presenceReadableLabel(presence),
			// F24 (J4 console gap-audit): same rewrite as AdminData's own
			// seats list above — the raw not-seen detail is a server-uptime
			// fact, not a room fact.
			"presence_detail": FriendlyPresenceDetail(detail), "presence_seen_at": formatClockInstant(seenAt),
			"board_count": boardCount, "board_gap": boardGap,
		})
	}
	draft := s.draftSummaryForState(now, state)
	schedule := s.adminScheduleMap(state, now)
	close := map[string]any{}
	if value, ok := schedule["close"].(map[string]any); ok {
		for _, key := range []string{"week", "ready", "final", "games_known", "games_total", "games_final", "stats_fresh", "reason", "progress_sentence"} {
			close[key] = value[key]
		}
	}
	phase := state.Phase
	if phase == "" {
		if state.Schedule == nil || now.Before(seasonStartAt()) {
			phase = "preseason"
		} else {
			phase = PhaseRegularSeason
		}
	}
	// open_claim_count/trades_in_review_count (F2, J4 console gap-audit):
	// once the draft is complete, the week's own open work — waivers and
	// trades — leads the panel instead of draft-night seat/board counts.
	// tradesInReview counts only TradeStatusAccepted offers (an open offer
	// still awaiting a response is not "in review" — see F12's identical
	// distinction, app/trades/page.server.go).
	openClaimCount := len(state.WaiverClaims)
	tradesInReview := 0
	for _, offer := range state.TradeOffers {
		if offer.Status == TradeStatusAccepted {
			tradesInReview++
		}
	}
	playoffActive := phase == PhasePlayoffs && postseasonPublished(state.Playoffs)
	playoffWeek := 0
	playoffProgress := ""
	playoffAdvanceReady := false
	if playoffActive {
		playoffWeek = currentFantasyWeek(state, now, state.Playoffs.Config.StartWeek)
		playoffProgress = s.playoffWeekProgressSentence(state, now)
		_, playoffAdvanceReady, _ = s.playoffAdvanceReadiness(state, *state.Playoffs, now)
	}
	return map[string]any{
		// season_state_sentence (F1, J4 console gap-audit): the console's
		// top line used to glue "phase" and "draft.status" together into
		// one raw string ("regular-season · COMPLETE"), read by a
		// commissioner as "the season is over" during week 1. This states
		// the true week progress in one plain sentence instead.
		"season_state_sentence":     s.consoleSeasonStateSentence(state, now),
		"playoff_active":            playoffActive,
		"playoff_week":              playoffWeek,
		"playoff_progress_sentence": playoffProgress,
		"playoff_advance_ready":     playoffAdvanceReady,
		"open_claim_count":          openClaimCount,
		"trades_in_review_count": tradesInReview,
		"phase":                  phase, "draft": map[string]any{
			"status": draft["status_label"], "at": draft["at"], "started": draft["started"],
			"complete": draft["complete"], "window_reached": draft["window_reached"],
			// date/time/published (item 5, 2026-09-02 audit): the live
			// readout used to print "at"'s own raw RFC3339 instant
			// ("2026-09-06T16:05:00-04:00") where every other draft-date
			// fact on this same page already reads through
			// draftSummaryForState's own league-local formatter
			// (data.draft.date/time, this page's own masthead and runbook
			// both use it). date/time carry that identical formatting,
			// including its TBD/started-with-no-recorded-time fallbacks.
			"date": draft["date"], "time": draft["time"], "published": draft["published"],
		}, "schedule": map[string]any{
			"status": schedule["status"], "has_schedule": schedule["has_schedule"],
			"week": schedule["start_week"], "close": close,
		}, "seats": seats,
		"seat_count": len(s.Teams()), "claimed_count": claimed, "ready_count": ready,
		"board_gap_count": boardGaps, "invite_count": pendingInviteCount(state),
		"presence_here": presenceCounts["here"], "presence_idle": presenceCounts["idle"],
		"presence_away": presenceCounts["away"], "presence_not_seen": presenceCounts["not_seen"],
		"presence_unclaimed": presenceCounts["unclaimed"],
		// generated_at used to be the bare now.UTC().Format(time.RFC3339)
		// instant, printed straight into the "READ AT" row with no
		// datetime attribute — a raw ISO stamp in the visible text and an
		// invalid <time> element (wave-2-verification item 6). This now
		// splits the same instant into the league-local display text,
		// generated_at_relative always reading "just now" (the instant
		// this projection was computed), and a datetime-valid ISO string,
		// matching the fleet card's own GeneratedAt/GeneratedAtISO/
		// GeneratedAtRelative split (app/commissioner/view.go).
		"generated_at":          s.leagueAbsoluteTimeStamp(now),
		"generated_at_iso":      now.UTC().Format(time.RFC3339),
		"generated_at_relative": RelativeTime(now, now),
	}
}

// AdminData builds the commissioner console's full view model. A
// signed-in non-commissioner reaches this page too (app/admin/page.gsx's
// own RESTRICTED branch is the only thing it renders for them), so this
// returns early with nothing but is_commissioner=false for them (audit
// item 16, 2026-09-23) — not a map built in full and then redacted field
// by field. Every prior leak this closed (mail health, the config source
// path, the roster-correction panel, member email/invite/release-token
// data) shared the same root cause: computing the full commissioner view
// before checking who was asking, and trusting the template's own <If>
// gate to hide the result. See
// TestAdminDataReturnsEarlyForNonCommissionerWithNoCommissionerFields.
func (s *Service) AdminData(r *http.Request) map[string]any {
	isCommissioner := s.IsCommissioner(r)
	if !isCommissioner {
		return map[string]any{
			"is_commissioner": false,
			"demo_mode":       s.demoMode,
		}
	}
	state := s.store.Snapshot()
	unclaimedSeatIDs := s.unclaimedSeatIDs(state)
	identityAvailable, identityError := s.identityView()
	seats := make([]map[string]any, 0, len(s.Teams()))
	for _, team := range s.Teams() {
		member := memberForTeam(state.Members, team.ID)
		claimed := strings.TrimSpace(member.Email) != ""
		item := s.teamMap(s.teamView(state, team.ID))
		item["release_confirmation"] = seatReleaseConfirmation(team.ID, item["name"].(string))
		if isCommissioner {
			item["release_token"] = seatReleaseToken(state, team.ID, item["name"].(string))
			item["email"] = member.Email
		} else {
			item["release_token"] = ""
			item["email"] = ""
		}
		item["managed"] = claimed
		item["ready"] = state.Ready[team.ID]
		item["autopick"] = claimed && state.Autopick[team.ID]
		// draft_complete (F24, J4 console gap-audit): gates the board-target
		// count and its "no board" warning — draft-era facts a seat row
		// keeps showing well into the season otherwise.
		item["draft_complete"] = draftComplete(state)
		presence, presenceDetail, presenceSeenAt := s.teamPresence(state, team.ID, s.clock())
		item["presence"] = presence
		item["presence_label"] = strings.ToUpper(strings.ReplaceAll(presence, "_", " "))
		// F24 (J4 console gap-audit): the raw not-seen detail ("No room
		// heartbeat since this server started.") is a server-uptime fact,
		// not a room fact, and reads as an operator error message. This
		// is the same rewrite the draft room's own commissioner drawer
		// already applies (FriendlyPresenceDetail's own doc comment).
		item["presence_detail"] = FriendlyPresenceDetail(presenceDetail)
		item["presence_seen_at"] = formatClockInstant(presenceSeenAt)
		item["operator_count"] = len(s.presenceKeysForTeam(state, team.ID))
		item["board_count"] = len(state.Boards[commissionerV1BoardOwnerKey(state, team.ID)])
		item["board_gap"] = claimed && len(state.Boards[commissionerV1BoardOwnerKey(state, team.ID)]) == 0
		// season_release_consequence (F7, J4 console gap-audit): the
		// release disclosure's own sentence names the roster, lineup, and
		// matchup a release leaves in place, once there is a season to
		// name them in.
		item["season_release_consequence"] = s.SeasonSeatReleaseConsequence(team.ID)
		// co_email (registration wave, build item 4): the admin seats grid
		// shows both managers, not just the primary — teamMembers returns
		// primary first, then the co-manager if one is bound.
		item["co_email"] = ""
		item["has_co"] = false
		item["identity_available"] = identityAvailable
		item["identity_error"] = identityError
		for _, candidate := range teamMembers(state.Members, team.ID) {
			if candidate.Role == "co" {
				if isCommissioner {
					item["co_email"] = candidate.Email
				}
				item["has_co"] = true
			}
		}
		seats = append(seats, item)
	}
	// seatlessMembers (gap-audit item 8): once every seat is claimed, "any
	// Google account may claim a seat ... the next open seat is theirs" is
	// false — there is no next seat. A signed-in member with no TeamID at
	// that point is an admitted, seatless member waiting on the
	// commissioner, not an invite still to be sent; the invites panel
	// switches to naming them instead of repeating the now-false claim.
	seatlessMembers := make([]map[string]any, 0)
	for _, member := range state.Members {
		if strings.TrimSpace(member.TeamID) != "" {
			continue
		}
		name := strings.TrimSpace(member.Name)
		if name == "" {
			name = "No display name yet"
		}
		seatlessMembers = append(seatlessMembers, map[string]any{"email": member.Email, "name": name})
	}
	slices.SortFunc(seatlessMembers, func(a, b map[string]any) int {
		return strings.Compare(a["email"].(string), b["email"].(string))
	})
	if !isCommissioner {
		for _, member := range seatlessMembers {
			member["email"] = ""
			member["name"] = ""
		}
	}
	envEmails := splitEmails(os.Getenv("LEAGUE_ALLOWED_EMAILS"))
	envSet := make(map[string]bool, len(envEmails))
	invites := make([]map[string]any, 0, len(envEmails)+len(state.Invites))
	for _, email := range envEmails {
		envSet[email] = true
		invites = append(invites, s.adminInviteMap(state, r, email, "PRESET", false))
	}
	for _, email := range state.Invites {
		if envSet[email] {
			continue
		}
		invites = append(invites, s.adminInviteMap(state, r, email, "INVITE", true))
	}
	inviteSignedInCount := 0
	inviteSeatedCount := 0
	inviteReadyCount := 0
	for _, invite := range invites {
		if signedIn, _ := invite["signed_in"].(bool); signedIn {
			inviteSignedInCount++
		}
		if seated, _ := invite["seated"].(bool); seated {
			inviteSeatedCount++
		}
		if ready, _ := invite["ready"].(bool); ready {
			inviteReadyCount++
		}
	}
	// The aggregate counts above are already final plain integers; redact
	// each invite's email/mailto now so neither the returned "invites"
	// list nor the preview lookup below (which reads invite["email"]) can
	// hand a non-commissioner viewer another member's address.
	if !isCommissioner {
		for _, invite := range invites {
			invite["email"] = ""
			invite["mailto"] = ""
		}
	}
	orderIDs := state.DraftOrder
	if len(orderIDs) == 0 {
		orderIDs = defaultTeamIDs()
	}
	draftOrder := make([]map[string]any, 0, len(orderIDs))
	for index, teamID := range orderIDs {
		row := s.teamMap(s.teamView(state, teamID))
		// pick_number (F29, gap-audit J2): the published order listed eight
		// teams with a division chip and no ordinal — "who picks seventh?"
		// is the week's most common question, and this card never
		// answered it directly.
		row["pick_number"] = index + 1
		draftOrder = append(draftOrder, row)
	}
	// previewEmail (F6, J4 console gap-audit): the preview used to always
	// address the fixed sentinel "their-email@example.com", which read as
	// a failed substitution — no real invite ever carries a
	// "@example.com" address. This addresses the first pending (not yet
	// seated) invite when one exists, so the preview shows the actual
	// letter that address will receive; with no pending invite to name,
	// it falls back to an honest bracketed placeholder instead of a fake
	// address.
	previewEmail := "<their address>"
	for _, invite := range invites {
		if seated, _ := invite["seated"].(bool); seated {
			continue
		}
		if candidate, _ := invite["email"].(string); strings.TrimSpace(candidate) != "" {
			previewEmail = candidate
			break
		}
	}
	previewSubject, previewText, previewHTML := s.InviteEmailTemplate(r, previewEmail)
	now := s.clock()
	// domainGate mirrors rulesMembershipMap's fix (scoring.go): "no invite
	// list" alone does not mean any Google account may claim a seat when a
	// membership.allowed_domain gate is configured — the admin console's
	// own "Who may claim a seat" banner made exactly that false claim for
	// a domain-gated league (instance B launch-prep dry run finding) until this.
	domainGate := strings.TrimSpace(s.cfg.Membership.AllowedDomain)
	scheduleMap := s.adminScheduleMap(state, now)
	// runbookStepStates (item 7, 2026-09-02 audit): the draft-night
	// runbook's own first four steps used to be static copy with no
	// relationship to league state at all — "About an hour early, drop
	// the seats nobody claimed" and "Draw the final order and publish
	// the schedule" kept telling the flagship league to do work it had
	// already done (every seat claimed, order drawn, schedule
	// published), while the real next action (confirm every seat ready)
	// went unnamed. Each step now carries its own done/next/later state.
	runbookStepStates := draftNightRunbookStepStates(
		len(unclaimedSeatIDs) == 0,
		len(state.DraftOrder) > 0 && scheduleMap["has_schedule"] == true,
		readyCount(state.Ready) == len(s.Teams()) && len(s.Teams()) > 0,
		state.DraftStarted,
	)
	return map[string]any{
		"viewer":                 s.Viewer(r),
		"playoff_truth":          s.playoffTruthMap(state, now, true),
		"identity_available":     identityAvailable,
		"identity_error":         identityError,
		"is_commissioner":        isCommissioner,
		"seats":                  seats,
		"invites":                invites,
		"invite_count":           len(invites),
		"invite_signed_in_count": inviteSignedInCount,
		"invite_seated_count":    inviteSeatedCount,
		"invite_ready_count":     inviteReadyCount,
		"invite_waiting_count":   len(invites) - inviteSignedInCount,
		"invite_seatless_count":  inviteSignedInCount - inviteSeatedCount,
		"league_open":            domainGate == "" && len(invites) == 0,
		"league_domain_gated":    domainGate != "",
		"league_domain":          domainGate,
		// seatless_members backs the invites panel's full-league state
		// (gap-audit item 8): once every seat is claimed there is no "next
		// open seat" left to promise a new sign-in, so the panel names the
		// admitted members still waiting on one instead.
		"seatless_members":       seatlessMembers,
		"seatless_members_empty": len(seatlessMembers) == 0,
		// The masthead labels this value SEATS. Seatless signed-in members and
		// co-managers are real members but do not occupy additional team seats,
		// so counting raw Member records overstates launch readiness.
		"member_count": claimedSeatCount(state.Members),
		"pick_count":   len(state.Picks),
		"seat_count":   len(s.Teams()),
		// ready_count feeds the masthead's "N/seats ready" line: the same
		// aggregate the draft room shows, so the commissioner reads seat
		// readiness at a glance without scrolling to 01 // SEATS.
		"ready_count":      readyCount(state.Ready),
		"draft":            s.draftSummary(now),
		"schedule":         scheduleMap,
		"demo_mode":        s.demoMode,
		"draft_order":      draftOrder,
		"order_randomized": len(state.DraftOrder) > 0,
		"draft_order_token": func() string {
			if len(state.DraftOrder) == 0 {
				return ""
			}
			return orderHash8(state.DraftOrder)
		}(),
		// unclaimed_seat_count drives the seat-trim control (04 // DRAFT
		// ORDER). The commissioner runs the trim an hour before the draft,
		// so the console must state exactly how many seats it would remove
		// before they commit to it. claimedSeatIDs counts a seat as claimed
		// for a primary manager or a co-manager, matching what
		// Store.TrimUnclaimedSeats itself drops.
		"unclaimed_seat_count":   len(unclaimedSeatIDs),
		"has_unclaimed_seats":    len(unclaimedSeatIDs) > 0,
		"unclaimed_seat_token":   seatTrimToken(unclaimedSeatIDs, state.DraftOrder, state.Schedule),
		"unclaimed_seat_confirm": seatTrimConfirmation(len(unclaimedSeatIDs)),
		// unclaimed_seat_label/_verb (gap-audit item 11): "N unclaimed
		// seat(s)" and "seat(s) have" read wrong at both ends of the count —
		// "1 unclaimed seat(s)" and "3 seat(s) have". Plural agrees the
		// noun; the verb needs its own singular/plural form since it is not
		// a noun Plural can render.
		"unclaimed_seat_label": CountNoun(len(unclaimedSeatIDs), "unclaimed seat"),
		"unclaimed_seat_verb":  pluralVerb(len(unclaimedSeatIDs), "has", "have"),
		// draft_started hides the seat-trim control once the first pick
		// lands, matching the roster-shape panel's own lock. The store
		// rejects a late trim anyway ("seats lock once the draft starts"),
		// but a live draft is the worst moment to offer a commissioner a
		// button whose only outcome is an error.
		"draft_started":          state.DraftStarted,
		"runbook_step_1_state":   runbookStepStates[0],
		"runbook_step_2_state":   runbookStepStates[1],
		"runbook_step_3_state":   runbookStepStates[2],
		"runbook_step_4_state":   runbookStepStates[3],
		"draft_required_players": len(s.Teams()) * CurrentDraftRounds(),
		"current_pick_token":     draftCurrentPickToken(state),
		"previous_pick_token":    draftPreviousPickToken(state),
		"pool":                   s.poolStatusMap(),
		"mail_enabled":           mailer.FromEnv().Enabled(),
		"notifications_enabled":  s.notifyReady(),
		"invite_preview":         map[string]any{"subject": previewSubject, "body": previewText, "html": previewHTML},
		// Draft clock card: armed/paused state, both deadlines, and where
		// the duration comes from (env default or a commissioner override).
		"clock":                 s.clockView(state, now),
		"clock_duration_source": clockDurationSource(state),
		// Mail-health card (design spec section 6.6): whether notifications
		// are wired and enabled, queue depth, the last transport failure,
		// and how many sends landed in the last 24 hours.
		"mail":   s.notifyMailMap(now),
		"league": s.leagueMapForSnapshot(r, state),
		// config_source shows which league.json is live (productization
		// spec section 3.4): "defaults" on an unconfigured checkout, or
		// "file:<path>" once one loads. is_default_config drives the
		// admin console's "running the built-in reference league" banner.
		"config_source":     s.cfg.Source,
		"is_default_config": s.cfg.Source == "defaults",
		// Roster shape panel (roster-shape-editor spec): the live shape, its
		// computed starters/bench/rounds line, whether an override is active
		// (drives the Reset button), and whether the draft has already
		// started (drives the read-only lock view).
		"roster_shape": s.rosterShapeMap(state),
		// Roster correction panel (same 06 // ROSTER SHAPE section): lets
		// the commissioner correct a NAMED team's roster on that team's own
		// behalf (a bad autopick, most often) — distinct from the shape
		// editor above, which only sets slot/bench/reserve/IR counts.
		"roster_correction": s.AdminRosterCorrectionData(r),
		// Announcements panel (league-announcements spec): the full stored
		// feed (newest first), for per-item delete. GSX conditions cannot
		// call .length on server data, so announcements_empty ships as its
		// own bool (see DashboardData's transactions_empty precedent).
		"announcements":       s.announcementAdminMaps(state),
		"announcements_empty": len(state.Announcements) == 0,
		// Waiver-run panel (2026-08-30 review, finding 3): the commissioner
		// force-run oversight AdminRunWaivers already implemented but no
		// control ever called. run_token binds the confirmation form to
		// this exact render — see waiverRunToken.
		"waivers": s.adminWaiversMap(state, now),
		// Danger zone typed confirmations (F16, J4 console gap-audit): both
		// reset phrases name the league itself, the same target-specific
		// pattern seatReleaseConfirmation already gives seat release, so a
		// phrase copied from another league's danger zone can never
		// authorize a reset here.
		"draft_reset_confirm":  resetDraftConfirmation(s.cfg.Name),
		"league_reset_confirm": resetLeagueConfirmation(s.cfg.Name),
		// draft_reset_consequence (F4, J4 console gap-audit): empty before
		// the season starts; once the season is under way it names the
		// in-season cost a draft reset does not otherwise state.
		"draft_reset_consequence": s.SeasonDraftResetConsequence(),
	}
}

// adminWaiversMap renders the commissioner's waiver-run oversight panel
// (F5, finding 3 of the 2026-08-30 review): how many claims are currently
// open and queued, when the processor last completed a run, and a fresh
// AdminRunWaivers confirmation token bound to this exact state.
func (s *Service) adminWaiversMap(state PersistedState, now time.Time) map[string]any {
	processedThrough := "never run"
	if !state.WaiversProcessedThrough.IsZero() {
		// F22 (J4 console gap-audit): LAST PROCESSED was the only time on
		// this page with a zone and no relative phrase — every other
		// timestamp on the console pairs both.
		processedThrough = formatResolvesAt(s.cfg, state.WaiversProcessedThrough) + " · " + relativeTime(now, state.WaiversProcessedThrough)
	}
	openClaims := len(state.WaiverClaims)
	// runState (F22, J4 console gap-audit): commissionerV1WaiverRunState
	// is a calendar signal alone — it read "overdue" whenever a run cycle
	// was missed, even with zero claims waiting, so the tile read as a
	// fault the very next sentence said there was nothing to fix. With no
	// open claims there is nothing a run could resolve, so this panel's
	// own tile reads "Idle — no claims due" instead; the HQ card that
	// also reads commissionerV1WaiverRunState keeps the calendar-only
	// signal, which is exactly what alerts an operator to a stuck ticker
	// even between claims. The other two states are title-cased here too
	// ("overdue" was the console's only lower-case status value).
	runState := "Scheduled"
	switch {
	case openClaims == 0:
		runState = "Idle — no claims due"
	case commissionerV1WaiverRunState(s.cfg, state, now) == "overdue":
		runState = "Overdue"
	}
	return map[string]any{
		"open_claim_count":  openClaims,
		"has_open_claims":   openClaims > 0,
		"processed_through": processedThrough,
		"run_state":         runState,
		"run_token":         waiverRunToken(state),
	}
}

// adminScheduleMap renders the durable regular-season plan and the
// commissioner-facing close-week readiness snapshot. It intentionally keeps
// playoff seeding explicit as a year-one unavailable capability.
func (s *Service) adminScheduleMap(state PersistedState, now time.Time) map[string]any {
	base := map[string]any{
		"has_schedule":           false,
		"season":                 seasonStartAt().Year(),
		"week_count":             0,
		"start_week":             0,
		"end_week":               0,
		"generated_at":           "",
		"seed":                   int64(0),
		"phase":                  strings.ToUpper(s.SeasonPhase(now)),
		"status":                 "NOT GENERATED",
		"final_weeks":            0,
		"total_matchups":         0,
		"final_matchups":         0,
		"regenerate_allowed":     false,
		"regenerate_lock_reason": "generate a schedule first",
		"playoffs_seeded":        state.Playoffs != nil,
		"playoffs_available":     false,
		"playoffs_note":          "",
	}
	truth := s.playoffTruthMap(state, now, true)
	base["playoff_truth"] = truth
	base["playoffs_available"] = truth["has_bracket"]
	base["playoffs_note"] = truth["detail"]
	base["playoffs_status"] = truth["status_label"]
	base["playoffs_recovery"] = truth["recovery"]
	if state.Schedule == nil {
		base["close"] = s.adminWeekCloseMapWithKickoff(1, now)
		return base
	}
	schedule := state.Schedule
	base["has_schedule"] = true
	base["season"] = schedule.Season
	base["week_count"] = len(schedule.Weeks)
	base["seed"] = schedule.Seed
	if !schedule.GeneratedAt.IsZero() {
		base["generated_at"] = schedule.GeneratedAt.In(s.matchupLocation()).Format("Jan 2, 2006 · 3:04 PM MST")
	}
	finalWeeks := 0
	finalMatchups := 0
	totalMatchups := 0
	// Select the earliest open week. A schedule can contain several future
	// weeks; showing the last one would make it look like earlier weeks were
	// skipped by the commissioner.
	nextWeek := 0
	endWeek := schedule.StartWeek
	for _, week := range schedule.Weeks {
		if week.Week > endWeek {
			endWeek = week.Week
		}
		totalMatchups += len(week.Matchups)
		weekFinal := scheduleWeekIsFinal(week)
		if weekFinal {
			finalWeeks++
			finalMatchups += len(week.Matchups)
		} else if nextWeek == 0 {
			nextWeek = week.Week
		}
	}
	base["start_week"] = schedule.StartWeek
	base["end_week"] = endWeek
	base["final_weeks"] = finalWeeks
	base["final_matchups"] = finalMatchups
	base["total_matchups"] = totalMatchups
	status := "GENERATED"
	if finalWeeks > 0 && finalWeeks < len(schedule.Weeks) {
		status = "IN PROGRESS"
	} else if len(schedule.Weeks) > 0 && finalWeeks == len(schedule.Weeks) {
		status = "COMPLETE"
	}
	base["status"] = status
	redrawAllowed := now.Before(seasonStartAt()) && !scheduleHasFinalMatchup(*schedule)
	base["regenerate_allowed"] = redrawAllowed
	if !redrawAllowed {
		if !now.Before(seasonStartAt()) {
			base["regenerate_lock_reason"] = "locked once the season starts"
		} else {
			base["regenerate_lock_reason"] = "locked once any matchup is final"
		}
	} else {
		base["regenerate_lock_reason"] = ""
	}
	if nextWeek <= 0 {
		if len(schedule.Weeks) > 0 {
			nextWeek = schedule.Weeks[0].Week
		} else {
			nextWeek = schedule.StartWeek
		}
	}
	base["close"] = s.adminWeekCloseMapWithKickoff(nextWeek, now)
	return base
}

// adminWeekCloseMapWithKickoff is adminWeekCloseMap plus the week's own
// first kickoff (coordinator follow-up, wave C, 2026-09-08): the console
// masthead needs "the week and its first kickoff" once the draft is
// complete, and earliestKickoffForWeek (schedule.go) is already the one
// lookup /matchups' weekly masthead and /scoring's season-start
// derivation both share — reusing it here keeps the masthead's kickoff
// fact the same one those pages would show, not a second computation.
func (s *Service) adminWeekCloseMapWithKickoff(week int, now time.Time) map[string]any {
	out := adminWeekCloseMap(s.AdminWeekCloseInfo(week, now), s.matchupLocation())
	if kickoff, ok := s.earliestKickoffForWeek(week); ok {
		out["has_first_kickoff"] = true
		out["first_kickoff_display"] = s.leagueAbsoluteTimeStamp(kickoff)
		out["first_kickoff_iso"] = kickoff.UTC().Format(time.RFC3339)
	} else {
		out["has_first_kickoff"] = false
		out["first_kickoff_display"] = ""
		out["first_kickoff_iso"] = ""
	}
	// progress_sentence (coordinator addendum, wave C, 2026-09-08): the
	// league-status card and the This week card's own first line used
	// close's readiness "reason" ("waiting for 16 of 16 games to go
	// final") even before the week's own first kickoff — a close reason
	// glued on before there was anything to close. weekProgressSentence
	// (season.go) is the exact function the attention line already reads
	// for this same week ("Week 2 starts Thu Sep 17 · 8:15 PM EDT"
	// before kickoff, in-progress and games-final counts after); both
	// cards now read that one function's own words instead of a second,
	// readiness-only sentence.
	out["progress_sentence"] = s.weekProgressSentence(week, now)
	return out
}

// adminWeekCloseMap renders the week-close readiness tiles (gap-audit item
// 9): "ready" stays the raw bool other callers switch on (adminScheduleMap,
// close-week-ready's own gate), but ready_label carries the plain-language
// word the tile actually prints — GoSX's raw-bool interpolation had shown
// the Go literal "false" on screen. stats_updated similarly needs a value
// or a reason in every tile, never a blank cell, so it falls back to
// "NOT YET" before the first stats sync instead of an empty string.
func adminWeekCloseMap(info WeekCloseInfo, location *time.Location) map[string]any {
	statsUpdated := "NOT YET"
	if !info.StatsUpdatedAt.IsZero() {
		statsUpdated = info.StatsUpdatedAt.In(location).Format("Jan 2, 2006 · 3:04 PM MST")
	}
	readyLabel := "NOT READY"
	if info.Ready {
		readyLabel = "READY"
	}
	return map[string]any{
		"week":          info.Week,
		"exists":        info.Exists,
		"final":         info.Final,
		"ready":         info.Ready,
		"ready_label":   readyLabel,
		"games_known":   info.GamesKnown,
		"games_total":   info.GamesTotal,
		"games_final":   info.GamesFinal,
		"stats_updated": statsUpdated,
		"stats_fresh":   info.StatsFresh,
		"reason":        info.Reason,
		// stale_feed_notice (F21, J4 console gap-audit): empty unless the
		// stat feed's last fetch predates this week's own last kickoff.
		"stale_feed_notice":     info.StaleFeedNotice,
		"has_stale_feed_notice": info.StaleFeedNotice != "",
		"auto_close_notice":     info.AutoCloseNotice,
		"has_auto_close_notice": info.AutoCloseNotice != "",
	}
}

// adminInviteMap turns the invite allowlist into a lightweight acceptance
// ledger for the commissioner. Invites are authorization records, so they
// deliberately survive seat claims; joining that durable list to the member
// snapshot lets the console distinguish "email added" from "person signed
// in", "seat claimed", and "manager ready" without adding another persisted
// state machine that could drift from the actual league state.
func (s *Service) adminInviteMap(state PersistedState, r *http.Request, email, source string, removable bool) map[string]any {
	email = strings.ToLower(strings.TrimSpace(email))
	item := map[string]any{
		"email":         email,
		"source":        source,
		"removable":     removable,
		"mailto":        inviteMailto(s, r, email),
		"signed_in":     false,
		"seated":        false,
		"ready":         false,
		"has_team":      false,
		"status":        "WAITING",
		"status_class":  "",
		"status_detail": "No sign-in yet",
		"team_name":     "",
		"role_label":    "",
	}

	member, ok := memberByEmail(state.Members, email)
	if !ok {
		// F9 (J4 console gap-audit): releaseSeat (store.go) deletes the
		// Members entry outright, so memberByEmail alone cannot tell
		// "never signed in" from "signed in, then released" — the console
		// read the second case as the first and told the commissioner a
		// person who drafted a full roster had never signed in.
		// SeatReleaseNotices (SetSeatReleaseNotices, store.go) already
		// survives the same release for the released manager's own arrival
		// page (SeatReleaseNotice, public_entry.go); this reads that same
		// durable record instead of inventing a second one.
		if teamName, releasedAt, released := s.SeatReleaseNotice(email); released {
			item["signed_in"] = true
			item["status"] = "SIGNED IN"
			item["status_detail"] = "Signed in · seat released " + releasedAt.In(s.matchupLocation()).Format("Jan 2") + " (" + teamName + ")"
		}
		return item
	}
	item["signed_in"] = true
	if strings.TrimSpace(member.TeamID) == "" {
		item["status"] = "SIGNED IN"
		item["status_detail"] = "No team seat claimed yet"
		return item
	}

	team := s.teamView(state, member.TeamID)
	ready := state.Ready[member.TeamID]
	role := "PRIMARY MANAGER"
	if member.Role == "co" {
		role = "CO-MANAGER"
	}
	item["seated"] = true
	item["ready"] = ready
	item["has_team"] = true
	item["team_name"] = team.Name
	item["role_label"] = role
	// F20 (gap-audit J2): a manager who already holds this seat must never
	// receive the "You're invited... you've got a seat waiting" copy —
	// nudgeMailto carries no claim language, just the room link and the
	// draft time.
	item["mailto"] = nudgeMailto(s, r, email)
	item["status"] = "SEATED"
	item["status_detail"] = team.Name + " · " + role + " · not ready"
	if ready {
		item["status"] = "READY"
		item["status_class"] = "is-ready"
		item["status_detail"] = team.Name + " · " + role
	}
	return item
}

// memberByEmail tolerates imported/older state whose map key and Member.Email
// disagree while keeping email normalization in one place. Current stores use
// the normalized email as the key, so the direct lookup is the common path.
func memberByEmail(members map[string]Member, email string) (Member, bool) {
	email = strings.ToLower(strings.TrimSpace(email))
	if member, ok := members[email]; ok {
		return member, true
	}
	for key, member := range members {
		if strings.ToLower(strings.TrimSpace(key)) == email || strings.ToLower(strings.TrimSpace(member.Email)) == email {
			return member, true
		}
	}
	return Member{}, false
}

// rosterShapeMap renders the admin console's Roster shape panel data: every
// slot in engine order with its live count, the computed starters/bench/
// rounds line, whether a commissioner override is active, and whether the
// draft has already started (picks lock the shape — see
// Store.SetRosterOverride).
func (s *Service) rosterShapeMap(state PersistedState) map[string]any {
	roster := CurrentRoster()
	slots := make([]map[string]any, 0, len(slotTable))
	for _, slot := range slotTable {
		slots = append(slots, map[string]any{
			"key":        slot.Key,
			"field_name": "slot_" + slot.Key,
			"count":      roster.Slots[slot.Key],
		})
	}
	// Reserve/Limits editor rows (instance B spec): one row per real player
	// position, so the form always offers the full, fixed key set
	// regardless of whether the active shape currently uses it — the same
	// "every key, current count" shape the starter slots grid above uses.
	reserveRows := make([]map[string]any, 0, len(playerPoolPositions))
	limitRows := make([]map[string]any, 0, len(playerPoolPositions))
	for _, position := range playerPoolPositions {
		reserveRows = append(reserveRows, map[string]any{
			"key": position, "field_name": "reserve_" + position, "count": roster.Reserve[position],
		})
		limitRows = append(limitRows, map[string]any{
			"key": position, "field_name": "limit_" + position, "count": roster.Limits[position],
		})
	}
	return map[string]any{
		"slots":         slots,
		"bench":         roster.Bench,
		"starters":      roster.Starters(),
		"rounds":        roster.Total(),
		"has_override":  state.RosterOverride != nil,
		"draft_started": state.DraftStarted,
		// Zones/Limits (roster-ops instance B spec): additive fields onto the same
		// panel. reserve_total counts toward rounds; ir sits outside it.
		"reserve_rows":  reserveRows,
		"reserve_total": roster.ReserveTotal(),
		"ir":            roster.IR,
		"limit_rows":    limitRows,
	}
}

// announcementAdminMaps renders the Announcements panel's current list
// (newest first, as stored) for the admin console's per-item delete.
func (s *Service) announcementAdminMaps(state PersistedState) []map[string]any {
	out := make([]map[string]any, 0, len(state.Announcements))
	for _, a := range state.Announcements {
		out = append(out, map[string]any{
			"id":        a.ID,
			"body":      a.Body,
			"posted_by": a.PostedBy,
			"posted_at": s.leagueTimeStamp(a.PostedAt),
			// posted_at_absolute drops the relative-text half for the
			// delete control's aria-label: that name is read once at
			// activation, not live-updated the way the visible row's own
			// text node is, so "3 minutes ago" baked into an accessible
			// name goes stale in the accessibility tree (wave-2-
			// verification item 5). The visible row keeps posted_at.
			"posted_at_absolute": s.leagueAbsoluteTimeStamp(a.PostedAt),
		})
	}
	return out
}

// clockDurationSource reports whether the pick-clock duration comes from
// the commissioner's persisted override or the PICK_CLOCK environment
// default, for the admin console's "Draft clock" card.
func clockDurationSource(state PersistedState) string {
	if state.ClockDurationSec > 0 {
		return "override"
	}
	return "env"
}

// inviteMailto builds a prefilled mailto: link for one invite email, using
// that email's own copy of the invite template's plain-text body (mailto:
// links cannot carry HTML, so the text version is the only option here).
func inviteMailto(s *Service, r *http.Request, email string) string {
	subject, text, _ := s.InviteEmailTemplate(r, email)
	return "mailto:" + email + "?subject=" + url.QueryEscape(subject) + "&body=" + url.QueryEscape(text)
}

// nudgeMailto builds a prefilled mailto: link reminding an already-seated
// manager to check in for the draft (F20, gap-audit J2): the console's
// only outbound control (inviteMailto) sent this exact address the same
// "You're invited... you've got a seat waiting" copy it sends someone who
// has never claimed a seat at all — the one way the commissioner could
// chase a not-ready manager doubled as inviting them to a seat they
// already own. This carries no claim language: just the room link and
// the draft time.
func nudgeMailto(s *Service, r *http.Request, email string) string {
	draft := s.draftSummary(s.clock())
	longDate, _ := draft["long_date"].(string)
	draftTime, _ := draft["time"].(string)
	roomURL := s.leagueDraftRoomURL(r)
	subject := fmt.Sprintf("Please check in for the %s draft", s.cfg.Name)
	draftSentence := fmt.Sprintf("The draft is %s at %s.", longDate, draftTime)
	if draftTime == "" {
		draftSentence = "The draft date is not published yet."
	}
	text := fmt.Sprintf(`Hi there,

Please check in for the draft.

%s

Open the draft room and mark yourself ready: %s

— The Commissioner`, draftSentence, roomURL)
	return "mailto:" + email + "?subject=" + url.QueryEscape(subject) + "&body=" + url.QueryEscape(text)
}

func (s *Service) requireCommissioner(r *http.Request) error {
	if !s.IsCommissioner(r) {
		return fmt.Errorf("commissioner access is required")
	}
	return nil
}

// commissionerProvenance renders the acting commissioner's identity for an
// admin-authored record (announcements today): the signed-in member's
// display name, or "The Commissioner" in demo mode or when no name is on
// hand — mirroring Viewer's own signed-in/demo split (service.go), the
// closest existing precedent for "who is this request" in the package.
// This never returns an email address: it is posted_by copy a member
// reads on the home page (service.go's commissioner notes), not an
// internal identifier.
func (s *Service) commissionerProvenance(r *http.Request) string {
	if user, ok := s.CurrentUser(r); ok && strings.TrimSpace(user.Name) != "" {
		return strings.TrimSpace(user.Name)
	}
	return "The Commissioner"
}

// AdminSetRosterShape applies a commissioner-chosen roster shape override
// (roster-shape-editor spec): persists it (Store.SetRosterOverride, which
// validates and enforces the post-first-pick lock) and, on success, updates
// the runtime accessors (CurrentRoster/CurrentDraftRounds) immediately.
func (s *Service) AdminSetRosterShape(r *http.Request, o RosterOverride) (RosterPreset, error) {
	if err := s.requireCommissioner(r); err != nil {
		return RosterPreset{}, err
	}
	topologyMutationMu.Lock()
	defer topologyMutationMu.Unlock()
	if err := s.store.SetRosterOverride(o); err != nil {
		return RosterPreset{}, err
	}
	s.topologyMutationCheckpoint("roster-shape-after-store")
	preset := rosterOverridePreset(o)
	setRosterShape(preset)
	// The pool cache keys on (source version, label) only; a roster-shape
	// change moves neither, so it must invalidate the cache directly or
	// HouseRank stays computed against the shape that just changed (see
	// invalidatePoolCache's doc comment, service.go).
	s.invalidatePoolCache()
	if _, err := s.RecordCommissionerEvent(r, "roster.shape_set", "set the roster shape", CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: roster.shape_set: %v", err)
	}
	return preset, nil
}

// AdminResetRosterShape drops the commissioner's roster-shape override,
// restoring the config-resolved default, and updates the runtime
// accessors to match.
func (s *Service) AdminResetRosterShape(r *http.Request) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	topologyMutationMu.Lock()
	defer topologyMutationMu.Unlock()
	if err := s.store.ClearRosterOverride(); err != nil {
		return err
	}
	s.topologyMutationCheckpoint("roster-shape-reset-after-store")
	clearRosterShape()
	// Same cache-key gap as AdminSetRosterShape above: the reset must
	// invalidate the pool cache directly too, or HouseRank stays computed
	// against the override that was just cleared.
	s.invalidatePoolCache()
	if _, err := s.RecordCommissionerEvent(r, "roster.shape_reset", "reset the roster shape", CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: roster.shape_reset: %v", err)
	}
	return nil
}

// TrimUnclaimedSeats applies the instance B unclaimed-seat spec's T-1hr commissioner
// action: every seat with no member (primary or co-manager) is dropped, and
// the league locks to its claimed team count for the rest of the season —
// schedule generation, draft order, and waiver priority all read
// defaultTeams() from this point on and see only the kept teams. Draft
// rounds are unaffected: they derive from the roster shape
// (CurrentDraftRounds), never from team count. Commissioner-only; rejected
// once the draft has picks on the tape or the claimed count would fall
// below the engine's team floor (Store.TrimUnclaimedSeats).
func (s *Service) TrimUnclaimedSeats(r *http.Request, confirmation, token string) (kept []Team, removed []string, err error) {
	if err := s.requireCommissioner(r); err != nil {
		return nil, nil, err
	}
	topologyMutationMu.Lock()
	defer topologyMutationMu.Unlock()
	kept, removed, err = s.store.TrimUnclaimedSeatsConfirmed(confirmation, token)
	if err != nil {
		return nil, nil, err
	}
	s.topologyMutationCheckpoint("trim-after-store")
	// Two writes, deliberately: applySeatTrim updates the package-level
	// override every non-Service call site reads (store.go, roster.go's
	// draftComplete, draftclock.go), and setTeams updates this Service
	// instance's own teams field, which every Service-method read site
	// reads through Teams() instead. Production only ever runs one
	// Service instance, so both agree from this call onward.
	applySeatTrim(kept)
	s.setTeams(kept)
	summary := fmt.Sprintf("trimmed %s", CountNoun(len(removed), "unclaimed seat"))
	if _, err := s.RecordCommissionerEvent(r, "seat.trim", summary, CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: seat.trim: %v", err)
	}
	return kept, removed, nil
}

// AdminPostAnnouncement posts a new league announcement (league-
// announcements spec). alsoEmail fires the N11 commissioner-broadcast
// email to every seated member, respecting each member's own notify
// preference (notifyAnnouncement, notifications.go); the returned receipt
// reports disabled or unwired delivery without claiming that mail was sent.
func (s *Service) AdminPostAnnouncement(r *http.Request, body string, alsoEmail bool) (Announcement, NotificationReceipt, error) {
	if err := s.requireCommissioner(r); err != nil {
		return Announcement{}, NotificationReceipt{}, err
	}
	postedBy := s.commissionerProvenance(r)
	announcement, err := s.store.PostAnnouncement(body, postedBy, s.clock())
	if err != nil {
		return Announcement{}, NotificationReceipt{}, err
	}
	receipt := NotificationReceipt{}
	if alsoEmail {
		receipt = s.notifyAnnouncement(announcement)
	}
	if _, err := s.RecordCommissionerEvent(r, "announcement.post", "posted an announcement", CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: announcement.post: %v", err)
	}
	return announcement, receipt, nil
}

// AdminDeleteAnnouncement removes one announcement by ID.
func (s *Service) AdminDeleteAnnouncement(r *http.Request, id string) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	if err := s.store.DeleteAnnouncement(id); err != nil {
		return err
	}
	if _, err := s.RecordCommissionerEvent(r, "announcement.delete", "deleted an announcement", CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: announcement.delete: %v", err)
	}
	return nil
}

// AdminAddInvite adds a manager email to the invite list.
func (s *Service) AdminAddInvite(r *http.Request, email string) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	if err := s.store.AddInvite(email); err != nil {
		return err
	}
	summary := fmt.Sprintf("invited %s", strings.TrimSpace(email))
	if _, err := s.RecordCommissionerEvent(r, "invite.add", summary, CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: invite.add: %v", err)
	}
	return nil
}

// inviteBlurb renders the invite's opening description: the config's own
// copy.invite_blurb when set, otherwise a generated line from the team
// count, mode, and division set (spec section 3.2: "derives from count,
// mode, and divisions"). With the reference league's config (8 teams,
// DYNASTY, Aqua/Orange) this reproduces "an eight-manager dynasty league
// split into the Aqua and Orange divisions" exactly.
func (s *Service) inviteBlurb() string {
	if blurb := strings.TrimSpace(s.cfg.Copy.InviteBlurb); blurb != "" {
		return blurb
	}
	word := countWord(len(s.Teams()))
	blurb := fmt.Sprintf("%s %s-manager %s league", article(word), word, strings.ToLower(s.cfg.ModeLabel))
	if divisions := s.divisionList(); len(divisions) > 0 {
		blurb += " split into the " + strings.Join(divisions, " and ") + " divisions"
	}
	return blurb
}

// inviteSeasonPosture keeps the invitation honest about what the configured
// format means today. DYNASTY is the league's long-term format intent, but
// automated multi-season roster rollover is not shipped yet; the commissioner
// must record and manage any future keepers or carryovers manually.
func inviteSeasonPosture(mode string) (plain, htmlCopy string) {
	if strings.EqualFold(strings.TrimSpace(mode), "DYNASTY") {
		return "\n\nDYNASTY FORMAT: This first season starts with a fresh draft. Future roster rollover is not automated yet; the commissioner will publish and manage any keeper or carryover decisions manually.",
			"Dynasty format is the long-term league intent. This first season starts with a fresh draft; future roster rollover is commissioner-managed until automation ships."
	}
	return "", "This is a fresh-season league. The commissioner publishes each season's roster and rules."
}

// requestOrigin reports r's own scheme and host ("https://league.example"),
// or "" when r is nil or carries no Host. It never trusts a client-supplied
// scheme header beyond the standard reverse-proxy convention: TLS on the
// connection itself, or X-Forwarded-Proto set by the proxy in front of it.
func requestOrigin(r *http.Request) string {
	if r == nil || strings.TrimSpace(r.Host) == "" {
		return ""
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	} else if proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); proto != "" {
		scheme = strings.ToLower(strings.TrimSpace(strings.SplitN(proto, ",", 2)[0]))
	}
	return scheme + "://" + r.Host
}

// leagueJoinURL resolves the seat-claim link an invite points to. A real
// deployment's own choice — league.json's url, or a LEAGUE_URL override —
// always wins outright. Only an unconfigured effective URL falls back to
// the viewing request's own scheme+host: that placeholder is never a real
// address a manager could reach, and printing it in invite copy was the
// 2026-09-01 wave-1-verification finding this fixes. r may be nil (an
// offline or request-less caller); leaguePathURL's own default is the
// final fallback.
func (s *Service) leagueJoinURL(r *http.Request) string {
	if s.leagueURLIsConfigured(r) {
		return s.leaguePathURL("join")
	}
	if origin := requestOrigin(r); origin != "" {
		if joined, err := url.JoinPath(origin, "join"); err == nil {
			return joined
		}
		return strings.TrimRight(origin, "/") + "/join"
	}
	return s.leaguePathURL("join")
}

// leagueDraftRoomURL is leagueJoinURL's own shape, pointed at the draft
// room instead of the seat-claim page — nudgeMailto's own link for a
// manager who already holds a seat and has nothing left to claim.
func (s *Service) leagueDraftRoomURL(r *http.Request) string {
	if s.leagueURLIsConfigured(r) {
		return s.leaguePathURL("draft")
	}
	if origin := requestOrigin(r); origin != "" {
		if joined, err := url.JoinPath(origin, "draft"); err == nil {
			return joined
		}
		return strings.TrimRight(origin, "/") + "/draft"
	}
	return s.leaguePathURL("draft")
}

// leagueURLIsConfigured reports whether the effective league URL
// (leagueURL: LEAGUE_URL env override, else cfg.URL) is a real address
// rather than the shipped placeholder — the original s.cfg.Source !=
// "defaults" check only caught DefaultConfig()'s in-memory placeholder; a
// file-sourced league.json copied from config/league.json.example (or any
// league that never edited its "url" field) carries the identical
// "http://localhost:8080" text with Source == "file:...", which read as
// configured and printed the placeholder verbatim (wave-2-verification
// finding). Two shapes now count as unconfigured regardless of Source:
// the exact defaultConfigURL placeholder, and any URL whose host is
// localhost or 127.0.0.1 while the viewing request's own host differs —
// a loopback address a manager clicking the invite link from a real host
// could never reach. A malformed or unparsable URL is left alone: that is
// an operator's own (if broken) choice, not a placeholder to second-guess.
func (s *Service) leagueURLIsConfigured(r *http.Request) bool {
	raw := strings.TrimSpace(s.leagueURL())
	if raw == "" || raw == defaultConfigURL {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" {
		return true
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "localhost" && host != "127.0.0.1" {
		return true
	}
	origin := requestOrigin(r)
	if origin == "" {
		return true
	}
	reqParsed, err := url.Parse(origin)
	if err != nil {
		return true
	}
	reqHost := strings.ToLower(reqParsed.Hostname())
	return reqHost == "" || reqHost == host
}

// InviteEmailTemplate builds the subject, plain-text body, and HTML body of
// the invite email sent to one manager. It draws the draft date and time
// from the live draft summary, so the copy always matches the console, and
// every identity fact (wordmark, short code, tagline, blurb, venue,
// footer) comes from config (productization spec section 5.2) — an empty
// copy.venue_line drops the venue clause and the HTML VENUE row entirely
// rather than inventing one for a league that has none. The HTML body
// carries the same facts as the text body, dressed in the league's
// Neo-Retro Stadium OS look; the text body is unchanged in shape from the
// plain-text-only era, since its mailto: use depends on the wording. r is
// the viewing/acting commissioner's own request, used only by
// leagueJoinURL's unconfigured-default fallback; pass nil when no request
// is available (r's absence never changes behavior for a configured URL).
func (s *Service) InviteEmailTemplate(r *http.Request, email string) (subject, text, htmlBody string) {
	draft := s.draftSummary(s.clock())
	shortDate, _ := draft["date"].(string)
	longDate, _ := draft["long_date"].(string)
	draftTime, _ := draft["time"].(string)
	joinURL := s.leagueJoinURL(r)
	blurb := s.inviteBlurb()

	venueClause := ""
	if venue := strings.TrimSpace(s.cfg.Copy.VenueLine); venue != "" {
		venueClause = " " + venue
	}
	seasonText, _ := inviteSeasonPosture(s.cfg.ModeLabel)

	// hasDraftDate (wave-6 item 7e) is the one guard the subject and the
	// body both derive from. draftSummaryForState (service.go) leaves
	// time "" in every branch with nothing real to report — the default
	// unpublished TBD case, and the already-started-with-no-recorded-
	// instant edge case — and a real, non-empty value in every other
	// branch, including "the draft already started, but the originally
	// scheduled date was never published," where the summary's own
	// "published" bool stays false even though a genuine start date/time
	// now exists. The prior code used "published" only for the body's
	// sentence while the subject always used the raw date fields
	// directly, so a started-but-unpublished league's subject could read
	// a real "draft TUE · SEP 1" beside a body claiming no date was
	// published at all.
	hasDraftDate := draftTime != ""
	// draftComplete (F6, J4 console gap-audit): a commissioner adding a
	// replacement manager mid-season used to send "The startup snake draft
	// is Sunday..." with a step-4 "Build your draft board before the
	// clock starts" — both factually wrong once the draft holds every
	// locked pick. draft["complete"] is draftSummaryForState's own signal
	// (draftComplete, roster.go), the same one the console's task board
	// already reads, so this branch can never disagree with the console
	// about whether the draft is over.
	draftComplete, _ := draft["complete"].(bool)
	// An unpublished draft date leaves long_date as the placeholder "Draft
	// time not published yet" and time as "" (draftSummaryForState,
	// service.go); interpolating those straight into "is %s at %s." read
	// as "is Draft time not published yet at ." (2026-09-01
	// wave-1-verification finding). State the unpublished date as its own
	// clean sentence instead, with no dangling "at" clause.
	draftSentence := fmt.Sprintf("The startup snake draft is %s at %s.", longDate, draftTime)
	subjectDate := shortDate
	toDoLead := "Here's what to do before then:"
	lineupStep := "Build your draft board before the clock starts"
	switch {
	case draftComplete:
		lineupStep = "Set your lineup before kickoff"
		toDoLead = "Here's what to do:"
		if week := nextOpenScheduleWeek(s.store.Snapshot().Schedule); week > 0 {
			draftSentence = fmt.Sprintf("The draft is finished. Claim your seat and set your week %d lineup.", week)
		} else {
			draftSentence = "The draft is finished. Claim your seat and set your lineup."
		}
		subjectDate = "complete"
	case !hasDraftDate:
		draftSentence = "The startup snake draft date is not published yet."
		subjectDate = "TBD"
	}

	subject = fmt.Sprintf("You're invited: %s — %s league, draft %s", s.cfg.Name, strings.ToLower(s.cfg.ModeLabel), subjectDate)
	text = fmt.Sprintf(`Hi there,

You've got a seat waiting in %s, %s.

%s%s

%s
  1. Open %s
  2. Sign in with Google using this address (%s is on the list)
  3. Claim your seat and rename your team
  4. %s

The full scoring system is on the Rules page.%s

— The Commissioner`, s.cfg.Name, blurb, draftSentence, venueClause, toDoLead, joinURL, email, lineupStep, seasonText)
	htmlBody = s.inviteEmailHTML(subjectDate, longDate, draftTime, joinURL, email, blurb)
	return subject, text, htmlBody
}

// inviteEmailHTML renders the designed HTML invite body: a single 600px
// table with every style inline and no external assets, so it survives
// clipping and dark/light rendering across mail clients. Every field is
// operator- or attacker-influenced (email via the invite form, joinURL
// via the environment, name/short_code/tagline/blurb/venue/footer via
// league.json) and is HTML-escaped before insertion.
func (s *Service) inviteEmailHTML(shortDate, longDate, draftTime, joinURL, email, blurb string) string {
	venueRow := ""
	if venue := strings.TrimSpace(s.cfg.Copy.VenueLine); venue != "" {
		venueRow = fmt.Sprintf(inviteEmailVenueRowTemplate, html.EscapeString(venue))
	}
	footerLine := s.cfg.Copy.FooterLine
	footerJoke := s.cfg.Name
	if footerLine != "" {
		footerJoke += " " + emDash + " " + footerLine
	}
	_, seasonPosture := inviteSeasonPosture(s.cfg.ModeLabel)
	return fmt.Sprintf(inviteEmailHTMLTemplate,
		html.EscapeString(s.cfg.Name),
		html.EscapeString(s.cfg.ShortCode),
		html.EscapeString(s.cfg.Name),
		html.EscapeString(s.cfg.Tagline),
		html.EscapeString(shortDate),
		html.EscapeString(blurb),
		html.EscapeString(seasonPosture),
		html.EscapeString(longDate),
		html.EscapeString(draftTime),
		venueRow,
		html.EscapeString(email),
		html.EscapeString(joinURL),
		html.EscapeString(footerJoke),
	)
}

// emDash is the invite footer's separator ("Name — footer line"), spelled
// once here instead of as a raw literal buried in a format call.
const emDash = "—"

// inviteEmailVenueRowTemplate is the invite HTML's optional VENUE row,
// spliced into inviteEmailHTMLTemplate's %s slot only when
// copy.venue_line is set (spec section 3.2, 5.2).
const inviteEmailVenueRowTemplate = `<tr>
<td style="padding:16px 20px; border-bottom:1px solid #26305A;">
<span style="display:inline-block; width:88px; color:#8995B8; font-family:'SFMono-Regular',Consolas,Menlo,monospace; font-size:11px; letter-spacing:0.06em; text-transform:uppercase; vertical-align:top;">VENUE</span>
<span style="color:#F7F4EA; font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif; font-size:14px;">%s</span>
</td>
</tr>
`

// inviteEmailHTMLTemplate is the invite email's HTML body: a single
// 600px-max table, all styles inline, system font stack only (no external
// assets or webfonts), dark ground with light-enough text to survive a
// client forcing light mode. %s placeholders fill, in order: the page
// title (name), the short-code badge, the wordmark, the tagline, the short
// draft date ("SAT · AUG 22" style) for the signal line, the invite blurb,
// the mode-specific season posture, the long draft date, the draft
// time, the optional VENUE row (empty string when copy.venue_line is
// unset), the invited email, the league URL (CTA href), and the footer
// joke ("{name} — {footer_line}", or just "{name}" when footer_line is
// empty).
const inviteEmailHTMLTemplate = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
</head>
<body style="margin:0; padding:0; overflow-wrap:anywhere; word-break:break-word; background-color:#070A16;">
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="width:100%%; background-color:#070A16; margin:0; padding:0;">
<tr>
<td align="center" style="padding:32px 16px;">
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="width:100%%; max-width:600px; background-color:#0B1024; border:1px solid #26305A; border-radius:4px;">
<tr>
<td style="padding:24px 32px 20px 32px; border-bottom:1px solid #26305A;">
<table role="presentation" cellpadding="0" cellspacing="0" border="0">
<tr>
<td width="44" valign="middle" style="padding-right:12px;">
<table role="presentation" cellpadding="0" cellspacing="0" border="0" style="border:1px solid #38E8FF; border-radius:2px;"><tr><td style="width:40px; height:40px; text-align:center; vertical-align:middle; color:#38E8FF; font-family:'SFMono-Regular',Consolas,Menlo,monospace; font-size:13px; font-weight:700;">%s</td></tr></table>
</td>
<td valign="middle">
<div style="color:#F7F4EA; font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif; font-size:19px; font-weight:800; letter-spacing:-0.02em; text-transform:uppercase;">%s</div>
<div style="color:#8995B8; font-family:'SFMono-Regular',Consolas,Menlo,monospace; font-size:11px; letter-spacing:0.08em; text-transform:uppercase; margin-top:3px;">%s</div>
</td>
</tr>
</table>
</td>
</tr>
<tr>
<td style="padding:20px 32px 0 32px;">
<div style="color:#38E8FF; font-family:'SFMono-Regular',Consolas,Menlo,monospace; font-size:12px; letter-spacing:0.08em; text-transform:uppercase;">&#9679; DRAFT EVENT // %s</div>
</td>
</tr>
<tr>
<td style="padding:14px 32px 0 32px;">
<div style="color:#F7F4EA; font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif; font-size:32px; font-weight:800; letter-spacing:-0.03em; text-transform:uppercase; line-height:1.08;">YOU'RE IN.</div>
<div style="color:#C2CAE1; font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif; font-size:15px; line-height:1.6; margin-top:12px;">A seat is holding for you in %s. %s Receipts are forever.</div>
</td>
</tr>
<tr>
<td style="padding:24px 32px 0 32px;">
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="width:100%%; border:1px solid #26305A; border-radius:4px; background-color:#131B3B;">
<tr>
<td style="padding:16px 20px; border-bottom:1px solid #26305A;">
<span style="display:inline-block; width:88px; color:#8995B8; font-family:'SFMono-Regular',Consolas,Menlo,monospace; font-size:11px; letter-spacing:0.06em; text-transform:uppercase; vertical-align:top;">DRAFT</span>
<span style="color:#F7F4EA; font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif; font-size:14px;">%s &middot; %s</span>
</td>
</tr>
%s<tr>
<td style="padding:16px 20px;">
<span style="display:inline-block; width:88px; color:#8995B8; font-family:'SFMono-Regular',Consolas,Menlo,monospace; font-size:11px; letter-spacing:0.06em; text-transform:uppercase; vertical-align:top;">YOUR KEY</span>
<span style="color:#F7F4EA; font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif; font-size:14px;">Sign in with Google as %s</span>
</td>
</tr>
</table>
</td>
</tr>
<tr>
<td align="center" style="padding:28px 32px 0 32px;">
<table role="presentation" cellpadding="0" cellspacing="0" border="0">
<tr>
<td style="border-radius:2px; background-color:#38E8FF;">
<a href="%s" style="display:inline-block; padding:14px 30px; color:#070A16; font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif; font-size:14px; font-weight:800; letter-spacing:0.04em; text-transform:uppercase; text-decoration:none; border-radius:2px;">CLAIM YOUR SEAT &rarr;</a>
</td>
</tr>
</table>
</td>
</tr>
<tr>
<td style="padding:28px 32px 0 32px;">
<div style="color:#8995B8; font-family:'SFMono-Regular',Consolas,Menlo,monospace; font-size:11px; letter-spacing:0.08em; text-transform:uppercase; margin-bottom:12px;">NEXT STEPS //</div>
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0">
<tr><td style="padding:5px 0; color:#C2CAE1; font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif; font-size:14px;"><span style="color:#38E8FF; font-family:'SFMono-Regular',Consolas,Menlo,monospace; font-weight:700;">1.</span>&nbsp; Claim your seat</td></tr>
<tr><td style="padding:5px 0; color:#C2CAE1; font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif; font-size:14px;"><span style="color:#38E8FF; font-family:'SFMono-Regular',Consolas,Menlo,monospace; font-weight:700;">2.</span>&nbsp; Rename your team</td></tr>
<tr><td style="padding:5px 0; color:#C2CAE1; font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif; font-size:14px;"><span style="color:#38E8FF; font-family:'SFMono-Regular',Consolas,Menlo,monospace; font-weight:700;">3.</span>&nbsp; Build your Big Board</td></tr>
<tr><td style="padding:5px 0; color:#C2CAE1; font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif; font-size:14px;"><span style="color:#38E8FF; font-family:'SFMono-Regular',Consolas,Menlo,monospace; font-weight:700;">4.</span>&nbsp; Read the Rules page</td></tr>
</table>
</td>
</tr>
<tr>
<td style="padding:28px 32px 32px 32px;">
<div style="border-top:1px solid #26305A; padding-top:20px; color:#C2CAE1; font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif; font-size:14px;">&mdash; The Commissioner</div>
<div style="color:#8995B8; font-family:'SFMono-Regular',Consolas,Menlo,monospace; font-size:11px; letter-spacing:0.04em; text-transform:uppercase; margin-top:10px;">%s</div>
</td>
</tr>
</table>
</td>
</tr>
</table>
</body>
</html>
`

// AdminSendInvite adds email to the invite list and, when SMTP is
// configured, sends it the warm invite template. Without SMTP credentials
// it still adds the invite and reports sent=false so the console can offer
// a mailto: link instead.
func (s *Service) AdminSendInvite(r *http.Request, email string) (bool, error) {
	if err := s.requireCommissioner(r); err != nil {
		return false, err
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if err := s.store.AddInvite(email); err != nil {
		return false, err
	}
	if _, err := s.RecordCommissionerEvent(r, "invite.send", fmt.Sprintf("invited %s", email), CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: invite.send: %v", err)
	}
	subject, text, htmlBody := s.InviteEmailTemplate(r, email)
	config := mailer.FromEnv()
	if !config.Enabled() {
		return false, nil
	}
	err := config.Send(email, subject, text, htmlBody)
	return true, err
}

// AdminRemoveInvite removes a stored invite. Environment-pinned emails stay.
func (s *Service) AdminRemoveInvite(r *http.Request, email string) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	if err := s.store.RemoveInvite(email); err != nil {
		return err
	}
	summary := fmt.Sprintf("removed the invite for %s", strings.TrimSpace(email))
	if _, err := s.RecordCommissionerEvent(r, "invite.remove", summary, CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: invite.remove: %v", err)
	}
	return nil
}

// SeasonSeatReleaseConsequence names what a seat release leaves behind in
// season (F7, J4 console gap-audit): the release disclosure's own
// sentence ("This releases the primary manager, co-manager, pending
// co-invite, and ready state for this seat.") never named the roster,
// the lineup, or the matchup the released team keeps playing with —
// nobody at the wheel, and no way for the commissioner to judge the
// consequence. Empty before the draft completes or before a schedule
// exists, when there is no roster or matchup yet to name.
func (s *Service) SeasonSeatReleaseConsequence(teamID string) string {
	state := s.store.Snapshot()
	if !draftComplete(state) {
		return ""
	}
	week := nextOpenScheduleWeek(state.Schedule)
	if week <= 0 {
		return ""
	}
	rosterCount := len(currentRosters(state)[teamID])
	return fmt.Sprintf("The %d-player roster, the week %d lineup, and the week %d matchup stay in place with no manager.", rosterCount, week, week)
}

// AdminReleaseSeat unbinds whoever holds the team seat.
func (s *Service) AdminReleaseSeat(r *http.Request, teamID, confirmation, token string) (Team, error) {
	if err := s.requireCommissioner(r); err != nil {
		return Team{}, err
	}
	// releasedEmails (F8, J4 console gap-audit) captures every member
	// email this release is about to unbind — the primary and, if bound,
	// the co-manager (teamMembers, primary first) — before the store
	// clears the binding, so a later visit to / can still tell that
	// specific person their seat was released, and by whom and when
	// (SeatReleaseNotice, below).
	var releasedEmails []string
	for _, member := range teamMembers(s.store.Snapshot().Members, teamID) {
		if email := strings.TrimSpace(member.Email); email != "" {
			releasedEmails = append(releasedEmails, email)
		}
	}
	if err := s.store.ReleaseSeatConfirmed(teamID, confirmation, token); err != nil {
		return Team{}, err
	}
	team := s.teamView(s.store.Snapshot(), teamID)
	now := s.clock()
	if err := s.store.SetSeatReleaseNotices(releasedEmails, teamID, now); err != nil {
		log.Printf("seat release notice: %v", err)
	}
	summary := fmt.Sprintf("released seat %s", team.Name)
	if _, err := s.RecordCommissionerEvent(r, "seat.release", summary, CommissionerEventRefs{TeamID: teamID}); err != nil {
		log.Printf("commissioner event: seat.release: %v", err)
	}
	return team, nil
}

// SeatReleaseNotice reports the most recent seat release that named email
// (F8, J4 console gap-audit): a member who held a seat an hour ago and
// lost it must read what happened, not a first-time-arrival welcome.
// found is false when email was never named in a release. Backed by
// PersistedState.SeatReleaseNotices — an additive map, round-tripped
// through the existing kv-backed scalar columns (SetSeatReleaseNotices,
// store.go), the same durability shape RosterCorrectionNotices uses, so
// this needs no SQL migration or schema-version change.
func (s *Service) SeatReleaseNotice(email string) (teamName string, at time.Time, found bool) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return "", time.Time{}, false
	}
	notice, ok := s.store.Snapshot().SeatReleaseNotices[email]
	if !ok {
		return "", time.Time{}, false
	}
	return s.TeamLabel(notice.TeamID), notice.At, true
}

// SeasonDraftResetConsequence names the in-season cost of a draft reset
// (F4, J4 console gap-audit): the card's own "Destroyed"/"Preserved" lists
// already name every collection a reset clears, but neither says what that
// means once the season has started. ResetDraft (store.go) clears
// PersistedState.Lineups for every week including closed ones, and a
// closed week's score is always computed live from that same map
// (Store.TeamWeekScore), so a closed week stays FINAL but its score reads
// zero the moment the lineup behind it is gone. Empty before the season
// starts: a pre-draft reset has no drafted roster or set lineup yet.
func (s *Service) SeasonDraftResetConsequence() string {
	if s.SeasonPhase(s.clock()) == "preseason" {
		return ""
	}
	return "The season is under way. This empties every drafted roster and every set lineup. Closed weeks stay final, but their scores read zero."
}

// AdminResetDraft clears the draft-scoped state after an exact confirmation.
// Seats, boards, league configuration, and the persisted season topology
// survive; see Store.ResetDraft for the complete collection contract.
func (s *Service) AdminResetDraft(r *http.Request, confirmation string) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	expected := resetDraftConfirmation(s.cfg.Name)
	if strings.TrimSpace(confirmation) != expected {
		return fmt.Errorf("type %s exactly to confirm", expected)
	}
	if err := s.store.ResetDraft(); err != nil {
		return err
	}
	// A reset always leaves the draft incomplete; re-arm the completion
	// latch so a later pick that completes the new draft emits draft:state.
	s.draftCompleteEmitted.Store(false)
	s.emitDraftState(s.store.Snapshot(), s.clock(), false, false)
	if _, err := s.RecordCommissionerEvent(r, "draft.reset", "reset the draft", CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: draft.reset: %v", err)
	}
	return nil
}

// AdminRescheduleDraft updates the informational pre-draft meeting. It is
// commissioner-only, future-only relative to the service clock, and refuses
// once the authoritative draft lifecycle has started.
func (s *Service) AdminRescheduleDraft(r *http.Request, raw string) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	state := s.store.Snapshot()
	if state.DraftStarted {
		return errors.New("the draft meeting cannot be rescheduled after the draft starts")
	}
	location := s.draftTZ
	if location == nil {
		location = parseDraftTZ(s.cfg.Timezone)
	}
	at, err := parseDraftMeetingLocal(raw, location)
	if err != nil {
		return err
	}
	if !at.After(s.clock()) {
		return errors.New("the new draft meeting must be strictly in the future")
	}
	if err := s.store.SetDraftAtOverride(at); err != nil {
		return err
	}
	if _, err := s.RecordCommissionerEvent(r, "draft.reschedule", "rescheduled the draft meeting", CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: draft.reschedule: %v", err)
	}
	return nil
}

// AdminResetLeague clears competitive-season state and seat-bound identity
// state after an exact confirmation. It also restores the runtime roster and
// team topology to the league config defaults; see Store.ResetLeague for the
// complete collection contract.
func (s *Service) AdminResetLeague(r *http.Request, confirmation string) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	expected := resetLeagueConfirmation(s.cfg.Name)
	if strings.TrimSpace(confirmation) != expected {
		return fmt.Errorf("type %s exactly to confirm", expected)
	}
	topologyMutationMu.Lock()
	defer topologyMutationMu.Unlock()
	if err := s.store.ResetLeague(); err != nil {
		return err
	}
	s.topologyMutationCheckpoint("league-reset-after-store")
	clearRosterShape()
	clearSeatTrim()
	s.setTeams(activeTeams)
	// CommissionerEvents is deliberately outside Store.ResetLeague's own
	// collection list above: the audit trail an action just performed
	// must survive the very reset it is recording, the same "a league
	// reset restores topology but never erases history" contract the
	// franchise-name-override/invite/scoring preservation note (this
	// method's own doc comment) already promises for other durable state.
	if _, err := s.RecordCommissionerEvent(r, "league.reset", "reset the league", CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: league.reset: %v", err)
	}
	return nil
}

// AdminRenameTeam overrides a team's display name. An empty name restores
// the default name.
func (s *Service) AdminRenameTeam(r *http.Request, teamID, name string) (Team, error) {
	if err := s.requireCommissioner(r); err != nil {
		return Team{}, err
	}
	// previous names the seat and its old name (wave-6 item 7f): a bare
	// "renamed a team to West 4" audit line, read days later beside a
	// dozen other seat.rename entries, does not say which seat or what it
	// was called before. Abbreviation is the stable seat reference (it
	// survives the very rename this event records), so the summary reads
	// "renamed Hot Path (W4) to West 4."
	previous := s.teamView(s.store.Snapshot(), teamID)
	if err := s.store.SetTeamName(teamID, name); err != nil {
		return Team{}, err
	}
	team := s.teamView(s.store.Snapshot(), teamID)
	summary := fmt.Sprintf("renamed %s (%s) to %s", previous.Name, previous.Abbreviation, team.Name)
	if _, err := s.RecordCommissionerEvent(r, "seat.rename", summary, CommissionerEventRefs{TeamID: teamID}); err != nil {
		log.Printf("commissioner event: seat.rename: %v", err)
	}
	return team, nil
}

// RenameTeam sets teamID's display name for the seat's own manager, or
// for the commissioner acting on any seat — the canSetAvatar authority
// model: team identity (name, avatar, badge) is the manager's own to
// shape, unlike the Admin* league-management actions above. Validation
// (trim, 40-character cap, empty clears the override back to the config
// name) lives in Store.SetTeamName, shared with the commissioner path.
func (s *Service) RenameTeam(r *http.Request, teamID, name string) (Team, error) {
	teamID = strings.TrimSpace(teamID)
	if !knownTeam(teamID) {
		return Team{}, fmt.Errorf("unknown team %q", teamID)
	}
	if !s.canSetAvatar(r, teamID) {
		return Team{}, errors.New("only the seat's manager or the commissioner can rename this team")
	}
	if err := s.store.SetTeamName(teamID, name); err != nil {
		return Team{}, err
	}
	return s.teamView(s.store.Snapshot(), teamID), nil
}

const (
	draftOrderShufflePasses  = 6
	defaultScheduleWeeks     = 14
	defaultScheduleStartWeek = 1
)

// AdminRandomizeDraftOrder runs several cryptographic Fisher-Yates passes in
// memory, publishes only the final order and the regular-season schedule,
// then evaluates one notification batch and returns its queue receipt.
// expectedToken is the order the commissioner actually saw; Store's atomic
// compare-and-set rejects stale/double submissions before they can notify.
// The bool result reports whether this draw created the schedule; an existing
// commissioner-authored schedule is deliberately preserved on replacement.
func (s *Service) AdminRandomizeDraftOrder(r *http.Request, expectedToken string) (bool, NotificationReceipt, error) {
	if err := s.requireCommissioner(r); err != nil {
		return false, NotificationReceipt{}, err
	}
	topologyMutationMu.Lock()
	defer topologyMutationMu.Unlock()
	previous := s.store.Snapshot().DraftOrder
	order := defaultTeamIDs()
	for range draftOrderShufflePasses {
		for i := len(order) - 1; i > 0; i-- {
			j, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
			if err != nil {
				return false, NotificationReceipt{}, err
			}
			order[i], order[j.Int64()] = order[j.Int64()], order[i]
		}
	}
	// A replacement draw must visibly replace the prior result. Landing on
	// the same permutation is extremely unlikely, but a final swap avoids a
	// confusing "redraw" that sends no new hash-keyed notification.
	if len(previous) == len(order) && slices.Equal(previous, order) && len(order) > 1 {
		order[0], order[1] = order[1], order[0]
	}
	schedule, err := s.buildSchedule(defaultScheduleWeeks, defaultScheduleStartWeek, 0)
	if err != nil {
		return false, NotificationReceipt{}, err
	}
	s.topologyMutationCheckpoint("draft-order-before-store")
	scheduleCreated, err := s.store.DrawDraftOrder(order, strings.TrimSpace(expectedToken), &schedule)
	if err != nil {
		return false, NotificationReceipt{}, err
	}
	// N4 runs only after the one final order commits. Intermediate shuffle
	// passes never touch persistence or the notification ledger.
	receipt := s.notifyDraftOrderDrawn(order)
	summary := "drew the draft order"
	if strings.TrimSpace(expectedToken) != "" {
		// A non-empty expectedToken means the commissioner confirmed
		// REDRAW ORDER against an already-published order (the route's
		// own "redraw" branch, app/admin/page.server.go); the first draw
		// never has a prior order to confirm against.
		summary = "redrew the draft order"
	}
	if _, err := s.RecordCommissionerEvent(r, "draft.order_randomize", summary, CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: draft.order_randomize: %v", err)
	}
	return scheduleCreated, receipt, nil
}

// AdminSetScoring overrides one scoring rule's point value. It requires
// commissioner access and fails once scoring locks for the season.
func (s *Service) AdminSetScoring(r *http.Request, key, rawValue string) (ScoringRule, error) {
	if err := s.requireCommissioner(r); err != nil {
		return ScoringRule{}, err
	}
	if s.ScoringLocked(s.clock()) {
		return ScoringRule{}, fmt.Errorf("scoring is locked for the season")
	}
	rule, ok := scoringRuleByKey(key)
	if !ok {
		return ScoringRule{}, fmt.Errorf("unknown scoring key %q", key)
	}
	points, err := strconv.ParseFloat(strings.TrimSpace(rawValue), 64)
	if err != nil {
		return ScoringRule{}, fmt.Errorf("enter a number")
	}
	if err := validateScoringPoints(points); err != nil {
		return ScoringRule{}, err
	}
	if err := s.store.SetScoringValue(key, points, s.clock()); err != nil {
		return ScoringRule{}, err
	}
	rule.Points = points
	// The pool cache keys on (source version, label) only; a scoring edit
	// moves neither, so every player's Hist line (season_hist.go, house-
	// scored under the league's live rules) would stay stale until the
	// pool source's version happens to move for an unrelated reason —
	// the same cache-key gap AdminSetRosterShape's own invalidatePoolCache
	// call documents (service.go).
	s.invalidatePoolCache()
	summary := fmt.Sprintf("set the %s scoring rule to %v", key, points)
	if _, err := s.RecordCommissionerEvent(r, "scoring.set", summary, CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: scoring.set: %v", err)
	}
	return rule, nil
}

// AdminResetScoring clears every scoring override, restoring the default
// rules. It requires commissioner access and fails once scoring locks.
// ResetScoringConfirmationPhrase is the exported form of
// resetScoringConfirmation, for the /scoring action handler's own
// pre-check (app/scoring/page.server.go), which sits outside this package
// (J6 gap-audit F33).
func (s *Service) ResetScoringConfirmationPhrase() string {
	return resetScoringConfirmation(s.cfg.Name)
}

func (s *Service) AdminResetScoring(r *http.Request) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	if s.ScoringLocked(s.clock()) {
		return fmt.Errorf("scoring is locked for the season")
	}
	if err := s.store.ResetScoring(s.clock()); err != nil {
		return err
	}
	// Same cache-key gap as AdminSetScoring above.
	s.invalidatePoolCache()
	if _, err := s.RecordCommissionerEvent(r, "scoring.reset", "reset scoring to the defaults", CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: scoring.reset: %v", err)
	}
	return nil
}

// AdminPauseClock stops the running pick clock. Picks stay allowed; only
// the timer and auto-pick stop (see the pick-clock spec, section 4.4).
func (s *Service) AdminPauseClock(r *http.Request) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	state := s.store.Snapshot()
	if state.ClockDeadline.IsZero() || state.ClockPaused {
		return errors.New("the clock is not running")
	}
	if err := s.store.PauseClock(s.clock()); err != nil {
		return err
	}
	s.emitDraftClock(s.store.Snapshot())
	if _, err := s.RecordCommissionerEvent(r, "clock.pause", "paused the pick clock", CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: clock.pause: %v", err)
	}
	return nil
}

// AdminResumeClock restarts the pick clock from its stored remaining time,
// or grants a full duration when nothing was captured. In demo mode this
// doubles as "start the clock" for rehearsals: demo never self-arms (see
// clockTick), so resume is the only way to begin one.
func (s *Service) AdminResumeClock(r *http.Request) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	state := s.store.Snapshot()
	if !state.DraftStarted {
		return errors.New("start the draft before resuming its clock")
	}
	if draftComplete(state) {
		return errors.New("the draft is complete; the clock cannot resume")
	}
	if !state.ClockDeadline.IsZero() && !state.ClockPaused {
		return errors.New("the clock is already running")
	}
	if err := s.store.ResumeClock(s.clock(), s.pickClock(state)); err != nil {
		return err
	}
	s.emitDraftClock(s.store.Snapshot())
	if _, err := s.RecordCommissionerEvent(r, "clock.resume", "resumed the pick clock", CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: clock.resume: %v", err)
	}
	return nil
}

// AdminStartDraft deliberately opens the draft and starts pick one's clock.
// Scheduled time is informational; commissioners may start early or late.
func (s *Service) AdminStartDraft(r *http.Request) (bool, error) {
	if err := s.requireCommissioner(r); err != nil {
		return false, err
	}
	state := s.store.Snapshot()
	if state.DraftStarted {
		return false, nil
	}
	pool := s.pool()
	required := len(s.Teams()) * CurrentDraftRounds()
	if err := draftStartReadiness(pool, s.demoMode, required); err != nil {
		return false, err
	}
	started, err := s.store.StartDraft(s.clock(), s.pickClock(state))
	if err != nil || !started {
		return started, err
	}
	// A fresh draft is never complete; re-arm the completion latch so a
	// later pick that completes it emits draft:state (mirrors
	// AdminResetDraft's identical guard).
	s.draftCompleteEmitted.Store(false)
	now := s.clock()
	snapshot := s.store.Snapshot()
	s.emitDraftState(snapshot, now, true, false)
	s.emitDraftClock(snapshot)
	if _, err := s.RecordCommissionerEvent(r, "draft.start", "started the draft", CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: draft.start: %v", err)
	}
	return started, nil
}

func draftStartReadiness(pool playerPool, demo bool, required int) error {
	// Live, cached, stale, and degraded all carry a real last-success
	// snapshot. Only offline/demo/unavailable pools are not draft-ready.
	if !demo && pool.label != "live" && pool.label != "cached" && pool.label != "stale" && pool.label != "degraded" {
		return fmt.Errorf("The player pool is not ready to draft from yet.")
	}
	// byID deliberately also contains the embedded rehearsal players so old
	// demo picks keep resolving after a live source is attached. Only the
	// source slice proves that the current draft pool is large enough.
	uniqueSourcePlayers := make(map[string]struct{}, len(pool.players))
	for _, player := range pool.players {
		if id := strings.TrimSpace(player.ID); id != "" {
			uniqueSourcePlayers[id] = struct{}{}
		}
	}
	if len(uniqueSourcePlayers) < required {
		return fmt.Errorf("The pool holds %d players. The draft needs %d.", len(uniqueSourcePlayers), required)
	}
	return nil
}

// AdminUndoPick removes the most recent pick and re-arms the clock for
// the reopened slot, using the same duration resolution the manual pick
// flow uses (see MakePick and pickClock). UndoLastPick itself skips the
// re-arm while the clock is paused, so this always passes a computed
// deadline; it is simply unused in that case (see AdminResumeClock for
// the same "state, then one store call" shape).
//
// It returns the removed pick and its resolved player/team (gap-audit
// F25): the caller builds "undid pick 42: In Shedeur Time / Bucky Irving"
// for both the commissioner-event log (the /activity record a manager
// asking "what did the commissioner undo?" reads) and the drawer's own
// confirm-panel consequence sentence, matching the shape
// AdminForceAutopick already returns for the same reason.
func (s *Service) AdminUndoPick(r *http.Request, expectedToken string) (DraftPick, Player, Team, error) {
	if err := s.requireCommissioner(r); err != nil {
		return DraftPick{}, Player{}, Team{}, err
	}
	now := s.clock()
	state := s.store.Snapshot()
	token := strings.TrimSpace(expectedToken)
	if token == "" || token != draftPreviousPickToken(state) {
		return DraftPick{}, Player{}, Team{}, errAdminActionStale
	}
	// draftPreviousPickToken returns "" for zero picks (confirmations.go),
	// which the check above already rejects (token == "" fails it before
	// ever comparing), so this can never fire today. Kept as a defensive
	// assertion, not dead code: a future change to that token function must
	// not turn a stale-token rejection into an index panic on the next line.
	if len(state.Picks) == 0 {
		return DraftPick{}, Player{}, Team{}, errors.New("no picks to undo")
	}
	removed := state.Picks[len(state.Picks)-1]
	if err := s.store.UndoLastPickIfCurrent(now, s.pickClock(state), token); err != nil {
		return DraftPick{}, Player{}, Team{}, err
	}
	snapshot := s.store.Snapshot()
	s.emitDraftUndo(snapshot, removed, now)
	if draftComplete(state) && !draftComplete(snapshot) {
		// The undo reopened the final slot: draft:undo alone only describes
		// the reopened cell, never the started/complete flags, so the room
		// also needs the lifecycle transition. Clearing the latch lets a
		// later pick that re-completes the draft emit draft:state again.
		s.draftCompleteEmitted.Store(false)
		s.emitDraftState(snapshot, now, true, false)
	}
	player := s.pool().byID[removed.PlayerID]
	team := s.teamByID(removed.TeamID)
	summary := fmt.Sprintf("undid pick %d: %s / %s", removed.Number, team.Name, player.Name)
	if _, err := s.RecordCommissionerEvent(r, "draft.undo_pick", summary, CommissionerEventRefs{TeamID: removed.TeamID, PlayerID: removed.PlayerID}); err != nil {
		log.Printf("commissioner event: draft.undo_pick: %v", err)
	}
	return removed, player, team, nil
}

// AdminExtendClock adds secs to the running deadline, clamped to
// [now+MinPickClock, now+MaxPickClock]. It is current-pick mercy only: a
// paused or unarmed clock has no running deadline to extend.
func (s *Service) AdminExtendClock(r *http.Request, secs int, expectedToken string) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	token := strings.TrimSpace(expectedToken)
	if token == "" || token != draftCurrentPickToken(s.store.Snapshot()) {
		return errAdminActionStale
	}
	if err := s.store.ExtendClockIfCurrent(s.clock(), time.Duration(secs)*time.Second, token); err != nil {
		return err
	}
	s.emitDraftClock(s.store.Snapshot())
	summary := fmt.Sprintf("extended the pick clock by %d seconds", secs)
	if _, err := s.RecordCommissionerEvent(r, "clock.extend", summary, CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: clock.extend: %v", err)
	}
	return nil
}

// AdminSetClockSeconds overrides the persisted pick-clock duration,
// clamped to [MinPickClock, MaxPickClock]. It applies starting with the
// next arm; the running deadline stays untouched (one control, one
// effect — ExtendClock and PauseClock cover current-pick mercy).
func (s *Service) AdminSetClockSeconds(r *http.Request, secs int) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	before := s.store.Snapshot()
	if err := s.store.SetClockDuration(secs); err != nil {
		return err
	}
	after := s.store.Snapshot()
	if after.ClockDurationSec == before.ClockDurationSec {
		return nil
	}
	s.emitDraftClock(after)
	summary := fmt.Sprintf("set the pick clock to %d seconds", after.ClockDurationSec)
	if _, err := s.RecordCommissionerEvent(r, "clock.set_duration", summary, CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: clock.set_duration: %v", err)
	}
	return nil
}

// AdminSetAutopick toggles any seat's Autopick flag on the commissioner's
// authority, rather than the manager's own (compare ToggleAutopick).
func (s *Service) AdminSetAutopick(r *http.Request, teamID string, on bool) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	teamID = strings.TrimSpace(teamID)
	before := s.store.Snapshot()
	if err := s.store.SetAutopickIfClaimed(teamID, on); err != nil {
		return err
	}
	after := s.store.Snapshot()
	if after.Autopick[teamID] == before.Autopick[teamID] {
		return nil
	}
	s.emitDraft("draft:seat", s.seatBinds(after, teamID, s.clock()))
	status := "off"
	if after.Autopick[teamID] {
		status = "on"
	}
	summary := fmt.Sprintf("turned autopick %s for %s", status, s.TeamLabel(teamID))
	if _, err := s.RecordCommissionerEvent(r, "clock.set_autopick", summary, CommissionerEventRefs{TeamID: teamID}); err != nil {
		log.Printf("commissioner event: clock.set_autopick: %v", err)
	}
	return nil
}

// AdminSetReady assigns any seat's Ready flag on the commissioner's
// authority, rather than the manager's own (compare ToggleReady, the
// manager's own path). It is a direct assignment, not a toggle: the
// commissioner states the outcome, so setting a seat ready twice stays
// ready rather than flipping back.
func (s *Service) AdminSetReady(r *http.Request, teamID string, on bool) error {
	if err := s.requireCommissioner(r); err != nil {
		return err
	}
	before := s.store.Snapshot()
	if err := s.store.SetReady(teamID, on); err != nil {
		return err
	}
	after := s.store.Snapshot()
	if after.Ready[teamID] == before.Ready[teamID] {
		return nil
	}
	s.emitDraft("draft:seat", s.seatBinds(after, teamID, s.clock()))
	status := "not ready"
	if after.Ready[teamID] {
		status = "ready"
	}
	summary := fmt.Sprintf("set %s to %s", s.TeamLabel(teamID), status)
	if _, err := s.RecordCommissionerEvent(r, "clock.set_ready", summary, CommissionerEventRefs{TeamID: teamID}); err != nil {
		log.Printf("commissioner event: clock.set_ready: %v", err)
	}
	return nil
}

// AdminForceAutopick fires an immediate auto-pick for the on-clock seat,
// with provenance "commissioner". It works while the clock is paused (this
// is the whole point: the commissioner is the human confirming a pick
// should happen right now) and is rejected before the draft is live or
// once every roster slot is filled.
func (s *Service) AdminForceAutopick(r *http.Request, confirmation, expectedToken string) (DraftPick, Player, Team, error) {
	if err := s.requireCommissioner(r); err != nil {
		return DraftPick{}, Player{}, Team{}, err
	}
	if err := requireMutationConfirmation(ForceCurrentPickConfirmation, confirmation); err != nil {
		return DraftPick{}, Player{}, Team{}, err
	}
	token := strings.TrimSpace(expectedToken)
	if token == "" {
		return DraftPick{}, Player{}, Team{}, errAdminActionStale
	}
	now := s.clock()
	if !s.draftIsLive(now) {
		return DraftPick{}, Player{}, Team{}, fmt.Errorf("the draft room is not open yet")
	}
	state := s.store.Snapshot()
	if token != draftCurrentPickToken(state) {
		return DraftPick{}, Player{}, Team{}, errAdminActionStale
	}
	totalPicks := draftTeamCount() * CurrentDraftRounds()
	number := len(state.Picks) + 1
	if number > totalPicks {
		return DraftPick{}, Player{}, Team{}, fmt.Errorf("the draft is complete")
	}
	teamID := teamOnClock(state.DraftOrder, number)
	playerID, ok := s.autopickChoice(state, teamID)
	if !ok {
		return DraftPick{}, Player{}, Team{}, fmt.Errorf("no undrafted player is available to auto-pick")
	}
	var pick DraftPick
	var err error
	pick, err = s.store.AutoPickIfCurrent(teamID, playerID, "commissioner", number, state.ClockDeadline, now, s.pickClock(state), token)
	if err != nil {
		return DraftPick{}, Player{}, Team{}, err
	}
	snapshot := s.store.Snapshot()
	s.emitDraft("draft:pick", s.draftPickPayload(snapshot, pick, now))
	s.maybeEmitDraftComplete(state, snapshot, now)
	// N6: notify the seat's manager that a pick fired on their behalf,
	// skipping a manager who was CONNECTED at pick time (spec section 3,
	// N6). state is the pre-fire snapshot already read above, matching the
	// world the commissioner's action actually saw — the same pattern
	// clockTick's own AutoPick call site uses (draftclock.go). This was
	// the one N6 call site WP-E3 left unwired: notifyAutopickMade itself
	// is provenance-agnostic and already fires for MadeBy=="commissioner"
	// from clockTick's path, but nothing called it from here.
	s.notifyAutopickMade(state, pick, "commissioner", now)
	player := s.pool().byID[playerID]
	team := s.teamByID(teamID)
	summary := fmt.Sprintf("forced an autopick: %s selects %s", team.Name, player.Name)
	if _, err := s.RecordCommissionerEvent(r, "clock.force_autopick", summary, CommissionerEventRefs{TeamID: teamID, PlayerID: playerID}); err != nil {
		log.Printf("commissioner event: clock.force_autopick: %v", err)
	}
	return pick, player, team, nil
}

// AdminGenerateSchedule generates and persists the first regular-season
// schedule from the league's current team list and divisions
// (competition-formats spec section 2.3). weeks is the regular-season
// length; league weeks map 1:1 onto NFL weeks. startWeek <= 0 defaults to
// 1. seed == 0 draws a fresh seed from crypto/rand; a nonzero seed is
// stored as given, matching a commissioner-supplied schedule.seed config
// value. It fails once a schedule already exists — use
// AdminRegenerateSchedule to redraw one.
func (s *Service) AdminGenerateSchedule(r *http.Request, weeks, startWeek int, seed int64) (SeasonSchedule, error) {
	if err := s.requireCommissioner(r); err != nil {
		return SeasonSchedule{}, err
	}
	topologyMutationMu.Lock()
	defer topologyMutationMu.Unlock()
	state := s.store.Snapshot()
	if state.Schedule != nil {
		return SeasonSchedule{}, fmt.Errorf("a schedule already exists; regenerate it instead")
	}
	sched, err := s.buildAndStoreSchedule(weeks, startWeek, seed, "schedule-generate-before-store")
	if err != nil {
		return SeasonSchedule{}, err
	}
	summary := fmt.Sprintf("generated the season schedule (%d weeks)", len(sched.Weeks))
	if _, err := s.RecordCommissionerEvent(r, "schedule.generate", summary, CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: schedule.generate: %v", err)
	}
	return sched, nil
}

// AdminRegenerateSchedule redraws the schedule with a fresh seed. The
// section 2.3 guard requires both: now < seasonStartAt(), and no matchup
// in the current schedule has Final == true — once week 1 kicks off the
// schedule is immutable, mirroring ScoringLocked. weeks <= 0 or startWeek
// <= 0 reuse the existing schedule's values.
func (s *Service) AdminRegenerateSchedule(r *http.Request, weeks, startWeek int) (SeasonSchedule, error) {
	if err := s.requireCommissioner(r); err != nil {
		return SeasonSchedule{}, err
	}
	topologyMutationMu.Lock()
	defer topologyMutationMu.Unlock()
	if !s.clock().Before(seasonStartAt()) {
		return SeasonSchedule{}, fmt.Errorf("the schedule is locked once the season starts")
	}
	state := s.store.Snapshot()
	if state.Schedule == nil {
		return SeasonSchedule{}, fmt.Errorf("no schedule exists yet; generate one first")
	}
	if scheduleHasFinalMatchup(*state.Schedule) {
		return SeasonSchedule{}, fmt.Errorf("the schedule is locked once a matchup has been scored")
	}
	if weeks <= 0 {
		weeks = len(state.Schedule.Weeks)
	}
	if startWeek <= 0 {
		startWeek = state.Schedule.StartWeek
	}
	seed, err := randomScheduleSeed()
	if err != nil {
		return SeasonSchedule{}, err
	}
	sched, err := s.buildAndStoreSchedule(weeks, startWeek, seed, "schedule-regenerate-before-store")
	if err != nil {
		return SeasonSchedule{}, err
	}
	if _, err := s.RecordCommissionerEvent(r, "schedule.regenerate", "regenerated the season schedule", CommissionerEventRefs{}); err != nil {
		log.Printf("commissioner event: schedule.regenerate: %v", err)
	}
	return sched, nil
}

// buildAndStoreSchedule runs the pure GenerateSchedule against the
// league's current team list and divisions, stamps GeneratedAt from the
// service clock (GenerateSchedule itself never touches the clock), and
// persists the result.
func (s *Service) buildAndStoreSchedule(weeks, startWeek int, seed int64, checkpoint string) (SeasonSchedule, error) {
	sched, err := s.buildSchedule(weeks, startWeek, seed)
	if err != nil {
		return SeasonSchedule{}, err
	}
	s.topologyMutationCheckpoint(checkpoint)
	if err := s.store.SetSchedule(sched); err != nil {
		return SeasonSchedule{}, err
	}
	return sched, nil
}

// buildSchedule creates a regular-season plan without mutating the store.
// Keeping generation pure lets the draft-order publication commit the order
// and first schedule together before any email is queued.
func (s *Service) buildSchedule(weeks, startWeek int, seed int64) (SeasonSchedule, error) {
	if startWeek <= 0 {
		startWeek = 1
	}
	if seed == 0 {
		drawn, err := randomScheduleSeed()
		if err != nil {
			return SeasonSchedule{}, err
		}
		seed = drawn
	}
	sched, err := GenerateSchedule(ScheduleParams{
		// cfg.Season is the one source of league-season truth (commissioner
		// HQ and the schedule panel label already read it); seasonStartAt()
		// is only a kickoff-timing sentinel and its year can disagree with
		// the configured season (gap-audit item 10).
		Season:    s.cfg.Season,
		TeamIDs:   teamIDList(s.Teams()),
		Divisions: teamDivisionMap(s.Teams()),
		StartWeek: startWeek,
		Weeks:     weeks,
		Seed:      seed,
	})
	if err != nil {
		return SeasonSchedule{}, err
	}
	sched.GeneratedAt = s.clock().UTC()
	return sched, nil
}

// scheduleHasFinalMatchup reports whether any matchup in sch has scored
// (Final == true) — the section 2.3 regeneration guard's second half.
func scheduleHasFinalMatchup(sch SeasonSchedule) bool {
	for _, wk := range sch.Weeks {
		for _, m := range wk.Matchups {
			if m.Final {
				return true
			}
		}
	}
	return false
}

// teamIDList and teamDivisionMap adapt the league's team list to
// GenerateSchedule's ScheduleParams shape. A team with an empty Division
// is omitted from the map, matching "empty = none" (section 2.2).
func teamIDList(teams []Team) []string {
	ids := make([]string, len(teams))
	for i, team := range teams {
		ids[i] = team.ID
	}
	return ids
}

func teamDivisionMap(teams []Team) map[string]string {
	out := make(map[string]string, len(teams))
	for _, team := range teams {
		if team.Division != "" {
			out[team.ID] = team.Division
		}
	}
	return out
}

// randomScheduleSeed draws a non-negative int64 seed from crypto/rand
// (section 2.3: "the seed comes from schedule.seed config when set, else
// from crypto/rand, and is stored").
func randomScheduleSeed() (int64, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return 0, err
	}
	return int64(binary.BigEndian.Uint64(buf[:]) &^ (1 << 63)), nil
}
