package notifier

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

const (
	outboxPoll = time.Second
	// outboxPause lets completions of a fast drain share one claim query.
	outboxPause = 100 * time.Millisecond
	// channelPause is shorter because each claim takes one alert per channel,
	// and costs little with few channels.
	channelPause = 10 * time.Millisecond
	// outboxLease must exceed the longest attempt plus the shutdown grace, or
	// a delivery could be claimed again while it is still being sent.
	outboxLease    = 2 * time.Minute
	outboxGrace    = 15 * time.Second
	settleTimeout  = 5 * time.Second
	settlePause    = 500 * time.Millisecond
	baseBackoff    = 2 * time.Second
	maxBackoff     = 5 * time.Minute
	maxRetryAfter  = time.Hour
	attemptTimeout = 10 * time.Second
	// emailTimeout covers relays that scan a message before accepting it.
	// Giving up on one that then accepts it sends the mail twice.
	emailTimeout = time.Minute
)

// DeliveryStats counts settled deliveries since the process started. Failed
// deliveries were given up on.
type DeliveryStats struct {
	Delivered, Failed uint64
}

type deliveryCounters struct {
	delivered, failed atomic.Uint64
}

func (c *deliveryCounters) stats() DeliveryStats {
	return DeliveryStats{Delivered: c.delivered.Load(), Failed: c.failed.Load()}
}

// outboxWorker sends the deliveries of one outbox queue. Every delivery is
// leased in the database, so one interrupted by a crash is sent again once its
// lease runs out: receivers get each alert at least once.
type outboxWorker struct {
	store       storage.Store
	queue       string
	concurrency int
	maxAge      time.Duration
	timeout     time.Duration
	poll        time.Duration
	pause       time.Duration
	grace       time.Duration
	backoff     time.Duration
	send        func(context.Context, *storage.OutboxDelivery) error
	counters    *deliveryCounters
	logger      *slog.Logger

	lanesMu sync.Mutex
	lanes   map[int64]laneState
}

// laneState is how a recipient has been responding. A restart forgets it: the
// next attempt is still due when the outbox says, and backoff starts over.
type laneState struct {
	failures int // consecutive
	// readyAt is exact, where the outbox stores whole seconds.
	readyAt time.Time
}

func laneOf(d *storage.OutboxDelivery) int64 { return cmp.Or(d.ChannelID, d.SubscriberID) }

func (w *outboxWorker) readyAt(d *storage.OutboxDelivery) time.Time {
	w.lanesMu.Lock()
	defer w.lanesMu.Unlock()
	return w.lanes[laneOf(d)].readyAt
}

func (w *outboxWorker) laneSucceeded(d *storage.OutboxDelivery) {
	w.lanesMu.Lock()
	defer w.lanesMu.Unlock()
	delete(w.lanes, laneOf(d))
}

// laneFailed returns when the recipient may be tried again.
func (w *outboxWorker) laneFailed(d *storage.OutboxDelivery, err error) time.Time {
	w.lanesMu.Lock()
	defer w.lanesMu.Unlock()
	if w.lanes == nil {
		w.lanes = make(map[int64]laneState)
	}
	lane := w.lanes[laneOf(d)]
	var delay time.Duration
	if isRateLimited(err) && retryAfter(err) > 0 {
		delay = retryAfter(err)
	} else {
		lane.failures++
		delay = w.retryDelay(lane.failures, err)
	}
	lane.readyAt = time.Now().Add(delay)
	w.lanes[laneOf(d)] = lane
	return lane.readyAt
}

// run claims and sends deliveries until ctx ends. It then gives attempts in
// progress a short grace period, returns what is left to the outbox, and only
// returns once nothing uses the store anymore.
func (w *outboxWorker) run(ctx context.Context) {
	sendCtx, cancelSends := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelSends()
	slots := make(chan struct{}, w.concurrency)
	freed := make(chan struct{}, 1)
	var active sync.WaitGroup

	ticker := time.NewTicker(w.poll)
	defer ticker.Stop()
	for ctx.Err() == nil {
		for _, d := range w.claim(ctx, cap(slots)-len(slots)) {
			slots <- struct{}{}
			active.Go(func() {
				w.process(sendCtx, d)
				<-slots
				select {
				case freed <- struct{}{}:
				default:
				}
			})
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		case <-freed:
			wait(ctx, w.pause)
		}
	}

	expire := time.AfterFunc(w.grace, cancelSends)
	defer expire.Stop()
	active.Wait()
}

