package league

import (
	"context"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gridiron-2000/internal/notify"
)

// newNotifyTestService builds a Service with a fake clock, a fresh Store,
// and a notify.Queue wired ready (SetNotifier(queue, true)) but never
// Started — messages Enqueue()'d sit in the queue's buffer, so tests read
// Queue.Depth() and Store.Snapshot().SentLog directly rather than
// synchronizing on a worker goroutine. Follows newClockTestService's
// direct-construction pattern (draftclock_test.go).
func newNotifyTestService(t *testing.T, draftAt, start time.Time) (*Service, *time.Time) {
	t.Helper()
	clock := start
	svc := &Service{
		store:    NewStore(filepath.Join(t.TempDir(), "state.json")),
		draftAt:  draftAt,
		teams:    defaultTeams(),
		players:  defaultPlayers(),
		cfg:      DefaultConfig(),
		presence: newPresenceTracker(start.Add(-24 * time.Hour)),
		now:      func() time.Time { return clock },
	}
	svc.feed = newLiveFeed(nil, svc)
	svc.store.draftLifecycleBypass = true
	queue := notify.New(func(notify.Message) error { return nil }, func(string, ...any) {})
	svc.SetNotifier(queue, true)
	return svc, &clock
}

// sentLogCount counts SentLog entries carrying prefix.
func sentLogCount(state PersistedState, prefix string) int {
	n := 0
	for key := range state.SentLog {
		if strings.HasPrefix(key, prefix) {
			n++
		}
	}
	return n
}

func TestDraftOrderDrawEmitsOneBatchAndRejectsRepeatSubmission(t *testing.T) {
	draftAt := time.Date(2026, 8, 22, 16, 0, 0, 0, time.UTC)
	service, _ := newNotifyTestService(t, draftAt, draftAt.Add(-time.Hour))
	service.demoMode = true
	for _, email := range []string{"a@example.com", "b@example.com"} {
		if _, _, err := service.store.AssignMember(email, strings.ToUpper(email[:1])); err != nil {
			t.Fatal(err)
		}
	}
	request, _ := http.NewRequest(http.MethodGet, "/admin", nil)
	if _, _, err := service.AdminRandomizeDraftOrder(request, ""); err != nil {
		t.Fatalf("first draw: %v", err)
	}
	if got := service.notifyQueue.Depth(); got != 2 {
		t.Fatalf("first draw queue depth = %d, want one email for each of 2 members", got)
	}
	if got := sentLogCount(service.store.Snapshot(), "order:"); got != 2 {
		t.Fatalf("first draw sent ledger = %d, want 2", got)
	}

	if _, _, err := service.AdminRandomizeDraftOrder(request, ""); err == nil {
		t.Fatal("repeated first-draw submission was accepted")
	}
	if got := service.notifyQueue.Depth(); got != 2 {
		t.Fatalf("repeated click queued another email batch: depth=%d, want 2", got)
	}
	if got := sentLogCount(service.store.Snapshot(), "order:"); got != 2 {
		t.Fatalf("repeated click added sent-ledger entries: %d", got)
	}

	current := service.store.Snapshot().DraftOrder
	if _, _, err := service.AdminRandomizeDraftOrder(request, orderHash8(current)); err != nil {
		t.Fatalf("confirmed replacement: %v", err)
	}
	if got := service.notifyQueue.Depth(); got != 4 {
		t.Fatalf("confirmed replacement queue depth = %d, want exactly one second batch", got)
	}
}

// ---------------------------------------------------------------------
// Test 18: catalog default matrix + notifyEnabled precedence
// ---------------------------------------------------------------------

// TestNotificationCatalogMatrix pins the section 3 summary matrix verbatim
// (spec section 9, test 18, extended by roster-ops spec section 9 test 25):
// every one of the 18 registered entries carries a category from the
// 10-set, the exact urgency and default from the table, a key builder that
// embeds the recipient email, and a freshness window exactly when (and
// only when) it is time-driven.
func TestNotificationCatalogMatrix(t *testing.T) {
	want := map[string]struct {
		Category string
		Urgency  string
		Default  bool
	}{
		"N1":  {categoryOnboarding, urgencyNormal, true},
		"N2":  {categoryDraftReminders, urgencyNormal, true},
		"N3":  {categoryDraftReminders, urgencyHigh, true},
		"N4":  {categoryDraftReminders, urgencyNormal, true},
		"N5":  {categoryDraftLive, urgencyHigh, true},
		"N6":  {categoryDraftLive, urgencyHigh, true},
		"N7":  {categoryDraftRecap, urgencyNormal, true},
		"N8":  {categoryPickem, urgencyNormal, true},
		"N9":  {categoryPickem, urgencyLow, true},
		"N10": {categoryLeagueNews, urgencyNormal, true},
		"N11": {categoryBroadcast, urgencyNormal, true},
		"N12": {categoryLeagueNews, urgencyLow, true},
		"N13": {categoryWeeklyRecap, urgencyLow, true},
		"N14": {categoryTransactions, urgencyNormal, true},
		"N15": {categoryTransactions, urgencyHigh, true},
		"N16": {categoryTransactions, urgencyNormal, true},
		"N17": {categoryTransactions, urgencyNormal, true},
		"N18": {categoryLineups, urgencyHigh, true},
		"N19": {categoryLineups, urgencyHigh, true},
	}
	if got := len(catalogEntries); got != len(want) {
		t.Fatalf("catalog has %d entries, want %d", got, len(want))
	}
	validCategory := map[string]bool{}
	for _, c := range notificationCategories {
		validCategory[c] = true
	}
	if len(notificationCategories) != 10 {
		t.Fatalf("notificationCategories has %d entries, want 10", len(notificationCategories))
	}

	seen := map[string]bool{}
	ctx := keyContext{
		TeamID: "team-1", Epoch: 42, LeadHours: 24,
		DraftAt:    time.Date(2026, 8, 22, 16, 0, 0, 0, time.UTC),
		OrderHash8: "abcd1234abcd1234", Season: "2026", Week: 3,
		ScoringHash8: "deadbeefdeadbeef", BroadcastID: "beefcafe", ClaimID: "clm-cafebabe",
		OfferID: "trd-cafebabe",
	}
	for _, entry := range catalogEntries {
		w, ok := want[entry.ID]
		if !ok {
			t.Fatalf("unexpected catalog entry %q", entry.ID)
		}
		seen[entry.ID] = true
		if entry.Category != w.Category || entry.Urgency != w.Urgency || entry.Default != w.Default {
			t.Errorf("%s = {%s %s %v}, want {%s %s %v}",
				entry.ID, entry.Category, entry.Urgency, entry.Default, w.Category, w.Urgency, w.Default)
		}
		if !validCategory[entry.Category] {
			t.Errorf("%s category %q is not in the 8-category set", entry.ID, entry.Category)
		}
		if entry.Key == nil {
			t.Fatalf("%s has no key builder", entry.ID)
		}
		key := entry.Key("someone@example.com", ctx)
		if !strings.Contains(key, "someone@example.com") {
			t.Errorf("%s key %q does not embed the recipient email", entry.ID, key)
		}
		if entry.TimeDriven && entry.Freshness <= 0 {
			t.Errorf("%s is time-driven but declares no positive Freshness window", entry.ID)
		}
		if !entry.TimeDriven && entry.Freshness != 0 {
			t.Errorf("%s is not time-driven but declares a Freshness window (%v)", entry.ID, entry.Freshness)
		}
	}
	for id := range want {
		if !seen[id] {
			t.Errorf("catalog is missing entry %q", id)
		}
	}
}

