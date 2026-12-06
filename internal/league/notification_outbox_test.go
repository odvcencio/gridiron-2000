package league

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"gridiron-2000/internal/notify"
)

func TestNotificationOutboxSurvivesRestartAndRecordsAcceptance(t *testing.T) {
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "state.json")
	store := NewStore(path)
	msg := notify.Message{Key: "event:1", To: "a@example.com", Subject: "A", Text: "Body", HTML: "<p>Body</p>", Durable: true}
	if created, err := store.recordNotification(msg, now, now.Add(time.Hour)); err != nil || !created {
		t.Fatalf("record = %v, %v", created, err)
	}
	reloaded := NewStore(path)
	if got := reloaded.Snapshot().NotificationOutbox[msg.Key]; got.State != "pending" || got.Message.Text != "Body" {
		t.Fatalf("after restart: %+v", got)
	}
	if created, err := reloaded.recordNotification(msg, now, now.Add(time.Hour)); err != nil || created {
		t.Fatalf("duplicate = %v, %v", created, err)
	}
	received := make(chan notify.Message, 1)
	queue := notify.New(func(m notify.Message) error { received <- m; return nil }, nil)
	svc := &Service{store: reloaded, now: func() time.Time { return now }}
	svc.SetNotifier(queue, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	queue.Start(ctx)
	svc.replayNotifications(now)
	select {
	case m := <-received:
		if m.Key != msg.Key {
			t.Fatalf("delivered %q", m.Key)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("persisted message was not replayed")
	}
	if left := queue.Drain(time.Second); left != 0 {
		t.Fatalf("drain = %d", left)
	}
	if got := NewStore(path).Snapshot().NotificationOutbox[msg.Key]; got.State != "accepted" || got.Message.Text != "" || got.Message.HTML != "" {
		t.Fatalf("persisted receipt = %+v, want accepted without retained bodies", got)
	}
}

func TestNotificationOutboxRetryExpiryAndInterruptedSMTP(t *testing.T) {
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	for _, safe := range []bool{false, true} {
		t.Run(map[bool]string{false: "smtp", true: "idempotent"}[safe], func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.json")
			store := NewStore(path)
			msg := notify.Message{Key: "event:1", To: "a@example.com"}
			if _, err := store.recordNotification(msg, now, now.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			if ok, err := store.beginNotification(msg.Key, now, safe); err != nil || !ok {
				t.Fatalf("begin = %v %v", ok, err)
			}
			restarted := NewStore(path)
			if err := restarted.recoverNotifications(now.Add(time.Minute), safe); err != nil {
				t.Fatal(err)
			}
			want := "unknown"
			if safe {
				want = "pending"
			}
			if got := restarted.Snapshot().NotificationOutbox[msg.Key].State; got != want {
				t.Fatalf("state = %s, want %s", got, want)
			}
			if !safe {
				return
			}
			if ok, err := restarted.beginNotification(msg.Key, now.Add(time.Minute), safe); err != nil || !ok {
				t.Fatalf("retry begin = %v %v", ok, err)
			}
			if err := restarted.finishNotification(msg.Key, now.Add(time.Minute), errors.New("provider unavailable")); err != nil {
				t.Fatal(err)
			}
			if ok, err := restarted.beginNotification(msg.Key, now.Add(time.Minute+10*time.Second), safe); err != nil || ok {
				t.Fatalf("early retry = %v %v", ok, err)
			}
			if ok, err := restarted.beginNotification(msg.Key, now.Add(2*time.Hour), safe); err != nil || ok {
				t.Fatalf("expired retry = %v %v", ok, err)
			}
			if got := restarted.Snapshot().NotificationOutbox[msg.Key].State; got != "expired" {
				t.Fatalf("state = %s, want expired", got)
			}
		})
	}
}

func TestNotificationOutboxReportsExplicitProviderRejection(t *testing.T) {
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	store := NewStore(filepath.Join(t.TempDir(), "state.json"))
	message := notify.Message{Key: "event:rejected", To: "a@example.com"}
	if _, err := store.recordNotification(message, now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.beginNotification(message.Key, now, true); err != nil || !ok {
		t.Fatalf("begin = %v, %v", ok, err)
	}
	if err := store.finishNotification(message.Key, now, notify.Rejected(errors.New("invalid address"))); err != nil {
		t.Fatal(err)
	}
	if got := store.Snapshot().NotificationOutbox[message.Key].State; got != "failed" {
		t.Fatalf("state = %q, want failed", got)
	}
	if ok, err := store.beginNotification(message.Key, now.Add(time.Minute), true); err != nil || ok {
		t.Fatalf("rejected message retried: %v, %v", ok, err)
	}
}

func TestNotificationOutboxDoesNotReplayInterruptedSMTPAfterProviderChange(t *testing.T) {
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	store := NewStore(filepath.Join(t.TempDir(), "state.json"))
	message := notify.Message{Key: "event:smtp", To: "a@example.com"}
	if _, err := store.recordNotification(message, now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.beginNotification(message.Key, now, false); err != nil || !ok {
		t.Fatalf("begin = %v, %v", ok, err)
	}
	if err := store.recoverNotifications(now.Add(time.Minute), true); err != nil {
		t.Fatal(err)
	}
	if got := store.Snapshot().NotificationOutbox[message.Key].State; got != "unknown" {
		t.Fatalf("state after switching providers = %q, want unknown", got)
	}
}

func TestFullWorkerBufferReplaysPersistedEmailAfterRestart(t *testing.T) {
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	svc, _ := newNotifyTestService(t, now.Add(time.Hour), now)
	full := notify.New(func(notify.Message) error { return nil }, nil)
	for full.Enqueue(notify.Message{Key: "prefill"}) != notify.EnqueueDropped {
	}
	svc.SetNotifier(full, true)
	member := Member{Email: "a@example.com"}
	state := svc.store.Snapshot()
	receipt := svc.recordAndSend(state, member.Email, categoryBroadcast, "broadcast:full:a@example.com", now, func() renderedNotification {
		return svc.buildAnnouncement(Announcement{ID: "full", Body: "A saved note."}, member)
	})
	if receipt.Queued != 1 {
		t.Fatalf("receipt = %+v, want durable queue acceptance", receipt)
	}
	reopened := NewStore(svc.store.filePath)
	if got := reopened.Snapshot().NotificationOutbox["broadcast:full:a@example.com"].State; got != "pending" {
		t.Fatalf("restarted state = %q", got)
	}
	delivered := make(chan notify.Message, 1)
	queue := notify.New(func(m notify.Message) error { delivered <- m; return nil }, nil)
	restarted := &Service{store: reopened, now: func() time.Time { return now }}
	restarted.SetNotifier(queue, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	queue.Start(ctx)
	restarted.replayNotifications(now)
	select {
	case <-delivered:
	case <-time.After(3 * time.Second):
		t.Fatal("persisted message did not replay")
	}
	if left := queue.Drain(time.Second); left != 0 {
		t.Fatalf("drain = %d", left)
	}
	if got := reopened.Snapshot().NotificationOutbox["broadcast:full:a@example.com"].State; got != "accepted" {
		t.Fatalf("state = %q", got)
	}
}

func TestOutboxReplayDoesNotRecoverAnActiveDelivery(t *testing.T) {
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	store := NewStore(filepath.Join(t.TempDir(), "state.json"))
	message := notify.Message{Key: "event:active", To: "a@example.com", Durable: true}
	if _, err := store.recordNotification(message, now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	queue := notify.New(func(notify.Message) error { close(started); <-release; return nil }, nil)
	svc := &Service{store: store, now: func() time.Time { return now }}
	svc.SetNotifier(queue, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	queue.Start(ctx)
	svc.replayNotifications(now)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("send did not start")
	}
	svc.replayNotifications(now)
	if got := store.Snapshot().NotificationOutbox[message.Key].State; got != "sending" {
		t.Fatalf("active delivery state = %q", got)
	}
	close(release)
	if left := queue.Drain(time.Second); left != 0 {
		t.Fatalf("drain = %d", left)
	}
	if got := store.Snapshot().NotificationOutbox[message.Key].State; got != "accepted" {
		t.Fatalf("finished delivery state = %q", got)
	}
}

func TestNotificationMailHealthUsesOutcomesNotLedgerCounts(t *testing.T) {
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	svc, _ := newNotifyTestService(t, now.Add(time.Hour), now)
	for _, state := range []string{"pending", "retry", "failed", "unknown", "accepted", "expired"} {
		message := notify.Message{Key: "health:" + state, To: "a@example.com"}
		if _, err := svc.store.recordNotification(message, now, now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if state == "pending" {
			continue
		}
		if ok, err := svc.store.beginNotification(message.Key, now, true); err != nil || !ok {
			t.Fatalf("begin %s: %v %v", state, ok, err)
		}
		var deliveryErr error
		switch state {
		case "retry":
			deliveryErr = errors.New("temporary")
		case "failed":
			deliveryErr = notify.Rejected(errors.New("rejected"))
		case "unknown":
			deliveryErr = notify.Permanent(errors.New("unknown"))
		case "expired":
			deliveryErr = errors.New("temporary")
		}
		if err := svc.store.finishNotification(message.Key, now, deliveryErr); err != nil {
			t.Fatal(err)
		}
		if state == "expired" {
			if ok, err := svc.store.beginNotification(message.Key, now.Add(2*time.Hour), true); err != nil || ok {
				t.Fatalf("expire: %v %v", ok, err)
			}
		}
	}
	if _, err := svc.store.FirstSend("skipped:not-delivered", now); err != nil {
		t.Fatal(err)
	}
	health := svc.notifyMailMap(now)
	for _, key := range []string{"pending", "retrying", "failed", "unknown", "accepted_today", "expired", "sent_today"} {
		if health[key] != 1 {
			t.Errorf("%s = %v, want 1", key, health[key])
		}
	}
}

func TestNotificationOutboxExponentialBackoffAndMaxAttempts(t *testing.T) {
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	store := NewStore(filepath.Join(t.TempDir(), "state.json"))
	msg := notify.Message{Key: "event:backoff", To: "a@example.com"}
	if _, err := store.recordNotification(msg, now, now.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}

	wantDelays := []time.Duration{
		30 * time.Second,
		time.Minute,
		2 * time.Minute,
		5 * time.Minute,
		15 * time.Minute,
		30 * time.Minute,
	}
	cur := now
	for attempt := 1; attempt <= outboxMaxAttempts; attempt++ {
		if ok, err := store.beginNotification(msg.Key, cur, true); err != nil || !ok {
			t.Fatalf("attempt %d begin = %v, %v; want true, nil", attempt, ok, err)
		}
		if err := store.finishNotification(msg.Key, cur, errors.New("503 upstream")); err != nil {
			t.Fatalf("attempt %d finish: %v", attempt, err)
		}
		got := store.Snapshot().NotificationOutbox[msg.Key]
		if attempt == outboxMaxAttempts {
			if got.State != "failed" {
				t.Fatalf("attempt %d state = %q, want failed", attempt, got.State)
			}
			if !got.NextAttempt.IsZero() {
				t.Fatalf("terminal failed entry retained NextAttempt = %v", got.NextAttempt)
			}
			if ok, err := store.beginNotification(msg.Key, cur.Add(time.Hour), true); err != nil || ok {
				t.Fatalf("terminal failed entry retried: %v, %v", ok, err)
			}
			break
		}
		if got.State != "retry" {
			t.Fatalf("attempt %d state = %q, want retry", attempt, got.State)
		}
		wantDelay := wantDelays[len(wantDelays)-1]
		if attempt-1 < len(wantDelays) {
			wantDelay = wantDelays[attempt-1]
		}
		if gotDelay := got.NextAttempt.Sub(cur); gotDelay != wantDelay {
			t.Fatalf("attempt %d backoff = %v, want %v", attempt, gotDelay, wantDelay)
		}
		if ok, err := store.beginNotification(msg.Key, got.NextAttempt.Add(-time.Second), true); err != nil || ok {
			t.Fatalf("attempt %d started before NextAttempt: %v, %v", attempt, ok, err)
		}
		cur = got.NextAttempt
	}
}

func TestOutboxDueWorkSkipsIdleAndFindsDueAndSending(t *testing.T) {
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	store := NewStore(filepath.Join(t.TempDir(), "state.json"))

	// Empty outbox returns nothing.
	sending, due := store.outboxDueWork(now)
	if len(sending) != 0 || len(due) != 0 {
		t.Fatalf("empty outboxDueWork = (%d, %d), want (0, 0)", len(sending), len(due))
	}

	// Accepted entry is ignored.
	doneMsg := notify.Message{Key: "event:done", To: "a@example.com"}
	if _, err := store.recordNotification(doneMsg, now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.beginNotification(doneMsg.Key, now, true); err != nil {
		t.Fatal(err)
	}
	if err := store.finishNotification(doneMsg.Key, now, nil); err != nil {
		t.Fatal(err)
	}
	sending, due = store.outboxDueWork(now)
	if len(sending) != 0 || len(due) != 0 {
		t.Fatalf("accepted-only outboxDueWork = (%d, %d), want (0, 0)", len(sending), len(due))
	}

	// Pending and sending entries are partitioned accurately.
	dueMsg := notify.Message{Key: "event:due", To: "a@example.com"}
	inFlightMsg := notify.Message{Key: "event:inflight", To: "a@example.com"}
	if _, err := store.recordNotification(dueMsg, now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.recordNotification(inFlightMsg, now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.beginNotification(inFlightMsg.Key, now, true); err != nil || !ok {
		t.Fatalf("begin inflight = %v, %v", ok, err)
	}
	sending, due = store.outboxDueWork(now)
	if len(sending) != 1 || sending[0] != inFlightMsg.Key {
		t.Fatalf("sendingKeys = %v, want [%s]", sending, inFlightMsg.Key)
	}
	if len(due) != 1 || due[0].Message.Key != dueMsg.Key {
		t.Fatalf("due = %+v, want [%s]", due, dueMsg.Key)
	}
}