func wait(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// claim ignores ctx's cancellation: interrupting it after the database
// committed would strand the claimed deliveries until their lease ends.
func (w *outboxWorker) claim(ctx context.Context, free int) []*storage.OutboxDelivery {
	if free == 0 {
		return nil
	}
	claimCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer cancel()
	deliveries, err := w.store.ClaimDeliveries(claimCtx, w.queue, free, outboxLease)
	if err != nil {
		w.logger.Error("claim notifications", "queue", w.queue, "error", err)
		return nil
	}
	return deliveries
}

func (w *outboxWorker) process(ctx context.Context, d *storage.OutboxDelivery) {
	deadline := d.OccurredAt.Add(w.maxAge)
	if time.Now().After(deadline) {
		w.fail(ctx, d, fmt.Errorf("expired: could not be sent within %s", w.maxAge))
		return
	}
	readyAt := w.readyAt(d)
	pause := time.Until(readyAt)
	if pause > time.Second {
		w.settle(ctx, d, func(ctx context.Context) error {
			return w.store.RetryDelivery(ctx, d, readyAt, errBackingOff.Error())
		})
		return
	}
	wait(ctx, pause)
	err := w.attempt(ctx, d)
	if err == nil {
		w.laneSucceeded(d)
		w.counters.delivered.Add(1)
		w.finish(ctx, d, storage.DeliverySent, "")
		return
	}
	if errors.Is(err, errBackingOff) {
		next := time.Now().Add(retryAfter(err))
		w.settle(ctx, d, func(ctx context.Context) error { return w.store.RetryDelivery(ctx, d, next, err.Error()) })
		return
	}
	if errors.Is(err, errSkip) {
		w.finish(ctx, d, storage.DeliverySkipped, err.Error())
		return
	}
	if ctx.Err() != nil {
		w.settle(ctx, d, func(ctx context.Context) error { return w.store.ReleaseDelivery(ctx, d) })
		return
	}
	if isPermanent(err) {
		w.fail(ctx, d, err)
		return
	}
	next := w.laneFailed(d, err)
	if next.After(deadline) {
		w.fail(ctx, d, err)
		return
	}
	reason := redactErr(err)
	w.logger.Warn("notification attempt failed", "delivery_id", d.DeliveryID, "event", d.EventType,
		"channel_id", d.ChannelID, "subscriber_id", d.SubscriberID, "attempt", d.Attempts, "retry_at", next, "error", reason)
	w.settle(ctx, d, func(ctx context.Context) error { return w.store.RetryDelivery(ctx, d, next, reason) })
}

func (w *outboxWorker) attempt(ctx context.Context, d *storage.OutboxDelivery) (err error) {
	defer func() {
		if recover() != nil {
			// Panic values may contain sender credentials or response bodies.
			err = permanent(errSenderPanicked)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()
	return w.send(ctx, d)
}

func (w *outboxWorker) fail(ctx context.Context, d *storage.OutboxDelivery, err error) {
	reason := redactErr(err)
	w.counters.failed.Add(1)
	w.logger.Error("notification delivery failed", "delivery_id", d.DeliveryID, "event", d.EventType,
		"channel_id", d.ChannelID, "subscriber_id", d.SubscriberID, "attempts", d.Attempts, "error", reason)
	w.finish(ctx, d, storage.DeliveryFailed, reason)
}

func (w *outboxWorker) finish(ctx context.Context, d *storage.OutboxDelivery, status, reason string) {
	w.settle(ctx, d, func(ctx context.Context) error { return w.store.FinishDelivery(ctx, d, status, reason) })
}

// settle records an outcome. Failing to repeats the alert, so it keeps trying
// for as long as the delivery is leased, or shortly once a shutdown gives up.
func (w *outboxWorker) settle(ctx context.Context, d *storage.OutboxDelivery, record func(context.Context) error) {
	deadline := time.Now().Add(settleTimeout)
	if end := d.LeasedUntil.Add(-settleTimeout); end.After(deadline) {
		deadline = end
	}
	settleCtx, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline)
	defer cancel()
	defer context.AfterFunc(ctx, func() {
		wait(settleCtx, settleTimeout)
		cancel()
	})()
	for {
		err := record(settleCtx)
		if err == nil {
			return
		}
		if settleCtx.Err() != nil {
			w.logger.Error("record notification outcome", "delivery_id", d.DeliveryID, "error", err)
			return
		}
		wait(settleCtx, settlePause)
	}
}

// retryDelay backs off exponentially in the number of consecutive failures at
// this recipient, with jitter so recipients that failed together spread out.
func (w *outboxWorker) retryDelay(failures int, err error) time.Duration {
	delay := min(w.backoff<<min(max(failures, 1)-1, 16), maxBackoff)
	delay += time.Duration((rand.Float64()*0.4 - 0.2) * float64(delay))
	return max(delay, retryAfter(err))
}
