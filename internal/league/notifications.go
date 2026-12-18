// Notification catalog, key builders, preference precedence, and the
// N1-N7 and N8 template builders (design spec "Notification Email System",
// sections 3, 6.4, 7.1). The catalog registers all 19 entries (N1-N19,
// roster-ops spec section 9's N14-N18 additions plus the instance B IR spec's
// N19) so the default matrix stays total (spec section 9, test 18;
// roster-ops spec section 12 test 25). N9-N13 are evaluated by this file's
// notifier ticker; N14 lives in waivers.go, N15-N17 in trades.go, N18 below,
// and N19 fires from the roster-ops ticker (rosterops.go's evalHealedIR).
package league

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"gridiron-2000/internal/emailkit"
	"gridiron-2000/internal/loopguard"
	"gridiron-2000/internal/notify"
)

// Notification preference categories (spec section 3, extended by
// roster-ops spec section 9). Every notification type belongs to exactly
// one of these ten; /settings (WP-E5) groups toggles by category, not by
// individual type. transactions and lineups are the roster-ops spec
// section 9 additions: N14 (waivers.go) and N15-N17 (trades.go) carry
// transactions; N18 (below) carries lineups.
const (
	categoryOnboarding     = "onboarding"
	categoryDraftReminders = "draft_reminders"
	categoryDraftLive      = "draft_live"
	categoryDraftRecap     = "draft_recap"
	categoryPickem         = "pickem"
	categoryWeeklyRecap    = "weekly_recap"
	categoryLeagueNews     = "league_news"
	categoryBroadcast      = "broadcast"
	categoryTransactions   = "transactions"
	categoryLineups        = "lineups"
)

// notificationCategories lists the ten-category set the catalog matrix
// test pins every entry's Category against (spec section 3, section 9 test
// 18, extended from eight to ten by roster-ops spec section 9).
var notificationCategories = []string{
	categoryOnboarding, categoryDraftReminders, categoryDraftLive, categoryDraftRecap,
	categoryPickem, categoryWeeklyRecap, categoryLeagueNews, categoryBroadcast,
	categoryTransactions, categoryLineups,
}

// notificationPreferenceCategories is the allowlist for manager-owned
// settings writes. Every category with a live catalog evaluator belongs here;
// keeping this list beside the catalog prevents a settings page or forged
// POST from creating a preference the delivery path cannot honor.
var notificationPreferenceCategories = []string{
	categoryOnboarding, categoryDraftReminders, categoryDraftLive, categoryDraftRecap,
	categoryPickem, categoryWeeklyRecap, categoryLeagueNews, categoryBroadcast,
	categoryTransactions, categoryLineups,
}

func notificationPreferenceCategoryAllowed(category string) bool {
	for _, candidate := range notificationPreferenceCategories {
		if category == candidate {
			return true
		}
	}
	return false
}

// Urgency levels (spec section 3). Only urgencyLow entries (N9, N12, N13)
// observe quiet hours; that gate lands with those entries' evaluation
// logic in WP-E4/E5.
const (
	urgencyLow    = "low"
	urgencyNormal = "normal"
	urgencyHigh   = "high"
)

// categoryLabel renders each category's human-readable name for the
// shell's PrefLine ("{label} alerts: on.", spec section 4.2, section 5's
// worked example: "Draft-room alerts: on.").
var categoryLabel = map[string]string{
	categoryOnboarding:     "Onboarding",
	categoryDraftReminders: "Draft-reminder",
	categoryDraftLive:      "Draft-room",
	categoryDraftRecap:     "Draft-recap",
	categoryPickem:         "Pick'em",
	categoryWeeklyRecap:    "Weekly-recap",
	categoryLeagueNews:     "League-news",
	categoryBroadcast:      "Broadcast",
	categoryTransactions:   "Transaction",
	categoryLineups:        "Lineup",
}

// leagueWordmark, leagueShortCode, and leagueTagline read the live config
// (productization spec section 3.4): league.name, league.short_code,
// league.tagline, uppercased where the shell's mono badges expect it.
// leagueFooterLine reads copy.footer_line. Service.leagueURL (service.go)
// reads league.url with the LEAGUE_URL env override.
func (s *Service) leagueWordmark() string  { return s.cfg.Name }
func (s *Service) leagueShortCode() string { return strings.ToUpper(s.cfg.ShortCode) }
func (s *Service) leagueTagline() string   { return strings.ToUpper(s.cfg.Tagline) }
func (s *Service) leagueFooterLine() string {
	return s.cfg.Copy.FooterLine
}

// keyContext carries every value a catalog entry's key builder might need.
// Each entry's Key func reads only the fields its own key shape uses (spec
// section 3, per entry).
type keyContext struct {
	TeamID       string
	Epoch        int64
	LeadHours    int
	DraftAt      time.Time
	OrderHash8   string
	Season       string
	Week         int
	ScoringHash8 string
	BroadcastID  string
	// ClaimID backs N14's key (roster-ops spec section 9): a resolved
	// WaiverClaim's ID, already unique per claim, so the key is naturally
	// idempotent across restarts with no epoch or hash needed.
	ClaimID string
	// OfferID backs N15/N16/N17's keys (roster-ops spec section 9): a
	// TradeOffer's ID, already unique per offer, the same
	// naturally-idempotent shape ClaimID uses for N14.
	OfferID string
	// PlayerID backs N19's key (roster-ops instance B spec): the healed IR
	// occupant's player ID, so two IR occupants on the same team in the
	// same week never collide on one idempotency key.
	PlayerID string
}

// catalogEntry is one row of the notification catalog (spec section 3):
// its identity, audience category, urgency, default enablement, whether it
// carries a time/derived freshness window, and a key builder that embeds
// the recipient email into its idempotency key shape.
type catalogEntry struct {
	ID         string
	TypeKey    string
	Category   string
	Urgency    string
	Default    bool
	TimeDriven bool
	// Freshness is the representative window length for a TimeDriven entry
	// (spec section 3's per-entry freshness rule). Zero when TimeDriven is
	// false.
	Freshness time.Duration
	// Key builds this entry's idempotency key for one recipient email and
	// a context. Every implementation embeds email in the result.
	Key func(email string, ctx keyContext) string
}

// catalogEntries is the full 19-entry registry (spec section 3's summary
// matrix, extended by roster-ops spec section 9's N14-N18, the pick'em
// HQ task's N8, and the instance B IR spec's N19). N9-N13 carry their complete
// catalog metadata, key builders, evaluators, and templates here; the
// remaining roster-operation entries keep their existing event hooks.
var catalogEntries = buildCatalog()

func buildCatalog() []catalogEntry {
	return []catalogEntry{
		{
			ID: "N1", TypeKey: "seat-claimed", Category: categoryOnboarding, Urgency: urgencyNormal, Default: true,
			Key: func(email string, ctx keyContext) string { return keySeatClaimed(ctx.TeamID, email) },
		},
		{
			ID: "N2", TypeKey: "draft-reminder", Category: categoryDraftReminders, Urgency: urgencyNormal, Default: true,
			TimeDriven: true, Freshness: 12 * time.Hour,
			Key: func(email string, ctx keyContext) string { return keyDraftReminder(24, ctx.DraftAt, email) },
		},
		{
			ID: "N3", TypeKey: "draft-reminder", Category: categoryDraftReminders, Urgency: urgencyHigh, Default: true,
			TimeDriven: true, Freshness: 30 * time.Minute,
			Key: func(email string, ctx keyContext) string { return keyDraftReminder(1, ctx.DraftAt, email) },
		},
		{
			ID: "N4", TypeKey: "draft-order-drawn", Category: categoryDraftReminders, Urgency: urgencyNormal, Default: true,
			Key: func(email string, ctx keyContext) string { return keyDraftOrderDrawn(ctx.OrderHash8, email) },
		},
		{
			ID: "N5", TypeKey: "on-the-clock", Category: categoryDraftLive, Urgency: urgencyHigh, Default: true,
			Key: func(email string, ctx keyContext) string { return keyOnTheClock(ctx.TeamID, ctx.Epoch, email) },
		},
		{
			ID: "N6", TypeKey: "autopick-made", Category: categoryDraftLive, Urgency: urgencyHigh, Default: true,
			Key: func(email string, ctx keyContext) string { return keyAutopickMade(ctx.TeamID, ctx.Epoch, email) },
		},
		{
			ID: "N7", TypeKey: "draft-complete", Category: categoryDraftRecap, Urgency: urgencyNormal, Default: true,
			TimeDriven: true, Freshness: 48 * time.Hour,
			Key: func(email string, ctx keyContext) string { return keyDraftComplete(ctx.OrderHash8, email) },
		},
		{
			ID: "N8", TypeKey: "pickem-reminder", Category: categoryPickem, Urgency: urgencyNormal, Default: true,
			TimeDriven: true, Freshness: 24 * time.Hour,
			Key: func(email string, ctx keyContext) string { return keyPickemRemind(ctx.Season, ctx.Week, email) },
		},
		{
			ID: "N9", TypeKey: "pickem-results", Category: categoryPickem, Urgency: urgencyLow, Default: true,
			TimeDriven: true, Freshness: 7 * 24 * time.Hour,
			Key: func(email string, ctx keyContext) string { return keyPickemResults(ctx.Season, ctx.Week, email) },
		},
		{
			ID: "N10", TypeKey: "scoring-change", Category: categoryLeagueNews, Urgency: urgencyNormal, Default: true,
			TimeDriven: true, Freshness: 15 * time.Minute,
			Key: func(email string, ctx keyContext) string { return keyScoringChange(ctx.ScoringHash8, email) },
		},
		{
			ID: "N11", TypeKey: "commissioner-broadcast", Category: categoryBroadcast, Urgency: urgencyNormal, Default: true,
			Key: func(email string, ctx keyContext) string { return keyBroadcast(ctx.BroadcastID, email) },
		},
		{
			ID: "N12", TypeKey: "season-kickoff", Category: categoryLeagueNews, Urgency: urgencyLow, Default: true,
			TimeDriven: true, Freshness: 48 * time.Hour,
			Key: func(email string, ctx keyContext) string { return keyKickoff(ctx.Season, email) },
		},
		{
			ID: "N13", TypeKey: "matchup-recap", Category: categoryWeeklyRecap, Urgency: urgencyLow, Default: true,
			TimeDriven: true, Freshness: 7 * 24 * time.Hour,
			Key: func(email string, ctx keyContext) string { return keyMatchupRecap(ctx.Season, ctx.Week, email) },
		},
		{
			ID: "N14", TypeKey: "waiver-result", Category: categoryTransactions, Urgency: urgencyNormal, Default: true,
			Key: func(email string, ctx keyContext) string { return keyWaiverResult(ctx.ClaimID, email) },
		},
		{
			ID: "N15", TypeKey: "trade-offer", Category: categoryTransactions, Urgency: urgencyHigh, Default: true,
			Key: func(email string, ctx keyContext) string { return keyTradeOffer(ctx.OfferID, email) },
		},
		{
			ID: "N16", TypeKey: "trade-executed", Category: categoryTransactions, Urgency: urgencyNormal, Default: true,
			Key: func(email string, ctx keyContext) string { return keyTradeExecuted(ctx.OfferID, email) },
		},
		{
			ID: "N17", TypeKey: "trade-vetoed", Category: categoryTransactions, Urgency: urgencyNormal, Default: true,
			Key: func(email string, ctx keyContext) string { return keyTradeVetoed(ctx.OfferID, email) },
		},
		{
			ID: "N18", TypeKey: "lineup-warning", Category: categoryLineups, Urgency: urgencyHigh, Default: true,
			TimeDriven: true, Freshness: 24 * time.Hour,
			Key: func(email string, ctx keyContext) string { return keyLineupWarning(ctx.Season, ctx.Week, email) },
		},
		{
			ID: "N19", TypeKey: "healed-ir-warning", Category: categoryLineups, Urgency: urgencyHigh, Default: true,
			TimeDriven: true, Freshness: 24 * time.Hour,
			Key: func(email string, ctx keyContext) string {
				return keyHealedIRWarning(ctx.Season, ctx.Week, ctx.PlayerID, email)
			},
		},
	}
}

// Key builders (spec section 3, per-entry "Key" formula). Each embeds the
// lower-cased recipient email, matching Store.SentLog's key convention
// (spec section 6.2).
func keySeatClaimed(teamID, email string) string {
	return fmt.Sprintf("seat:%s:%s", teamID, normalizeEmail(email))
}

func keyDraftReminder(leadHours int, draftAt time.Time, email string) string {
	return fmt.Sprintf("draftrem:%d:%s:%s", leadHours, draftAt.UTC().Format(time.RFC3339), normalizeEmail(email))
}

func keyDraftOrderDrawn(orderHash8, email string) string {
	return fmt.Sprintf("order:%s:%s", orderHash8, normalizeEmail(email))
}

func keyOnTheClock(teamID string, epoch int64, email string) string {
	return fmt.Sprintf("onclock:%s:%d:%s", teamID, epoch, normalizeEmail(email))
}

func keyAutopickMade(teamID string, epoch int64, email string) string {
	return fmt.Sprintf("autopick:%s:%d:%s", teamID, epoch, normalizeEmail(email))
}

func keyDraftComplete(orderHash8, email string) string {
	return fmt.Sprintf("draftdone:%s:%s", orderHash8, normalizeEmail(email))
}

