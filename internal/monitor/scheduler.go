package monitor

import (
	"cmp"
	"container/heap"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math/bits"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

const (
	// New monitors are first checked this far apart, but never later than the
	// window, so startup neither floods the queue nor delays coverage.
	initialSpacing = int64(50 * time.Millisecond)
	initialWindow  = int64(30 * time.Second)

	saturationLogInterval = time.Minute

	notQueued = -1
)

type schedulerEntry struct {
	monitorID int64
	nextRun   int64 // UnixNano for fast comparison
	lastRun   int64 // UnixNano of the last dispatch
	index     int   // heap position, notQueued while the check is in flight
}

// advance schedules the run after the one dispatched at now and returns how
// many scheduled runs were missed. Runs keep their cadence regardless of
// dispatch delays, but a late run is never followed by another one within half
// an interval, so a stall cannot cause a catch-up burst.
func (e *schedulerEntry) advance(now, interval int64) (missed int64) {
	earliest := now + interval/2
	if e.lastRun == 0 {
		// Monitors loaded together run together once; from here on their
		// phases are spread over the whole interval.
		e.nextRun = earliest + spread(e.monitorID, interval)
	} else {
		e.nextRun += interval
		if late := earliest - e.nextRun; late > 0 {
			missed = (late + interval - 1) / interval
			e.nextRun += missed * interval
		}
	}
	e.lastRun = now
	return missed
}

// spread maps a monitor to a stable offset in [0, interval). Fibonacci hashing
// places consecutive IDs nearly evenly.
func spread(monitorID, interval int64) int64 {
	offset, _ := bits.Mul64(uint64(monitorID)*0x9E3779B97F4A7C15, uint64(interval))
	return int64(offset)
}

type schedulerHeap []*schedulerEntry

func (h schedulerHeap) Len() int           { return len(h) }
func (h schedulerHeap) Less(i, j int) bool { return h[i].nextRun < h[j].nextRun }
func (h schedulerHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index = i
	h[j].index = j
}

func (h *schedulerHeap) Push(x any) {
	entry := x.(*schedulerEntry)
	entry.index = len(*h)
	*h = append(*h, entry)
}

func (h *schedulerHeap) Pop() any {
	old := *h
	n := len(old)
	entry := old[n-1]
	old[n-1] = nil
	entry.index = notQueued
	*h = old[:n-1]
	return entry
}

// Scheduler dispatches check jobs using a min-heap ordered by next-run time.
type Scheduler struct {
	store             storage.Store
	jobs              chan<- Job
	logger            *slog.Logger
	mu                sync.RWMutex
	monitors          map[int64]*storage.Monitor
	entries           map[int64]*schedulerEntry
	inFlight          map[int64]struct{} // queued, running, or awaiting result processing
	heap              schedulerHeap
	effectiveInterval map[int64]int64 // nanoseconds
	reload            chan struct{}
	capacityFreed     chan struct{}
	afterLoad         func(context.Context, map[int64]struct{}) bool
	droppedJobs       atomic.Int64 // scheduled runs that never happened because a check started too late
	saturationLogged  time.Time
}

func NewScheduler(store storage.Store, jobs chan<- Job, logger *slog.Logger) *Scheduler {
	return &Scheduler{
		store:             store,
		jobs:              jobs,
		logger:            logger,
		monitors:          make(map[int64]*storage.Monitor),
		entries:           make(map[int64]*schedulerEntry),
		inFlight:          make(map[int64]struct{}),
		effectiveInterval: make(map[int64]int64),
		reload:            make(chan struct{}, 1),
		capacityFreed:     make(chan struct{}, 1),
	}
}

// TriggerReload signals the scheduler to reload monitors.
func (s *Scheduler) TriggerReload() {
	select {
	case s.reload <- struct{}{}:
	default:
	}
}

func (s *Scheduler) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	retry := time.NewTicker(5 * time.Second)
	defer retry.Stop()

	reloadPending := !s.loadMonitors(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-s.reload:
			reloadPending = !s.loadMonitors(ctx)
		case <-retry.C:
			if reloadPending {
				reloadPending = !s.loadMonitors(ctx)
			}
		case now := <-ticker.C:
			s.dispatch(now)
		case <-s.capacityFreed:
			s.dispatch(time.Now())
		}
	}
}