// TestNotifyEnabledPrecedence checks the three-tier resolution (spec
// section 7.1): a member preference beats the (currently no-op)
// league.json layer and the catalog default in both directions; with no
// stored preference, the catalog default (on, in v1) applies.
func TestNotifyEnabledPrecedence(t *testing.T) {
	svc := newTestService(t, false)
	state := svc.store.Snapshot()
	if !svc.notifyEnabled(state, "a@example.com", categoryDraftLive) {
		t.Fatal("with no stored pref, notifyEnabled must fall back to the catalog default (on)")
	}

	if err := svc.store.SetNotifyPref("a@example.com", categoryDraftLive, false); err != nil {
		t.Fatal(err)
	}
	state = svc.store.Snapshot()
	if svc.notifyEnabled(state, "a@example.com", categoryDraftLive) {
		t.Fatal("a false member pref must beat the catalog default")
	}

	if err := svc.store.SetNotifyPref("a@example.com", categoryDraftLive, true); err != nil {
		t.Fatal(err)
	}
	state = svc.store.Snapshot()
	if !svc.notifyEnabled(state, "a@example.com", categoryDraftLive) {
		t.Fatal("a true member pref must apply")
	}
	if !svc.notifyEnabled(state, "A@EXAMPLE.COM", categoryDraftLive) {
		t.Fatal("notifyEnabled must normalize email case the same way Store.SetNotifyPref does")
	}

	// A different category on the same member falls through to the
	// catalog default independently.
	if !svc.notifyEnabled(state, "a@example.com", categoryBroadcast) {
		t.Fatal("an unrelated category must not inherit another category's override")
	}
}

// ---------------------------------------------------------------------
// Test 9: N5 AWAY-only matrix
// ---------------------------------------------------------------------

func TestOnTheClockAwayOnly(t *testing.T) {
	draftAt := time.Date(2026, 8, 22, 16, 0, 0, 0, time.UTC)
	service, clock := newNotifyTestService(t, draftAt, draftAt)
	service.SetPlayerSource(func() ([]Player, int64, string) { return testPool(20), 1, "live" })
	member, _, err := service.store.AssignMember("a@example.com", "A") // team-1
	if err != nil {
		t.Fatal(err)
	}
	if err := service.store.ArmClock(clock.Add(90 * time.Second)); err != nil {
		t.Fatal(err)
	}

	count := func() int { return sentLogCount(service.store.Snapshot(), "onclock:") }

	t.Run("connected: no send", func(t *testing.T) {
		service.presence.record(member.Email, *clock)
		service.evalOnTheClock(service.store.Snapshot(), *clock)
		if got := count(); got != 0 {
			t.Fatalf("sent = %d, want 0 (connected)", got)
		}
	})

	t.Run("idle: no send", func(t *testing.T) {
		service.presence.record(member.Email, clock.Add(-30*time.Second))
		service.evalOnTheClock(service.store.Snapshot(), *clock)
		if got := count(); got != 0 {
			t.Fatalf("sent = %d, want 0 (idle)", got)
		}
	})

	var firstEpochAt time.Time
	t.Run("away: send", func(t *testing.T) {
		firstEpochAt = clock.Add(-90 * time.Second)
		service.presence.record(member.Email, firstEpochAt)
		service.evalOnTheClock(service.store.Snapshot(), *clock)
		if got := count(); got != 1 {
			t.Fatalf("sent = %d, want 1 (away)", got)
		}
	})

	t.Run("same episode: no additional send", func(t *testing.T) {
		service.evalOnTheClock(service.store.Snapshot(), clock.Add(time.Second))
		if got := count(); got != 1 {
			t.Fatalf("sent = %d, want still 1 (same absence episode)", got)
		}
	})

	t.Run("reconnect then away again: one more send", func(t *testing.T) {
		reconnectAt := clock.Add(2 * time.Second)
		service.presence.record(member.Email, reconnectAt)
		laterAway := reconnectAt.Add(90 * time.Second)
		service.evalOnTheClock(service.store.Snapshot(), laterAway)
		if got := count(); got != 2 {
			t.Fatalf("sent = %d, want 2 (a new absence episode)", got)
		}
	})

	t.Run("autopick toggled: no send", func(t *testing.T) {
		if err := service.store.SetAutopick("team-1", true); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = service.store.SetAutopick("team-1", false) }()
		before := count()
		service.evalOnTheClock(service.store.Snapshot(), clock.Add(500*time.Second))
		if got := count(); got != before {
			t.Fatalf("sent = %d, want unchanged %d (Autopick toggled)", got, before)
		}
	})

	t.Run("unclaimed seat: no send", func(t *testing.T) {
		unclaimed, uclock := newNotifyTestService(t, draftAt, draftAt)
		unclaimed.SetPlayerSource(func() ([]Player, int64, string) { return testPool(20), 1, "live" })
		if err := unclaimed.store.ArmClock(uclock.Add(90 * time.Second)); err != nil {
			t.Fatal(err)
		}
		unclaimed.evalOnTheClock(unclaimed.store.Snapshot(), uclock.Add(200*time.Second))
		if got := sentLogCount(unclaimed.store.Snapshot(), "onclock:"); got != 0 {
			t.Fatalf("sent = %d, want 0 (unclaimed seat)", got)
		}
	})
}

// ---------------------------------------------------------------------
// Test 10: N6 matrix
// ---------------------------------------------------------------------

func TestAutopickMadeNotification(t *testing.T) {
	draftAt := time.Date(2026, 8, 22, 16, 0, 0, 0, time.UTC)
	service, _ := newNotifyTestService(t, draftAt, draftAt)
	service.SetPlayerSource(func() ([]Player, int64, string) { return testPool(20), 1, "live" })
	member, _, err := service.store.AssignMember("a@example.com", "A") // team-1
	if err != nil {
		t.Fatal(err)
	}

	count := func() int { return sentLogCount(service.store.Snapshot(), "autopick:") }

	t.Run("MadeBy=manager: never hooked, no send", func(t *testing.T) {
		// notifyAutopickMade is only ever called after a Store.AutoPick
		// success (clockTick); a manual MakePick never reaches it. Nothing
		// to trigger here — the count must simply stay at zero.
		if got := count(); got != 0 {
			t.Fatalf("sent = %d, want 0 before any auto-pick", got)
		}
	})

	t.Run("auto with connected manager: no send", func(t *testing.T) {
		now := draftAt.Add(time.Minute)
		service.presence.record(member.Email, now)
		preState := service.store.Snapshot()
		pick := DraftPick{Number: 1, Round: 1, TeamID: "team-1", PlayerID: "pool-001", MadeAt: now, MadeBy: "auto"}
		service.notifyAutopickMade(preState, pick, "away-cap", now)
		if got := count(); got != 0 {
			t.Fatalf("sent = %d, want 0 (connected manager)", got)
		}
	})

	t.Run("auto with away manager: send once per episode", func(t *testing.T) {
		awaySince := draftAt.Add(-2 * time.Hour)
		service.presence.record(member.Email, awaySince)
		now := draftAt.Add(2 * time.Minute)
		preState := service.store.Snapshot()
		pick := DraftPick{Number: 2, Round: 1, TeamID: "team-1", PlayerID: "pool-002", MadeAt: now, MadeBy: "auto"}
		service.notifyAutopickMade(preState, pick, "away-cap", now)
		if got := count(); got != 1 {
			t.Fatalf("sent = %d, want 1 (away, first pick of the episode)", got)
		}

		pick2 := DraftPick{Number: 3, Round: 1, TeamID: "team-1", PlayerID: "pool-003", MadeAt: now.Add(time.Minute), MadeBy: "auto"}
		service.notifyAutopickMade(preState, pick2, "away-cap", now.Add(time.Minute))
		if got := count(); got != 1 {
			t.Fatalf("sent = %d, want still 1 (a second auto-pick in the same episode stays silent)", got)
		}
	})

	t.Run("commissioner: send", func(t *testing.T) {
		// notifyAutopickMade is provenance-agnostic and fires for any
		// MadeBy once presence is not CONNECTED; this exercises it
		// directly, against a new absence episode. AdminForceAutopick's
		// own wiring of this same hook (the N6 gap WP-E3 left open, per
		// the design spec's commissioner trigger) is covered end to end by
		// TestAdminForceAutopickFiresN6Hook in admin_test.go.
		reconnectAt := draftAt.Add(10 * time.Minute)
		service.presence.record(member.Email, reconnectAt)
		laterAway := reconnectAt.Add(2 * time.Hour)
		preState := service.store.Snapshot()
		pick := DraftPick{Number: 4, Round: 1, TeamID: "team-1", PlayerID: "pool-004", MadeAt: laterAway, MadeBy: "commissioner"}
		service.notifyAutopickMade(preState, pick, "commissioner", laterAway)
		if got := count(); got != 2 {
			t.Fatalf("sent = %d, want 2 (a commissioner-forced pick, new episode)", got)
		}
	})
}