// keyPickemRemind, keyPickemResults, keyScoringChange, keyBroadcast,
// keyKickoff, and keyMatchupRecap back N8-N13's catalog entries. The shapes
// are stable event identities shared by every evaluator and restart.
func keyPickemRemind(season string, week int, email string) string {
	return fmt.Sprintf("pickem-remind:%s-w%d:%s", season, week, normalizeEmail(email))
}

func keyPickemRemindStage(season string, week int, stage, email string) string {
	return fmt.Sprintf("pickem-remind:%s-w%d:%s:%s", season, week, stage, normalizeEmail(email))
}

func keyPickemResults(season string, week int, email string) string {
	return fmt.Sprintf("pickem-results:%s-w%d:%s", season, week, normalizeEmail(email))
}

func keyScoringChange(scoringHash8, email string) string {
	return fmt.Sprintf("scoring:%s:%s", scoringHash8, normalizeEmail(email))
}

func keyBroadcast(id, email string) string {
	return fmt.Sprintf("broadcast:%s:%s", id, normalizeEmail(email))
}

func keyKickoff(season, email string) string {
	return fmt.Sprintf("kickoff:%s:%s", season, normalizeEmail(email))
}

func keyMatchupRecap(season string, week int, email string) string {
	return fmt.Sprintf("recap:%s-w%d:%s", season, week, normalizeEmail(email))
}

// keyWaiverResult backs N14's catalog entry (roster-ops spec section 9):
// one key per resolved claim per recipient — claim IDs are unique, so the
// key is naturally idempotent across restarts.
func keyWaiverResult(claimID, email string) string {
	return fmt.Sprintf("waiver:%s:%s", claimID, normalizeEmail(email))
}

