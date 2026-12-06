// Package notify is the bounded, throttled email delivery worker. Durable
// messages use outbox hooks; other callers retain the retry-once queue.
package notify

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"gridiron-2000/internal/loopguard"
)

// queueCapacity bounds the FIFO. 256 covers a full league-wide send burst
// forty times over (spec section 6.1); Enqueue on a full queue drops the
// message and logs it rather than blocking the caller.
const queueCapacity = 256
const urgentQueueCapacity = 64

const (
	// sendThrottle is the worker's pause between messages, keeping the
	// send rate under Resend's documented default of 2 req/s.
	sendThrottle = 600 * time.Millisecond
	// retryDelay is the pause before a failed send's one retry.
	retryDelay = 30 * time.Second
)

// ErrPermanent is the sentinel errors.Is detects on an error Permanent has
// wrapped (finding M3). Callers should not compare it directly; call
// errors.Is(err, ErrPermanent).
var ErrPermanent = errors.New("notify: permanent delivery error")

// ErrRejected means the provider explicitly rejected the message, rather
// than returning an ambiguous transport failure.
var ErrRejected = errors.New("notify: provider rejected message")

func Rejected(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %v", ErrRejected, err)
}

// permanentError marks a delivery error Queue.deliver must not retry.
type permanentError struct{ err error }

func (p *permanentError) Error() string        { return p.err.Error() }
func (p *permanentError) Unwrap() error        { return p.err }
func (p *permanentError) Is(target error) bool { return target == ErrPermanent }

// Permanent marks err as one Queue.deliver must not retry (design spec
// section 6.3; finding M3): some transports can fail after the message was
// already accepted (for example SMTP's DATA/QUIT sequence), so retrying
// blindly risks a duplicate. A Sender wraps only the failures its own
// transport cannot safely retry — a transport protected by an
// idempotency key (Resend) should leave its errors unwrapped, since those
// stay safely retryable. Permanent(nil) returns nil.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &permanentError{err: err}
}

// Message is one fully rendered email plus its ledger key.
type Message struct {
	Key      string // idempotency key; also the Resend Idempotency-Key
	Category string // catalog category, for tags and logs
	To       string
	Subject  string
	Text     string
	HTML     string
	Durable  bool // delivery state is owned by the configured outbox hooks
	Urgent   bool // deadline-sensitive messages use a reserved worker buffer
}

// Sender delivers one message. The league package wires mailer.Config's
// send call here.
type Sender func(Message) error

// EnqueueResult reports what happened when a message was offered to the
// bounded queue. Queued means the message was accepted into the FIFO; Dropped
// means the FIFO was full and the message was not accepted. Delivery is still
// asynchronous, so Queued is deliberately not a delivery receipt.
type EnqueueResult string

const (
	EnqueueQueued  EnqueueResult = "queued"
	EnqueueDropped EnqueueResult = "dropped"
)

// Accepted reports whether the message entered the queue.
func (r EnqueueResult) Accepted() bool { return r == EnqueueQueued }

// sleeper pauses for d or returns early when ctx is done, reporting which
// happened (true: the full duration elapsed; false: ctx ended the wait
// early). New wires the real, context-aware implementation; tests inject a
// fake that records the requested duration without actually blocking
// (spec section 9: "no sleeps in tests"). Both the throttle and the
// retry-once delay call it, so a bounded shutdown drain (finding m1) can
// cut either wait short instead of leaving deliver stuck in an up-to-30s
// retry sleep after the caller has given up waiting.
type sleeper func(ctx context.Context, d time.Duration) bool

