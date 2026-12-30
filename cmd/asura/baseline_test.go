package main

import (
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

// stopAfterUpdate ends the worker after its first update.
type stopAfterUpdate struct {
	*storage.SQLStore
	stop context.CancelFunc
}

func (s stopAfterUpdate) UpdateBaseline(ctx context.Context, id int64, avg, stddev float64) error {
	defer s.stop()
	return s.SQLStore.UpdateBaseline(ctx, id, avg, stddev)
}

func TestBaselineNeedsEnoughRecentChecks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "asura.db")
	s, err := storage.NewSQLiteStore(path, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mon := &storage.Monitor{Name: "api", Type: "http", Target: "https://a.example", Interval: 60, Timeout: 10, Enabled: true, AnomalySensitivity: "high"}
	if err := s.CreateMonitor(t.Context(), mon); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertMonitorStatus(t.Context(), &storage.MonitorStatus{MonitorID: mon.ID, Status: "up", ObservationKind: storage.ObservationProbe}); err != nil {
		t.Fatal(err)
	}
	check := func(status string, count int, ms int64) {
		t.Helper()
		for range count {
			if err := s.InsertCheckResult(t.Context(), &storage.CheckResult{MonitorID: mon.ID, Status: status, ResponseTime: ms}); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := func(when string, avg float64) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			runBaselineWorker(ctx, stopAfterUpdate{s, cancel}, slog.New(slog.DiscardHandler))
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			cancel()
			t.Fatalf("%s: the baseline was not updated", when)
		}
		status, err := s.GetMonitorStatus(t.Context(), mon.ID)
		if err != nil {
			t.Fatal(err)
		}
		if status.BaselineAvg != avg || (status.BaselineUpdatedAt != nil) != (avg > 0) {
			t.Errorf("%s: baseline %v from %v, want %v", when, status.BaselineAvg, status.BaselineUpdatedAt, avg)
		}
	}

	check("up", 29, 50)
	want("with too few checks", 0)
	check("up", 11, 50)
	want("with enough checks", 50)

	old := time.Now().UTC().AddDate(0, 0, -8).Format(time.RFC3339)
	if _, err := db.Exec("UPDATE check_results SET created_at=?", old); err != nil {
		t.Fatal(err)
	}
	check("degraded", 40, 400)
	want("after a week of slow checks", 0)
	check("up", 30, 400)
	want("with enough checks at the new speed", 400)
}
