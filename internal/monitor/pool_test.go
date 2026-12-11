package monitor

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/checker"
	"github.com/y0f/asura/v4/internal/incident"
	"github.com/y0f/asura/v4/internal/storage"
)

type panickingChecker struct{}

func (panickingChecker) Type() string { return "http" }

func (panickingChecker) Check(_ context.Context, m *storage.Monitor) (*checker.Result, error) {
	if m.Target == "defect" {
		panic("secret detail")
	}
	return &checker.Result{Status: "up"}, nil
}

func TestPoolSurvivesCheckerPanic(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := testStore(t)
	broken := createTestMonitor(t, store, &storage.Monitor{Type: "http", Target: "defect", Interval: 60})
	healthy := createTestMonitor(t, store, &storage.Monitor{Type: "http", Target: "fine", Interval: 60})

	registry := checker.NewRegistry()
	registry.Register(panickingChecker{})
	p := NewPipeline(store, registry, incident.NewManager(store, discardLogger()), 1, false, discardLogger())
	if !p.scheduler.loadMonitors(ctx) {
		t.Fatal("load monitors")
	}
	p.scheduler.dispatch(time.Now().Add(time.Second))
	pool := NewPool(1, registry, p.jobs, p.results, discardLogger())
	go pool.Run(ctx)

	for range 2 {
		select {
		case wr := <-p.results:
			p.handleResult(ctx, wr)
		case <-time.After(5 * time.Second):
			t.Fatal("the worker did not survive the panic")
		}
	}
	if len(p.scheduler.inFlight) != 0 {
		t.Errorf("monitors still in flight: %v", p.scheduler.inFlight)
	}
	for id, want := range map[int64]string{broken.ID: "down", healthy.ID: "up"} {
		result, err := store.GetLatestCheckResult(ctx, id)
		if err != nil || result.Status != want || strings.Contains(result.Message, "secret") {
			t.Errorf("monitor %d: result=%+v err=%v, want %s", id, result, err, want)
		}
	}
}
