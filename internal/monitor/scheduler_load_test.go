package monitor

import (
	"context"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/y0f/asura/v4/internal/checker"
	"github.com/y0f/asura/v4/internal/storage"
)

type fleetStore struct {
	storage.Store
	monitors []*storage.Monitor
}

func (s fleetStore) GetAllEnabledMonitors(context.Context) ([]*storage.Monitor, error) {
	return s.monitors, nil
}

type fleetChecker struct {
	duration func(monitorID int64) time.Duration
	mu       sync.Mutex
	runs     map[int64][]time.Time
}

func (*fleetChecker) Type() string { return "http" }

func (c *fleetChecker) Check(_ context.Context, m *storage.Monitor) (*checker.Result, error) {
	c.mu.Lock()
	c.runs[m.ID] = append(c.runs[m.ID], time.Now())
	c.mu.Unlock()
	time.Sleep(c.duration(m.ID))
	return &checker.Result{Status: "up"}, nil
}

type fleetReport struct {
	started time.Time
	runs    map[int64][]time.Time
	dropped int64
}

// simulateFleet runs the real scheduler and worker pool against a fake clock.
func simulateFleet(t *testing.T, monitors, workers int, interval, length time.Duration, duration func(int64) time.Duration) (report fleetReport) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		store := fleetStore{}
		for id := range monitors {
			store.monitors = append(store.monitors, &storage.Monitor{
				ID: int64(id + 1), Type: "http", Interval: int(interval / time.Second), Timeout: 30,
			})
		}
		c := &fleetChecker{duration: duration, runs: make(map[int64][]time.Time)}
		registry := checker.NewRegistry()
		registry.Register(c)
		jobs := make(chan Job, 2*workers)
		results := make(chan WorkerResult, 2*workers)
		scheduler := NewScheduler(store, jobs, discardLogger())
		pool := NewPool(workers, registry, jobs, results, discardLogger())

		started := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), length)
		defer cancel()
		var running sync.WaitGroup
		running.Go(func() { scheduler.Run(ctx) })
		running.Go(func() { pool.Run(ctx) })
		for ctx.Err() == nil {
			select {
			case r := <-results:
				scheduler.complete(r.Monitor.ID)
			case <-ctx.Done():
			}
		}
		running.Wait()
		report = fleetReport{started: started, runs: c.runs, dropped: scheduler.droppedJobs.Load()}
	})
	return report
}

func TestSchedulerRunsEveryMonitorAtItsInterval(t *testing.T) {
	const (
		interval = time.Minute
		tick     = time.Second
	)
	// 100 to 900 ms per check needs 8.3 of the 10 workers on average.
	report := simulateFleet(t, 1000, 10, interval, 10*time.Minute, func(id int64) time.Duration {
		return time.Duration(100+id%9*100) * time.Millisecond
	})

	if len(report.runs) != 1000 {
		t.Fatalf("only %d of 1000 monitors ran", len(report.runs))
	}
	for id, runs := range report.runs {
		if first := runs[0].Sub(report.started); first > interval {
			t.Errorf("monitor %d first ran after %v", id, first)
		}
		if len(runs) < 9 {
			t.Fatalf("monitor %d ran %d times in 10 intervals", id, len(runs))
		}
		if second := runs[1].Sub(runs[0]); second < interval/2-2*tick || second > interval*3/2+2*tick {
			t.Errorf("monitor %d waited %v for its second run", id, second)
		}
		// Initial checks and first scheduled runs overlap while the fleet starts.
		settled := slices.IndexFunc(runs, func(run time.Time) bool { return run.Sub(report.started) > 2*interval })
		for i, run := range runs[settled:] {
			if drift := run.Sub(runs[settled]) - time.Duration(i)*interval; drift.Abs() > 2*tick {
				t.Errorf("monitor %d drifted %v from its cadence", id, drift)
			}
		}
	}
	if report.dropped != 0 {
		t.Errorf("%d runs missed with capacity to spare", report.dropped)
	}
}

// One worker completes 1000 checks an hour, a sixth of the demand.
func TestSchedulerSharesInsufficientCapacityFairly(t *testing.T) {
	report := simulateFleet(t, 100, 1, time.Minute, time.Hour, func(int64) time.Duration {
		return 3600 * time.Millisecond
	})
	fewest, most := 1<<30, 0
	for id := int64(1); id <= 100; id++ {
		fewest = min(fewest, len(report.runs[id]))
		most = max(most, len(report.runs[id]))
	}
	if fewest == 0 || most-fewest > 2 {
		t.Errorf("saturated scheduler ran monitors between %d and %d times", fewest, most)
	}
	if total := time.Hour / (3600 * time.Millisecond); fewest*100 < int(total)*8/10 {
		t.Errorf("a single worker completed only %d runs per monitor, capacity is %d", fewest, total/100)
	}
	if report.dropped == 0 {
		t.Error("missed runs were not counted")
	}
}