func (s *Scheduler) loadMonitors(ctx context.Context) bool {
	monitors, err := s.store.GetAllEnabledMonitors(ctx)
	if err != nil {
		s.logger.Error("scheduler: load monitors", "error", err)
		return false
	}

	if err := s.resolveProxyURLs(ctx, monitors); err != nil {
		s.logger.Error("scheduler: load proxy routes", "error", err)
		return false
	}

	enabledIDs := make(map[int64]struct{}, len(monitors))
	checked := make(map[int64]*storage.Monitor, len(monitors))
	for _, m := range monitors {
		enabledIDs[m.ID] = struct{}{}
		if activelyChecked(m) {
			checked[m.ID] = m
		}
	}

	s.mu.Lock()
	s.syncEntries(checked)
	s.mu.Unlock()
	s.logger.Debug("scheduler: loaded monitors", "count", len(monitors))
	if s.afterLoad != nil {
		return s.afterLoad(ctx, enabledIDs)
	}
	return true
}

// activelyChecked reports whether Asura probes m. Passive monitors report their
// own state and are never scheduled.
func activelyChecked(m *storage.Monitor) bool {
	return m.Type != "heartbeat" && m.Type != "manual"
}

// syncEntries reconciles the schedule with the monitors to check. The caller
// must hold s.mu.
func (s *Scheduler) syncEntries(monitors map[int64]*storage.Monitor) {
	for id, entry := range s.entries {
		if _, ok := monitors[id]; ok {
			continue
		}
		if entry.index != notQueued {
			heap.Remove(&s.heap, entry.index)
		}
		delete(s.entries, id)
		delete(s.effectiveInterval, id)
	}

	var added []*storage.Monitor
	for id, m := range monitors {
		entry, exists := s.entries[id]
		if !exists {
			added = append(added, m)
		} else if s.monitors[id].Interval != m.Interval {
			s.applyEditedInterval(entry, m.Interval)
		}
	}
	slices.SortFunc(added, func(a, b *storage.Monitor) int { return cmp.Compare(a.ID, b.ID) })
	s.addEntries(added)

	s.monitors = monitors
}

func (s *Scheduler) addEntries(monitors []*storage.Monitor) {
	now := time.Now().UnixNano()
	for i, m := range monitors {
		spacing := min(initialSpacing, initialWindow/int64(len(monitors)))
		entry := &schedulerEntry{monitorID: m.ID, nextRun: now + int64(i)*spacing, index: notQueued}
		s.entries[m.ID] = entry
		s.effectiveInterval[m.ID] = int64(m.Interval) * int64(time.Second)
		if _, busy := s.inFlight[m.ID]; !busy {
			heap.Push(&s.heap, entry)
		}
	}
}

// reorder restores the heap order after entry.nextRun changed.
func (s *Scheduler) reorder(entry *schedulerEntry) {
	if entry.index != notQueued {
		heap.Fix(&s.heap, entry.index)
	}
}

// applyEditedInterval resets the effective interval of an edited monitor to
// its new base interval and reschedules the pending run on the new cadence.
// The caller must hold s.mu.
func (s *Scheduler) applyEditedInterval(entry *schedulerEntry, intervalSecs int) {
	nano := int64(intervalSecs) * int64(time.Second)
	s.effectiveInterval[entry.monitorID] = nano
	if entry.lastRun == 0 {
		return // never dispatched yet: already due
	}
	entry.nextRun = max(entry.lastRun+nano, time.Now().UnixNano())
	s.reorder(entry)
}

// interval returns the effective interval in nanoseconds for a monitor,
// falling back to the monitor's base interval.
func (s *Scheduler) interval(monitorID int64, baseIntervalSecs int) int64 {
	if eff := s.effectiveInterval[monitorID]; eff > 0 {
		return eff
	}
	return int64(max(baseIntervalSecs, 1)) * int64(time.Second)
}

// dispatch queues due checks, longest overdue first. A check that does not fit
// in the queue stays due and is retried as soon as capacity frees up.
func (s *Scheduler) dispatch(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	nowNano := now.UnixNano()

	for s.heap.Len() > 0 && s.heap[0].nextRun <= nowNano {
		entry := s.heap[0]
		mon := s.monitors[entry.monitorID]
		interval := s.interval(mon.ID, mon.Interval)

		select {
		case s.jobs <- Job{Monitor: mon}:
			heap.Pop(&s.heap)
			s.inFlight[mon.ID] = struct{}{}
			s.droppedJobs.Add(entry.advance(nowNano, interval))
		default:
			if late := nowNano - entry.nextRun; late > interval {
				s.logSaturation(now, time.Duration(late))
			}
			return
		}
	}
}

