package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/checker"
	"github.com/y0f/asura/v4/internal/model"
)

func newWorkAgent(srv *httptest.Server, check func(context.Context, *model.Monitor) (*checker.Result, error)) *agent {
	registry := checker.NewRegistry()
	registry.Register(workChecker{check: check})
	return newAgent(srv.Client(), srv.URL, "fixture", registry, testLogger)
}

// start runs a until the test ends and returns the channel that triggers polls.
func start(t *testing.T, a *agent) chan<- time.Time {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	ticks, done := make(chan time.Time), make(chan struct{})
	go func() { defer close(done); a.run(ctx, ticks) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("agent did not stop")
		}
	})
	return ticks
}

func within[T any](t *testing.T, ch <-chan T, what string) (v T) {
	t.Helper()
	select {
	case v = <-ch:
	case <-time.After(10 * time.Second):
		t.Fatal(what)
	}
	return v
}

func TestAgentSlowCheckDelaysNothingElse(t *testing.T) {
	const slow, quick = 1, 2
	posts := make(chan []result, 100)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			// Without an interval, monitors are due on every poll.
			json.NewEncoder(w).Encode(map[string]any{"jobs": []job{
				{ID: slow, ConfigRevision: 1, Type: "http", Timeout: 30},
				{ID: quick, ConfigRevision: 1, Type: "http", Timeout: 30},
			}})
			return
		}
		var batch []result
		json.NewDecoder(r.Body).Decode(&batch)
		posts <- batch
		json.NewEncoder(w).Encode(map[string]int{"accepted": len(batch)})
	}))
	defer srv.Close()

	release := make(chan struct{})
	var slowChecks atomic.Int64
	a := newWorkAgent(srv, func(ctx context.Context, m *model.Monitor) (*checker.Result, error) {
		if m.ID == slow {
			slowChecks.Add(1)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return &checker.Result{Status: "up"}, nil
	})
	a.flushInterval = 10 * time.Millisecond
	ticks := start(t, a)

	stopTicks := make(chan struct{})
	go func() {
		for {
			select {
			case ticks <- time.Now():
			case <-stopTicks:
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	defer close(stopTicks)
	for range 3 {
		batch := within(t, posts, "a finished result waited for a slow check, or the check blocked the next poll")
		if len(batch) != 1 || batch[0].MonitorID != quick {
			t.Fatalf("posted %+v while the slow check was running", batch)
		}
	}
	if n := slowChecks.Load(); n != 1 {
		t.Fatalf("the slow monitor was checked %d times at once", n)
	}
	close(release)
	for {
		if batch := within(t, posts, "the slow result was never posted"); slices.ContainsFunc(batch, func(r result) bool { return r.MonitorID == slow }) {
			return
		}
	}
}

// Results with more checks under way share requests.
func TestAgentBatchesResults(t *testing.T) {
	jobs := make([]job, 50)
	for i := range jobs {
		jobs[i] = job{ID: int64(i + 1), ConfigRevision: 1, Type: "http", Interval: 3600, Timeout: 5}
	}
	f, srv := newFakeAsura(t, jobs)
	a := newWorkAgent(srv, func(context.Context, *model.Monitor) (*checker.Result, error) {
		return &checker.Result{Status: "up"}, nil
	})
	a.flushInterval = time.Hour
	runOnce(a, context.Background())
	if len(f.results) != len(jobs) || len(f.posted) > 2 {
		t.Fatalf("%d results arrived in %d requests", len(f.results), len(f.posted))
	}
}

func TestAgentSurvivesCheckerPanic(t *testing.T) {
	f, srv := newFakeAsura(t, []job{
		{ID: 1, ConfigRevision: 1, Type: "http", Interval: 60, Timeout: 5},
		{ID: 2, ConfigRevision: 1, Type: "http", Interval: 60, Timeout: 5},
	})
	a := newWorkAgent(srv, func(_ context.Context, m *model.Monitor) (*checker.Result, error) {
		if m.ID == 1 {
			panic("defect")
		}
		return &checker.Result{Status: "up"}, nil
	})
	a.concurrency = 1
	runOnce(a, context.Background())
	slices.SortFunc(f.results, func(x, y result) int { return int(x.MonitorID - y.MonitorID) })
	if len(f.results) != 2 || f.results[0].Status != "down" || strings.Contains(f.results[0].Message, "defect") || f.results[1].Status != "up" {
		t.Fatalf("results = %+v", f.results)
	}
}

func TestAgentAppliesStatusAssertions(t *testing.T) {
	target := httptest.NewServer(http.NotFoundHandler())
	defer target.Close()
	assertions := json.RawMessage(`{"groups":[{"conditions":[{"type":"status_code","operator":"eq","value":"404"}]}]}`)
	f, srv := newFakeAsura(t, []job{
		{ID: 1, ConfigRevision: 1, Type: "http", Target: target.URL, Timeout: 5},
		{ID: 2, ConfigRevision: 1, Type: "http", Target: target.URL, Timeout: 5, Assertions: assertions},
	})
	runOnce(newAgent(srv.Client(), srv.URL, "tok", checker.DefaultRegistry(nil, true), testLogger), context.Background())
	for _, r := range f.results {
		if want := map[int64]string{1: "down", 2: "up"}[r.MonitorID]; r.Status != want {
			t.Errorf("monitor %d reported %s, want %s", r.MonitorID, r.Status, want)
		}
	}
	if len(f.results) != 2 {
		t.Errorf("results = %+v", f.results)
	}
}

// With too little capacity the queue is rebuilt before it empties. The oldest
// checks must go first or the last monitors would never run.
func TestAgentQueueIsFair(t *testing.T) {
	a := newAgent(http.DefaultClient, "", "", checker.NewRegistry(), testLogger)
	clock := time.Now()
	a.now = func() time.Time { return clock }
	jobs := []job{{ID: 1, ConfigRevision: 1}, {ID: 2, ConfigRevision: 1}, {ID: 3, ConfigRevision: 1}, {ID: 4, ConfigRevision: 1}}
	a.runs[1] = checkRun{started: clock.Add(-time.Minute), revision: 1, acknowledged: true}
	a.runs[2] = checkRun{started: clock.Add(-time.Hour), revision: 1}
	a.runs[3] = checkRun{started: clock.Add(-time.Hour), revision: 1, pending: true}
	a.runs[9] = checkRun{started: clock}
	a.enqueue(fetchOutcome{jobs: jobs})
	var order []int64
	for _, j := range a.queue {
		order = append(order, j.ID)
	}
	if !slices.Equal(order, []int64{4, 2, 1}) {
		t.Fatalf("queue order = %v", order)
	}
	if _, kept := a.runs[9]; kept {
		t.Error("state of a removed monitor was kept")
	}
}

func TestAgentAppliesBackpressureAndKeepsAcknowledgedSchedules(t *testing.T) {
	jobs := make([]job, 100)
	for i := range jobs {
		jobs[i] = job{ID: int64(i + 1), ConfigRevision: 1, Type: "http", Interval: 3600, Timeout: 5}
	}
	var checks, requests atomic.Int64
	var mu sync.Mutex
	checked := make(map[int64]int)
	var first, rejected []result
	blocked, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			json.NewEncoder(w).Encode(map[string]any{"jobs": jobs})
			return
		}
		var batch []result
		if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
			t.Error(err)
		}
		switch requests.Add(1) {
		case 1:
			first = batch
		case 2:
			rejected = batch
			close(blocked)
			<-release
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		json.NewEncoder(w).Encode(map[string]int{"accepted": len(batch)})
	}))
	defer srv.Close()
	message := strings.Repeat("x", 1<<20)
	a := newWorkAgent(srv, func(_ context.Context, m *model.Monitor) (*checker.Result, error) {
		checks.Add(1)
		mu.Lock()
		checked[m.ID]++
		mu.Unlock()
		return &checker.Result{Status: "up", Message: message}, nil
	})
	a.concurrency = 2
	a.flushInterval = time.Hour
	done := make(chan struct{})
	go func() { defer close(done); runOnce(a, context.Background()) }()

	within(t, blocked, "full batches were not posted while jobs remained")
	time.Sleep(100 * time.Millisecond)
	// Three batches of seven results, one that did not fit and two checks.
	if n := checks.Load(); n > 24 {
		t.Errorf("a blocked request let %d of 100 checks accumulate", n)
	}
	close(release)
	within(t, done, "agent did not finish after a failed request")

	if len(first) != 7 || len(rejected) != 7 {
		t.Fatalf("batches of %d and %d results, want 7", len(first), len(rejected))
	}
	for _, r := range first {
		if run := a.runs[r.MonitorID]; !run.acknowledged || run.started != r.CheckedAt {
			t.Error("schedule does not use the check's actual start time")
		}
	}
	runOnce(a, context.Background())
	for _, r := range first {
		if checked[r.MonitorID] != 1 {
			t.Errorf("acknowledged monitor %d was checked again before its interval", r.MonitorID)
		}
	}
	for _, r := range rejected {
		if checked[r.MonitorID] != 2 {
			t.Errorf("unacknowledged monitor %d was checked %d times", r.MonitorID, checked[r.MonitorID])
		}
	}
	for _, j := range jobs {
		if !a.runs[j.ID].acknowledged {
			t.Errorf("monitor %d has no acknowledged check", j.ID)
		}
	}
}