// ---------------------------------------------------------------------
// Test 11: N2/N3 reminder windows
// ---------------------------------------------------------------------

func TestDraftReminderWindows(t *testing.T) {
	draftAt := time.Date(2026, 8, 22, 16, 0, 0, 0, time.UTC)

	t.Run("before window: not due", func(t *testing.T) {
		svc, _ := newNotifyTestService(t, draftAt, draftAt)
		if _, _, err := svc.store.AssignMember("a@example.com", "A"); err != nil {
			t.Fatal(err)
		}
		key := keyDraftReminder(24, draftAt, "a@example.com")
		svc.evalDraftReminders(svc.store.Snapshot(), draftAt.Add(-25*time.Hour))
		if _, ok := svc.store.Snapshot().SentLog[key]; ok {
			t.Fatal("a reminder before its window must not be recorded")
		}
		if got := svc.notifyQueue.Depth(); got != 0 {
			t.Fatalf("queue depth = %d, want 0", got)
		}
	})

	t.Run("inside window: due once", func(t *testing.T) {
		svc, _ := newNotifyTestService(t, draftAt, draftAt)
		if _, _, err := svc.store.AssignMember("a@example.com", "A"); err != nil {
			t.Fatal(err)
		}
		key := keyDraftReminder(24, draftAt, "a@example.com")
		svc.evalDraftReminders(svc.store.Snapshot(), draftAt.Add(-24*time.Hour))
		if _, ok := svc.store.Snapshot().SentLog[key]; !ok {
			t.Fatal("a reminder inside its window must be recorded")
		}
		if got := svc.notifyQueue.Depth(); got != 1 {
			t.Fatalf("queue depth = %d, want 1", got)
		}
		// A second evaluation still inside the window must not re-send.
		svc.evalDraftReminders(svc.store.Snapshot(), draftAt.Add(-23*time.Hour))
		if got := svc.notifyQueue.Depth(); got != 1 {
			t.Fatalf("queue depth after a second in-window tick = %d, want still 1", got)
		}
	})

	t.Run("past window: skipped and recorded", func(t *testing.T) {
		svc, _ := newNotifyTestService(t, draftAt, draftAt)
		if _, _, err := svc.store.AssignMember("b@example.com", "B"); err != nil {
			t.Fatal(err)
		}
		// The 24h lead's window closes at draftAt-12h; -11h is past it,
		// simulating downtime, with the draft still ahead.
		now := draftAt.Add(-11 * time.Hour)
		svc.evalDraftReminders(svc.store.Snapshot(), now)
		key := keyDraftReminder(24, draftAt, "b@example.com")
		if _, ok := svc.store.Snapshot().SentLog[key]; !ok {
			t.Fatal("a reminder past its window must still be recorded")
		}
		if got := svc.notifyQueue.Depth(); got != 0 {
			t.Fatalf("queue depth = %d, want 0 (skipped, not sent)", got)
		}
	})

	t.Run("both leads evaluate independently", func(t *testing.T) {
		svc, _ := newNotifyTestService(t, draftAt, draftAt)
		if _, _, err := svc.store.AssignMember("d@example.com", "D"); err != nil {
			t.Fatal(err)
		}
		// Past the 24h lead's window (closes at draftAt-12h); inside the
		// 1h lead's window (draftAt-1h .. draftAt-30m).
		now := draftAt.Add(-1 * time.Hour)
		svc.evalDraftReminders(svc.store.Snapshot(), now)
		snap := svc.store.Snapshot()
		if _, ok := snap.SentLog[keyDraftReminder(24, draftAt, "d@example.com")]; !ok {
			t.Fatal("the 24h reminder's closed window must still record")
		}
		if _, ok := snap.SentLog[keyDraftReminder(1, draftAt, "d@example.com")]; !ok {
			t.Fatal("the 1h reminder must be due and recorded inside its own window")
		}
		if got := svc.notifyQueue.Depth(); got != 1 {
			t.Fatalf("queue depth = %d, want 1 (only the 1h reminder actually sends)", got)
		}
	})

	t.Run("draft rescheduled: new keys due", func(t *testing.T) {
		svc, _ := newNotifyTestService(t, draftAt, draftAt)
		if _, _, err := svc.store.AssignMember("c@example.com", "C"); err != nil {
			t.Fatal(err)
		}
		oldKey := keyDraftReminder(24, draftAt, "c@example.com")
		svc.evalDraftReminders(svc.store.Snapshot(), draftAt.Add(-24*time.Hour))
		if _, ok := svc.store.Snapshot().SentLog[oldKey]; !ok {
			t.Fatal("the original draftAt's reminder must be recorded")
		}

		// The draft is rescheduled a day later; the key formula embeds
		// draftAt, so the new draftAt re-arms both reminders naturally.
		rescheduled := draftAt.Add(24 * time.Hour)
		svc.draftAt = rescheduled
		newKey := keyDraftReminder(24, rescheduled, "c@example.com")
		svc.evalDraftReminders(svc.store.Snapshot(), rescheduled.Add(-24*time.Hour))
		if _, ok := svc.store.Snapshot().SentLog[newKey]; !ok {
			t.Fatal("a rescheduled draftAt must produce a new, due key")
		}
		if got := svc.notifyQueue.Depth(); got != 2 {
			t.Fatalf("queue depth = %d, want 2 (one send per draftAt)", got)
		}
	})

	t.Run("24h lead also reaches an unclaimed invitee", func(t *testing.T) {
		svc, _ := newNotifyTestService(t, draftAt, draftAt)
		t.Setenv("LEAGUE_URL", "https://league.example.com/fantasy/")
		if err := svc.store.AddInvite("invitee@example.com"); err != nil {
			t.Fatal(err)
		}
		state := svc.store.Snapshot()
		reminder := svc.buildDraftReminderInvitee(state, "invitee@example.com", reminderLeads[0])
		if want := "https://league.example.com/fantasy/join"; !strings.Contains(reminder.HTML, want) || !strings.Contains(reminder.Text, want) {
			t.Fatalf("invitee reminder must link directly to seat claim %q:\ntext:\n%s\nhtml:\n%s", want, reminder.Text, reminder.HTML)
		}

		svc.evalDraftReminders(state, draftAt.Add(-24*time.Hour))
		key := keyDraftReminder(24, draftAt, "invitee@example.com")
		if _, ok := svc.store.Snapshot().SentLog[key]; !ok {
			t.Fatal("the 24h reminder must also reach unclaimed invitees")
		}
	})
}

// ---------------------------------------------------------------------
// Test 15: N7 draft-complete derivation
// ---------------------------------------------------------------------