func TestSchedulerCheckLongerThanIntervalRunsAgainImmediately(t *testing.T) {
	report := simulateFleet(t, 1, 1, time.Minute, 10*time.Minute, func(int64) time.Duration {
		return 75 * time.Second
	})
	runs := report.runs[1]
	if len(runs) < 7 {
		t.Fatalf("a slow check ran %d times in 10 minutes", len(runs))
	}
	for i := 2; i < len(runs); i++ {
		if idle := runs[i].Sub(runs[i-1]) - 75*time.Second; idle > time.Minute/2 {
			t.Errorf("run %d waited %v after the previous one finished", i, idle)
		}
	}
}

func TestSchedulerFullQueueKeepsMonitorsDue(t *testing.T) {
	store := testStore(t)
	for range 3 {
		createTestMonitor(t, store, &storage.Monitor{Interval: 60})
	}
	jobs := make(chan Job, 1)
	s := NewScheduler(store, jobs, discardLogger())
	s.loadMonitors(context.Background())

	now := time.Now().Add(time.Minute)
	ran := make(map[int64]bool)
	for range 3 {
		s.dispatch(now)
		job := <-jobs
		ran[job.Monitor.ID] = true
		s.complete(job.Monitor.ID)
	}
	if len(ran) != 3 {
		t.Fatalf("%d of 3 monitors ran when the queue held one job at a time", len(ran))
	}
	if n := s.droppedJobs.Load(); n != 0 {
		t.Fatalf("delayed runs counted as missed: %d", n)
	}
}

func TestSchedulerStallDoesNotBurst(t *testing.T) {
	store := testStore(t)
	mon := createTestMonitor(t, store, &storage.Monitor{Interval: 60})
	jobs := make(chan Job, 100)
	s := NewScheduler(store, jobs, discardLogger())
	s.loadMonitors(context.Background())
	runs := func(at time.Time) (n int) {
		s.dispatch(at)
		for len(jobs) > 0 {
			<-jobs
			n++
			s.complete(mon.ID)
			s.dispatch(at)
		}
		return n
	}

	start := time.Now()
	runs(start)
	due := time.Unix(0, s.entries[mon.ID].nextRun)
	if n := runs(due); n != 1 {
		t.Fatalf("due monitor ran %d times", n)
	}
	// The slots at 60 and 120 s are overdue, the one at 180 s is too close.
	stalled := due.Add(150*time.Second + time.Millisecond)
	if n := runs(stalled); n != 1 {
		t.Fatalf("monitor ran %d times after a stall", n)
	}
	if next := time.Unix(0, s.entries[mon.ID].nextRun); !next.Equal(due.Add(240 * time.Second)) {
		t.Fatalf("next run %v after the last due time, want 4m0s on the original cadence", next.Sub(due))
	}
	if n := s.droppedJobs.Load(); n != 2 {
		t.Fatalf("missed runs = %d, want 2", n)
	}
}

func TestSchedulerSpreadsMonitorsOverInterval(t *testing.T) {
	const monitors, buckets = 1000, 60
	var perBucket [buckets]int
	for id := int64(1); id <= monitors; id++ {
		offset := spread(id, int64(time.Minute))
		if offset != spread(id, int64(time.Minute)) {
			t.Fatal("spread is not deterministic")
		}
		perBucket[offset/int64(time.Second)]++
	}
	for second, n := range perBucket {
		if n > 2*monitors/buckets {
			t.Errorf("%d of %d monitors share second %d", n, monitors, second)
		}
	}
}

func TestSchedulerPassiveMonitorsAreNotScheduled(t *testing.T) {
	store := testStore(t)
	createTestMonitor(t, store, &storage.Monitor{Type: "manual"})
	mon := createTestMonitor(t, store, &storage.Monitor{Type: "http"})
	s := NewScheduler(store, make(chan Job, 1), discardLogger())
	s.loadMonitors(context.Background())
	if len(s.entries) != 1 || s.entries[mon.ID] == nil {
		t.Fatalf("scheduled entries = %v, want only monitor %d", s.entries, mon.ID)
	}
	mon.Type = "heartbeat"
	if err := store.UpdateMonitor(context.Background(), mon); err != nil {
		t.Fatal(err)
	}
	s.loadMonitors(context.Background())
	if len(s.entries) != 0 || s.heap.Len() != 0 {
		t.Fatal("monitor converted to a passive type stayed scheduled")
	}
}