// keyLineupWarning backs N18's catalog entry: one warning per team per
// week — fixed lineups do not re-key, which is correct (roster-ops spec
// section 9, N18's Key formula, verbatim).
func keyLineupWarning(season string, week int, email string) string {
	return fmt.Sprintf("lineupwarn:%s-w%d:%s", season, week, normalizeEmail(email))
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// orderHash8 hashes the joined draft order and returns its first 8 bytes
// as 16 hex characters (spec section 3, N4/N7: "the first 8 hex bytes of
// SHA-256"). A redraw with a different order produces a new hash; drawing
// the same order twice deduplicates, which is correct.
func orderHash8(order []string) string {
	sum := sha256.Sum256([]byte(strings.Join(order, ",")))
	return hex.EncodeToString(sum[:8])
}

// categoryCatalogDefault reports the catalog default for category: every
// entry's Default is true in v1 (spec section 3), so this returns the
// first registered entry's Default for that category (they all agree
// today); an unknown category fails open, matching "every default is on."
func categoryCatalogDefault(category string) bool {
	for _, entry := range catalogEntries {
		if entry.Category == category {
			return entry.Default
		}
	}
	return true
}

// notifyEnabled resolves whether email should receive a category email,
// first hit wins (spec section 7.1):
//  1. the member's own preference (state.NotifyPrefs);
//  2. the league.json default — TODO(WP-E5, productization WP1): read
//     notifications.categories[category] from config.go, which does not
//     exist yet; this step is a no-op pass-through until it lands;
//  3. the catalog default (all on in v1).
//
// Every builder in this file calls notifyEnabled; nothing else reads
// state.NotifyPrefs (spec section 7.1).
func (s *Service) notifyEnabled(state PersistedState, email, category string) bool {
	email = normalizeEmail(email)
	if prefs, ok := state.NotifyPrefs[email]; ok {
		if enabled, ok := prefs[category]; ok {
			return enabled
		}
	}
	return categoryCatalogDefault(category)
}

// renderedNotification is one fully composed email, ready for the ledger
// and the queue.
type renderedNotification struct {
	Key       string
	Category  string
	To        string
	Subject   string
	Text      string
	HTML      string
	ExpiresAt time.Time
}

// recordAndSend checks preferences, dispatches push independently, and
// atomically records each email and its deduplication key in the outbox.
func (s *Service) recordAndSend(state PersistedState, email, category, key string, now time.Time, build func() renderedNotification) NotificationReceipt {
	receipt := NotificationReceipt{Requested: 1}
	queue, enabled := s.notificationTransport()
	_, _, pushEnabled := s.pushConfigured()
	hasPush := pushEnabled && len(state.PushSubscriptions[normalizeEmail(email)]) > 0
	if queue == nil && !hasPush {
		receipt.TransportNotWired = true
		return receipt
	}
	if !enabled && !hasPush {
		receipt.TransportDisabled = true
		return receipt
	}
	if !s.notifyEnabled(state, email, category) {
		receipt.PreferenceSuppressed = 1
		return receipt
	}
	var rendered renderedNotification
	built := false
	render := func() renderedNotification {
		if !built {
			rendered = build()
			built = true
		}
		return rendered
	}
	if hasPush {
		pushFirst, err := s.store.FirstSend(key+":push", now)
		if err != nil {
			log.Printf("notify: push ledger write failed: key=%s err=%v", key, err)
			receipt.LedgerFailures++
		} else if pushFirst {
			s.pushNotify(email, render(), pushURLForNotification(category, key))
			receipt.Pushed = 1
		}
	}
	if queue == nil || !enabled {
		return receipt
	}
	mail := render()
	message := notify.Message{Key: key, Category: category, To: mail.To, Subject: mail.Subject, Text: mail.Text, HTML: mail.HTML, Durable: true,
		Urgent: category == categoryDraftLive || category == categoryLineups || strings.HasPrefix(key, "tradeoffer:")}
	expires := mail.ExpiresAt
	if expires.IsZero() {
		expires = s.notificationExpiry(category, key, state, now)
	}
	// The provider's idempotency window is finite. Stop before it expires so
	// an ambiguous response cannot become a duplicate after a long outage.
	if cap := now.Add(23 * time.Hour); expires.After(cap) {
		expires = cap
	}
	sent, err := s.store.recordNotification(message, now, expires)
	if err != nil {
		log.Printf("notify: ledger write failed: key=%s err=%v", key, err)
		receipt.LedgerFailures++
		return receipt
	}
	if !sent {
		receipt.AlreadyRecorded = 1
		return receipt
	}
	// A full worker buffer only defers the persisted message; the outbox
	// replay loop will enqueue it when capacity returns.
	queue.Enqueue(message)
	receipt.Queued = 1
	return receipt
}

// recordOnly commits key to the ledger without building or enqueuing
// anything: the "skipped and recorded" branch of a freshness window that
// has already closed. A stale reminder is worse than none (spec section 3,
// N2/N3/N7).
func (s *Service) recordOnly(key string, now time.Time) {
	if _, err := s.store.FirstSend(key, now); err != nil {
		log.Printf("notify: ledger write failed: key=%s err=%v", key, err)
	}
}

// shellFor builds the shared shell fields for a member email (spec section
// 4.2, 5).
func (s *Service) shellFor(category, signal string) emailkit.Shell {
	label := categoryLabel[category]
	if label == "" {
		label = "League"
	}
	return emailkit.Shell{
		Wordmark:   s.leagueWordmark(),
		ShortCode:  s.leagueShortCode(),
		Tagline:    s.leagueTagline(),
		Signal:     signal,
		Signoff:    "— The Commissioner",
		FooterJoke: s.leagueWordmark() + " · " + s.leagueFooterLine(),
		PrefLine:   fmt.Sprintf("You hold a seat in %s. %s alerts: on.", s.leagueWordmark(), label),
		PrefURL:    s.leaguePathURL("settings"),
	}
}

// shellForInvitee builds the shell for the N2 unclaimed-invitee variant
// (spec section 7.1): no seat, no prefs, a claim link instead of settings.
func (s *Service) shellForInvitee(signal string) emailkit.Shell {
	return emailkit.Shell{
		Wordmark:   s.leagueWordmark(),
		ShortCode:  s.leagueShortCode(),
		Tagline:    s.leagueTagline(),
		Signal:     signal,
		Signoff:    "— The Commissioner",
		FooterJoke: s.leagueWordmark() + " · " + s.leagueFooterLine(),
		PrefLine:   fmt.Sprintf("You were invited to %s. Claim your seat to manage alerts.", s.leagueWordmark()),
		PrefURL:    s.leagueURL(),
	}
}

// pickLabel formats a pick number as "{round}.{slot}" (for example
// "3.07"), the pick-tape convention used throughout the draft room. n is
// the league's team count.
func pickLabel(number, n int) string {
	round := ((number - 1) / n) + 1
	pos := ((number - 1) % n) + 1
	return fmt.Sprintf("%d.%02d", round, pos)
}

// formatMMSS renders a duration as "m:ss" (spec section 5's worked
// example: "0:20", "1:30"). Negative durations floor at zero.
func formatMMSS(d time.Duration) string {
	total := int(d.Seconds())
	if total < 0 {
		total = 0
	}
	return fmt.Sprintf("%d:%02d", total/60, total%60)
}

func indexOfTeam(order []string, teamID string) int {
	for i, id := range order {
		if id == teamID {
			return i
		}
	}
	return -1
}

// ---------------------------------------------------------------------
// N1 — seat-claimed
// ---------------------------------------------------------------------

// notifySeatClaimed fires N1 for a brand-new member. Called from
// assignMember only when Store.AssignMember reports created == true (spec
// section 3, N1).
func (s *Service) notifySeatClaimed(member Member) {
	if !s.notifyReady() {
		return
	}
	state := s.store.Snapshot()
	now := s.clock()
	key := keySeatClaimed(member.TeamID, member.Email)
	s.recordAndSend(state, member.Email, categoryOnboarding, key, now, func() renderedNotification {
		return s.buildSeatClaimed(state, member)
	})
}

func (s *Service) buildSeatClaimed(state PersistedState, member Member) renderedNotification {
	team := s.teamView(state, member.TeamID)
	draft := s.draftSummary(s.clock())
	date, _ := draft["date"].(string)
	dtime, _ := draft["time"].(string)

	subject := fmt.Sprintf("Seat claimed: %s is yours — %s", team.Name, s.leagueWordmark())
	shell := s.shellFor(categoryOnboarding, "SEAT CLAIMED // "+team.Abbreviation)
	blocks := []emailkit.Block{
		emailkit.Headline{
			Title: "WELCOME TO THE ROOM.",
			Lede: fmt.Sprintf("%s is yours, in the %s division. The startup draft is %s at %s.",
				team.Name, strings.ToUpper(team.Division), date, dtime),
		},
		emailkit.PickList{
			Title: "NEXT STEPS",
			Items: []string{
				"Build your Big Board before the clock starts.",
				"Your board drives your autopick when you can't be there.",
				"Read the Rules page for the full scoring system.",
				"Bookmark the draft room — that's where it all happens.",
			},
		},
		emailkit.CTA{Label: "BUILD YOUR BOARD →", URL: s.leaguePathURL("board")},
	}
	text, html := emailkit.Render(shell, blocks)
	return renderedNotification{
		Key: keySeatClaimed(member.TeamID, member.Email), Category: categoryOnboarding,
		To: member.Email, Subject: subject, Text: text, HTML: html,
	}
}

// ---------------------------------------------------------------------
// N2 / N3 — draft reminders
// ---------------------------------------------------------------------

// reminderLead describes one draft-reminder catalog entry's lead (N2's 24h
// default, N3's 1h default). league.json's
// notifications.draft_reminder_lead_hours makes this a configurable list
// in WP-E5; until config.go lands, these two defaults are the whole set
// (spec section 3, section 8).
type reminderLead struct {
	hours           int
	includeInvitees bool
}

var reminderLeads = []reminderLead{
	{hours: 24, includeInvitees: true},
	{hours: 1, includeInvitees: false},
}

// draftReminderWindow returns one lead's freshness window (spec section 3,
// N2/N3): [draftAt-lead, min(draftAt, draftAt-lead+lead/2)].
func draftReminderWindow(draftAt time.Time, hours int) (start, end time.Time) {
	lead := time.Duration(hours) * time.Hour
	start = draftAt.Add(-lead)
	end = start.Add(lead / 2)
	if end.After(draftAt) {
		end = draftAt
	}
	return start, end
}

// evalDraftReminders evaluates N2 and N3 on every notifier tick (spec
// section 6.4): a recipient before their window does nothing (re-checked
// next tick); inside the window, build and send; a window that already
// closed is recorded without a send — a stale reminder is worse than none.
func (s *Service) evalDraftReminders(state PersistedState, now time.Time) {
	if state.DraftStarted {
		return
	}
	draftAt := s.EffectiveDraftAt(state)
	for _, lead := range reminderLeads {
		start, end := draftReminderWindow(draftAt, lead.hours)
		if now.Before(start) {
			continue
		}
		due := !now.After(end)

		for email, member := range state.Members {
			key := keyDraftReminder(lead.hours, draftAt, email)
			if due {
				s.recordAndSend(state, email, categoryDraftReminders, key, now, func() renderedNotification {
					return s.buildDraftReminder(state, member, lead)
				})
			} else {
				s.recordOnly(key, now)
			}
		}

		if !lead.includeInvitees {
			continue
		}
		for _, email := range state.Invites {
			if _, claimed := state.Members[normalizeEmail(email)]; claimed {
				continue
			}
			key := keyDraftReminder(lead.hours, draftAt, email)
			if due {
				s.recordAndSend(state, email, categoryDraftReminders, key, now, func() renderedNotification {
					return s.buildDraftReminderInvitee(state, email, lead)
				})
			} else {
				s.recordOnly(key, now)
			}
		}
	}
}

// draftReminderSubject and its T-code/lead label share the two leads'
// formula split (spec section 3): the 24h subject and lede differ in
// wording from the 1h one beyond the number.
func draftReminderSubject(hours int, shortDate, draftTime string) (subject, tCode, leadLabel string) {
	if hours == 24 {
		return fmt.Sprintf("T-MINUS 24 HOURS — draft %s · %s", shortDate, draftTime), "T-24H", "24 hours"
	}
	return fmt.Sprintf("T-MINUS 1 HOUR — scheduled for %s; commissioner start required", draftTime), "T-1H", "1 hour"
}

func (s *Service) buildDraftReminder(state PersistedState, member Member, lead reminderLead) renderedNotification {
	now := s.clock()
	draft := s.draftSummaryForState(now, state)
	shortDate, _ := draft["date"].(string)
	draftTime, _ := draft["time"].(string)
	format, _ := draft["format"].(string)
	duration := s.pickClock(state)
	draftAt := s.EffectiveDraftAt(state)

	subject, tCode, leadLabel := draftReminderSubject(lead.hours, shortDate, draftTime)
	shell := s.shellFor(categoryDraftReminders, "DRAFT EVENT // "+tCode)
	blocks := []emailkit.Block{
		emailkit.Headline{
			Title: "THE CLOCK IS COMING.",
			Lede: fmt.Sprintf("%s. %d-second picks. Scheduled in %s; the commissioner starts the room — get your board ready.",
				format, int(duration.Seconds()), leadLabel),
		},
		emailkit.Panel{Rows: []emailkit.PanelRow{
			{Label: "DRAFT", Value: shortDate + " · " + draftTime},
			{Label: "ORDER", Value: s.draftOrderSummary(state)},
			{Label: "YOUR SLOT", Value: s.yourSlotSummary(state, member.TeamID)},
		}},
		emailkit.CTA{Label: "ENTER THE DRAFT ROOM →", URL: s.leaguePathURL("draft")},
	}
	text, html := emailkit.Render(shell, blocks)
	return renderedNotification{
		Key: keyDraftReminder(lead.hours, draftAt, member.Email), Category: categoryDraftReminders,
		To: member.Email, Subject: subject, Text: text, HTML: html,
	}
}

func (s *Service) buildDraftReminderInvitee(state PersistedState, email string, lead reminderLead) renderedNotification {
	draft := s.draftSummaryForState(s.clock(), state)
	shortDate, _ := draft["date"].(string)
	draftTime, _ := draft["time"].(string)
	format, _ := draft["format"].(string)
	duration := s.pickClock(state)
	draftAt := s.EffectiveDraftAt(state)

	subject, tCode, leadLabel := draftReminderSubject(lead.hours, shortDate, draftTime)
	shell := s.shellForInvitee("DRAFT EVENT // " + tCode)
	blocks := []emailkit.Block{
		emailkit.Headline{
			Title: "THE CLOCK IS COMING.",
			Lede: fmt.Sprintf("%s. %d-second picks. Scheduled in %s; the commissioner starts the room. Claim your seat before it fills.",
				format, int(duration.Seconds()), leadLabel),
		},
		emailkit.Panel{Rows: []emailkit.PanelRow{
			{Label: "DRAFT", Value: shortDate + " · " + draftTime},
			{Label: "ORDER", Value: s.draftOrderSummary(state)},
		}},
		emailkit.CTA{Label: "CLAIM YOUR SEAT →", URL: s.leaguePathURL("join")},
	}
	text, html := emailkit.Render(shell, blocks)
	return renderedNotification{
		Key: keyDraftReminder(lead.hours, draftAt, email), Category: categoryDraftReminders,
		To: email, Subject: subject, Text: text, HTML: html,
	}
}

// draftOrderSummary renders the drawn order as "1. OR3 2. AQ4 ..." (spec
// section 3, N2/N3), or the not-drawn-yet placeholder.
func (s *Service) draftOrderSummary(state PersistedState) string {
	if len(state.DraftOrder) == 0 {
		return "Not drawn yet — watch for the draw announcement"
	}
	parts := make([]string, 0, len(state.DraftOrder))
	for i, teamID := range state.DraftOrder {
		parts = append(parts, fmt.Sprintf("%d. %s", i+1, s.teamAbbreviation(teamID)))
	}
	return strings.Join(parts, "  ")
}

// yourSlotSummary reports the recipient's round-1 and round-2 pick
// positions once the order is drawn (spec section 3, N2/N3).
func (s *Service) yourSlotSummary(state PersistedState, teamID string) string {
	if len(state.DraftOrder) == 0 {
		return "Not assigned yet — the draw sets every slot at once"
	}
	index := indexOfTeam(state.DraftOrder, teamID)
	if index < 0 {
		return "Not assigned yet — the draw sets every slot at once"
	}
	slot := index + 1
	n := len(state.DraftOrder)
	round2Slot := n + 1 - slot
	round2Overall := n + round2Slot
	return fmt.Sprintf("Round 1: pick %d (overall %d) · Round 2: pick %d (overall %d)",
		slot, slot, round2Slot, round2Overall)
}

// ---------------------------------------------------------------------
// N4 — draft-order-drawn
// ---------------------------------------------------------------------

// notifyDraftOrderDrawn fires N4 for every seated member once a new draft
// order is drawn. Called from AdminRandomizeDraftOrder after the final order
// and first regular-season schedule are durably published (spec section 3,
// N4).
func (s *Service) notifyDraftOrderDrawn(order []string) NotificationReceipt {
	receipt := s.notificationTransportReceipt()
	state := s.store.Snapshot()
	now := s.clock()
	hash := orderHash8(order)
	for email, member := range state.Members {
		key := keyDraftOrderDrawn(hash, email)
		receipt.merge(s.recordAndSend(state, email, categoryDraftReminders, key, now, func() renderedNotification {
			return s.buildDraftOrderDrawn(state, order, hash, member)
		}))
	}
	return receipt
}

func (s *Service) buildDraftOrderDrawn(state PersistedState, order []string, hash string, member Member) renderedNotification {
	n := len(order)
	slot := indexOfTeam(order, member.TeamID) + 1
	subject := fmt.Sprintf("THE ORDER IS DRAWN — you pick %d of %d", slot, n)

	rows := make([][]string, 0, n)
	markRow := 0 // 1-based; 0 means no row marked (finding m5)
	for i, teamID := range order {
		team := s.teamView(state, teamID)
		manager := strings.TrimSpace(team.Manager)
		if manager == "" {
			manager = "UNCLAIMED"
		}
		rows = append(rows, []string{strconv.Itoa(i + 1), team.Name, manager})
		if teamID == member.TeamID {
			markRow = i + 1
		}
	}

	shell := s.shellFor(categoryDraftReminders, "DRAFT ORDER // OFFICIAL")
	blocks := []emailkit.Block{
		emailkit.Headline{
			Title: "FATE HAS SPOKEN.",
			Lede: fmt.Sprintf("Six shuffle passes set one final order. A replacement requires explicit commissioner "+
				"confirmation and sends a new league-wide notice. You hold slot %d. Round 2 snakes back to you at pick %d.",
				slot, 2*n+1-slot),
		},
		emailkit.StatTable{Title: "THE ORDER", Header: []string{"SLOT", "TEAM", "MANAGER"}, Rows: rows, MarkRow: markRow},
		emailkit.CTA{Label: "SEE THE BOARD →", URL: s.leaguePathURL("draft")},
	}
	text, html := emailkit.Render(shell, blocks)
	return renderedNotification{
		Key: keyDraftOrderDrawn(hash, member.Email), Category: categoryDraftReminders,
		To: member.Email, Subject: subject, Text: text, HTML: html,
	}
}

// ---------------------------------------------------------------------
// N5 — on-the-clock (observed-away or not-seen managers)
// ---------------------------------------------------------------------

// evalOnTheClock evaluates N5 for the current on-clock seat, called from
// clockTick every tick (spec section 3, N5). It fires once per absence
// episode: a seated manager whose aggregate presence is AWAY or NOT SEEN,
// whose seat is not Autopick-toggled, and whose epoch key has not already
// sent. HERE and IDLE managers, an unclaimed seat, and an Autopick-toggled
// seat never receive it. Presence never changes the clock.
func (s *Service) evalOnTheClock(state PersistedState, now time.Time) {
	if !s.notifyReady() {
		return
	}
	if state.ClockPaused || state.ClockDeadline.IsZero() {
		return
	}
	n := len(defaultTeams())
	if len(state.Picks) >= n*CurrentDraftRounds() {
		return
	}
	number := len(state.Picks) + 1
	teamID := teamOnClock(state.DraftOrder, number)
	if state.Autopick[teamID] {
		return
	}
	member := memberForTeam(state.Members, teamID)
	if member.Email == "" {
		return
	}
	presence, _, seenAt := s.teamPresence(state, teamID, now)
	if presence != "away" && presence != "not_seen" {
		return
	}
	if seenAt.IsZero() {
		seenAt = s.presence.startedAt
	}
	epoch := seenAt.Unix()
	ledgerKey := keyOnTheClock(teamID, epoch, member.Email)
	s.recordAndSend(state, member.Email, categoryDraftLive, ledgerKey, now, func() renderedNotification {
		return s.buildOnTheClock(state, now, teamID, member, epoch)
	})
}

func (s *Service) buildOnTheClock(state PersistedState, now time.Time, teamID string, member Member, epoch int64) renderedNotification {
	n := len(defaultTeams())
	number := len(state.Picks) + 1
	label := pickLabel(number, n)
	subject := fmt.Sprintf("ON THE CLOCK — pick %s is yours. The room is watching.", label)
	signal := fmt.Sprintf("DRAFT LIVE // PICK %s // OVERALL %d", label, number)

	boardKey := s.boardKeyForTeam(state, teamID)
	shell := s.shellFor(categoryDraftLive, signal)
	blocks := []emailkit.Block{
		emailkit.Headline{
			Title: "YOU'RE ON THE CLOCK.",
			Lede: fmt.Sprintf("%d picks are on the tape. The board just turned to your seat and stopped. "+
				"Everything from here is your call — or your autopick's.", number-1),
		},
		emailkit.Panel{Rows: []emailkit.PanelRow{
			{Label: "PICK", Value: fmt.Sprintf("%s · overall %d", label, number)},
			{Label: "CLOCK", Value: s.onClockClockRow(state, now)},
			{Label: "YOUR BOARD", Value: s.onClockBoardRow(state, boardKey)},
		}},
		emailkit.CTA{Label: "TAKE YOUR PICK →", URL: s.leaguePathURL("draft")},
		emailkit.Note{Text: "The full pick clock remains yours. If it expires, auto-select takes the top available player on your Big Board; " +
			"with no eligible board entry, it takes the best available player by league rank. Turn on AUTO when you want the short-grace cover."},
	}
	text, html := emailkit.Render(shell, blocks)
	return renderedNotification{
		Key: keyOnTheClock(teamID, epoch, member.Email), Category: categoryDraftLive,
		To: member.Email, Subject: subject, Text: text, HTML: html,
	}
}

// onClockClockRow renders the CLOCK panel row from effectiveDeadline's
// reason. Presence is never a deadline authority: only an explicit AUTO
// toggle can use the short grace; otherwise the full persisted clock remains.
func (s *Service) onClockClockRow(state PersistedState, now time.Time) string {
	effective, reason := s.effectiveDeadline(state, now)
	remaining := effective.Sub(now)
	switch reason {
	case "paused":
		return "PAUSED — the commissioner stopped the clock. Your pick waits for you."
	case "autopick":
		return fmt.Sprintf("%s remaining · AUTO grace is active.", formatMMSS(remaining))
	default:
		return fmt.Sprintf("%s remaining on the clock.", formatMMSS(remaining))
	}
}

// onClockBoardRow renders the YOUR BOARD panel row: the top available
// board entry, or the spec's exact empty-board fallback (spec section 5).
func (s *Service) onClockBoardRow(state PersistedState, key string) string {
	pool := s.pool()
	picked := make(map[string]bool, len(state.Picks))
	for _, pick := range state.Picks {
		picked[pick.PlayerID] = true
	}
	for _, id := range state.Boards[key] {
		if picked[id] {
			continue
		}
		if player, ok := pool.byID[id]; ok {
			return fmt.Sprintf("%s · %s · %s still sits at #1 on your board.", player.Name, player.Position, player.NFLTeam)
		}
	}
	return "Your board is empty. Autopick will take best available ADP. You have opinions — go use them."
}

// ---------------------------------------------------------------------
// N6 — autopick-made
// ---------------------------------------------------------------------

// notifyAutopickMade fires N6 for one auto-fired pick, skipping when the
// seat's operators were HERE at pick time (spec section 3, N6). state
// must be the pre-fire snapshot (the same world the auto-pick decision
// saw), so board-source and epoch reads agree with what actually happened;
// pick is the just-recorded DraftPick, and reason is effectiveDeadline's
// pre-fire reason ("clock", "autopick", or "commissioner"), used for the MODE
// row.
func (s *Service) notifyAutopickMade(preState PersistedState, pick DraftPick, reason string, now time.Time) {
	if !s.notifyReady() {
		return
	}
	member := memberForTeam(preState.Members, pick.TeamID)
	if member.Email == "" {
		return
	}
	presence, _, seenAt := s.teamPresence(preState, pick.TeamID, now)
	if presence == "here" {
		return
	}
	if seenAt.IsZero() {
		seenAt = s.presence.startedAt
	}
	epoch := seenAt.Unix()
	ledgerKey := keyAutopickMade(pick.TeamID, epoch, member.Email)
	s.recordAndSend(preState, member.Email, categoryDraftLive, ledgerKey, now, func() renderedNotification {
		return s.buildAutopickMade(preState, pick, member, reason, epoch)
	})
}

func (s *Service) buildAutopickMade(state PersistedState, pick DraftPick, member Member, reason string, epoch int64) renderedNotification {
	n := len(defaultTeams())
	label := pickLabel(pick.Number, n)
	pool := s.pool()
	player := pool.byID[pick.PlayerID]

	sourceLabel := "best available ADP"
	if reason == "commissioner" {
		sourceLabel = "forced by the commissioner"
	} else {
		boardKey := s.boardKeyForTeam(state, pick.TeamID)
		for _, id := range state.Boards[boardKey] {
			if id == pick.PlayerID {
				sourceLabel = "top of your Big Board"
				break
			}
		}
	}

	mode := "CLOCK EXPIRED"
	switch reason {
	case "autopick":
		mode = "AUTO MODE"
	case "commissioner":
		mode = "COMMISSIONER"
	}

	subject := fmt.Sprintf("AUTO: %s is yours — pick %s", player.Name, label)
	signal := fmt.Sprintf("AUTOPICK // PICK %s", label)

	shell := s.shellFor(categoryDraftLive, signal)
	blocks := []emailkit.Block{
		emailkit.Headline{
			Title: "THE MACHINE DRAFTED FOR YOU.",
			Lede:  fmt.Sprintf("%s (%s, %s) is now yours — %s.", player.Name, player.Position, player.NFLTeam, sourceLabel),
		},
		emailkit.Panel{Rows: []emailkit.PanelRow{
			{Label: "PICK", Value: fmt.Sprintf("%s · overall %d", label, pick.Number)},
			{Label: "NEXT UP", Value: s.nextUpSummary(state, pick.TeamID, pick.Number)},
			{Label: "MODE", Value: mode},
		}},
		emailkit.Note{Text: "Further auto picks stay quiet until you return."},
		emailkit.CTA{Label: "RETAKE THE WHEEL →", URL: s.leaguePathURL("draft")},
	}
	text, html := emailkit.Render(shell, blocks)
	return renderedNotification{
		Key: keyAutopickMade(pick.TeamID, epoch, member.Email), Category: categoryDraftLive,
		To: member.Email, Subject: subject, Text: text, HTML: html,
	}
}

// nextUpSummary renders the NEXT UP panel row: the recipient's next pick
// number and a rough time estimate from the pick-clock duration (spec
// section 3, N6).
func (s *Service) nextUpSummary(state PersistedState, teamID string, after int) string {
	n := len(defaultTeams())
	order := state.DraftOrder
	if len(order) == 0 {
		order = defaultTeamIDs()
	}
	total := n * CurrentDraftRounds()
	for number := after + 1; number <= total; number++ {
		if teamOnClock(order, number) == teamID {
			eta := time.Duration(number-after) * s.pickClock(state)
			return fmt.Sprintf("%s · overall %d · roughly %s away", pickLabel(number, n), number, formatMMSS(eta))
		}
	}
	return "You're done — the draft wraps after this round."
}

// ---------------------------------------------------------------------
// N7 — draft-complete recap
// ---------------------------------------------------------------------

// evalDraftComplete evaluates N7 on every notifier tick (spec section 3,
// N7). Deriving from state rather than hooking the final pick makes the
// send restart-proof: a crash right after the last pick still sends on the
// next tick. Past the 48h freshness window the key is recorded without a
// send, mirroring N2/N3.
func (s *Service) evalDraftComplete(state PersistedState, now time.Time) {
	n := len(defaultTeams())
	total := n * CurrentDraftRounds()
	if len(state.Picks) < total {
		return
	}
	lastPick := state.Picks[len(state.Picks)-1]
	within := now.Sub(lastPick.MadeAt) <= 48*time.Hour

	order := state.DraftOrder
	if len(order) == 0 {
		order = defaultTeamIDs()
	}
	hash := orderHash8(order)
	for email, member := range state.Members {
		key := keyDraftComplete(hash, email)
		if within {
			s.recordAndSend(state, email, categoryDraftRecap, key, now, func() renderedNotification {
				return s.buildDraftComplete(state, member, hash)
			})
		} else {
			s.recordOnly(key, now)
		}
	}
}

func (s *Service) buildDraftComplete(state PersistedState, member Member, hash string) renderedNotification {
	pool := s.pool()
	n := len(defaultTeams())

	manual, auto, commissioner := 0, 0, 0
	for _, pick := range state.Picks {
		switch pick.MadeBy {
		case "auto":
			auto++
		case "commissioner":
			commissioner++
		default:
			manual++
		}
	}
	var duration time.Duration
	if len(state.Picks) > 0 {
		duration = state.Picks[len(state.Picks)-1].MadeAt.Sub(state.Picks[0].MadeAt)
	}

	subject := fmt.Sprintf("DRAFT COMPLETE — %d picks on the tape. Your haul inside.", len(state.Picks))
	signal := fmt.Sprintf("DRAFT COMPLETE // %d PICKS", len(state.Picks))

	haulRows := make([][]string, 0, CurrentDraftRounds())
	for _, pick := range state.Picks {
		if pick.TeamID != member.TeamID {
			continue
		}
		player := pool.byID[pick.PlayerID]
		haulRows = append(haulRows, []string{strconv.Itoa(pick.Round), pickLabel(pick.Number, n), player.Name, player.Position, player.NFLTeam})
	}

	order := state.DraftOrder
	if len(order) == 0 {
		order = defaultTeamIDs()
	}
	leagueRows := make([][]string, 0, n)
	markRow := 0 // 1-based; 0 means no row marked (finding m5)
	for i, teamID := range order {
		team := s.teamView(state, teamID)
		round1 := ""
		counts := map[string]int{}
		for _, pick := range state.Picks {
			if pick.TeamID != teamID {
				continue
			}
			player := pool.byID[pick.PlayerID]
			counts[player.Position]++
			if pick.Round == 1 {
				round1 = player.Name
			}
		}
		posSummary := fmt.Sprintf("%dQB/%dRB/%dWR/%dTE", counts["QB"], counts["RB"], counts["WR"], counts["TE"])
		leagueRows = append(leagueRows, []string{strconv.Itoa(i + 1), team.Name, round1, posSummary})
		if teamID == member.TeamID {
			markRow = i + 1
		}
	}

	shell := s.shellFor(categoryDraftRecap, signal)
	blocks := []emailkit.Block{
		emailkit.Headline{
			Title: "THE TAPE IS SEALED.",
			Lede: fmt.Sprintf("%s of drafting. %d manual, %d auto, %d commissioner picks on the tape.",
				duration.Round(time.Minute), manual, auto, commissioner),
		},
		emailkit.StatTable{Title: "YOUR HAUL", Header: []string{"ROUND", "PICK", "PLAYER", "POS", "TEAM"}, Rows: haulRows},
		emailkit.StatTable{Title: "AROUND THE LEAGUE", Header: []string{"SLOT", "TEAM", "ROUND 1", "POSITIONS"}, Rows: leagueRows, MarkRow: markRow},
		emailkit.CTA{Label: "SEE THE FULL BOARD →", URL: s.leaguePathURL("draft")},
	}
	text, html := emailkit.Render(shell, blocks)
	return renderedNotification{
		Key: keyDraftComplete(hash, member.Email), Category: categoryDraftRecap,
		To: member.Email, Subject: subject, Text: text, HTML: html,
	}
}

// ---------------------------------------------------------------------
// N8 — pickem-reminder (pick'em HQ task)
// ---------------------------------------------------------------------

// pickemDueGames returns games (already narrowed to the current pick'em
// week) that the recipient has not picked and that kick off within the
// next 24 hours. A game already locked (kickoff at or before now) is never
// due; there is nothing left to remind about.
func pickemDueGames(games []GameInfo, picks map[string]string, now time.Time) []GameInfo {
	horizon := now.Add(24 * time.Hour)
	due := make([]GameInfo, 0, len(games))
	for _, game := range games {
		if !game.Kickoff.After(now) || game.Kickoff.After(horizon) {
			continue
		}
		if picks[game.ID] != "" {
			continue
		}
		due = append(due, game)
	}
	return due
}

// isPickemEarlySlateGame reports whether game kicks off on a pre-Sunday NFL
// game day (Wednesday through Saturday in league local time, e.g. Thursday
// Night Football or holiday/late-season Friday/Saturday openers). Sunday and
// Monday games belong to the main weekend slate reminded on Saturday evening.
func isPickemEarlySlateGame(game GameInfo, location *time.Location) bool {
	if game.Kickoff.IsZero() {
		return false
	}
	if location == nil {
		location = time.UTC
	}
	switch game.Kickoff.In(location).Weekday() {
	case time.Wednesday, time.Thursday, time.Friday, time.Saturday:
		return true
	default:
		return false
	}
}

func pickemUnpickedUpcomingCount(games []GameInfo, picks map[string]string, now time.Time) int {
	count := 0
	for _, game := range games {
		if game.Kickoff.After(now) && picks[game.ID] == "" {
			count++
		}
	}
	return count
}

// pickemEarlyDueGames returns unpicked pre-Sunday games (typically Thursday
// Night Football) kicking off within 24 hours.
func pickemEarlyDueGames(games []GameInfo, picks map[string]string, now time.Time, location *time.Location) []GameInfo {
	horizon := now.Add(24 * time.Hour)
	due := make([]GameInfo, 0, len(games))
	for _, game := range games {
		if !isPickemEarlySlateGame(game, location) {
			continue
		}
		if !game.Kickoff.After(now) || game.Kickoff.After(horizon) {
			continue
		}
		if picks[game.ID] != "" {
			continue
		}
		due = append(due, game)
	}
	sortGamesByKickoff(due)
	return due
}

// pickemSaturdayEveningDueGames returns unpicked Sunday/Monday games once the
// Saturday evening reminder window opens (6:00 PM league local time on the
// Saturday before Sunday kickoff, or 24 hours before kickoff when only
// Monday/Tuesday games remain).
func pickemSaturdayEveningDueGames(games []GameInfo, picks map[string]string, now time.Time, location *time.Location) []GameInfo {
	if location == nil {
		location = time.UTC
	}
	var earliestWeekend time.Time
	due := make([]GameInfo, 0, len(games))
	for _, game := range games {
		if isPickemEarlySlateGame(game, location) || !game.Kickoff.After(now) {
			continue
		}
		if earliestWeekend.IsZero() || game.Kickoff.Before(earliestWeekend) {
			earliestWeekend = game.Kickoff
		}
		if picks[game.ID] == "" {
			due = append(due, game)
		}
	}
	if len(due) == 0 || earliestWeekend.IsZero() {
		return nil
	}
	localEarliest := earliestWeekend.In(location)
	var windowStart time.Time
	if localEarliest.Weekday() == time.Sunday {
		sat := localEarliest.AddDate(0, 0, -1)
		windowStart = time.Date(sat.Year(), sat.Month(), sat.Day(), 18, 0, 0, 0, location)
		if latest := earliestWeekend.Add(-2 * time.Hour); windowStart.After(latest) {
			windowStart = latest
		}
	} else {
		windowStart = earliestWeekend.Add(-24 * time.Hour)
	}
	if now.Before(windowStart) {
		return nil
	}
	sortGamesByKickoff(due)
	return due
}

// pickemReminderEligible gates N8 to members pick'em already knows: anyone
// who has recorded at least one pick this season, or who has explicitly
// turned the pickem category on in /settings. Every category defaults to
// enabled (categoryCatalogDefault), so a bare, never-touched default
// cannot count as "on" here — otherwise every fantasy-only member who has
// never opened pick'em would qualify by default, which is exactly the
// spam this gate exists to prevent (documented gating choice, pick'em HQ
// task item 4).
func (s *Service) pickemReminderEligible(state PersistedState, email string) bool {
	key := normalizeEmail(email)
	if len(state.Pickems[key]) > 0 {
		return true
	}
	if prefs, ok := state.NotifyPrefs[key]; ok {
		if on, ok := prefs[categoryPickem]; ok && on {
			return true
		}
	}
	return false
}

// evalPickemReminders evaluates N8 on every notifier tick across two weekly
// checkpoints in league local time:
//  1. Pre-Thursday / early-slate (keyPickemRemind): fires within 24h of any
//     unpicked pre-Sunday opener (typically Thursday Night Football).
//  2. Saturday evening / weekend-slate (keyPickemRemindStage(..., "sat", ...)):
//     fires starting Saturday 6:00 PM league time when Sunday/Monday games
//     remain unpicked.
//
// Each checkpoint is at-most-once per member per week and self-closes once
// those games kick off.
func (s *Service) evalPickemReminders(state PersistedState, now time.Time) {
	games := s.pickemSchedule()
	week := s.pickemWeek(games, now)
	weekGames := gamesInWeek(games, week)
	if len(weekGames) == 0 {
		return
	}
	location := s.LeagueLocation()
	season := strconv.Itoa(s.cfg.Season)
	for _, recipient := range notificationMemberEntries(state) {
		if !s.pickemReminderEligible(state, recipient.email) {
			continue
		}
		picks := state.Pickems[recipient.email]
		if earlyDue := pickemEarlyDueGames(weekGames, picks, now, location); len(earlyDue) > 0 {
			totalRemaining := pickemUnpickedUpcomingCount(weekGames, picks, now)
			key := keyPickemRemind(season, week, recipient.email)
			s.recordAndSend(state, recipient.email, categoryPickem, key, now, func() renderedNotification {
				return s.buildPickemReminderForStage(recipient.member, week, "early", key, earlyDue, totalRemaining)
			})
		}
		if weekendDue := pickemSaturdayEveningDueGames(weekGames, picks, now, location); len(weekendDue) > 0 {
			totalRemaining := pickemUnpickedUpcomingCount(weekGames, picks, now)
			key := keyPickemRemindStage(season, week, "sat", recipient.email)
			s.recordAndSend(state, recipient.email, categoryPickem, key, now, func() renderedNotification {
				return s.buildPickemReminderForStage(recipient.member, week, "sat", key, weekendDue, totalRemaining)
			})
		}
	}
}

func (s *Service) buildPickemReminder(member Member, week int, due []GameInfo) renderedNotification {
	key := keyPickemRemind(strconv.Itoa(s.cfg.Season), week, member.Email)
	return s.buildPickemReminderForStage(member, week, "early", key, due, len(due))
}

func (s *Service) buildPickemReminderForStage(member Member, week int, stage, key string, due []GameInfo, totalRemaining int) renderedNotification {
	location := s.LeagueLocation()
	n := len(due)
	plural, verb, kickVerb := "s", "are", "kick off"
	if n == 1 {
		plural, verb, kickVerb = "", "is", "kicks off"
	}
	subject := fmt.Sprintf("PICK'EM: %d game%s %s within 24 hours", n, plural, kickVerb)
	title := "THE CLOCK IS RUNNING OUT."
	lede := fmt.Sprintf("%d game%s on your week-%d slate %s within 24 hours and %s still unpicked.",
		n, plural, week, kickVerb, verb)
	if stage == "early" && totalRemaining > n {
		lede = fmt.Sprintf("%d early game%s on your week-%d slate %s within 24 hours (%d total games still unpicked this week).",
			n, plural, week, kickVerb, totalRemaining)
	}
	if stage == "sat" {
		subject = fmt.Sprintf("PICK'EM: %d game%s left for Sunday — Week %d", n, plural, week)
		title = "LOCK IN YOUR SUNDAY SLATE."
		lede = fmt.Sprintf("You still have %d unpicked game%s left on your week-%d slate before Sunday kickoff.",
			n, plural, week)
	}
	shell := s.shellFor(categoryPickem, fmt.Sprintf("WEEK %d // PICK'EM", week))

	rows := make([][]string, 0, n)
	for _, game := range due {
		rows = append(rows, []string{game.Away + " @ " + game.Home, game.Kickoff.In(location).Format("Mon 3:04 PM MST")})
	}
	blocks := []emailkit.Block{
		emailkit.Headline{
			Title: title,
			Lede:  lede,
		},
		emailkit.StatTable{Title: "UNPICKED", Header: []string{"MATCHUP", "KICKOFF"}, Rows: rows},
		emailkit.CTA{Label: "MAKE YOUR PICKS →", URL: s.notificationWeekURL("pickem", week)},
	}
	text, html := emailkit.Render(shell, blocks)
	expires, _ := firstKickoff(due, week)
	return renderedNotification{
		Key: key, Category: categoryPickem,
		To: member.Email, Subject: subject, Text: text, HTML: html, ExpiresAt: expires,
	}
}

// notificationMemberEntries returns one deterministic recipient list for the
// derived notification evaluators. State map keys are normally canonical
// emails, but old JSON imports can carry the identity only in Member.Email;
// normalize both and suppress an accidental duplicate before rendering.
type notificationMemberEntry struct {
	email  string
	member Member
}

func notificationMemberEntries(state PersistedState) []notificationMemberEntry {
	byEmail := make(map[string]Member, len(state.Members))
	for owner, member := range state.Members {
		email := normalizeEmail(member.Email)
		if email == "" {
			email = normalizeEmail(owner)
		}
		if email == "" {
			continue
		}
		if _, exists := byEmail[email]; !exists {
			member.Email = email
			byEmail[email] = member
		}
	}
	out := make([]notificationMemberEntry, 0, len(byEmail))
	for email, member := range byEmail {
		out = append(out, notificationMemberEntry{email: email, member: member})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].email < out[j].email })
	return out
}