// realSleep is the production sleeper: it blocks for d or until ctx is
// done, whichever comes first.
func realSleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// Queue is a bounded FIFO with one worker. Durable messages that cannot fit
// remain in the outbox; their retry timing is managed independently so one
// failure does not block other mail. Non-durable messages retain the original
// in-memory retry-once behavior.
type Queue struct {
	send Sender
	logf func(string, ...any)

	queue     chan Message
	urgent    chan Message
	startOnce sync.Once
	// started reports whether Start has run. Enqueue reads it to log a
	// one-time warning when a message arrives before the worker exists
	// (finding m2): silent, unbounded buffering with zero operator
	// visibility until the queue eventually filled was the complaint: the
	// message still buffers (a queue that is about to Start must not lose
	// it), but the operator now finds out immediately, not 256 messages
	// later.
	started         atomic.Bool
	warnedUnstarted atomic.Bool
	// outstanding counts every message Enqueue has successfully buffered
	// but deliver has not yet finished with (including any retry wait). It
	// is incremented before publishing to the channel and
	// decremented only after delivery completes, so there is no window
	// where a message is neither "in the channel" nor "counted in
	// flight" — the gap len(queue)+inFlight would have between a channel
	// receive and a separate increment. Drain (finding m1) polls it to
	// know when every already-enqueued message has been accounted for.
	outstanding atomic.Int32

	mu          sync.Mutex
	lastError   string
	lastErrorAt time.Time
	hookMu      sync.Mutex
	before      func(Message) (bool, error)
	after       func(Message, error)
	replaySafe  bool
	queuedKeys  map[string]bool

	// now and sleep are the injectable clock seam (mirrors league.Service's
	// now field): tests replace them with a fake so the throttle and retry
	// timing are deterministic and no test sleeps in wall-clock time.
	now   func() time.Time
	sleep sleeper
}

// New builds a Queue. send delivers one message; logf records drops and
// failures (the caller typically wires log.Printf).
func New(send Sender, logf func(string, ...any)) *Queue {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Queue{
		send:       send,
		logf:       logf,
		queue:      make(chan Message, queueCapacity),
		urgent:     make(chan Message, urgentQueueCapacity),
		queuedKeys: make(map[string]bool),
		now:        time.Now,
		sleep:      realSleep,
	}
}

// SetOutboxHooks connects durable messages to their persisted lifecycle.
// Configure before starting the queue. replaySafe means the transport can
// safely retry an interrupted send using the message's idempotency key.
func (q *Queue) SetOutboxHooks(before func(Message) (bool, error), after func(Message, error), replaySafe bool) {
	q.hookMu.Lock()
	defer q.hookMu.Unlock()
	q.before, q.after, q.replaySafe = before, after, replaySafe
}

func (q *Queue) ReplaySafe() bool {
	q.hookMu.Lock()
	defer q.hookMu.Unlock()
	return q.replaySafe
}

// ContainsDurable reports whether this worker owns the key in its buffer or
// is currently delivering it. The outbox uses this to reconcile an outcome
// that could not be persisted after a transport call.
func (q *Queue) ContainsDurable(key string) bool {
	q.hookMu.Lock()
	defer q.hookMu.Unlock()
	return q.queuedKeys[key]
}

// Start launches the worker goroutine once. Call it once from main.go,
// like fantasy.Service.Start (internal/fantasy/service.go:95-102). The
// worker stops when ctx is canceled.
func (q *Queue) Start(ctx context.Context) {
	q.startOnce.Do(func() {
		q.started.Store(true)
		go q.run(ctx)
	})
}

// Enqueue adds m without blocking. A full buffer reports EnqueueDropped;
// durable callers retain the message in their outbox for later replay.
// Messages offered before Start buffer and trigger one warning.
func (q *Queue) Enqueue(m Message) EnqueueResult {
	if !q.started.Load() {
		if !q.warnedUnstarted.Swap(true) {
			q.logf("notify: message enqueued before Start; queued sends will not be delivered until the worker starts")
		}
	}
	if m.Durable {
		q.hookMu.Lock()
		if q.queuedKeys[m.Key] {
			q.hookMu.Unlock()
			return EnqueueQueued
		}
		q.queuedKeys[m.Key] = true
		q.hookMu.Unlock()
	}
	q.outstanding.Add(1)
	buffer, capacity := q.queue, queueCapacity
	if m.Urgent {
		buffer, capacity = q.urgent, urgentQueueCapacity
	}
	select {
	case buffer <- m:
		return EnqueueQueued
	default:
		q.outstanding.Add(-1)
		q.releaseKey(m)
		if m.Durable {
			q.logf("notify: queue full (capacity %d); deferring durable key=%s", capacity, m.Key)
		} else {
			q.logf("notify: queue full (capacity %d); dropping key=%s to=%s", capacity, m.Key, m.To)
		}
		return EnqueueDropped
	}
}

func (q *Queue) releaseKey(m Message) {
	if m.Durable {
		q.hookMu.Lock()
		delete(q.queuedKeys, m.Key)
		q.hookMu.Unlock()
	}
}

