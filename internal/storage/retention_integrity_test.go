package storage

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestRetentionWorkerSkipsPurgeOnRollupFailure(t *testing.T) {
	s := testStore(t)
	m := newTestMonitor(t, s, "kept")
	insertRollupCheck(t, s, m.ID, time.Now().UTC().AddDate(0, 0, -30), "up", 100)
	restore := rejectWrites(t, s, "BEFORE INSERT", "check_result_daily", "")
	worker := NewRetentionWorker(s, 7, 7, time.Hour, discardLogger())
	run := func() (left int) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		worker.Run(ctx)
		if err := s.readDB.QueryRow("SELECT COUNT(*) FROM check_results").Scan(&left); err != nil {
			t.Fatal(err)
		}
		return left
	}
	if _, err := s.writeDB.Exec(`INSERT INTO audit_log (action,entity,created_at) VALUES ('old','test',?)`, formatTime(time.Now().AddDate(0, 0, -30))); err != nil {
		t.Fatal(err)
	}
	if run() != 1 {
		t.Fatal("worker purged source history after rollup failed")
	}
	var audits int
	if err := s.readDB.QueryRow("SELECT COUNT(*) FROM audit_log WHERE action='old'").Scan(&audits); err != nil || audits != 0 {
		t.Fatalf("a failed rollup held up the rest: %d audit entries, %v", audits, err)
	}
	restore()
	if run() != 0 {
		t.Fatal("worker kept expired history after the rollup succeeded")
	}
}

