package league

import (
	"context"
	"errors"
	"log"
	"sort"
	"strings"
	"time"

	"gridiron-2000/internal/notify"
)

const outboxMaxAttempts = 12

// outboxRetryDelay backs off transient provider failures from 30s up to 30m so
// an outage does not hammer the mail provider or SQLite every 30 seconds for
// the entire expiry window.
func outboxRetryDelay(attempts int) time.Duration {
	switch {
	case attempts <= 1:
		return 30 * time.Second
	case attempts == 2:
		return time.Minute
	case attempts == 3:
		return 2 * time.Minute
	case attempts == 4:
		return 5 * time.Minute
	case attempts == 5:
		return 15 * time.Minute
	default:
		return 30 * time.Minute
	}
}

// NotificationDelivery is a durable record of one email's transport state.
// Accepted means the configured provider accepted the request; inbox delivery
// needs provider delivery events and is not inferred here.
type NotificationDelivery struct {
	Message     notify.Message `json:"message"`
	State       string         `json:"state"` // pending, sending, retry, accepted, failed, unknown, expired
	CreatedAt   time.Time      `json:"createdAt"`
	UpdatedAt   time.Time      `json:"updatedAt"`
	ExpiresAt   time.Time      `json:"expiresAt"`
	NextAttempt time.Time      `json:"nextAttempt,omitzero"`
	Attempts    int            `json:"attempts"`
	ReplaySafe  bool           `json:"replaySafe,omitempty"`
	LastError   string         `json:"lastError,omitempty"`
}

// recordNotification persists the deduplication key and message atomically.
func (s *Store) recordNotification(m notify.Message, now, expires time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writeErrorLocked(); err != nil {
		return false, err
	}
	if _, ok := s.state.SentLog[m.Key]; ok {
		return false, nil
	}
	if s.state.SentLog == nil {
		s.state.SentLog = map[string]time.Time{}
	}
	if s.state.NotificationOutbox == nil {
		s.state.NotificationOutbox = map[string]NotificationDelivery{}
	}
	m.Durable = true
	s.state.SentLog[m.Key] = now.UTC()
	s.state.NotificationOutbox[m.Key] = NotificationDelivery{Message: m, State: "pending", CreatedAt: now.UTC(), UpdatedAt: now.UTC(), ExpiresAt: expires.UTC()}
	if err := s.persistLocked(colSentLog, colScalars); err != nil {
		delete(s.state.SentLog, m.Key)
		delete(s.state.NotificationOutbox, m.Key)
		return false, err
	}
	return true, nil
}

func (s *Store) beginNotification(key string, now time.Time, replaySafe bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writeErrorLocked(); err != nil {
		return false, err
	}
	old, ok := s.state.NotificationOutbox[key]
	if !ok || (old.State != "pending" && old.State != "retry") || now.Before(old.NextAttempt) {
		return false, nil
	}
	next := old
	next.UpdatedAt = now.UTC()
	if !old.ExpiresAt.IsZero() && !now.Before(old.ExpiresAt) {
		next.State = "expired"
		next.Message.Text, next.Message.HTML = "", ""
	} else {
		next.State = "sending"
		next.Attempts++
		next.ReplaySafe = replaySafe
	}
	s.state.NotificationOutbox[key] = next
	if err := s.persistLocked(colScalars); err != nil {
		s.state.NotificationOutbox[key] = old
		return false, err
	}
	return next.State == "sending", nil
}

func (s *Store) finishNotification(key string, now time.Time, deliveryErr error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writeErrorLocked(); err != nil {
		return err
	}
	old, ok := s.state.NotificationOutbox[key]
	if !ok || old.State != "sending" {
		return nil
	}
	next := old
	next.UpdatedAt = now.UTC()
	switch {
	case deliveryErr == nil:
		next.State = "accepted"
		next.LastError = ""
		// Accepted messages need only their receipt; dropping rendered bodies
		// keeps the persisted outbox small and reduces retained content.
		next.Message.Text, next.Message.HTML = "", ""
	case errors.Is(deliveryErr, notify.ErrRejected):
		next.State = "failed"
		next.LastError = deliveryErr.Error()
	case errors.Is(deliveryErr, notify.ErrPermanent):
		// SMTP may have accepted DATA before reporting a failure. Do not
		// automatically resend and risk duplicate communications.
		next.State = "unknown"
		next.LastError = deliveryErr.Error()
	default:
		next.LastError = deliveryErr.Error()
		if next.Attempts >= outboxMaxAttempts {
			next.State = "failed"
			next.NextAttempt = time.Time{}
		} else {
			next.State = "retry"
			next.NextAttempt = now.Add(outboxRetryDelay(next.Attempts)).UTC()
		}
	}
	s.state.NotificationOutbox[key] = next
	if err := s.persistLocked(colScalars); err != nil {
		s.state.NotificationOutbox[key] = old
		return err
	}
	return nil
}