// LastError reports the most recent transport failure and when it was
// recorded, for the admin mail panel (spec section 6.6). It reports a
// zero time when no failure has happened yet.
func (q *Queue) LastError() (string, time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.lastError, q.lastErrorAt
}

// Depth reports the number of messages currently queued and not yet
// delivered, for the admin mail panel's queue_depth field (spec section
// 6.6). WP-E2 deliberately deferred this accessor until a caller needed
// it; WP-E3's mail-health card is that caller.
func (q *Queue) Depth() int {
	return len(q.queue) + len(q.urgent)
}

// Drain blocks until every already-enqueued message has been delivered or
// dropped, or until timeout elapses, whichever comes first. Call it once
// after canceling the notify worker's context and after the HTTP server
// has stopped accepting new requests, so a graceful shutdown does not
// silently abandon a message the ledger already marked "sent" (spec
// section 6.3; finding m1). It logs and returns the number of messages
// still outstanding when the deadline hits; a queue that drains naturally
// returns 0 and logs nothing.
func (q *Queue) Drain(timeout time.Duration) int {
	const pollInterval = 10 * time.Millisecond
	deadline := time.Now().Add(timeout)
	for {
		remaining := int(q.outstanding.Load())
		if remaining == 0 {
			return 0
		}
		if !time.Now().Before(deadline) {
			q.logf("notify: shutdown drain timed out with %d message(s) still undelivered", remaining)
			return remaining
		}
		time.Sleep(pollInterval)
	}
}

func (q *Queue) recordError(err error) {
	q.mu.Lock()
	q.lastError = err.Error()
	q.lastErrorAt = q.now()
	q.mu.Unlock()
}

// run sends urgent work first and applies the throttle across both buffers.
func (q *Queue) run(ctx context.Context) {
	for {
		// Prefer urgent work already waiting, while keeping FIFO order within
		// each buffer. The throttle still applies across both buffers.
		var m Message
		select {
		case <-ctx.Done():
			return
		case m = <-q.urgent:
		default:
			select {
			case <-ctx.Done():
				return
			case m = <-q.urgent:
			case m = <-q.queue:
			}
		}
		// loopguard.Tick: this goroutine (go q.run(ctx), Start above)
		// has no caller to recover a panic for it, so one malformed
		// message or provider response in deliver would otherwise
		// crash the whole process, not just drop this one send (audit
		// item 12). The outstanding decrement stays inside fn's own
		// defer so it still runs on a recovered panic — a leaked
		// outstanding count would otherwise make Drain wait out its
		// full timeout for a message that will never complete.
		loopguard.Tick(ctx, "notify.Queue", 0, func() {
			defer q.outstanding.Add(-1)
			defer q.releaseKey(m)
			q.hookMu.Lock()
			before, after := q.before, q.after
			q.hookMu.Unlock()
			if m.Durable && before != nil {
				ready, err := before(m)
				if err != nil {
					q.recordError(err)
					q.logf("notify: outbox start failed: key=%s err=%v", m.Key, err)
					return
				}
				if !ready {
					return
				}
			}
			err := q.deliver(ctx, m)
			if m.Durable && after != nil {
				after(m, err)
			}
		})
		select {
		case <-ctx.Done():
			return
		default:
		}
		q.sleep(ctx, sendThrottle)
	}
}

// deliver makes one attempt for durable mail, leaving retry scheduling to
// the outbox. Non-durable mail retains its single context-aware retry.
func (q *Queue) deliver(ctx context.Context, m Message) error {
	err := q.send(m)
	if err == nil {
		return nil
	}
	q.recordError(err)
	if m.Durable {
		// The outbox schedules this retry independently, so one failing
		// provider request does not block every later message for 30s.
		return err
	}
	if errors.Is(err, ErrPermanent) || errors.Is(err, ErrRejected) {
		q.logf("notify: send failed (permanent, no retry): key=%s to=%s err=%v", m.Key, m.To, err)
		return err
	}
	if !q.sleep(ctx, retryDelay) {
		q.logf("notify: shutdown during retry wait: key=%s to=%s left undelivered", m.Key, m.To)
		return err
	}
	err = q.send(m)
	if err != nil {
		q.recordError(err)
		q.logf("notify: send failed twice: key=%s to=%s err=%v", m.Key, m.To, err)
	}
	return err
}