func TestDraftCompleteDerivation(t *testing.T) {
	draftAt := time.Date(2026, 8, 22, 16, 0, 0, 0, time.UTC)
	n := len(defaultTeams())
	total := n * DraftRounds
	pool := testPool(total + 5)
	hash := orderHash8(defaultTeamIDs())

	setupComplete := func(t *testing.T, svc *Service, lastPickAt time.Time) {
		t.Helper()
		svc.SetPlayerSource(func() ([]Player, int64, string) { return pool, 1, "live" })
		if _, _, err := svc.store.AssignMember("a@example.com", "A"); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < total; i++ {
			teamID := teamOnClock(nil, i+1)
			madeAt := draftAt.Add(time.Duration(i) * time.Minute)
			if i == total-1 {
				madeAt = lastPickAt
			}
			if _, err := svc.store.MakePick(teamID, pool[i].ID, "manager", madeAt, time.Time{}); err != nil {
				t.Fatalf("pick %d: %v", i+1, err)
			}
		}
	}

	t.Run("complete draft: due within 48h", func(t *testing.T) {
		svc, _ := newNotifyTestService(t, draftAt, draftAt)
		lastPickAt := draftAt.Add(3 * time.Hour)
		setupComplete(t, svc, lastPickAt)
		svc.evalDraftComplete(svc.store.Snapshot(), lastPickAt.Add(time.Hour))
		key := keyDraftComplete(hash, "a@example.com")
		if _, ok := svc.store.Snapshot().SentLog[key]; !ok {
			t.Fatal("a just-completed draft must be recorded and due")
		}
		if got := svc.notifyQueue.Depth(); got != 1 {
			t.Fatalf("queue depth = %d, want 1", got)
		}
	})

	t.Run("crash simulation: reload with key absent, still due", func(t *testing.T) {
		statePath := filepath.Join(t.TempDir(), "state.json")
		svc, _ := newNotifyTestService(t, draftAt, draftAt)
		svc.store = NewStore(statePath)
		svc.store.draftLifecycleBypass = true
		lastPickAt := draftAt.Add(3 * time.Hour)
		setupComplete(t, svc, lastPickAt)

		// A crash right after the last pick, then a fresh reload from the
		// same file: SentLog carries no draftdone: entry yet, because the
		// notifier's next tick never ran before the "crash."
		svc.store = NewStore(statePath)
		svc.evalDraftComplete(svc.store.Snapshot(), lastPickAt.Add(2*time.Hour))
		key := keyDraftComplete(hash, "a@example.com")
		if _, ok := svc.store.Snapshot().SentLog[key]; !ok {
			t.Fatal("a reloaded, already-complete draft must still be due")
		}
		if got := svc.notifyQueue.Depth(); got != 1 {
			t.Fatalf("queue depth = %d, want 1", got)
		}
	})

	t.Run("49 hours later: skipped and recorded", func(t *testing.T) {
		svc, _ := newNotifyTestService(t, draftAt, draftAt)
		lastPickAt := draftAt.Add(3 * time.Hour)
		setupComplete(t, svc, lastPickAt)
		svc.evalDraftComplete(svc.store.Snapshot(), lastPickAt.Add(49*time.Hour))
		key := keyDraftComplete(hash, "a@example.com")
		if _, ok := svc.store.Snapshot().SentLog[key]; !ok {
			t.Fatal("a stale completed-draft key must still be recorded")
		}
		if got := svc.notifyQueue.Depth(); got != 0 {
			t.Fatalf("queue depth = %d, want 0 (49h stale, skipped)", got)
		}
	})

	t.Run("incomplete draft: never evaluated", func(t *testing.T) {
		svc, _ := newNotifyTestService(t, draftAt, draftAt)
		svc.SetPlayerSource(func() ([]Player, int64, string) { return pool, 1, "live" })
		if _, _, err := svc.store.AssignMember("a@example.com", "A"); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.store.MakePick("team-1", pool[0].ID, "manager", draftAt, time.Time{}); err != nil {
			t.Fatal(err)
		}
		svc.evalDraftComplete(svc.store.Snapshot(), draftAt.Add(time.Hour))
		if got := sentLogCount(svc.store.Snapshot(), "draftdone:"); got != 0 {
			t.Fatalf("sent = %d, want 0 (draft not complete)", got)
		}
	})
}

// ---------------------------------------------------------------------
// Test 17 (missing half): disabled transport writes nothing
// ---------------------------------------------------------------------