// notificationWeekURL keeps all derived links on the configured league host
// and writes the integer week through url.Values. No recipient- or feed-owned
// string is ever interpreted as a route.
func (s *Service) notificationWeekURL(route string, week int) string {
	base := s.leaguePathURL(route)
	parsed, err := url.Parse(base)
	if err != nil {
		return base + "?week=" + strconv.Itoa(week)
	}
	query := parsed.Query()
	query.Set("week", strconv.Itoa(week))
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

// pickemGameTerminal is stricter than gradePickemAt's display fallback. A
// result recap waits for an authoritative final score and a frozen market,
// except for a durable void, so a transient feed gap can never be presented
// as a completed contest.
func pickemGameTerminal(game GameInfo, market PickemMarket, now time.Time) bool {
	if game.Kickoff.IsZero() || now.Before(game.Kickoff) {
		return false
	}
	if market.Void {
		return true
	}
	return game.Final && game.ScoresPresent && market.Frozen && market.LinePresent
}

func pickemWeekAnchor(games []GameInfo) time.Time {
	var latest time.Time
	for _, game := range games {
		if game.Kickoff.After(latest) {
			latest = game.Kickoff
		}
	}
	return latest
}

func pickemOutcomeLabel(outcome PickemOutcome) string {
	switch outcome {
	case pickemWin:
		return "WIN"
	case pickemLoss:
		return "LOSS"
	case pickemMissedLoss:
		return "MISSED — LOSS"
	case pickemVoid:
		return "VOID"
	default:
		return "PENDING"
	}
}

// evalPickemResults derives N9 for every completed schedule week, not just
// the currently selected HQ week. That makes a restart after a feed outage
// safe: each participant receives at most one canonical season/week result,
// and a recap outside the seven-day freshness window is ledger-recorded
// without being sent.
func (s *Service) evalPickemResults(state PersistedState, now time.Time) {
	if !s.notifyReady() {
		return
	}
	games := s.pickemSchedule()
	season := strconv.Itoa(s.cfg.Season)
	for _, week := range pickemWeeks(games) {
		weekGames := gamesInWeek(games, week)
		if len(weekGames) == 0 {
			continue
		}
		terminal := true
		for _, game := range weekGames {
			if !pickemGameTerminal(game, state.PickemMarkets[game.ID], now) {
				terminal = false
				break
			}
		}
		if !terminal {
			continue
		}
		anchor := pickemWeekAnchor(weekGames)
		fresh := !anchor.IsZero() && !now.After(anchor.Add(7*24*time.Hour))
		for _, recipient := range notificationMemberEntries(state) {
			picks := state.Pickems[recipient.email]
			enteredAt := effectivePickemEnteredAt(state, recipient.email, weekGames)
			if !pickemEntryAppliesToAnyGame(weekGames, enteredAt) {
				continue
			}
			key := keyPickemResults(season, week, recipient.email)
			if !fresh {
				s.recordOnly(key, now)
				continue
			}
			s.recordAndSend(state, recipient.email, categoryPickem, key, now, func() renderedNotification {
				return s.buildPickemResults(recipient.member, week, weekGames, state.PickemMarkets, picks, enteredAt, now)
			})
		}
	}
}

func (s *Service) buildPickemResults(member Member, week int, games []GameInfo, markets map[string]PickemMarket, picks map[string]string, enteredAt, now time.Time) renderedNotification {
	sortedGames := append([]GameInfo(nil), games...)
	sortGamesByKickoff(sortedGames)
	record := tallyPicks(sortedGames, markets, picks, enteredAt, now)
	rows := make([][]string, 0, len(sortedGames))
	for _, game := range sortedGames {
		grade := gradePickemAt(game, markets[game.ID], picks[game.ID], enteredAt, now)
		pick := picks[game.ID]
		if pick == "" {
			pick = "No pick"
		}
		rows = append(rows, []string{game.Away + " @ " + game.Home, pick, pickemOutcomeLabel(grade.Outcome)})
	}
	subject := fmt.Sprintf("PICK'EM RESULTS — week %d is in the books (%d-%d)", week, record.Wins, record.Losses)
	shell := s.shellFor(categoryPickem, fmt.Sprintf("WEEK %d // PICK'EM RESULTS", week))
	blocks := []emailkit.Block{
		emailkit.Headline{
			Title: "THE SLATE IS SETTLED.",
			Lede:  fmt.Sprintf("Your week-%d against-the-spread record: %d wins, %d losses.", week, record.Wins, record.Losses),
		},
		emailkit.StatTable{Title: "YOUR RESULTS", Header: []string{"MATCHUP", "PICK", "RESULT"}, Rows: rows},
		emailkit.CTA{Label: "REVIEW PICK'EM →", URL: s.notificationWeekURL("pickem", week)},
	}
	text, html := emailkit.Render(shell, blocks)
	return renderedNotification{
		Key: keyPickemResults(strconv.Itoa(s.cfg.Season), week, member.Email), Category: categoryPickem,
		To: member.Email, Subject: subject, Text: text, HTML: html,
	}
}

func scoringValuesForState(state PersistedState) map[string]float64 {
	values := breakdownDefaultValues()
	for key, points := range state.Scoring {
		if _, known := values[key]; known && finiteScoringPoints(points) {
			values[key] = points
		}
	}
	return values
}

// scoringHash8 is a canonical hash of the complete effective ruleset. Map
// iteration order never changes an event key, and the key therefore denotes
// the rules the recipient will actually see rather than one map mutation.
func scoringHash8(values map[string]float64) string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var canonical strings.Builder
	for _, key := range keys {
		canonical.WriteString(key)
		canonical.WriteByte('=')
		canonical.WriteString(strconv.FormatFloat(values[key], 'g', -1, 64))
		canonical.WriteByte('\n')
	}
	sum := sha256.Sum256([]byte(canonical.String()))
	return hex.EncodeToString(sum[:8])
}

