package league

import (
	"fmt"
	"net/http"
	"strings"
)

// NotificationPreference is the manager-facing view of one notification
// category. It deliberately describes category scope, rather than exposing
// the internal N1-N19 catalog rows: the settings contract is one preference
// per category and delivery copy must remain honest when a category is only
// partially implemented.
type NotificationPreference struct {
	Category    string
	Label       string
	Description string
	Delivery    string
	State       string
	Enabled     bool
	CanEdit     bool
	Planned     bool
}

// notificationPreferenceCopy is the product's current delivery inventory.
// Keep this table adjacent to the settings view so a new category cannot be
// presented as live without an explicit copy decision.
var notificationPreferenceCopy = map[string]struct {
	label       string
	description string
	delivery    string
}{
	categoryOnboarding: {
		label:       "Onboarding",
		description: "Seat and league-access updates for your manager account.",
		delivery:    "Seat claimed",
	},
	categoryDraftReminders: {
		label:       "Draft reminders",
		description: "The 24-hour and one-hour draft reminders, plus draft-order updates.",
		delivery:    "24-hour, 1-hour, and order reminders",
	},
	categoryDraftLive: {
		label:       "Live draft",
		description: "On-the-clock and autopick activity while the draft is live.",
		delivery:    "On the clock and autopick",
	},
	categoryDraftRecap: {
		label:       "Draft recap",
		description: "A recap when the draft is complete.",
		delivery:    "Draft complete",
	},
	categoryPickem: {
		label:       "Pick'em",
		description: "Pick'em reminders activate after your first pick or when you explicitly choose On here: before Thursday's opener and on Saturday evening if games remain unpicked. Completed slates send a results recap.",
		delivery:    "Pre-Thursday & Saturday-evening reminders (after activation) and slate results",
	},
	categoryWeeklyRecap: {
		label:       "Weekly recap",
		description: "A recap of your league matchups after a scheduled week is final.",
		delivery:    "Final matchup recap",
	},
	categoryLeagueNews: {
		label:       "League news",
		description: "Scoring-rule changes settle into one coalesced notice, and the season kickoff gets a timely league update.",
		delivery:    "Scoring changes and season kickoff",
	},
	categoryBroadcast: {
		label:       "Commissioner broadcasts",
		description: "Announcements sent by your league commissioner.",
		delivery:    "Commissioner announcements",
	},
	categoryTransactions: {
		label:       "Transactions",
		description: "Waiver results and trade offer, execution, and veto updates.",
		delivery:    "Waivers and trades",
	},
	categoryLineups: {
		label:       "Lineups",
		description: "Lineup deadline and healed-IR warnings that can affect your roster.",
		delivery:    "Lineup and IR warnings",
	},
}

func notificationPreferenceView(category string, enabled, canEdit bool) NotificationPreference {
	copy := notificationPreferenceCopy[category]
	return NotificationPreference{
		Category:    category,
		Label:       copy.label,
		Description: copy.description,
		Delivery:    copy.delivery,
		State:       notificationStateLabel(enabled),
		Enabled:     enabled,
		CanEdit:     canEdit,
	}
}

// NotificationCategoryLabel returns the manager-facing label for a
// notification category (for example "draft_reminders" -> "Draft
// reminders"), so a caller outside this package — the settings action's own
// saved-preference confirmation (F9, 2026-09-04 UX pass) — can name the
// category instead of leaving a manager to guess which of ten toggles the
// confirmation refers to. Falls back to the raw category id for anything
// this catalog does not carry, rather than returning an empty label.
func NotificationCategoryLabel(category string) string {
	if entry, ok := notificationPreferenceCopy[category]; ok {
		return entry.label
	}
	return category
}

func notificationStateLabel(enabled bool) string {
	if enabled {
		return "ON"
	}
	return "OFF"
}

func notificationPreferenceViews(categories []string, prefs map[string]bool, canEdit bool) []NotificationPreference {
	preferences := make([]NotificationPreference, 0, len(categories))
	for _, category := range categories {
		enabled := categoryCatalogDefault(category)
		if value, ok := prefs[category]; ok {
			enabled = value
		}
		preferences = append(preferences, notificationPreferenceView(category, enabled, canEdit))
	}
	return preferences
}

