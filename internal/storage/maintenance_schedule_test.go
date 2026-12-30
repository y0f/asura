package storage

import (
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestMonthlyMaintenanceUsesTheLastDayOfAShortMonth(t *testing.T) {
	from := func(day int, length time.Duration) *MaintenanceWindow {
		start := time.Date(2026, 1, day, 23, 0, 0, 0, time.UTC)
		return &MaintenanceWindow{Recurring: "monthly", StartTime: start, EndTime: start.Add(length)}
	}
	for _, tc := range []struct {
		name string
		mw   *MaintenanceWindow
		at   string
		want bool
	}{
		{"31st in January", from(31, time.Hour), "2026-01-31T23:30:00Z", true},
		{"31st in February", from(31, time.Hour), "2026-02-28T23:30:00Z", true},
		{"31st in a leap year", from(31, time.Hour), "2028-02-29T23:30:00Z", true},
		{"31st, a day early in a leap year", from(31, time.Hour), "2028-02-28T23:30:00Z", false},
		{"31st in April", from(31, time.Hour), "2026-04-30T23:30:00Z", true},
		{"31st, a day early in March", from(31, time.Hour), "2026-03-30T23:30:00Z", false},
		{"31st into the next month", from(31, 2*time.Hour), "2026-03-01T00:30:00Z", true},
		{"31st, over", from(31, 2*time.Hour), "2026-03-01T01:00:00Z", false},
		{"30th in February", from(30, time.Hour), "2026-02-28T23:30:00Z", true},
		{"30th in April", from(30, time.Hour), "2026-04-30T23:30:00Z", true},
		{"30th in March", from(30, time.Hour), "2026-03-31T23:30:00Z", false},
		{"28th in March", from(28, time.Hour), "2026-03-31T23:30:00Z", false},
	} {
		at, err := time.Parse(time.RFC3339, tc.at)
		if err != nil {
			t.Fatal(err)
		}
		if got := isInWindow(tc.mw, at); got != tc.want {
			t.Errorf("%s: %v at %s, want %v", tc.name, got, tc.at, tc.want)
		}
	}
}

func TestRecurringMaintenanceWaitsForItsFirstWindow(t *testing.T) {
	start := time.Date(2027, 3, 31, 23, 0, 0, 500, time.UTC)
	for _, recurring := range []string{"daily", "weekly", "monthly"} {
		s := testStore(t)
		mon := createTestMonitor(t, s, t.Context(), recurring)
		mw := &MaintenanceWindow{Name: recurring, Recurring: recurring, StartTime: start, EndTime: start.Add(2 * time.Hour)}
		if err := s.CreateMaintenanceWindow(t.Context(), mw); err != nil {
			t.Fatal(err)
		}
		previous := map[string]time.Time{
			"daily":   start.AddDate(0, 0, -1),
			"weekly":  start.AddDate(0, 0, -7),
			"monthly": time.Date(2027, 2, 28, 23, 0, 0, 0, time.UTC),
		}[recurring]
		for _, tc := range []struct {
			name string
			at   time.Time
			want bool
		}{
			{"an earlier occurrence", previous.Add(time.Minute), false},
			{"an earlier occurrence, past midnight", previous.Add(90 * time.Minute), false},
			{"the first window", start.Add(time.Minute), true},
			{"the first window, past midnight", start.Add(90 * time.Minute), true},
		} {
			got, err := s.IsMonitorInMaintenance(t.Context(), mon.ID, tc.at)
			if err != nil || got != tc.want {
				t.Errorf("%s, %s: %v %v, want %v", recurring, tc.name, got, err, tc.want)
			}
		}
	}
}

func TestCronMaintenanceLastsExactlyAsLongAsItsWindow(t *testing.T) {
	start := time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC)
	for _, length := range []time.Duration{time.Second, 30 * time.Second, time.Minute, 90 * time.Second, time.Hour} {
		mw := &MaintenanceWindow{Recurring: "cron", CronExpr: "0 2 * * *", StartTime: start, EndTime: start.Add(length)}
		fires := time.Date(2026, 11, 3, 2, 0, 0, 0, time.UTC)
		for _, tc := range []struct {
			after time.Duration
			want  bool
		}{{-time.Nanosecond, false}, {0, true}, {length - time.Nanosecond, true}, {length, false}} {
			if got := isInWindow(mw, fires.Add(tc.after)); got != tc.want {
				t.Errorf("%s window, %s after it fires: %v, want %v", length, tc.after, got, tc.want)
			}
		}
	}
}