func scoringChangeRows(values map[string]float64) [][]string {
	rows := make([][]string, 0)
	for _, rule := range defaultScoringRules() {
		if points := values[rule.Key]; points != rule.Points {
			rows = append(rows, []string{rule.Label, strconv.FormatFloat(points, 'g', -1, 64), strconv.FormatFloat(rule.Points, 'g', -1, 64)})
		}
	}
	return rows
}

// evalScoringChanges waits for the 15-minute quiet period recorded by the
// Store scoring mutators, then emits one N10 key per member. The timestamp is
// intentionally retained: FirstSend keeps the event idempotent while a
// preference or transport that was unavailable on the first eligible tick
// can still receive the same coalesced event later.
func (s *Service) evalScoringChanges(state PersistedState, now time.Time) {
	if !s.notifyReady() {
		return
	}
	if state.ScoringChangedAt.IsZero() || now.Before(state.ScoringChangedAt.Add(15*time.Minute)) {
		return
	}
	values := scoringValuesForState(state)
	hash := scoringHash8(values)
	rows := scoringChangeRows(values)
	for _, recipient := range notificationMemberEntries(state) {
		key := keyScoringChange(hash, recipient.email)
		s.recordAndSend(state, recipient.email, categoryLeagueNews, key, now, func() renderedNotification {
			return s.buildScoringChange(recipient.member, hash, rows)
		})
	}
}

func (s *Service) buildScoringChange(member Member, hash string, rows [][]string) renderedNotification {
	lede := "The league's scoring rules were updated after a quiet period. Review the current values before the next slate."
	if len(rows) == 0 {
		lede = "The commissioner restored the league's default scoring rules. Review the current values before the next slate."
	}
	subject := "SCORING UPDATE — the league rules are settled"
	shell := s.shellFor(categoryLeagueNews, "LEAGUE NEWS // SCORING")
	blocks := []emailkit.Block{
		emailkit.Headline{Title: "THE RULES MOVED.", Lede: lede},
	}
	if len(rows) > 0 {
		blocks = append(blocks, emailkit.StatTable{Title: "UPDATED VALUES", Header: []string{"RULE", "NOW", "DEFAULT"}, Rows: rows})
	}
	blocks = append(blocks,
		emailkit.CTA{Label: "REVIEW SCORING →", URL: s.leaguePathURL("scoring")},
		emailkit.Note{Text: "This notice is keyed to the complete effective ruleset, so repeated edits that settle on the same values stay deduplicated."},
	)
	text, html := emailkit.Render(shell, blocks)
	return renderedNotification{
		Key: keyScoringChange(hash, member.Email), Category: categoryLeagueNews,
		To: member.Email, Subject: subject, Text: text, HTML: html,
	}
}

func (s *Service) evalSeasonKickoff(state PersistedState, now time.Time) {
	if !s.notifyReady() {
		return
	}
	if state.Schedule == nil {
		return
	}
	start := seasonStartAt()
	if start.IsZero() || now.Before(start.Add(-48*time.Hour)) {
		return
	}
	season := strconv.Itoa(s.cfg.Season)
	for _, recipient := range notificationMemberEntries(state) {
		key := keyKickoff(season, recipient.email)
		if !now.Before(start) {
			s.recordOnly(key, now)
			continue
		}
		s.recordAndSend(state, recipient.email, categoryLeagueNews, key, now, func() renderedNotification {
			return s.buildSeasonKickoff(recipient.member, start)
		})
	}
}