// recoverNotifications handles an interrupted in-flight request. Idempotent
// transports may retry while their key is valid; SMTP's outcome is unknown.
func (s *Store) recoverNotifications(now time.Time, replaySafe bool, keys ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writeErrorLocked(); err != nil {
		return err
	}
	before := make(map[string]NotificationDelivery)
	for key, old := range s.state.NotificationOutbox {
		if old.State != "sending" {
			continue
		}
		if len(keys) > 0 && key != keys[0] {
			continue
		}
		before[key] = old
		next := old
		next.UpdatedAt = now.UTC()
		if replaySafe && old.ReplaySafe && now.Sub(old.CreatedAt) < 24*time.Hour && (old.ExpiresAt.IsZero() || now.Before(old.ExpiresAt)) {
			next.State = "pending"
		} else {
			next.State = "unknown"
			next.LastError = "Delivery was interrupted; provider acceptance is unknown."
		}
		s.state.NotificationOutbox[key] = next
	}
	if len(before) == 0 {
		return nil
	}
	if err := s.persistLocked(colScalars); err != nil {
		for key, old := range before {
			s.state.NotificationOutbox[key] = old
		}
		return err
	}
	return nil
}

func (s *Service) notificationExpiry(category, key string, state PersistedState, now time.Time) time.Time {
	if strings.HasPrefix(key, "onclock:") && !state.ClockDeadline.IsZero() {
		return state.ClockDeadline
	}
	if category == categoryDraftReminders {
		if at := s.EffectiveDraftAt(state); at.After(now) {
			return at
		}
	}
	if category == categoryDraftLive {
		return now.Add(5 * time.Minute)
	}
	if category == categoryLineups {
		return now.Add(24 * time.Hour)
	}
	return now.Add(48 * time.Hour)
}

// outboxDueWork inspects the outbox under a read lock without cloning the
// entire league state. The 5-second outbox poller calls this so an idle league
// allocates nothing and avoids full Snapshot copies.
func (s *Store) outboxDueWork(now time.Time) (sendingKeys []string, due []NotificationDelivery) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for key, delivery := range s.state.NotificationOutbox {
		switch delivery.State {
		case "sending":
			sendingKeys = append(sendingKeys, key)
		case "pending", "retry":
			if !now.Before(delivery.NextAttempt) {
				due = append(due, delivery)
			}
		}
	}
	return sendingKeys, due
}

func (s *Service) replayNotifications(now time.Time) {
	queue, enabled := s.notificationTransport()
	if queue == nil || !enabled {
		return
	}
	sendingKeys, pending := s.store.outboxDueWork(now)
	recovered := false
	for _, key := range sendingKeys {
		if !queue.ContainsDurable(key) {
			if err := s.store.recoverNotifications(now, queue.ReplaySafe(), key); err != nil {
				log.Printf("notify: reconcile interrupted outcome: key=%s err=%v", key, err)
			} else {
				recovered = true
			}
		}
	}
	if recovered {
		_, pending = s.store.outboxDueWork(now)
	}
	if len(pending) == 0 {
		return
	}
	sort.Slice(pending, func(i, j int) bool {
		if pending[i].Message.Urgent != pending[j].Message.Urgent {
			return pending[i].Message.Urgent
		}
		return pending[i].CreatedAt.Before(pending[j].CreatedAt)
	})
	for _, delivery := range pending {
		if queue.Enqueue(delivery.Message) == notify.EnqueueDropped {
			return
		}
	}
}

// RecoverNotificationOutbox must run before the delivery worker starts, so
// it cannot mistake a new in-flight send for one interrupted by a restart.
func (s *Service) RecoverNotificationOutbox() {
	queue, enabled := s.notificationTransport()
	if queue == nil || !enabled {
		return
	}
	if err := s.store.recoverNotifications(s.clock(), queue.ReplaySafe()); err != nil {
		log.Printf("notify: outbox recovery: %v", err)
	}
}

// StartNotificationOutbox retries due persisted messages after recovery.
func (s *Service) StartNotificationOutbox(ctx context.Context) {
	queue, enabled := s.notificationTransport()
	if queue == nil || !enabled {
		return
	}
	s.replayNotifications(s.clock())
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.replayNotifications(s.clock())
			}
		}
	}()
}