func (s *Scheduler) logSaturation(now time.Time, late time.Duration) {
	if now.Sub(s.saturationLogged) < saturationLogInterval {
		return
	}
	s.saturationLogged = now
	s.logger.Warn("scheduler: checks are running late, increase monitor.workers", "overdue", late.Round(time.Second))
}

// complete releases the local slot only after the result has been processed.
// Reloads retain the slot, including disable/re-enable while a check is running.
func (s *Scheduler) complete(monitorID int64) {
	s.mu.Lock()
	delete(s.inFlight, monitorID)
	if entry, ok := s.entries[monitorID]; ok && entry.index == notQueued {
		heap.Push(&s.heap, entry)
	}
	s.mu.Unlock()

	select {
	case s.capacityFreed <- struct{}{}:
	default:
	}
}

// GetMultiplier returns the current effective interval multiplier for a monitor.
func (s *Scheduler) GetMultiplier(monitorID int64) float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()

	eff, ok := s.effectiveInterval[monitorID]
	if !ok {
		return 1.0
	}

	mon, exists := s.monitors[monitorID]
	if !exists || mon.Interval <= 0 {
		return 1.0
	}

	base := int64(mon.Interval) * int64(time.Second)
	return float64(eff) / float64(base)
}

// resolveProxyURLs populates ProxyURL for monitors that have a ProxyID set.
func (s *Scheduler) resolveProxyURLs(ctx context.Context, monitors []*storage.Monitor) error {
	proxyIDs := make(map[int64]struct{})
	for _, m := range monitors {
		if m.ProxyID != nil {
			proxyIDs[*m.ProxyID] = struct{}{}
		}
	}
	if len(proxyIDs) == 0 {
		return nil
	}

	proxyCache := make(map[int64]string)
	for id := range proxyIDs {
		p, err := s.store.GetProxy(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			continue // A missing configured route stays fail-closed.
		}
		if errors.Is(err, storage.ErrUnreadableSecret) {
			s.logger.Error("scheduler: proxy password cannot be read with database.encryption_key", "proxy_id", id)
			continue // So does an unreadable one.
		}
		if err != nil {
			return err // Keep the previous complete snapshot and retry transient reads.
		}
		if !p.Enabled {
			continue
		}
		u := &url.URL{
			Scheme: p.Protocol,
			Host:   net.JoinHostPort(strings.Trim(p.Host, "[]"), strconv.Itoa(p.Port)),
		}
		if p.AuthUser != "" {
			u.User = url.UserPassword(p.AuthUser, p.AuthPass)
		}
		proxyCache[id] = u.String()
	}

	for _, m := range monitors {
		if m.ProxyID != nil {
			m.ProxyURL = proxyCache[*m.ProxyID]
		}
	}
	return nil
}

// UpdateInterval sets the effective interval for a monitor and adjusts the heap.
func (s *Scheduler) UpdateInterval(monitorID int64, interval time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()

	nano := int64(interval)
	entry, exists := s.entries[monitorID]
	if !exists || s.effectiveInterval[monitorID] == nano {
		return
	}
	s.effectiveInterval[monitorID] = nano

	// When the interval shrinks (adaptive snap-to-fast on failure), the new
	// cadence takes effect immediately instead of after the next dispatch.
	s.pullForward(entry, nano)
}

// RetryWithin brings the next run forward to at most interval after the last
// one. The runs after it keep the effective interval.
func (s *Scheduler) RetryWithin(monitorID int64, interval time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry, ok := s.entries[monitorID]; ok {
		s.pullForward(entry, int64(interval))
	}
}

// pullForward never delays a run. The caller must hold s.mu.
func (s *Scheduler) pullForward(entry *schedulerEntry, interval int64) {
	candidate := max(entry.lastRun+interval, time.Now().UnixNano())
	if candidate < entry.nextRun {
		entry.nextRun = candidate
		s.reorder(entry)
	}
}