func (s *Service) buildSeasonKickoff(member Member, start time.Time) renderedNotification {
	location := s.LeagueLocation()
	subject := "SEASON KICKOFF — the league is about to open"
	shell := s.shellFor(categoryLeagueNews, "LEAGUE NEWS // SEASON KICKOFF")
	blocks := []emailkit.Block{
		emailkit.Headline{Title: "THE SEASON IS NEAR.", Lede: fmt.Sprintf("The %d season opens %s.", s.cfg.Season, start.In(location).Format("Monday, January 2 at 3:04 PM MST"))},
		emailkit.CTA{Label: "OPEN MATCHUPS →", URL: s.leaguePathURL("matchups")},
	}
	text, html := emailkit.Render(shell, blocks)
	return renderedNotification{
		Key: keyKickoff(strconv.Itoa(s.cfg.Season), member.Email), Category: categoryLeagueNews,
		To: member.Email, Subject: subject, Text: text, HTML: html, ExpiresAt: start,
	}
}

func matchupRecapAnchor(s *Service, state PersistedState, week ScheduleWeek, now time.Time) time.Time {
	games := gamesInWeek(s.schedule(), week.Week)
	if anchor := pickemWeekAnchor(games); !anchor.IsZero() {
		return anchor
	}
	if state.Schedule != nil && !state.Schedule.GeneratedAt.IsZero() {
		return state.Schedule.GeneratedAt
	}
	// A manually closed schedule can predate any attached game feed. The
	// close transaction is the authoritative event in that degraded mode, so
	// use this evaluation instant rather than inventing an old timestamp.
	return now
}

func (s *Service) evalMatchupRecaps(state PersistedState, now time.Time) {
	if !s.notifyReady() {
		return
	}
	if state.Schedule == nil {
		return
	}
	for _, week := range state.Schedule.Weeks {
		if !scheduleWeekIsFinal(week) {
			continue
		}
		s.emitMatchupRecap(state, week, now)
	}
}

func (s *Service) emitMatchupRecap(state PersistedState, week ScheduleWeek, now time.Time) {
	anchor := matchupRecapAnchor(s, state, week, now)
	if now.After(anchor.Add(7 * 24 * time.Hour)) {
		for _, recipient := range notificationMemberEntries(state) {
			s.recordOnly(keyMatchupRecap(strconv.Itoa(s.cfg.Season), week.Week, recipient.email), now)
		}
		return
	}
	s.notifyMatchupRecap(state, week, now)
}

func (s *Service) notifyMatchupRecap(state PersistedState, week ScheduleWeek, now time.Time) {
	season := strconv.Itoa(s.cfg.Season)
	for _, recipient := range notificationMemberEntries(state) {
		key := keyMatchupRecap(season, week.Week, recipient.email)
		s.recordAndSend(state, recipient.email, categoryWeeklyRecap, key, now, func() renderedNotification {
			return s.buildMatchupRecap(state, recipient.member, week)
		})
	}
}

func (s *Service) buildMatchupRecap(state PersistedState, member Member, week ScheduleWeek) renderedNotification {
	rows := make([][]string, 0, len(week.Matchups))
	memberResult := "BYE"
	for _, matchup := range week.Matchups {
		home := s.teamView(state, matchup.HomeTeamID).Name
		away := s.teamView(state, matchup.AwayTeamID).Name
		if home == "" {
			home = matchup.HomeTeamID
		}
		if away == "" {
			away = matchup.AwayTeamID
		}
		result := "FINAL"
		if member.TeamID == matchup.HomeTeamID {
			memberResult = fmt.Sprintf("%s %.1f — %.1f", home, matchup.HomeScore, matchup.AwayScore)
			if matchup.HomeScore > matchup.AwayScore {
				result = "WIN"
			} else if matchup.HomeScore < matchup.AwayScore {
				result = "LOSS"
			} else {
				result = "TIE"
			}
		} else if member.TeamID == matchup.AwayTeamID {
			memberResult = fmt.Sprintf("%s %.1f — %.1f", away, matchup.AwayScore, matchup.HomeScore)
			if matchup.AwayScore > matchup.HomeScore {
				result = "WIN"
			} else if matchup.AwayScore < matchup.HomeScore {
				result = "LOSS"
			} else {
				result = "TIE"
			}
		}
		rows = append(rows, []string{away + " @ " + home, fmt.Sprintf("%.1f — %.1f", matchup.AwayScore, matchup.HomeScore), result})
	}
	subject := fmt.Sprintf("WEEK %d RECAP — final scores are in", week.Week)
	shell := s.shellFor(categoryWeeklyRecap, fmt.Sprintf("WEEK %d // MATCHUP RECAP", week.Week))
	blocks := []emailkit.Block{
		emailkit.Headline{Title: "THE WEEK IS FINAL.", Lede: fmt.Sprintf("Your week-%d result: %s. The full league slate is below.", week.Week, memberResult)},
	}
	memberAwards := s.weeklyAwardsForMember(state, member, week.Week)
	if len(memberAwards) > 0 {
		awardRows := make([][]string, 0, len(memberAwards))
		for _, award := range memberAwards {
			awardRows = append(awardRows, []string{award.Icon + " " + award.Title, award.Detail})
		}
		blocks = append(blocks, emailkit.StatTable{Title: "YOUR WEEKLY AWARDS", Header: []string{"AWARD", "RESULT"}, Rows: awardRows})
	}
	blocks = append(blocks,
		emailkit.StatTable{Title: "FINAL MATCHUPS", Header: []string{"MATCHUP", "SCORE", "STATUS"}, Rows: rows},
		emailkit.CTA{Label: "REVIEW MATCHUPS →", URL: s.notificationWeekURL("matchups", week.Week)},
	)
	if len(memberAwards) > 0 {
		blocks = append(blocks, emailkit.CTA{Label: "OPEN YOUR TROPHY CASE →", URL: s.leaguePathURL("team") + "#trophy-case"})
	}
	text, html := emailkit.Render(shell, blocks)
	return renderedNotification{
		Key: keyMatchupRecap(strconv.Itoa(s.cfg.Season), week.Week, member.Email), Category: categoryWeeklyRecap,
		To: member.Email, Subject: subject, Text: text, HTML: html,
	}
}

// notifyPlayoffUpdate reuses the existing league-news preference category and
// at-most-once notification ledger for persisted postseason transitions. The
// message is emitted only after the Store mutation succeeds, and its key is
// the bracket revision, so publish/advance/correction retries cannot send a
// second copy. Preview remains commissioner-only and never notifies managers.
func (s *Service) notifyPlayoffUpdate(state PersistedState, truth PlayoffState, action string, now time.Time) NotificationReceipt {
	receipt := s.notificationTransportReceipt()
	for _, recipient := range notificationMemberEntries(state) {
		key := fmt.Sprintf("playoff:%s:r%d:%s", strings.ToLower(strings.TrimSpace(action)), truth.Revision, recipient.email)
		receipt.merge(s.recordAndSend(state, recipient.email, categoryLeagueNews, key, now, func() renderedNotification {
			return s.buildPlayoffUpdate(state, truth, action, recipient.member)
		}))
	}
	return receipt
}

func (s *Service) buildPlayoffUpdate(state PersistedState, truth PlayoffState, action string, member Member) renderedNotification {
	action = strings.ToLower(strings.TrimSpace(action))
	verb := "changed"
	subjectVerb := "UPDATE"
	switch action {
	case "published":
		verb, subjectVerb = "published", "PUBLISHED"
	case "advanced":
		verb, subjectVerb = "advanced", "ADVANCED"
	case "corrected":
		verb, subjectVerb = "corrected", "CORRECTED"
	}
	memberTeam := s.teamView(state, member.TeamID).Name
	if strings.TrimSpace(memberTeam) == "" {
		memberTeam = "your team"
	}
	rows := make([][]string, 0, 3)
	for _, matchup := range truth.Matchups {
		if matchup.HomeTeamID != member.TeamID && matchup.AwayTeamID != member.TeamID {
			continue
		}
		homeName, awayName := "BYE", "BYE"
		if matchup.HomeTeamID != "" {
			homeName = s.teamView(state, matchup.HomeTeamID).Name
		}
		if matchup.AwayTeamID != "" {
			awayName = s.teamView(state, matchup.AwayTeamID).Name
		}
		rows = append(rows, []string{
			fmt.Sprintf("%s · ROUND %d · WEEK %d", strings.ToUpper(matchup.Bracket), matchup.Round, matchup.Week),
			fmt.Sprintf("%s %.1f — %s %.1f", homeName, matchup.HomeScore, awayName, matchup.AwayScore),
			map[bool]string{true: "FINAL", false: "WAITING"}[matchup.Final],
		})
		if len(rows) == 3 {
			break
		}
	}
	if truth.ThirdPlaceTeamID != "" {
		thirdPlaceName := s.teamView(state, truth.ThirdPlaceTeamID).Name
		if strings.TrimSpace(thirdPlaceName) == "" {
			thirdPlaceName = truth.ThirdPlaceTeamID
		}
		rows = append(rows, []string{"3RD PLACE", thirdPlaceName, "FINAL"})
	}
	if truth.BestOfWorst != nil {
		bow := truth.BestOfWorst
		bowIndex := -1
		for i := range bow.Standings {
			if bow.Standings[i].TeamID == member.TeamID {
				bowIndex = i
				break
			}
		}
		if bowIndex < 0 && bow.WinnerTeamID != "" {
			for i := range bow.Standings {
				if bow.Standings[i].TeamID == bow.WinnerTeamID {
					bowIndex = i
					break
				}
			}
		}
		if bowIndex >= 0 || bow.WinnerTeamID != "" {
			subjectID := member.TeamID
			rank := 0
			total := 0.0
			if bowIndex >= 0 {
				standing := bow.Standings[bowIndex]
				subjectID = standing.TeamID
				rank = standing.Rank
				if rank == 0 {
					rank = bowIndex + 1
				}
				total = standing.TotalScore
				if total == 0 && len(standing.WeekScores) > 0 {
					for _, score := range standing.WeekScores {
						total += score
					}
				}
			} else if bow.WinnerTeamID != "" {
				subjectID = bow.WinnerTeamID
			}
			subjectName := s.teamView(state, subjectID).Name
			if strings.TrimSpace(subjectName) == "" {
				subjectName = subjectID
			}
			detail := subjectName
			if bowIndex >= 0 {
				detail = fmt.Sprintf("%s · #%d · %.1f pts (2-week total)", subjectName, rank, total)
			}
			if bow.WinnerTeamID != "" {
				winnerName := s.teamView(state, bow.WinnerTeamID).Name
				if strings.TrimSpace(winnerName) == "" {
					winnerName = bow.WinnerTeamID
				}
				detail += fmt.Sprintf(" · Winner: %s", winnerName)
			}
			rows = append(rows, []string{
				"BEST OF WORST",
				detail,
				map[bool]string{true: "FINAL", false: "WAITING"}[bow.Final || bow.WinnerTeamID != ""],
			})
		}
	}
	blocks := []emailkit.Block{
		emailkit.Headline{Title: "PLAYOFF TRUTH " + subjectVerb + ".", Lede: fmt.Sprintf("The commissioner %s the persisted bracket. %s remains the one shared bracket truth; your team is %s.", verb, memberTeam, memberTeam)},
	}
	if len(rows) > 0 {
		blocks = append(blocks, emailkit.StatTable{Title: "YOUR BRACKET", Header: []string{"ROUND", "MATCHUP", "STATE"}, Rows: rows})
	}
	blocks = append(blocks, emailkit.CTA{Label: "REVIEW PLAYOFF TRUTH →", URL: s.leaguePathURL("matchups")})
	shell := s.shellFor(categoryLeagueNews, "POSTSEASON // PLAYOFF TRUTH")
	text, html := emailkit.Render(shell, blocks)
	return renderedNotification{
		Key: fmt.Sprintf("playoff:%s:r%d:%s", action, truth.Revision, normalizeEmail(member.Email)), Category: categoryLeagueNews,
		To: member.Email, Subject: "PLAYOFF BRACKET " + subjectVerb, Text: text, HTML: html,
	}
}

// ---------------------------------------------------------------------
// N11 — commissioner-broadcast (league announcements)
// ---------------------------------------------------------------------

// notifyAnnouncement fires N11 for a newly posted announcement, to every
// seated member: called from AdminPostAnnouncement when the commissioner
// checks "also email the league" (league-announcements spec). This reuses
// N11's existing catalog entry (categoryBroadcast, keyBroadcast) rather
// than adding a new category — the catalog already carries exactly this
// entry ("commissioner-broadcast"), registered with N8-N13 pending a
// template builder; this is that builder. When delivery is disabled or not
// wired, this returns that state in its receipt without writing a ledger.
func (s *Service) notifyAnnouncement(a Announcement) NotificationReceipt {
	receipt := s.notificationTransportReceipt()
	state := s.store.Snapshot()
	now := s.clock()
	for email, member := range state.Members {
		key := keyBroadcast(a.ID, email)
		receipt.merge(s.recordAndSend(state, email, categoryBroadcast, key, now, func() renderedNotification {
			return s.buildAnnouncement(a, member)
		}))
	}
	return receipt
}

