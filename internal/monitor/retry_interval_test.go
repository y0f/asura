package monitor

import (
	"slices"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/checker"
	"github.com/y0f/asura/v4/internal/incident"
	"github.com/y0f/asura/v4/internal/storage"
)

func TestRetryIntervalUntilTheFailureIsConfirmed(t *testing.T) {
	const normal, retry = 15 * time.Minute, 30 * time.Second
	for _, tc := range []struct {
		name    string
		retry   time.Duration
		results []string
		want    []time.Duration // from each result to the next check
	}{
		{"confirmed", retry, []string{"down", "degraded", "down", "down"}, []time.Duration{retry, retry, normal, normal}},
		{"recovered", retry, []string{"down", "up", "up"}, []time.Duration{retry, normal, normal}},
		{"not set", 0, []string{"down", "down"}, []time.Duration{normal, normal}},
	} {
		for _, adaptive := range []bool{false, true} {
			t.Run(tc.name, func(t *testing.T) {
				store := testStore(t)
				createTestMonitor(t, store, &storage.Monitor{
					Interval: int(normal.Seconds()), RetryInterval: int(tc.retry.Seconds()), FailureThreshold: 3,
				})
				logger := discardLogger()
				p := NewPipeline(store, checker.NewRegistry(), incident.NewManager(store, logger), 1, adaptive, logger)
				p.scheduler.loadMonitors(t.Context())

				now := time.Now()
				check := func(status string) time.Duration {
					t.Helper()
					last := now
					for ; now.Sub(last) <= 2*normal; now = now.Add(time.Second) {
						p.scheduler.dispatch(now)
						select {
						case job := <-p.jobs:
							p.handleResult(t.Context(), WorkerResult{Monitor: job.Monitor, Result: &checker.Result{Status: status}})
							return now.Sub(last)
						default:
						}
					}
					t.Fatal("the monitor was not checked again")
					return 0
				}
				check("up")
				check("up") // The first run also spreads the monitors over the interval.

				check(tc.results[0])
				var got []time.Duration
				for _, status := range append(tc.results[1:], "up") {
					got = append(got, check(status))
				}
				if !slices.Equal(got, tc.want) {
					t.Errorf("adaptive %t: checked again after %v, want %v", adaptive, got, tc.want)
				}
			})
		}
	}
}