func TestMaintenanceAlertsNameTheirWindow(t *testing.T) {
	s := testStore(t)
	newTestChannel(t, s, "webhook")
	window := startMaintenance(t, s)
	other := &MaintenanceWindow{Name: "switched off", Recurring: "manual"}
	if err := s.CreateMaintenanceWindow(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{window.ID, other.ID} {
		if err := s.DeleteMaintenanceWindow(t.Context(), id, MonitorAccess{All: true}); err != nil {
			t.Fatal(err)
		}
	}
	// Deleting a window that is on ends it; one that is off ended before.
	wantOutboxEvents(t, s, EventMaintenanceEnded)
	got := claim(t, s, 1)
	if len(got) != 1 || got[0].Payload.MaintenanceID != window.ID || got[0].Payload.Message != "[MAINTENANCE] maintenance ended" {
		t.Fatalf("claimed %+v", got)
	}
}

func TestDeletingAMonitorEndsTheMaintenanceItTakesAlong(t *testing.T) {
	s := testStore(t)
	mon, other := newTestMonitor(t, s, "deleted"), newTestMonitor(t, s, "kept")
	newTestChannel(t, s, "webhook")
	var only *MaintenanceWindow
	for _, mw := range []*MaintenanceWindow{
		{Name: "only", Recurring: "manual", Active: true, MonitorIDs: []int64{mon.ID}},
		{Name: "off", Recurring: "manual", MonitorIDs: []int64{mon.ID}},
		{Name: "shared", Recurring: "manual", Active: true, MonitorIDs: []int64{mon.ID, other.ID}},
	} {
		if err := s.CreateMaintenanceWindow(t.Context(), mw); err != nil {
			t.Fatal(err)
		}
		if only == nil {
			only = mw
		}
	}
	if err := s.DeleteMonitor(t.Context(), mon.ID); err != nil {
		t.Fatal(err)
	}
	wantOutboxEvents(t, s, EventMaintenanceEnded)
	if got := claim(t, s, 1); len(got) != 1 || got[0].Payload.MaintenanceID != only.ID {
		t.Fatalf("claimed %+v", got)
	}
}

func TestMaintenanceEndWaitsForItsStart(t *testing.T) {
	s := testStore(t)
	newTestChannel(t, s, "webhook")
	window := &MaintenanceWindow{Name: "upgrade", Recurring: "manual"}
	if err := s.CreateMaintenanceWindow(t.Context(), window); err != nil {
		t.Fatal(err)
	}
	toggle := func() {
		t.Helper()
		if _, err := s.FlipMaintenanceWindow(t.Context(), window.ID, []MonitorAccess{{All: true}}); err != nil {
			t.Fatal(err)
		}
	}
	toggle()
	if got := claim(t, s, 1); len(got) != 1 || got[0].EventType != EventMaintenanceStarted {
		t.Fatalf("claimed %+v", got)
	}
	toggle()
	makeDue(t, s) // The first attempt failed.
	for _, want := range []string{EventMaintenanceStarted, EventMaintenanceEnded} {
		got := claim(t, s, 1)
		if len(got) != 1 || got[0].EventType != want {
			t.Fatalf("claimed %+v, want %s", got, want)
		}
		finish(t, s, got[0])
	}
}

func TestChangingARunningMaintenanceToAScheduleEndsIt(t *testing.T) {
	s := testStore(t)
	newTestChannel(t, s, "webhook")
	window := startMaintenance(t, s)
	all := []MonitorAccess{{All: true}}
	reschedule := func(recurring string) {
		t.Helper()
		start := time.Now().Add(3 * time.Hour)
		if _, err := s.UpdateMaintenanceWindowWithActions(t.Context(), window.ID, func(current *MaintenanceWindow) (*MaintenanceWindow, error) {
			current.Recurring, current.StartTime, current.EndTime = recurring, start, start.Add(time.Hour)
			return current, nil
		}, MaintenanceUpdateAccess{Update: all, Toggle: all}); err != nil {
			t.Fatal(err)
		}
	}
	reschedule("daily")
	wantOutboxEvents(t, s, EventMaintenanceEnded)
	reschedule("weekly")
	if err := s.DeleteMaintenanceWindow(t.Context(), window.ID, all...); err != nil {
		t.Fatal(err)
	}
	wantOutboxEvents(t, s, EventMaintenanceEnded)
}

func TestMaintenanceWithAnUnreadableMonitorListCanBeDeleted(t *testing.T) {
	s := testStore(t)
	window := startMaintenance(t, s)
	if _, err := s.writeDB.Exec("UPDATE maintenance_windows SET monitor_ids='' WHERE id=?", window.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMaintenanceWindow(t.Context(), window.ID); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.readDB.QueryRow("SELECT COUNT(*) FROM maintenance_windows").Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d windows left, %v", left, err)
	}
}

func TestMaintenanceAlertsOfOtherWindowsDoNotWait(t *testing.T) {
	s := testStore(t)
	newTestChannel(t, s, "webhook")
	var windows []*MaintenanceWindow
	for range 12 { // IDs 1 and 12 share a first digit.
		window := &MaintenanceWindow{Name: "upgrade", Recurring: "manual"}
		if err := s.CreateMaintenanceWindow(t.Context(), window); err != nil {
			t.Fatal(err)
		}
		windows = append(windows, window)
	}
	first, last := windows[0], windows[11]
	for _, window := range []*MaintenanceWindow{first, last} {
		if _, err := s.FlipMaintenanceWindow(t.Context(), window.ID, []MonitorAccess{{All: true}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []int64{first.ID, last.ID} {
		got := claim(t, s, 1)
		if len(got) != 1 || got[0].Payload.MaintenanceID != want {
			t.Fatalf("claimed %+v, want window %d", got, want)
		}
		makeDue(t, s) // The attempt failed.
	}
}

// Making a window that is on follow a schedule, or the reverse, switches it.
func TestSwitchingMaintenanceThroughItsScheduleNeedsToggle(t *testing.T) {
	all, none := []MonitorAccess{{All: true}}, []MonitorAccess{{}}
	for _, tc := range []struct {
		from, to string
		active   bool
		needs    bool
	}{
		{"manual", "daily", true, true},
		{"daily", "manual", true, true},
		{"manual", "daily", false, false},
		{"daily", "weekly", true, false},
	} {
		s := testStore(t)
		newTestChannel(t, s, "webhook")
		start := time.Now()
		window := &MaintenanceWindow{Name: "upgrade", Recurring: tc.from, Active: tc.active, StartTime: start, EndTime: start.Add(time.Hour)}
		if err := s.CreateMaintenanceWindow(t.Context(), window); err != nil {
			t.Fatal(err)
		}
		update := func(toggle []MonitorAccess) error {
			_, err := s.UpdateMaintenanceWindowWithActions(t.Context(), window.ID, func(current *MaintenanceWindow) (*MaintenanceWindow, error) {
				current.Recurring = tc.to
				return current, nil
			}, MaintenanceUpdateAccess{Update: all, Toggle: toggle})
			return err
		}
		if err := update(none); errors.Is(err, sql.ErrNoRows) != tc.needs || (err != nil) != tc.needs {
			t.Errorf("%s to %s, active %v: %v without toggle, want refused %v", tc.from, tc.to, tc.active, err, tc.needs)
		}
		if tc.needs {
			wantOutboxEvents(t, s)
			if err := update(all); err != nil {
				t.Errorf("%s to %s with toggle: %v", tc.from, tc.to, err)
			}
		}
	}
}

func TestLongCronMaintenanceIsFoundQuickly(t *testing.T) {
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	window := &MaintenanceWindow{Recurring: "cron", CronExpr: "0 0 30 2 *", StartTime: at, EndTime: at.Add(1<<63 - 1)}
	begin := time.Now()
	if isInWindow(window, at) {
		t.Error("30 February does not exist")
	}
	if took := time.Since(begin); took > time.Second {
		t.Errorf("took %v", took)
	}
	window.CronExpr = "0 0 1 1 *"
	if !isInWindow(window, at) {
		t.Error("the window of 1 January lasts for centuries")
	}
}