func (s *Service) buildAnnouncement(a Announcement, member Member) renderedNotification {
	subject := fmt.Sprintf("COMMISSIONER NOTE — %s", s.leagueWordmark())
	shell := s.shellFor(categoryBroadcast, "LEAGUE ANNOUNCEMENT")
	blocks := []emailkit.Block{
		emailkit.Headline{
			Title: "A WORD FROM THE COMMISSIONER.",
			Lede:  a.Body,
		},
		emailkit.CTA{Label: "OPEN THE LEAGUE →", URL: s.leagueURL()},
	}
	text, html := emailkit.Render(shell, blocks)
	return renderedNotification{
		Key: keyBroadcast(a.ID, member.Email), Category: categoryBroadcast,
		To: member.Email, Subject: subject, Text: text, HTML: html,
	}
}

// ---------------------------------------------------------------------
// N14 — waiver-result (roster-ops spec section 9)
// ---------------------------------------------------------------------

// notifyWaiverResult fires N14 for one claim outcome (won, beaten, failed,
// deferred, or expired — 2026-08-30 review round 2, finding 9: this fires
// for every outcome Store.ProcessWaivers can produce, not only the three
// terminal-resolution ones), to every operator of the claiming seat — the
// primary and, if bound, the co-manager (registration wave, build item 4:
// team-scoped notifications reach both). Called from Service.evalWaiverRun
// after Store.ProcessWaivers's single persist has already committed (section
// 5.4 step 6): a claim's outcome is never emailed before it is durable.
// processedAt is the run's instant (nextRun), the Headline's "WAIVERS //
// RUN {date}" anchor.
func (s *Service) notifyWaiverResult(result WaiverResult, processedAt time.Time) {
	if !s.notifyReady() {
		return
	}
	state := s.store.Snapshot()
	for _, member := range teamMembers(state.Members, result.Claim.TeamID) {
		if member.Email == "" {
			continue
		}
		key := waiverResultKey(result)(member.Email)
		s.recordAndSend(state, member.Email, categoryTransactions, key, s.clock(), func() renderedNotification {
			return s.buildWaiverResult(state, result, member, processedAt)
		})
	}
}

// waiverResultKey returns the idempotency key function for result's
// outcome. A "deferred" notice (finding 6, 2026-08-30 review) is not a
// terminal resolution: the claim stays open and may still resolve
// won/beaten/failed/expired later under the same claim ID, so it needs
// its own key — reusing keyWaiverResult would let this earlier, unrelated
// notice suppress that later, genuinely terminal one.
func waiverResultKey(result WaiverResult) func(email string) string {
	if result.Outcome == "deferred" {
		return func(email string) string { return keyWaiverClaimDeferred(result.Claim.ID, email) }
	}
	return func(email string) string { return keyWaiverResult(result.Claim.ID, email) }
}

// keyWaiverClaimDeferred is the F6-follow-up idempotency key for a
// claim's one-time first-deferral notice: distinct from keyWaiverResult
// (see waiverResultKey).
func keyWaiverClaimDeferred(claimID, email string) string {
	return fmt.Sprintf("waiver-deferred:%s:%s", claimID, normalizeEmail(email))
}

func (s *Service) buildWaiverResult(state PersistedState, result WaiverResult, member Member, processedAt time.Time) renderedNotification {
	pool := s.pool()
	addPlayer := pool.byID[result.Claim.AddID]
	// F6 follow-up: "deferred" and "expired" fire precisely when AddID
	// sits outside the bounded pool, so the player's name is unknown here
	// by definition; fall back to the raw ID rather than an empty string.
	addLabel := addPlayer.Name
	if addLabel == "" {
		addLabel = result.Claim.AddID
	}
	var dropPlayer Player
	if result.Claim.DropID != "" {
		dropPlayer = pool.byID[result.Claim.DropID]
	}
	faab := s.cfg.Waivers.Mode == "faab"
	order := waiverOrder(state, s.cfg, s.schedule(), processedAt)
	n := len(order)
	winningTeamName := ""
	if result.WinningTeamID != "" {
		winningTeamName = s.teamByID(result.WinningTeamID).Name
	}

	var subject, title string
	switch result.Outcome {
	case "won":
		title = "THE WIRE DELIVERS."
		if faab {
			subject = fmt.Sprintf("CLAIM WON: %s is yours — %s", addLabel, faabUnits(result.WinningBid))
		} else {
			subject = fmt.Sprintf("CLAIM WON: %s is yours — priority %d of %d", addLabel, result.Position, n)
		}
	case "beaten":
		if faab {
			title = "OUTBID."
			// F8: never disclose the winning bid amount to the team that
			// lost the claim (app/help/content.go's documented "never
			// expose another team's private bid") — only that they were
			// outbid. The winner still sees their own bid, below.
			subject = fmt.Sprintf("OUTBID: %s went to %s", addLabel, winningTeamName)
		} else {
			title = "BEATEN TO IT."
			subject = fmt.Sprintf("MISSED: %s went to %s on priority", addLabel, winningTeamName)
		}
	case "deferred":
		title = "CLAIM ON HOLD."
		subject = fmt.Sprintf("CLAIM DEFERRED: %s is temporarily unavailable in the pool", addLabel)
	case "expired":
		title = "CLAIM EXPIRED."
		subject = fmt.Sprintf("CLAIM EXPIRED: %s — %s", addLabel, result.Reason)
	default: // failed
		title = "CLAIM BOUNCED."
		subject = fmt.Sprintf("CLAIM FAILED: %s — %s", addLabel, result.Reason)
	}

	lede := fmt.Sprintf("You filed for %s", addLabel)
	if dropPlayer.Name != "" {
		lede += fmt.Sprintf(", dropping %s", dropPlayer.Name)
	}
	if faab {
		lede += fmt.Sprintf(" — bid %s.", faabUnits(result.Claim.Bid))
	} else {
		lede += "."
	}

	playerRow := emailkit.PanelRow{Label: "PLAYER", Value: addLabel}
	// 2026-08-30 review round 2, finding 10: join only the non-empty parts.
	// The old fixed three-way Sprintf left a trailing " · " whenever
	// exactly one of Position/NFLTeam was empty (a player mid-transaction
	// on the real NFL wire, or a source gap on one field but not both).
	if addPlayer.Position != "" || addPlayer.NFLTeam != "" {
		parts := []string{addLabel}
		if addPlayer.Position != "" {
			parts = append(parts, addPlayer.Position)
		}
		if addPlayer.NFLTeam != "" {
			parts = append(parts, addPlayer.NFLTeam)
		}
		playerRow.Value = strings.Join(parts, " · ")
	}
	rows := []emailkit.PanelRow{playerRow}
	switch {
	case result.Outcome == "won" && !faab:
		rows = append(rows,
			emailkit.PanelRow{Label: "PRIORITY", Value: fmt.Sprintf("you claimed at position %d of %d", result.Position, n)},
			// F8 (2026-08-30 review): the prior copy named a specific
			// "week-N" recompute — a promise the corrected boundary
			// (finding 1) cannot always keep, since a bye gap or the
			// season's final week may never produce that exact week number
			// again. The penalty clears at the next weekly recompute,
			// whichever week that turns out to be (configuration.md's
			// `waivers` section carries this same wording).
			emailkit.PanelRow{Label: "NEXT", Value: "a win drops you to the back until the next weekly recompute"},
		)
	case result.Outcome == "won" && faab:
		remaining := faabRemaining(state, s.cfg.Waivers.FAABBudget)[result.Claim.TeamID]
		rows = append(rows,
			emailkit.PanelRow{Label: "BID", Value: fmt.Sprintf("yours: %s", faabUnits(result.Claim.Bid))},
			emailkit.PanelRow{Label: "BUDGET", Value: fmt.Sprintf("%s remaining", faabUnits(remaining))},
		)
	case result.Outcome == "beaten" && !faab:
		rows = append(rows, emailkit.PanelRow{Label: "PRIORITY", Value: fmt.Sprintf("%s claimed it first", winningTeamName)})
	case result.Outcome == "beaten" && faab:
		remaining := faabRemaining(state, s.cfg.Waivers.FAABBudget)[result.Claim.TeamID]
		// F8: the beaten team sees only its own bid, never the winning
		// amount that outbid it.
		rows = append(rows,
			emailkit.PanelRow{Label: "BID", Value: fmt.Sprintf("yours: %s", faabUnits(result.Claim.Bid))},
			emailkit.PanelRow{Label: "BUDGET", Value: fmt.Sprintf("%s remaining", faabUnits(remaining))},
		)
	case result.Outcome == "deferred":
		rows = append(rows, emailkit.PanelRow{Label: "STATUS", Value: "The player briefly left the pool. Your claim stays open and resolves once they return, or you cancel it."})
	default: // failed, expired
		rows = append(rows, emailkit.PanelRow{Label: "REASON", Value: result.Reason})
	}

	location := s.LeagueLocation()
	shell := s.shellFor(categoryTransactions, fmt.Sprintf("WAIVERS // RUN %s", processedAt.In(location).Format("Jan 2")))
	blocks := []emailkit.Block{
		emailkit.Headline{Title: title, Lede: lede},
		emailkit.Panel{Rows: rows},
		emailkit.CTA{Label: "SCAN THE WIRE →", URL: s.leaguePathURL("players")},
	}
	text, html := emailkit.Render(shell, blocks)
	return renderedNotification{
		Key: waiverResultKey(result)(member.Email), Category: categoryTransactions,
		To: member.Email, Subject: subject, Text: text, HTML: html,
	}
}

// ---------------------------------------------------------------------
// N18 — lineup-warning (roster-ops spec section 9)
// ---------------------------------------------------------------------

// firstKickoff returns the earliest kickoff among games in week, and
// whether week has any game at all — the anchor N18's due window measures
// against (roster-ops spec section 9: "firstKickoff reads the week's
// earliest GameInfo.Kickoff").
func firstKickoff(games []GameInfo, week int) (time.Time, bool) {
	var first time.Time
	found := false
	for _, g := range games {
		if g.Week != week {
			continue
		}
		if !found || g.Kickoff.Before(first) {
			first = g.Kickoff
			found = true
		}
	}
	return first, found
}

// nextGameDayKickoff finds the first kickoff on the next league-local game
// day whose first game has not started. Later games that day share a single
// reminder, avoiding repeated warnings for each Sunday kickoff slot.
func nextGameDayKickoff(games []GameInfo, week int, now time.Time, location *time.Location) (time.Time, bool) {
	if location == nil {
		location = time.UTC
	}
	days := map[string]time.Time{}
	for _, game := range games {
		if game.Week != week || game.Kickoff.IsZero() {
			continue
		}
		day := game.Kickoff.In(location).Format("2006-01-02")
		if prior, ok := days[day]; !ok || game.Kickoff.Before(prior) {
			days[day] = game.Kickoff
		}
	}
	var next time.Time
	for _, kickoff := range days {
		if !now.Before(kickoff) {
			continue
		}
		if next.IsZero() || kickoff.Before(next) {
			next = kickoff
		}
	}
	return next, !next.IsZero()
}

// lineupProblem is one N18 StatTable row (roster-ops spec section 9, N18
// block 2): a warning slot paired with the best unlocked bench player who
// fits it, by projection.
type lineupProblem struct {
	SlotID      string
	PlayerLabel string // the occupant's name, or "EMPTY"
	Issue       string // BYE / OUT / EMPTY (slotWarningLabel's vocabulary)
	Replacement string // best bench replacement's name, or "" when none fits
}

// lineupProblems collects every warning slot in lineup, in engine order,
// each paired with its best bench replacement (bestAutoFillCandidate's own
// bye/injury/tie-break rules, restricted to bench players who fit the slot
// and are not locked for lineup.Week).
func lineupProblems(lineup EffectiveLineup, games []GameInfo, now time.Time) []lineupProblem {
	var out []lineupProblem
	for _, a := range lineup.Slots {
		if a.Locked {
			continue
		}
		issue, warns := slotWarningLabel(a)
		if !warns {
			continue
		}
		playerLabel := "EMPTY"
		if a.HasPlayer {
			playerLabel = a.Player.Name
		}
		var candidates []Player
		for _, p := range lineup.Bench {
			if !a.Slot.Def.Fits(p.Position) || playerLocked(games, lineup.Week, p.NFLTeam, now) {
				continue
			}
			candidates = append(candidates, p)
		}
		replacement := ""
		if best, ok := bestAutoFillCandidate(candidates, lineup.Week); ok {
			replacement = best.Name
		}
		out = append(out, lineupProblem{SlotID: a.Slot.ID, PlayerLabel: playerLabel, Issue: issue, Replacement: replacement})
	}
	return out
}

// nextProblemPlayerLock is a real lock on an affected starter. An empty
// slot has no player-specific deadline until the manager chooses a player.
func nextProblemPlayerLock(lineup EffectiveLineup, games []GameInfo, now time.Time) (time.Time, bool) {
	var next time.Time
	for _, slot := range lineup.Slots {
		_, warns := slotWarningLabel(slot)
		if !warns || slot.Locked || !slot.HasPlayer {
			continue
		}
		kickoff, ok := playerLockAt(games, lineup.Week, slot.Player.NFLTeam)
		if !ok || !now.Before(kickoff) {
			continue
		}
		if next.IsZero() || kickoff.Before(next) {
			next = kickoff
		}
	}
	return next, !next.IsZero()
}