// NotificationSettingsData assembles the signed-in manager's notification
// settings. It reads the preference map with the same canonical identity
// that the write path uses. Demo mode intentionally exposes the inventory
// and current defaults but marks every control read-only; a rehearsal visit
// must never create a durable preference for the shared demo guest.
func (s *Service) NotificationSettingsData(r *http.Request) map[string]any {
	viewer := s.Viewer(r)
	user, signedIn := s.CurrentUser(r)
	owner := ""
	if signedIn {
		owner = user.Email
	}
	state := s.store.Snapshot()
	prefs := state.NotifyPrefs[owner]
	// An untouched Pick'em preference does not activate reminders until the
	// first pick. Display that effective state rather than the catalog default.
	if _, set := prefs[categoryPickem]; !set && len(state.Pickems[normalizeEmail(owner)]) == 0 {
		copyPrefs := make(map[string]bool, len(prefs)+1)
		for category, enabled := range prefs {
			copyPrefs[category] = enabled
		}
		copyPrefs[categoryPickem] = false
		prefs = copyPrefs
	}
	hasIdentity := signedIn && strings.TrimSpace(owner) != ""
	readOnly := s.demoMode || !hasIdentity
	draftPreferences := notificationPreferenceViews([]string{categoryDraftReminders, categoryDraftLive, categoryDraftRecap}, prefs, !readOnly)
	weeklyPreferences := notificationPreferenceViews([]string{categoryPickem, categoryTransactions, categoryLineups}, prefs, !readOnly)
	weeklyPreferences = append(weeklyPreferences, notificationPreferenceViews([]string{categoryWeeklyRecap}, prefs, !readOnly)...)
	leaguePreferences := notificationPreferenceViews([]string{categoryOnboarding, categoryBroadcast, categoryLeagueNews}, prefs, !readOnly)
	preferences := append(append(append([]NotificationPreference{}, draftPreferences...), weeklyPreferences...), leaguePreferences...)
	// Keep the future-compatible field in the response contract. NT-1 moves
	// the former planned categories into the live groups above, so it is empty
	// for the current catalog.
	planned := []NotificationPreference{}
	readOnlyReason := ""
	liveCategoryCount := len(preferences)
	plannedCategoryCount := len(planned)
	if s.demoMode {
		readOnlyReason = "Demo mode is read-only. Sign in to save notification preferences."
	} else if !hasIdentity {
		readOnlyReason = "Sign in to save notification preferences."
	}
	deliveryReady := s.mailReady()
	deliveryMessage := "Email delivery is not configured. Your choices are saved and take effect if the commissioner enables email."
	if deliveryReady {
		deliveryMessage = "Email is configured; inbox delivery is not verified. Changes apply to future alerts; mail already queued may still arrive."
	}
	return map[string]any{
		"viewer":                 viewer,
		"league":                 s.leagueMapForSnapshot(r, state),
		"email":                  owner,
		"has_email":              owner != "",
		"signed_in":              signedIn,
		"demo_mode":              s.demoMode,
		"read_only":              readOnly,
		"read_only_reason":       readOnlyReason,
		"delivery_ready":         deliveryReady,
		"delivery_message":       deliveryMessage,
		"preferences":            preferences,
		"live_category_count":    liveCategoryCount,
		"planned_category_count": plannedCategoryCount,
		"draft_preferences":      draftPreferences,
		"weekly_preferences":     weeklyPreferences,
		"league_preferences":     leaguePreferences,
		"planned_preferences":    planned,
	}
}

// SetNotificationPreference writes one manager-owned preference using the authenticated
// request identity. The form never supplies an email: CurrentUser resolves
// an explicit identity alias before the canonical key reaches Store. Demo
// mode is always read-only, even when a local test happens to attach an auth
// provider to a demo request.
func (s *Service) SetNotificationPreference(r *http.Request, category string, enabled bool) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("notification settings are unavailable")
	}
	if s.demoMode {
		return fmt.Errorf("notification settings are read-only in demo mode")
	}
	if r == nil {
		return fmt.Errorf("Google sign-in is required for notification settings")
	}
	user, ok := s.CurrentUser(r)
	if !ok || strings.TrimSpace(user.Email) == "" {
		return fmt.Errorf("Google sign-in is required for notification settings")
	}
	if !notificationPreferenceCategoryAllowed(category) {
		return fmt.Errorf("unsupported notification category %q", category)
	}
	return s.store.SetNotifyPref(user.Email, category, enabled)
}

// ArrivalStripDismissed reports whether the signed-in viewer has already
// dismissed the home page's first-session arrival strip (J5 F37). False
// for a signed-out or unresolvable viewer — the strip's own page-level
// gate already requires a seated manager before this is ever consulted.
func (s *Service) ArrivalStripDismissed(r *http.Request) bool {
	if s == nil || s.store == nil || r == nil {
		return false
	}
	user, ok := s.CurrentUser(r)
	if !ok || strings.TrimSpace(user.Email) == "" {
		return false
	}
	return s.store.UIPreference(user.Email, arrivalStripDismissalKey)
}

// DismissArrivalStrip records the signed-in viewer's dismissal of the
// arrival strip so it does not return on a later visit.
func (s *Service) DismissArrivalStrip(r *http.Request) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("preferences are unavailable")
	}
	if r == nil {
		return fmt.Errorf("Google sign-in is required")
	}
	user, ok := s.CurrentUser(r)
	if !ok || strings.TrimSpace(user.Email) == "" {
		return fmt.Errorf("Google sign-in is required")
	}
	return s.store.SetUIPreference(user.Email, arrivalStripDismissalKey, true)
}

// TeamHasSavedLineupThisWeek reports whether teamID has any explicitly
// saved lineup slot for the current lineup week — the raw Store.Lineups
// map a manager's own SetLineup/SetLineupWeek writes, not the auto-filled
// EffectiveLineup a manager who has never touched /team still sees. This
// is the arrival strip's own gate (J5 F37): a first-session manager whose
// team has never had a lineup saved reads true here; one who has saved
// even a single slot reads false. A pre-draft roster (nothing to assign
// yet) also reads false, which is the honest read — nothing has been
// saved either way.
func (s *Service) TeamHasSavedLineupThisWeek(teamID string) bool {
	if s == nil || s.store == nil || teamID == "" {
		return false
	}
	week := s.NormalizeLineupWeek("")
	return s.store.hasSavedLineup(teamID, week)
}