func TestRollupCheckpointHandlesOpenHoursLateRowsAndRetry(t *testing.T) {
	s := testStore(t)
	m := newTestMonitor(t, s, "incremental")
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Hour).Add(30 * time.Minute)
	old := now.Truncate(24*time.Hour).AddDate(0, 0, -2)
	insertRollupCheck(t, s, m.ID, old, "up", 100)
	insertRollupCheck(t, s, m.ID, now, "up", 100)
	if err := s.RollupPending(ctx, now); err != nil {
		t.Fatal(err)
	}
	var open int
	if err := s.readDB.QueryRow(`SELECT COUNT(*) FROM check_result_hourly WHERE hour=?`, now.Format("2006-01-02T15")).Scan(&open); err != nil {
		t.Fatal(err)
	}
	if open != 0 {
		t.Fatal("current hour was summarized before closing")
	}
	insertRollupCheck(t, s, m.ID, old, "down", 200)
	if err := s.RollupPending(ctx, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var total, up int
	if err := s.readDB.QueryRow(`SELECT total, up_count FROM check_result_daily WHERE monitor_id=? AND day=?`, m.ID, old.Format("2006-01-02")).Scan(&total, &up); err != nil {
		t.Fatal(err)
	}
	if total != 2 || up != 1 {
		t.Fatalf("late result missing: total=%d, up=%d", total, up)
	}
	if err := s.readDB.QueryRow(`SELECT total FROM check_result_hourly WHERE monitor_id=? AND hour=?`, m.ID, now.Format("2006-01-02T15")).Scan(&open); err != nil || open != 1 {
		t.Fatalf("previously open hour was skipped: total=%d, error=%v", open, err)
	}
	var checkpoint string
	if err := s.readDB.QueryRow(`SELECT value FROM meta WHERE key='rollup_scan_id'`).Scan(&checkpoint); err != nil {
		t.Fatal(err)
	}
	insertRollupCheck(t, s, m.ID, old, "down", 300)
	restore := rejectWrites(t, s, "BEFORE INSERT", "check_result_daily", "")
	if err := s.RollupPending(ctx, now.Add(time.Hour)); err == nil {
		t.Fatal("injected daily failure ignored")
	}
	var after string
	if err := s.readDB.QueryRow(`SELECT value FROM meta WHERE key='rollup_scan_id'`).Scan(&after); err != nil || after != checkpoint {
		t.Fatalf("failed pass advanced checkpoint: before=%s, after=%s, error=%v", checkpoint, after, err)
	}
	restore()
	if err := s.RollupPending(ctx, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.readDB.QueryRow(`SELECT total, up_count FROM check_result_daily WHERE monitor_id=? AND day=?`, m.ID, old.Format("2006-01-02")).Scan(&total, &up); err != nil {
		t.Fatal(err)
	}
	if total != 3 || up != 1 {
		t.Fatalf("retry missed failed day: total=%d, up=%d", total, up)
	}
}

func TestInterruptedPurgeProtectsCompleteSummary(t *testing.T) {
	s := testStore(t)
	m := newTestMonitor(t, s, "interrupted purge")
	ctx := context.Background()
	hour := time.Now().UTC().Truncate(time.Hour).AddDate(0, 0, -10)
	times := make([]time.Time, purgeBatchSize+2)
	for i := range times {
		times[i] = hour
	}
	seedChecks(t, s, m.ID, times, func(int) string { return "up" })
	rejectWrites(t, s, "BEFORE DELETE", "check_results", "OLD.id > 5000")
	if _, err := s.PurgeOldData(ctx, hour.Add(time.Hour)); err == nil {
		t.Fatal("expected second purge batch to fail")
	}
	var remaining int
	if err := s.readDB.QueryRow(`SELECT COUNT(*) FROM check_results`).Scan(&remaining); err != nil || remaining != 2 {
		t.Fatalf("partial purge fixture: remaining=%d, error=%v", remaining, err)
	}
	// The surviving data plus late additions now outnumbers the original
	// summary, so a simple count comparison cannot detect partial source data.
	seedChecks(t, s, m.ID, times, func(int) string { return "down" })
	if err := s.RollupHourly(ctx, hour.Format("2006-01-02T15")); err != nil {
		t.Fatal(err)
	}
	var total, up int
	if err := s.readDB.QueryRow(`SELECT total, up_count FROM check_result_hourly WHERE monitor_id=? AND hour=?`, m.ID, hour.Format("2006-01-02T15")).Scan(&total, &up); err != nil {
		t.Fatal(err)
	}
	if total != len(times) || up != len(times) {
		t.Fatalf("partial sources replaced complete summary: total=%d, up=%d", total, up)
	}
}

func TestLegacyPartialSourcesKeepExistingSummaries(t *testing.T) {
	for _, tier := range []string{"raw", "hourly"} {
		t.Run(tier, func(t *testing.T) {
			s := testStore(t)
			m := newTestMonitor(t, s, "legacy partial")
			ctx := context.Background()
			day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -10)
			for h := 0; h < 2; h++ {
				hour := day.Add(time.Duration(h) * time.Hour)
				insertRollupCheck(t, s, m.ID, hour.Add(time.Minute), "up", 100)
				insertRollupCheck(t, s, m.ID, hour.Add(40*time.Minute), "up", 100)
				if err := s.RollupHourly(ctx, hour.Format("2006-01-02T15")); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.RollupDaily(ctx, day.Format("2006-01-02")); err != nil {
				t.Fatal(err)
			}
			if tier == "raw" {
				if _, err := s.writeDB.Exec(`DELETE FROM check_results WHERE created_at < ?`, formatTime(day.Add(30*time.Minute))); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := s.writeDB.Exec(`DELETE FROM check_results WHERE created_at < ?`, formatTime(day.Add(time.Hour))); err != nil {
					t.Fatal(err)
				}
				if _, err := s.writeDB.Exec(`DELETE FROM check_result_hourly WHERE hour=?`, day.Format("2006-01-02T15")); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.RollupPending(ctx, time.Now()); err != nil {
				t.Fatal(err)
			}
			var total int
			if err := s.readDB.QueryRow(`SELECT total FROM check_result_daily WHERE monitor_id=? AND day=?`, m.ID, day.Format("2006-01-02")).Scan(&total); err != nil {
				t.Fatal(err)
			}
			if total != 4 {
				t.Errorf("legacy complete daily summary replaced: total=%d, want 4", total)
			}
		})
	}
}

func TestRetentionSummarizesOldBacklogAndHoles(t *testing.T) {
	s := testStore(t)
	m := newTestMonitor(t, s, "backlog")
	ctx := context.Background()
	today := time.Now().UTC().Truncate(24 * time.Hour)
	for _, days := range []int{120, 5, 2} {
		at := today.AddDate(0, 0, -days).Add(12 * time.Hour)
		insertRollupCheck(t, s, m.ID, at, "up", 100)
		if days == 2 {
			if err := s.RollupHourly(ctx, at.Format("2006-01-02T15")); err != nil {
				t.Fatal(err)
			}
			if err := s.RollupDaily(ctx, at.Format("2006-01-02")); err != nil {
				t.Fatal(err)
			}
		}
	}
	NewRetentionWorker(s, 7, 7, time.Hour, discardLogger()).rollup(ctx)
	for _, days := range []int{120, 5, 2} {
		day := today.AddDate(0, 0, -days).Format("2006-01-02")
		var count int
		if err := s.readDB.QueryRow(`SELECT COALESCE(SUM(total),0) FROM check_result_daily WHERE monitor_id=? AND day=?`, m.ID, day).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Errorf("%s: summarized %d checks, want 1", day, count)
		}
	}
}

func TestPurgeRetainsRawOnSummaryFailure(t *testing.T) {
	s := testStore(t)
	m := newTestMonitor(t, s, "summary failure")
	old := time.Now().UTC().AddDate(0, 0, -10)
	insertRollupCheck(t, s, m.ID, old, "down", 100)
	rejectWrites(t, s, "BEFORE INSERT", "check_result_hourly", "")
	if _, err := s.PurgeOldData(context.Background(), old.Add(24*time.Hour)); err == nil {
		t.Error("purge succeeded despite a failed summary")
	}
	var count int
	if err := s.readDB.QueryRow(`SELECT COUNT(*) FROM check_results WHERE monitor_id=?`, m.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("raw checks after summary failure = %d, want 1", count)
	}
}

func TestRollupPreservesPurgedSourcesAfterRestart(t *testing.T) {
	sqliteOnly(t)
	s := testStore(t)
	m := newTestMonitor(t, s, "purge restart")
	ctx := context.Background()
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -10)
	for h := 0; h < 2; h++ {
		for i := 0; i < 3; i++ {
			insertRollupCheck(t, s, m.ID, day.Add(time.Duration(h)*time.Hour), "up", 100)
		}
		if err := s.RollupHourly(ctx, day.Add(time.Duration(h)*time.Hour).Format("2006-01-02T15")); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RollupDaily(ctx, day.Format("2006-01-02")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PurgeOldData(ctx, day.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	path := s.dbPath
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewSQLiteStore(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	insertRollupCheck(t, reopened, m.ID, day, "down", 500)
	if err := reopened.RollupHourly(ctx, day.Format("2006-01-02T15")); err != nil {
		t.Fatal(err)
	}
	var total, up int
	if err := reopened.readDB.QueryRow(`SELECT total, up_count FROM check_result_hourly WHERE monitor_id=? AND hour=?`, m.ID, day.Format("2006-01-02T15")).Scan(&total, &up); err != nil {
		t.Fatal(err)
	}
	if total != 3 || up != 3 {
		t.Errorf("purged hourly summary replaced: total=%d, up=%d; want 3, 3", total, up)
	}
	if _, err := reopened.PurgeHourlyBefore(ctx, day.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := reopened.RollupHourly(ctx, day.Add(time.Hour).Format("2006-01-02T15")); err != nil {
		t.Fatal(err)
	}
	if err := reopened.RollupDaily(ctx, day.Format("2006-01-02")); err != nil {
		t.Fatal(err)
	}
	if err := reopened.readDB.QueryRow(`SELECT total, up_count FROM check_result_daily WHERE monitor_id=? AND day=?`, m.ID, day.Format("2006-01-02")).Scan(&total, &up); err != nil {
		t.Fatal(err)
	}
	if total != 6 || up != 6 {
		t.Errorf("purged daily summary replaced: total=%d, up=%d; want 6, 6", total, up)
	}
}

func TestDeletingMonitorsDeletesTheirHistoryFirst(t *testing.T) {
	s := testStore(t)
	kept := newTestMonitor(t, s, "kept")
	var ids []int64
	for _, name := range []string{"one", "two", "three"} {
		ids = append(ids, newTestMonitor(t, s, name).ID)
	}
	for _, id := range append(ids, kept.ID) {
		insertRollupCheck(t, s, id, time.Now(), "up", 100)
	}
	count := func(table string) (n int) {
		t.Helper()
		if err := s.readDB.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	expect := func(monitors, checks int) {
		t.Helper()
		if m, c := count("monitors"), count("check_results"); m != monitors || c != checks {
			t.Fatalf("%d monitors with %d checks, want %d with %d", m, c, monitors, checks)
		}
	}
	none := MonitorAccess{MonitorIDs: []int64{kept.ID}}
	if err := s.DeleteMonitor(t.Context(), ids[0], none); err == nil {
		t.Fatal("deleted a monitor without access")
	}
	if _, err := s.BulkDeleteMonitors(t.Context(), append(ids, kept.ID), none); err == nil {
		t.Fatal("deleted monitors without access")
	}
	expect(4, 4)
	allow := rejectWrites(t, s, "BEFORE DELETE", "monitors", "")
	if err := s.DeleteMonitor(t.Context(), ids[0]); err == nil {
		t.Fatal("ignored a failure")
	}
	expect(4, 3)
	allow()
	if err := s.DeleteMonitor(t.Context(), ids[0]); err != nil {
		t.Fatal(err)
	}
	expect(3, 3)
	if n, err := s.BulkDeleteMonitors(t.Context(), ids[1:]); err != nil || n != 2 {
		t.Fatalf("bulk delete: %d %v", n, err)
	}
	expect(1, 1)
}

func TestRollupSurvivesHugeResponseTimes(t *testing.T) {
	s := testStore(t)
	m := newTestMonitor(t, s, "huge")
	day := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -3)
	for _, rt := range []int64{math.MaxInt64, math.MaxInt64, math.MinInt64, 100} {
		insertRollupCheck(t, s, m.ID, day, "up", rt)
	}
	// As saved before response times were limited.
	for _, hour := range []string{"T10", "T11"} {
		if _, err := s.writeDB.Exec(`INSERT INTO check_result_hourly (monitor_id,hour,observation_kind,sum_rt,avg_rt,min_rt,max_rt,p95_rt,up_count,down_count,total)
			VALUES (?,?,'probe',?,?,0,0,0,1,0,1)`, m.ID, day.Format("2006-01-02")+hour, int64(math.MaxInt64), int64(math.MaxInt64)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RollupPending(t.Context(), time.Now()); err != nil {
		t.Fatal(err)
	}
	var sum, total int64
	if err := s.readDB.QueryRow("SELECT sum_rt, total FROM check_result_daily WHERE monitor_id=?", m.ID).Scan(&sum, &total); err != nil {
		t.Fatal(err)
	}
	if total != 6 || sum != 4*MaxResponseTime+100 {
		t.Fatalf("sum %d of %d checks", sum, total)
	}
}