// teamHasOpenFantasyWeek reports whether teamID has an active, unclosed
// fantasy matchup in week. Before a schedule exists (state.Schedule == nil),
// drafted rosters remain eligible. Once a schedule exists, closed weeks,
// fantasy bye weeks, and post-season NFL weeks with no active playoff matchup
// for teamID do not emit lineup warnings.
func teamHasOpenFantasyWeek(state PersistedState, teamID string, week int) bool {
	if state.Schedule == nil {
		return true
	}
	for _, scheduled := range state.Schedule.Weeks {
		if scheduled.Week != week {
			continue
		}
		if scheduleWeekIsFinal(scheduled) {
			return false
		}
		return scheduled.ByeTeamID != teamID
	}
	if postseasonPublished(state.Playoffs) {
		roundLen := postseasonRoundLen(state.Playoffs)
		for _, matchup := range state.Playoffs.Matchups {
			if matchup.Final || week < matchup.Week || week >= matchup.Week+roundLen {
				continue
			}
			if (matchup.HomeTeamID == teamID && matchup.AwayTeamID != "") ||
				(matchup.AwayTeamID == teamID && matchup.HomeTeamID != "") {
				return true
			}
		}
		if bow := state.Playoffs.BestOfWorst; bow != nil && !bow.Final && containsInt(bow.Weeks, week) && !containsInt(bow.FinalWeeks, week) {
			for _, id := range bow.TeamIDs {
				if id == teamID {
					return true
				}
			}
			for _, st := range bow.Standings {
				if st.TeamID == teamID {
					return true
				}
			}
		}
	}
	return false
}

// evalLineupWarnings checks the 24 hours before each upcoming game day in
// the current week. A team with actionable problem slots gets at most one
// warning per day; a clean lineup remains eligible if it changes later.
// Teams without a drafted roster, unavailable/unresolved player pools, closed
// fantasy weeks, and fantasy bye weeks never emit false "all slots EMPTY"
// warnings.
func (s *Service) evalLineupWarnings(state PersistedState, now time.Time) {
	pool := s.pool()
	if playerPoolIsUnavailable(pool) {
		return
	}
	games := s.schedule()
	week := s.pickemWeek(games, now)
	location := s.LeagueLocation()
	first, ok := nextGameDayKickoff(games, week, now, location)
	if !ok {
		return
	}
	start := first.Add(-24 * time.Hour)
	if now.Before(start) {
		return
	}
	season := strconv.Itoa(s.cfg.Season)
	preset := CurrentRoster()
	rosters := currentRosters(state)
	dayStamp := first.In(location).Format("2006-01-02")
	for _, recipient := range notificationMemberEntries(state) {
		member := recipient.member
		if member.TeamID == "" {
			continue
		}
		ownedIDs := rosters[member.TeamID]
		if len(ownedIDs) == 0 {
			continue
		}
		if !teamHasOpenFantasyWeek(state, member.TeamID, week) {
			continue
		}
		key := fmt.Sprintf("lineupwarn:%s-w%d:%s:%s", season, week, dayStamp, recipient.email)
		// Resolved against the passed-in now, not s.clock(): notifierTick
		// already threads its own instant through here, and tests drive
		// this function directly with a fake clock (spec section 6.4).
		roster, _ := s.rosterForTeam(state, member.TeamID)
		if len(roster) == 0 || (len(ownedIDs) >= preset.Starters() && len(roster) < preset.Starters()) {
			log.Printf("notify: skipping lineup warning for %s: resolved %d of %d rostered players", member.TeamID, len(roster), len(ownedIDs))
			continue
		}
		general, _, _ := splitRosterZones(state, member.TeamID, roster)
		lineup := effectiveLineupWithState(preset, general, state, member.TeamID, week, games, now)
		problems := lineupProblems(lineup, games, now)
		if len(problems) == 0 {
			continue
		}
		s.recordAndSend(state, recipient.email, categoryLineups, key, now, func() renderedNotification {
			rendered := s.buildLineupWarning(member, lineup, problems, week, first)
			rendered.Key = key
			return rendered
		})
	}
}

func (s *Service) buildLineupWarning(member Member, lineup EffectiveLineup, problems []lineupProblem, week int, firstKickoffAt time.Time) renderedNotification {
	location := s.LeagueLocation()
	n := len(problems)
	plural := "s"
	if n == 1 {
		plural = ""
	}
	subject := fmt.Sprintf("LINEUP ALERT: %d problem starter%s before kickoff", n, plural)
	shell := s.shellFor(categoryLineups, fmt.Sprintf("WEEK %d // LINEUP CHECK", week))
	rows := make([]emailkit.PanelRow, 0, len(problems))
	for _, p := range problems {
		value := p.Issue
		if p.PlayerLabel != "EMPTY" {
			value = p.PlayerLabel + " · " + p.Issue
		}
		if p.Replacement != "" {
			value += " · Replacement: " + p.Replacement
		} else {
			value += " · No eligible bench replacement"
		}
		rows = append(rows, emailkit.PanelRow{Label: p.SlotID, Value: value})
	}
	blocks := []emailkit.Block{
		emailkit.Headline{
			Title: "YOUR LINEUP HAS HOLES.",
			Lede: fmt.Sprintf("Next game day starts %s. Your lineup has %d problem starter%s.",
				firstKickoffAt.In(location).Format("Mon 3:04 PM MST"), n, plural),
		},
		emailkit.Panel{Rows: rows},
		emailkit.CTA{Label: "FIX IT NOW →", URL: s.leaguePathURL("team")},
		emailkit.Note{Text: "SET BEST LINEUP selects eligible players by projection for unlocked slots. Some slots may remain empty if your roster has no eligible player."},
	}
	text, html := emailkit.Render(shell, blocks)
	return renderedNotification{
		Key: keyLineupWarning(strconv.Itoa(s.cfg.Season), week, member.Email), Category: categoryLineups,
		To: member.Email, Subject: subject, Text: text, HTML: html, ExpiresAt: firstKickoffAt,
	}
}

// ---------------------------------------------------------------------
// N19 — healed-ir-warning (roster-ops instance B spec, 2026-08-18 owner decision)
// ---------------------------------------------------------------------

// keyHealedIRWarning is N19's idempotency key: season+week+player+email,
// so the same IR occupant only ever warns once per NFL week per seat.
func keyHealedIRWarning(season string, week int, playerID, email string) string {
	return fmt.Sprintf("irheal:%s-w%d:%s:%s", season, week, playerID, normalizeEmail(email))
}

// notifyHealedIRWarning fires N19 for teamID's seat, evaluated by
// evalHealedIR (rosterops.go) — the roster-ops ticker, not the notifier
// ticker, matching N14's own precedent (evalWaiverRun fires N14 from the
// same ticker). Recipient resolution: this league carries one manager per
// seat (Member), so the seat's single primary manager is the recipient;
// there is no co-manager list to fan out to yet.
func (s *Service) notifyHealedIRWarning(state PersistedState, teamID string, player Player, week int, kickoff, now time.Time) {
	if !s.notifyReady() {
		return
	}
	for _, member := range teamMembers(state.Members, teamID) {
		if member.Email == "" {
			continue
		}
		key := keyHealedIRWarning(strconv.Itoa(s.cfg.Season), week, player.ID, member.Email)
		s.recordAndSend(state, member.Email, categoryLineups, key, now, func() renderedNotification {
			return s.buildHealedIRWarning(member, player, week, kickoff)
		})
	}
}

func (s *Service) buildHealedIRWarning(member Member, player Player, week int, kickoff time.Time) renderedNotification {
	location := s.LeagueLocation()
	subject := fmt.Sprintf("IR DEADLINE: activate %s before kickoff", player.Name)
	shell := s.shellFor(categoryLineups, fmt.Sprintf("WEEK %d // IR DEADLINE", week))
	blocks := []emailkit.Block{
		emailkit.Headline{
			Title: strings.ToUpper(player.Name) + " IS OFF THE INJURY REPORT.",
			Lede: fmt.Sprintf("Activate %s (with a corresponding drop) before %s's game at %s, or the league drops him automatically.",
				player.Name, player.NFLTeam, kickoff.In(location).Format("Mon 3:04 PM MST")),
		},
		emailkit.CTA{Label: "MANAGE YOUR IR →", URL: s.leaguePathURL("team")},
		emailkit.Note{Text: "An unresolved IR slot auto-cuts at kickoff and clears to waivers the following week — never an instant free agent."},
	}
	text, html := emailkit.Render(shell, blocks)
	return renderedNotification{
		Key: keyHealedIRWarning(strconv.Itoa(s.cfg.Season), week, player.ID, member.Email), Category: categoryLineups,
		To: member.Email, Subject: subject, Text: text, HTML: html, ExpiresAt: kickoff,
	}
}

// ---------------------------------------------------------------------
// Notifier ticker and admin mail-health map
// ---------------------------------------------------------------------

// notifierTickPeriod is StartNotifier's evaluation interval (spec section
// 6.4). Sixty-second resolution is exact enough for every window in the
// catalog; the tightest is the 1-hour reminder.
const notifierTickPeriod = 60 * time.Second

// sentLogRetention is how long a SentLog entry survives the daily prune
// (spec section 6.2).
const sentLogRetention = 180 * 24 * time.Hour

// StartNotifier runs the 60-second trigger-evaluation and ledger-pruning
// loop. Call it once from main.go, beside StartDraftClock. All decision
// logic lives in notifierTick, which tests drive directly with a fake
// clock — no goroutine, no sleeps, in the test suite (spec section 6.4).
// Without an email or push transport the loop does not start.
func (s *Service) StartNotifier(ctx context.Context) {
	if !s.notifyReady() {
		log.Printf("notify: no mail transport configured; notifications disabled")
		return
	}
	go func() {
		// Evaluate immediately after startup so a restart inside a reminder
		// window does not add another full tick of delay.
		loopguard.Tick(ctx, "notifier", 0, func() { s.notifierTick(s.clock()) })
		ticker := time.NewTicker(notifierTickPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// loopguard.Tick: a panic in one tick's trigger evaluation
				// must not end notifications for the rest of the
				// process's life (audit item 12); the next tick still runs.
				loopguard.Tick(ctx, "notifier", 0, func() { s.notifierTick(s.clock()) })
			}
		}
	}()
}

// notifierTick is the whole time-driven and derived trigger evaluation for
// one instant (spec section 6.4), in catalog order: reminder windows, draft
// recap, pick'em reminder/results, coalesced league news, kickoff, weekly
// recap, lineup warnings, then the daily SentLog prune.
func (s *Service) notifierTick(now time.Time) {
	if !s.notifyReady() {
		return
	}
	state := s.store.Snapshot()

	s.evalDraftReminders(state, now)  // N2, N3
	s.evalDraftComplete(state, now)   // N7
	s.evalPickemReminders(state, now) // N8
	s.evalPickemResults(state, now)   // N9
	s.evalScoringChanges(state, now)  // N10
	s.evalSeasonKickoff(state, now)   // N12
	s.evalMatchupRecaps(state, now)   // N13

	s.evalLineupWarnings(state, now) // N18

	s.dailyPrune(now)
}

// dailyPrune drops SentLog entries older than sentLogRetention, once per
// day and once at boot (spec section 6.2). notifyLastPruneAt is
// process-local and starts zero, so the first tick after startup always
// prunes; pruning is idempotent, so a restart re-running it costs one lock
// and one persist, nothing more.
func (s *Service) dailyPrune(now time.Time) {
	s.poolMu.Lock()
	due := s.notifyLastPruneAt.IsZero() || now.Sub(s.notifyLastPruneAt) >= 24*time.Hour
	if due {
		s.notifyLastPruneAt = now
	}
	s.poolMu.Unlock()
	if !due {
		return
	}
	if err := s.store.PruneSentLog(now.Add(-sentLogRetention)); err != nil {
		log.Printf("notify: daily prune failed: %v", err)
	}
}

// notifyMailMap reports persisted email outcomes. Provider acceptance does
// not establish inbox delivery.
func (s *Service) notifyMailMap(now time.Time) map[string]any {
	s.poolMu.Lock()
	queue := s.notifyQueue
	enabled := s.notifyTransportEnabled
	s.poolMu.Unlock()

	queueDepth := 0
	lastError := ""
	var lastErrorAt time.Time
	if queue != nil {
		queueDepth = queue.Depth()
		lastError, lastErrorAt = queue.LastError()
	}
	acceptedToday, pending, retrying, failed, unknown, expired := 0, 0, 0, 0, 0, 0
	for _, delivery := range s.store.Snapshot().NotificationOutbox {
		switch delivery.State {
		case "accepted":
			if !delivery.UpdatedAt.After(now) && now.Sub(delivery.UpdatedAt) < 24*time.Hour {
				acceptedToday++
			}
		case "pending", "sending":
			pending++
		case "retry":
			retrying++
		case "failed":
			failed++
		case "unknown":
			unknown++
		case "expired":
			expired++
		}
	}
	lastErrorAtStr := ""
	if !lastErrorAt.IsZero() {
		lastErrorAtStr = lastErrorAt.UTC().Format(time.RFC3339)
	}
	return map[string]any{
		"enabled":        enabled && queue != nil,
		"queue_depth":    queueDepth,
		"last_error":     lastError,
		"last_error_at":  lastErrorAtStr,
		"sent_today":     acceptedToday,
		"accepted_today": acceptedToday,
		"pending":        pending,
		"retrying":       retrying,
		"failed":         failed,
		"unknown":        unknown,
		"expired":        expired,
	}
}