// TestDisabledTransportWritesNothing checks that with no live, wired mail
// transport, every trigger path this package owns (N1, N4, N5, N6, and
// StartNotifier itself) writes no SentLog entry and enqueues nothing (spec
// section 6.6, section 9 test 17's league-side half; the queue-side half —
// TestQueueNeverDeliversWithoutStart — already lives in internal/notify).
func TestDisabledTransportWritesNothing(t *testing.T) {
	draftAt := time.Date(2026, 8, 22, 16, 0, 0, 0, time.UTC)

	t.Run("no queue wired: every hook no-ops", func(t *testing.T) {
		service, clock := newClockTestService(t, false, draftAt, draftAt)
		service.SetPlayerSource(func() ([]Player, int64, string) { return testPool(20), 1, "live" })
		if service.notifyReady() {
			t.Fatal("a service with no notifier wired must report notifyReady() == false")
		}

		if _, err := service.assignMember("a@example.com", "A"); err != nil {
			t.Fatal(err)
		}
		if got := len(service.store.Snapshot().SentLog); got != 0 {
			t.Fatalf("SentLog after a seat claim with no transport = %d entries, want 0", got)
		}

		service.notifyDraftOrderDrawn(defaultTeamIDs())
		if got := len(service.store.Snapshot().SentLog); got != 0 {
			t.Fatalf("SentLog after a draw with no transport = %d entries, want 0", got)
		}

		if err := service.store.ArmClock(clock.Add(90 * time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := service.store.AssignMember("b@example.com", "B"); err != nil {
			t.Fatal(err)
		}
		state := service.store.Snapshot()
		service.evalOnTheClock(state, clock.Add(200*time.Second))
		if got := len(service.store.Snapshot().SentLog); got != 0 {
			t.Fatalf("SentLog after an away tick with no transport = %d entries, want 0", got)
		}

		pick := DraftPick{Number: 1, Round: 1, TeamID: "team-1", PlayerID: "pool-001", MadeAt: *clock, MadeBy: "auto"}
		service.notifyAutopickMade(state, pick, "away-cap", *clock)
		if got := len(service.store.Snapshot().SentLog); got != 0 {
			t.Fatalf("SentLog after an auto-pick with no transport = %d entries, want 0", got)
		}

		// StartNotifier must log its single disabled line and return
		// without starting the ticker goroutine or touching the store.
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		service.StartNotifier(ctx)
		if got := len(service.store.Snapshot().SentLog); got != 0 {
			t.Fatalf("SentLog after StartNotifier with no transport = %d entries, want 0", got)
		}
	})

	t.Run("queue wired but transport disabled: same guarantee", func(t *testing.T) {
		service, _ := newClockTestService(t, false, draftAt, draftAt)
		service.SetPlayerSource(func() ([]Player, int64, string) { return testPool(20), 1, "live" })
		queue := notify.New(func(notify.Message) error { return nil }, func(string, ...any) {})
		service.SetNotifier(queue, false) // mirrors main.go's !mailer.Enabled() wiring
		if service.notifyReady() {
			t.Fatal("notifyTransportEnabled == false must still report notifyReady() == false")
		}

		if _, err := service.assignMember("c@example.com", "C"); err != nil {
			t.Fatal(err)
		}
		if got := len(service.store.Snapshot().SentLog); got != 0 {
			t.Fatalf("SentLog with a disabled transport = %d entries, want 0", got)
		}
		if got := queue.Depth(); got != 0 {
			t.Fatalf("queue depth with a disabled transport = %d, want 0", got)
		}
	})
}

// ---------------------------------------------------------------------
// N18 — lineup-warning (roster-ops spec section 9, WP-R2)
// ---------------------------------------------------------------------

// lineupWarningPlayerIDs returns players' IDs in order, for
// draftFixtureOntoTeam1's playerIDs argument.
func lineupWarningPlayerIDs(players []Player) []string {
	ids := make([]string, len(players))
	for i, p := range players {
		ids[i] = p.ID
	}
	return ids
}

// lineupWarningTestService builds a notify-ready service (fake clock,
// queue wired but never started) with one week-1 game (kickoff the sole
// N18 window anchor) and players drafted onto team-1, whose seat carries a
// manager email so N18 has an audience.
func lineupWarningTestService(t *testing.T, kickoff time.Time, players []Player) *Service {
	t.Helper()
	svc, _ := newNotifyTestService(t, kickoff, kickoff.Add(-72*time.Hour))
	games := []GameInfo{{ID: "g1", Week: 1, Kickoff: kickoff, Away: "PIT", Home: "NYJ"}}
	svc.SetScheduleSource(func() []GameInfo { return games })
	svc.SetPlayerSource(func() ([]Player, int64, string) { return players, 1, "test" })
	if _, _, err := svc.store.AssignMember("manager@example.com", "Manager One"); err != nil {
		t.Fatal(err)
	}
	draftFixtureOntoTeam1(t, svc, kickoff.Add(-72*time.Hour), lineupWarningPlayerIDs(players))
	return svc
}

// TestLineupWarningSendsInsideWindowWhenLineupWarns pins N18's core trigger:
// inside [firstKickoff-24h, firstKickoff], a team whose effective lineup
// carries at least one warning slot (lineupFixturePlayers' 5-player roster
// leaves several standard-preset slots EMPTY) gets exactly one send,
// recorded under the lineupwarn: key prefix.
func TestLineupWarningSendsInsideWindowWhenLineupWarns(t *testing.T) {
	kickoff := time.Date(2026, 9, 13, 17, 0, 0, 0, time.UTC)
	svc := lineupWarningTestService(t, kickoff, lineupFixturePlayers())

	state := svc.store.Snapshot()
	svc.evalLineupWarnings(state, kickoff.Add(-12*time.Hour)) // inside the window
	state = svc.store.Snapshot()
	if got := sentLogCount(state, "lineupwarn:"); got != 1 {
		t.Fatalf("SentLog lineupwarn: entries = %d, want 1", got)
	}
	if got := svc.notifyQueue.Depth(); got != 1 {
		t.Fatalf("queue depth = %d, want 1", got)
	}

	// A second evaluation still inside the window must not re-send
	// (FirstSend's at-most-once ledger).
	svc.evalLineupWarnings(svc.store.Snapshot(), kickoff.Add(-11*time.Hour))
	if got := svc.notifyQueue.Depth(); got != 1 {
		t.Fatalf("queue depth after a second in-window tick = %d, want still 1", got)
	}
}

func TestLineupWarningSkipsMembersWithoutTeams(t *testing.T) {
	kickoff := time.Date(2026, 9, 13, 17, 0, 0, 0, time.UTC)
	svc := lineupWarningTestService(t, kickoff, lineupFixturePlayers())
	state := svc.store.Snapshot()
	state.Members = map[string]Member{"unseated@example.com": {Email: "unseated@example.com"}}
	svc.evalLineupWarnings(state, kickoff.Add(-time.Hour))
	if got := svc.notifyQueue.Depth(); got != 0 {
		t.Fatalf("unseated member received %d lineup warnings", got)
	}
	if got := sentLogCount(svc.store.Snapshot(), "lineupwarn:"); got != 0 {
		t.Fatalf("unseated member has %d lineup warning records", got)
	}
}

func TestNotifierEvaluatesDueWarningsOnStartup(t *testing.T) {
	kickoff := time.Date(2026, 9, 13, 17, 0, 0, 0, time.UTC)
	svc := lineupWarningTestService(t, kickoff, lineupFixturePlayers())
	svc.now = func() time.Time { return kickoff.Add(-12 * time.Hour) }
	delivered := make(chan notify.Message, 8)
	queue := notify.New(func(m notify.Message) error { delivered <- m; return nil }, nil)
	svc.SetNotifier(queue, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	queue.Start(ctx)
	svc.StartNotifier(ctx)
	timeout := time.NewTimer(3 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case msg := <-delivered:
			if msg.Category == categoryLineups {
				return
			}
		case <-timeout.C:
			t.Fatal("due lineup warning was not sent when notifier started")
		}
	}
}

func TestLineupWarningContent(t *testing.T) {
	kickoff := time.Date(2026, 9, 13, 17, 0, 0, 0, time.UTC)
	svc := lineupWarningTestService(t, kickoff, lineupFixturePlayers())
	message := svc.buildLineupWarning(Member{Email: "manager@example.com"}, EffectiveLineup{}, []lineupProblem{
		{SlotID: "QB", PlayerLabel: "EMPTY", Issue: "EMPTY"},
		{SlotID: "RB1", PlayerLabel: "Player One", Issue: "OUT", Replacement: "Player Two"},
	}, 1, kickoff)
	for _, content := range []string{"QB", "EMPTY", "No eligible bench replacement", "Player One", "OUT", "Replacement: Player Two", "Some slots may remain empty"} {
		if !strings.Contains(message.Text, content) || !strings.Contains(message.HTML, content) {
			t.Errorf("lineup warning missing %q from text or HTML", content)
		}
	}
}

// TestLineupWarningRecordsWithoutSendingPastWindow pins the N2/N3 rule N18
// reuses: once now is past firstKickoff, the key is recorded but nothing
// sends — a stale warning is worse than none.
func TestLineupWarningDoesNotSendAfterLastGameDayStarts(t *testing.T) {
	kickoff := time.Date(2026, 9, 13, 17, 0, 0, 0, time.UTC)
	svc := lineupWarningTestService(t, kickoff, lineupFixturePlayers())

	svc.evalLineupWarnings(svc.store.Snapshot(), kickoff.Add(time.Minute)) // past kickoff
	state := svc.store.Snapshot()
	if got := sentLogCount(state, "lineupwarn:"); got != 0 {
		t.Fatalf("SentLog lineupwarn: entries past the window = %d, want 0", got)
	}
	if got := svc.notifyQueue.Depth(); got != 0 {
		t.Fatalf("queue depth past the window = %d, want 0", got)
	}
}

func TestLineupWarningsRepeatForLaterGameDay(t *testing.T) {
	thursday := time.Date(2026, 9, 10, 20, 15, 0, 0, time.UTC)
	sunday := time.Date(2026, 9, 13, 17, 0, 0, 0, time.UTC)
	svc := lineupWarningTestService(t, thursday, lineupFixturePlayers())
	svc.SetScheduleSource(func() []GameInfo {
		return []GameInfo{
			{ID: "thu", Week: 1, Kickoff: thursday, Away: "PIT", Home: "NYJ"},
			{ID: "sun", Week: 1, Kickoff: sunday, Away: "TB", Home: "DAL"},
			{ID: "sun-late", Week: 1, Kickoff: sunday.Add(3 * time.Hour), Away: "KC", Home: "BUF"},
		}
	})
	svc.evalLineupWarnings(svc.store.Snapshot(), thursday.Add(-time.Hour))
	svc.evalLineupWarnings(svc.store.Snapshot(), sunday.Add(-time.Hour))
	svc.evalLineupWarnings(svc.store.Snapshot(), sunday.Add(-30*time.Minute))
	if got := svc.notifyQueue.Depth(); got != 2 {
		t.Fatalf("game-day reminders = %d, want one Thursday and one Sunday", got)
	}
}

// TestLineupWarningStaysSilentBeforeWindow checks that before
// firstKickoff-24h nothing is recorded at all, so a later tick inside the
// window can still evaluate and fire.
func TestLineupWarningStaysSilentBeforeWindow(t *testing.T) {
	kickoff := time.Date(2026, 9, 13, 17, 0, 0, 0, time.UTC)
	svc := lineupWarningTestService(t, kickoff, lineupFixturePlayers())

	svc.evalLineupWarnings(svc.store.Snapshot(), kickoff.Add(-25*time.Hour)) // before the window opens
	state := svc.store.Snapshot()
	if got := sentLogCount(state, "lineupwarn:"); got != 0 {
		t.Fatalf("SentLog lineupwarn: entries before the window = %d, want 0", got)
	}
	if got := svc.notifyQueue.Depth(); got != 0 {
		t.Fatalf("queue depth before the window = %d, want 0", got)
	}
}

// TestLineupWarningStaysSilentForCleanLineup checks the "send when at
// least one slot warns" condition: lineupFixtureRoster's 11-player roster
// fills every one of the standard preset's 9 starter slots with no bye and
// no injury, so N18 neither sends nor records inside the window — a later
// tick (were the lineup to turn bad) could still fire.
func TestLineupWarningStaysSilentForCleanLineup(t *testing.T) {
	kickoff := time.Date(2026, 9, 13, 17, 0, 0, 0, time.UTC)
	roster := lineupFixtureRoster()
	for i := range roster {
		roster[i].NFLTeam = "PIT" // every player's game already exists in the fixture's one game
		roster[i].ByeWeek = 0
	}
	svc := lineupWarningTestService(t, kickoff, roster)

	svc.evalLineupWarnings(svc.store.Snapshot(), kickoff.Add(-12*time.Hour)) // inside the window
	state := svc.store.Snapshot()
	if got := sentLogCount(state, "lineupwarn:"); got != 0 {
		t.Fatalf("SentLog lineupwarn: entries for a clean lineup = %d, want 0 (no send, no record)", got)
	}
	if got := svc.notifyQueue.Depth(); got != 0 {
		t.Fatalf("queue depth for a clean lineup = %d, want 0", got)
	}
}

// ---------------------------------------------------------------------
// N8 — pickem-reminder (pick'em HQ task)
// ---------------------------------------------------------------------

// pickemReminderTestService builds a notify-ready service (fake clock,
// queue wired but never started) with games attached, mirroring
// lineupWarningTestService's shape for the same reasons.
func pickemReminderTestService(t *testing.T, now time.Time, games []GameInfo) *Service {
	t.Helper()
	svc, _ := newNotifyTestService(t, now.Add(72*time.Hour), now.Add(-72*time.Hour))
	svc.SetScheduleSource(func() []GameInfo { return games })
	return svc
}

// TestPickemReminderSendsForUnpickedGameWithin24h pins N8's due-window
// core: a member who has already picked this season (eligible) with an
// unpicked game due inside 24 hours gets exactly one send, and a second
// evaluation in the same window does not re-send (FirstSend's
// at-most-once ledger — the idempotency half of build item 4's tests).
func TestPickemReminderSendsForUnpickedGameWithin24h(t *testing.T) {
	now := time.Date(2026, 9, 13, 12, 0, 0, 0, time.UTC)
	games := []GameInfo{
		{ID: "g1", Week: 1, Kickoff: now.Add(20 * time.Hour), Away: "PIT", Home: "NYJ"},
	}
	svc := pickemReminderTestService(t, now, games)
	if _, _, err := svc.store.AssignMember("a@example.com", "Alice"); err != nil {
		t.Fatal(err)
	}
	// Prior-season pick makes Alice an eligible, known pick'em participant.
	if err := svc.store.SetPickem("a@example.com", "prior-game", "PIT", now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}

	svc.evalPickemReminders(svc.store.Snapshot(), now)
	state := svc.store.Snapshot()
	if got := sentLogCount(state, "pickem-remind:"); got != 1 {
		t.Fatalf("SentLog pickem-remind: entries = %d, want 1", got)
	}
	if got := svc.notifyQueue.Depth(); got != 1 {
		t.Fatalf("queue depth = %d, want 1", got)
	}

	svc.evalPickemReminders(svc.store.Snapshot(), now.Add(time.Hour))
	if got := svc.notifyQueue.Depth(); got != 1 {
		t.Fatalf("queue depth after a second in-window tick = %d, want still 1", got)
	}
}

// TestPickemReminderStaysSilentMoreThan24hOut checks the due-window's
// other edge: a game more than 24 hours out is not due yet, so a later
// tick can still catch it.
func TestPickemReminderStaysSilentMoreThan24hOut(t *testing.T) {
	now := time.Date(2026, 9, 13, 12, 0, 0, 0, time.UTC)
	games := []GameInfo{
		{ID: "g1", Week: 1, Kickoff: now.Add(48 * time.Hour), Away: "PIT", Home: "NYJ"},
	}
	svc := pickemReminderTestService(t, now, games)
	if _, _, err := svc.store.AssignMember("a@example.com", "Alice"); err != nil {
		t.Fatal(err)
	}
	if err := svc.store.SetPickem("a@example.com", "prior-game", "PIT", now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}

	svc.evalPickemReminders(svc.store.Snapshot(), now)
	if got := svc.notifyQueue.Depth(); got != 0 {
		t.Fatalf("queue depth for a game 48h out = %d, want 0", got)
	}
	if got := sentLogCount(svc.store.Snapshot(), "pickem-remind:"); got != 0 {
		t.Fatalf("SentLog entries for a game 48h out = %d, want 0", got)
	}
}

// TestPickemReminderStaysSilentOncePicked checks that a member with no
// outstanding unpicked game in the due window never sends, even though
// they are otherwise eligible.
func TestPickemReminderStaysSilentOncePicked(t *testing.T) {
	now := time.Date(2026, 9, 13, 12, 0, 0, 0, time.UTC)
	games := []GameInfo{
		{ID: "g1", Week: 1, Kickoff: now.Add(6 * time.Hour), Away: "PIT", Home: "NYJ"},
	}
	svc := pickemReminderTestService(t, now, games)
	if _, _, err := svc.store.AssignMember("a@example.com", "Alice"); err != nil {
		t.Fatal(err)
	}
	if err := svc.store.SetPickem("a@example.com", "g1", "PIT", now); err != nil {
		t.Fatal(err)
	}

	svc.evalPickemReminders(svc.store.Snapshot(), now)
	if got := svc.notifyQueue.Depth(); got != 0 {
		t.Fatalf("queue depth once every due game is picked = %d, want 0", got)
	}
}

// TestPickemReminderGatesFFOnlyMembers pins build item 4's documented
// gating choice: a member who has never made a pick and has not touched
// the pickem preference stays silent, even with an unpicked game due
// within 24 hours — the reminder must never spam a fantasy-only member.
func TestPickemReminderGatesFFOnlyMembers(t *testing.T) {
	now := time.Date(2026, 9, 13, 12, 0, 0, 0, time.UTC)
	games := []GameInfo{
		{ID: "g1", Week: 1, Kickoff: now.Add(6 * time.Hour), Away: "PIT", Home: "NYJ"},
	}
	svc := pickemReminderTestService(t, now, games)
	if _, _, err := svc.store.AssignMember("ffonly@example.com", "FF Only"); err != nil {
		t.Fatal(err)
	}

	svc.evalPickemReminders(svc.store.Snapshot(), now)
	if got := svc.notifyQueue.Depth(); got != 0 {
		t.Fatalf("queue depth for an FF-only member = %d, want 0", got)
	}
	if got := sentLogCount(svc.store.Snapshot(), "pickem-remind:"); got != 0 {
		t.Fatalf("SentLog entries for an FF-only member = %d, want 0", got)
	}
}

// TestPickemReminderExplicitOptInWithoutPriorPicks checks the gate's other
// branch: a member with no pick history who has explicitly turned the
// pickem category on still qualifies (the default-on category setting
// alone does not count — see pickemReminderEligible's doc comment).
func TestPickemReminderExplicitOptInWithoutPriorPicks(t *testing.T) {
	now := time.Date(2026, 9, 13, 12, 0, 0, 0, time.UTC)
	games := []GameInfo{
		{ID: "g1", Week: 1, Kickoff: now.Add(6 * time.Hour), Away: "PIT", Home: "NYJ"},
	}
	svc := pickemReminderTestService(t, now, games)
	if _, _, err := svc.store.AssignMember("optin@example.com", "Opt In"); err != nil {
		t.Fatal(err)
	}
	if err := svc.store.SetNotifyPref("optin@example.com", categoryPickem, true); err != nil {
		t.Fatal(err)
	}

	svc.evalPickemReminders(svc.store.Snapshot(), now)
	if got := svc.notifyQueue.Depth(); got != 1 {
		t.Fatalf("queue depth for an explicit opt-in with no pick history = %d, want 1", got)
	}
}

// TestBuildWaiverResultNeverDisclosesWinningBidToBeatenTeam pins F8: a
// beaten team's N14 notification says only that it was outbid, never the
// amount that beat it (app/help/content.go's documented "never expose
// another team's private bid"). The beaten team's own bid still appears.
func TestBuildWaiverResultNeverDisclosesWinningBidToBeatenTeam(t *testing.T) {
	now := time.Date(2026, 9, 20, 9, 0, 0, 0, time.UTC)
	svc, _ := newNotifyTestService(t, now.Add(-24*time.Hour), now)
	svc.cfg.Waivers.Mode = "faab"
	state := PersistedState{}
	result := WaiverResult{
		Claim:         WaiverClaim{ID: "clm-1", TeamID: "team-2", AddID: "wv-1", Bid: 9},
		Outcome:       "beaten",
		WinningTeamID: "team-7",
		WinningBid:    47,
		Week:          1,
	}
	member := Member{Email: "beaten@example.com", TeamID: "team-2"}
	rn := svc.buildWaiverResult(state, result, member, now)
	if strings.Contains(rn.Subject, "47 FAAB") || strings.Contains(rn.Text, "47 FAAB") || strings.Contains(rn.HTML, "47 FAAB") {
		t.Fatalf("beaten notification discloses the winning bid: subject=%q text=%q", rn.Subject, rn.Text)
	}
	if !strings.Contains(rn.Text, "9 FAAB") {
		t.Fatalf("beaten notification must still show the team's own bid: %q", rn.Text)
	}
}

func TestLineupWarningCatchesNewSundayProblemAfterCleanThursday(t *testing.T) {
	thursday := time.Date(2026, 9, 10, 20, 15, 0, 0, time.UTC)
	sunday := time.Date(2026, 9, 13, 17, 0, 0, 0, time.UTC)
	players := lineupFixtureRoster()
	for i := range players {
		players[i].NFLTeam = "TB"
		players[i].ByeWeek = 0
	}
	svc := lineupWarningTestService(t, thursday, players)
	if err := svc.store.SetLineupSlot("team-1", 1, "QB", players[0].ID, thursday.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	svc.SetScheduleSource(func() []GameInfo {
		return []GameInfo{
			{ID: "thu", Week: 1, Kickoff: thursday, Away: "PIT", Home: "NYJ"},
			{ID: "sun", Week: 1, Kickoff: sunday, Away: "TB", Home: "KC"},
		}
	})
	svc.evalLineupWarnings(svc.store.Snapshot(), thursday.Add(-time.Hour))
	if got := svc.notifyQueue.Depth(); got != 0 {
		t.Fatalf("clean Thursday lineup queued %d warnings", got)
	}
	players[0].Injury = "Out"
	svc.SetPlayerSource(func() ([]Player, int64, string) { return players, 2, "test" })
	svc.evalLineupWarnings(svc.store.Snapshot(), sunday.Add(-time.Hour))
	if got := svc.notifyQueue.Depth(); got != 1 {
		t.Fatalf("new Sunday problem queued %d warnings, want 1", got)
	}
}

func TestLineupActionDeadlineUsesAffectedPlayerLock(t *testing.T) {
	thursday := time.Date(2026, 9, 10, 20, 15, 0, 0, time.UTC)
	sunday := time.Date(2026, 9, 13, 17, 0, 0, 0, time.UTC)
	games := []GameInfo{{Week: 1, Kickoff: thursday, Away: "PIT", Home: "NYJ"}, {Week: 1, Kickoff: sunday, Away: "TB", Home: "KC"}}
	lineup := EffectiveLineup{Week: 1, Slots: []SlotAssignment{
		{Slot: SlotInstance{ID: "QB"}, HasPlayer: true, Player: Player{NFLTeam: "TB"}, WarnInjury: true},
		{Slot: SlotInstance{ID: "RB"}},
	}}
	got, ok := nextProblemPlayerLock(lineup, games, thursday.Add(-time.Hour))
	if !ok || !got.Equal(sunday) {
		t.Fatalf("affected player lock = %v, %v; want Sunday %v", got, ok, sunday)
	}
	lineup.Slots[0].Locked = true
	if got, ok := nextProblemPlayerLock(lineup, games, thursday.Add(time.Hour)); ok {
		t.Fatalf("empty slot invented a deadline: %v", got)
	}
}

func TestLineupWarningSkipsPreDraftEmptyRoster(t *testing.T) {
	kickoff := time.Date(2026, 9, 13, 17, 0, 0, 0, time.UTC)
	svc, _ := newNotifyTestService(t, kickoff, kickoff.Add(-72*time.Hour))
	svc.SetScheduleSource(func() []GameInfo {
		return []GameInfo{{ID: "g1", Week: 1, Kickoff: kickoff, Away: "PIT", Home: "NYJ"}}
	})
	svc.SetPlayerSource(func() ([]Player, int64, string) { return lineupFixturePlayers(), 1, "test" })
	if _, _, err := svc.store.AssignMember("manager@example.com", "Manager One"); err != nil {
		t.Fatal(err)
	}
	// Team is claimed, but no players have been drafted (pre-draft or Pick'em-only league).
	svc.evalLineupWarnings(svc.store.Snapshot(), kickoff.Add(-12*time.Hour))
	if got := svc.notifyQueue.Depth(); got != 0 {
		t.Fatalf("pre-draft empty roster queued %d warnings, want 0", got)
	}
	if got := sentLogCount(svc.store.Snapshot(), "lineupwarn:"); got != 0 {
		t.Fatalf("pre-draft empty roster logged %d lineupwarn entries, want 0", got)
	}
}

func TestLineupWarningSkipsWhenPlayerPoolUnavailableOrUnresolved(t *testing.T) {
	kickoff := time.Date(2026, 9, 13, 17, 0, 0, 0, time.UTC)
	players := lineupFixtureRoster()
	svc := lineupWarningTestService(t, kickoff, players)

	// 1) Unavailable player pool (e.g., startup before first sync or upstream outage).
	svc.SetPlayerSource(func() ([]Player, int64, string) { return nil, 0, "unavailable" })
	svc.evalLineupWarnings(svc.store.Snapshot(), kickoff.Add(-12*time.Hour))
	if got := svc.notifyQueue.Depth(); got != 0 {
		t.Fatalf("unavailable player pool queued %d warnings, want 0", got)
	}

	// 2) Live pool whose IDs do not resolve the team's drafted roster (ID mismatch / partial pool).
	svc.SetPlayerSource(func() ([]Player, int64, string) {
		return []Player{{ID: "unrelated-1", Name: "Other Player", Position: "QB", NFLTeam: "KC"}}, 2, "live"
	})
	svc.evalLineupWarnings(svc.store.Snapshot(), kickoff.Add(-12*time.Hour))
	if got := svc.notifyQueue.Depth(); got != 0 {
		t.Fatalf("unresolved roster queued %d warnings, want 0", got)
	}
}

func TestLineupWarningSkipsClosedWeekByeAndPostFantasyWeeks(t *testing.T) {
	kickoffW1 := time.Date(2026, 9, 13, 17, 0, 0, 0, time.UTC)
	kickoffW2 := kickoffW1.Add(7 * 24 * time.Hour)
	kickoffW3 := kickoffW2.Add(7 * 24 * time.Hour)
	kickoffW18 := kickoffW1.Add(17 * 7 * 24 * time.Hour)

	svc := lineupWarningTestService(t, kickoffW1, lineupFixturePlayers())
	svc.SetScheduleSource(func() []GameInfo {
		return []GameInfo{
			{ID: "g-w1", Week: 1, Kickoff: kickoffW1, Away: "PIT", Home: "NYJ"},
			{ID: "g-w2", Week: 2, Kickoff: kickoffW2, Away: "PIT", Home: "NYJ"},
			{ID: "g-w3", Week: 3, Kickoff: kickoffW3, Away: "PIT", Home: "NYJ"},
			{ID: "g-w18", Week: 18, Kickoff: kickoffW18, Away: "PIT", Home: "NYJ"},
		}
	})

	// Configure a regular-season schedule where Week 1 is finalized, Week 2 is
	// team-1's fantasy BYE, and Week 3 has an open matchup for team-1.
	state := svc.store.Snapshot()
	state.Schedule = &SeasonSchedule{
		Season:    svc.cfg.Season,
		StartWeek: 1,
		Weeks: []ScheduleWeek{
			{Week: 1, Matchups: []LeagueMatchup{{ID: "m1", Week: 1, HomeTeamID: "team-1", AwayTeamID: "team-2", Final: true}}},
			{Week: 2, ByeTeamID: "team-1", Matchups: []LeagueMatchup{{ID: "m2", Week: 2, HomeTeamID: "team-2", AwayTeamID: "team-3"}}},
			{Week: 3, Matchups: []LeagueMatchup{{ID: "m3", Week: 3, HomeTeamID: "team-1", AwayTeamID: "team-3"}}},
		},
	}

	// Closed week (Week 1) must stay silent.
	svc.evalLineupWarnings(state, kickoffW1.Add(-6*time.Hour))
	if got := svc.notifyQueue.Depth(); got != 0 {
		t.Fatalf("closed week queued %d warnings, want 0", got)
	}

	// Fantasy BYE week (Week 2) must stay silent.
	svc.evalLineupWarnings(state, kickoffW2.Add(-6*time.Hour))
	if got := svc.notifyQueue.Depth(); got != 0 {
		t.Fatalf("fantasy BYE week queued %d warnings, want 0", got)
	}

	// Post-fantasy week (Week 18) with no playoff matchup must stay silent.
	svc.evalLineupWarnings(state, kickoffW18.Add(-6*time.Hour))
	if got := svc.notifyQueue.Depth(); got != 0 {
		t.Fatalf("post-fantasy week without playoff matchup queued %d warnings, want 0", got)
	}

	// Open regular-season week (Week 3) must still warn.
	svc.evalLineupWarnings(state, kickoffW3.Add(-6*time.Hour))
	if got := svc.notifyQueue.Depth(); got != 1 {
		t.Fatalf("open regular-season week queued %d warnings, want 1", got)
	}

	// Active non-bye playoff matchup covering Week 18 must warn.
	state.Playoffs = &PlayoffState{
		Matchups: []PlayoffMatchup{
			{ID: "p1", Week: 18, HomeTeamID: "team-1", AwayTeamID: "team-2", Final: false},
		},
	}
	svc.evalLineupWarnings(state, kickoffW18.Add(-6*time.Hour))
	if got := svc.notifyQueue.Depth(); got != 2 {
		t.Fatalf("active playoff matchup queued total %d warnings, want 2", got)
	}
}

func TestPickemReminderFiresPreThursdayAndSaturdayEvening(t *testing.T) {
	loc, err := time.LoadLocation(DefaultDraftTZ)
	if err != nil {
		t.Fatal(err)
	}
	thuKick := time.Date(2026, 9, 10, 20, 15, 0, 0, loc) // Thu 8:15 PM ET
	sunEarly := time.Date(2026, 9, 13, 13, 0, 0, 0, loc) // Sun 1:00 PM ET
	sunLate := time.Date(2026, 9, 13, 16, 25, 0, 0, loc) // Sun 4:25 PM ET
	monKick := time.Date(2026, 9, 14, 20, 15, 0, 0, loc) // Mon 8:15 PM ET
	games := []GameInfo{
		{ID: "thu", Week: 1, Kickoff: thuKick.UTC(), Away: "PIT", Home: "NYJ"},
		{ID: "sun1", Week: 1, Kickoff: sunEarly.UTC(), Away: "TB", Home: "KC"},
		{ID: "sun2", Week: 1, Kickoff: sunLate.UTC(), Away: "BUF", Home: "SF"},
		{ID: "mon", Week: 1, Kickoff: monKick.UTC(), Away: "DAL", Home: "PHI"},
	}

	wedNight := time.Date(2026, 9, 9, 21, 0, 0, 0, loc) // Wed 9:00 PM ET (23h15m before TNF)
	svc := pickemReminderTestService(t, wedNight.UTC(), games)
	if _, _, err := svc.store.AssignMember("alice@example.com", "Alice"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.store.AssignMember("bob@example.com", "Bob"); err != nil {
		t.Fatal(err)
	}
	// Prior pick qualifies both Alice and Bob for Pick'em reminders.
	for _, email := range []string{"alice@example.com", "bob@example.com"} {
		if err := svc.store.SetPickem(email, "prior-game", "PIT", wedNight.Add(-48*time.Hour).UTC()); err != nil {
			t.Fatal(err)
		}
	}

	// Stage 1: Wednesday night (within 24h of TNF) notifies both Alice and Bob once.
	svc.evalPickemReminders(svc.store.Snapshot(), wedNight.UTC())
	if got := svc.notifyQueue.Depth(); got != 2 {
		t.Fatalf("pre-Thursday queue depth = %d, want 2", got)
	}
	aliceEarlyKey := keyPickemRemind(strconv.Itoa(svc.cfg.Season), 1, "alice@example.com")
	earlyOutbox := svc.store.Snapshot().NotificationOutbox[aliceEarlyKey]
	earlyFlat := strings.Join(strings.Fields(earlyOutbox.Message.Text), " ")
	if !strings.Contains(earlyFlat, "1 early game on your week-1 slate kicks off within 24 hours (4 total games still unpicked this week).") {
		t.Fatalf("pre-Thursday email should mention early opener and total remaining weekly games, got:\n%s", earlyOutbox.Message.Text)
	}

	// Thursday morning: second tick must not duplicate Stage 1.
	thuMorning := time.Date(2026, 9, 10, 10, 0, 0, 0, loc)
	svc.evalPickemReminders(svc.store.Snapshot(), thuMorning.UTC())
	if got := svc.notifyQueue.Depth(); got != 2 {
		t.Fatalf("duplicate pre-Thursday queue depth = %d, want still 2", got)
	}

	// Bob completes his weekend picks on Friday; Alice leaves Sun/Mon unpicked.
	friNoon := time.Date(2026, 9, 11, 12, 0, 0, 0, loc)
	for _, id := range []string{"sun1", "sun2", "mon"} {
		if err := svc.store.SetPickem("bob@example.com", id, "HOME", friNoon.UTC()); err != nil {
			t.Fatal(err)
		}
	}

	// Saturday 1:00 PM ET (before 6:00 PM ET): Saturday-evening reminder must wait.
	satAfternoon := time.Date(2026, 9, 12, 13, 0, 0, 0, loc)
	svc.evalPickemReminders(svc.store.Snapshot(), satAfternoon.UTC())
	if got := svc.notifyQueue.Depth(); got != 2 {
		t.Fatalf("Saturday 1pm queue depth = %d, want still 2 (waits for Saturday evening)", got)
	}

	// Saturday 6:05 PM ET: Alice gets the Saturday-evening reminder; Bob stays silent.
	satEvening := time.Date(2026, 9, 12, 18, 5, 0, 0, loc)
	svc.evalPickemReminders(svc.store.Snapshot(), satEvening.UTC())
	if got := svc.notifyQueue.Depth(); got != 3 {
		t.Fatalf("Saturday evening queue depth = %d, want 3 (only Alice)", got)
	}
	aliceSatKey := keyPickemRemindStage(strconv.Itoa(svc.cfg.Season), 1, "sat", "alice@example.com")
	satOutbox, ok := svc.store.Snapshot().NotificationOutbox[aliceSatKey]
	if !ok {
		t.Fatalf("missing Saturday-evening outbox entry %q", aliceSatKey)
	}
	if !strings.Contains(satOutbox.Message.Subject, "3 games left for Sunday") {
		t.Fatalf("Saturday-evening subject = %q, want 3 games left for Sunday", satOutbox.Message.Subject)
	}
	if !strings.Contains(satOutbox.Message.Text, "LOCK IN YOUR SUNDAY SLATE.") {
		t.Fatalf("Saturday-evening text missing headline, got:\n%s", satOutbox.Message.Text)
	}
	bobSatKey := keyPickemRemindStage(strconv.Itoa(svc.cfg.Season), 1, "sat", "bob@example.com")
	if _, exists := svc.store.Snapshot().SentLog[bobSatKey]; exists {
		t.Fatalf("Bob already picked all weekend games and must not receive %q", bobSatKey)
	}

	// Sunday morning: Alice must not receive a duplicate Stage 2 reminder.
	sunMorning := time.Date(2026, 9, 13, 10, 0, 0, 0, loc)
	svc.evalPickemReminders(svc.store.Snapshot(), sunMorning.UTC())
	if got := svc.notifyQueue.Depth(); got != 3 {
		t.Fatalf("duplicate Saturday-evening queue depth = %d, want still 3", got)
	}
}
