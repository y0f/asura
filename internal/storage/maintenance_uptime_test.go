package storage

import (
	"testing"
	"time"
)

func TestUptimeLeavesOutChecksDuringMaintenance(t *testing.T) {
	s := testStore(t)
	agent := &Agent{Name: "late", Enabled: true}
	if err := s.CreateAgent(t.Context(), agent); err != nil {
		t.Fatal(err)
	}
	worked, other := newTestMonitor(t, s, "worked on"), newTestMonitor(t, s, "other")
	worked.AgentEnabled = true
	if err := s.UpdateMonitor(t.Context(), worked); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMonitorAgentIDs(t.Context(), worked.ID, []int64{agent.ID}); err != nil {
		t.Fatal(err)
	}
	worked, err := s.GetMonitor(t.Context(), worked.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	day := now.Truncate(24*time.Hour).AddDate(0, 0, -2)
	noon := day.Add(12 * time.Hour)
	// record saves a check now, as in use, and then moves it to its place in history.
	record := func(m *Monitor, at time.Time, check CheckResult) {
		t.Helper()
		check.MonitorID = m.ID
		if err := s.RecordMonitorCheck(t.Context(), m, &check, nil, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := s.writeDB.Exec("UPDATE check_results SET created_at=? WHERE id=?", formatTime(at), check.ID); err != nil {
			t.Fatal(err)
		}
	}
	record(worked, noon, CheckResult{Status: "down", ResponseTime: 100})
	record(worked, noon.Add(time.Minute), CheckResult{Status: "up", ResponseTime: 100})

	window := &MaintenanceWindow{Name: "deploy", Recurring: "manual", Active: true, MonitorIDs: []int64{worked.ID}}
	past := &MaintenanceWindow{Name: "over", StartTime: now.Add(-2 * time.Hour), EndTime: now.Add(-time.Hour), MonitorIDs: []int64{worked.ID}}
	for _, mw := range []*MaintenanceWindow{window, past} {
		if err := s.CreateMaintenanceWindow(t.Context(), mw); err != nil {
			t.Fatal(err)
		}
	}
	for _, status := range []string{"down", "degraded", "up"} {
		record(worked, noon.Add(2*time.Minute), CheckResult{Status: status, ResponseTime: 9000})
		record(worked, noon.Add(time.Hour), CheckResult{Status: status, ResponseTime: 9000})
		record(other, noon.Add(2*time.Minute), CheckResult{Status: status, ResponseTime: 100})
	}
	// Deleting the window does not bring its checks back.
	if err := s.DeleteMaintenanceWindow(t.Context(), window.ID); err != nil {
		t.Fatal(err)
	}
	// An agent can report a check after the window in which it ran.
	record(worked, noon.Add(3*time.Minute), CheckResult{Status: "down", ResponseTime: 9000, AgentID: &agent.ID, CreatedAt: now.Add(-90 * time.Minute)})
	record(worked, noon.Add(3*time.Minute), CheckResult{Status: "up", ResponseTime: 100, AgentID: &agent.ID, CreatedAt: now.Add(-30 * time.Minute)})

	for _, source := range []string{"checks", "summaries", "days"} {
		switch source {
		case "summaries":
			if err := s.RollupPending(t.Context(), day.Add(20*time.Hour)); err != nil {
				t.Fatal(err)
			}
		case "days":
			if _, err := s.purgeCheckHistory(t.Context(), now, now); err != nil {
				t.Fatal(err)
			}
		}
		for _, maxPoints := range []int{1, 500} {
			points, err := s.GetResponseTimeSeries(t.Context(), worked.ID, now.AddDate(0, 0, -30), now, maxPoints)
			if err != nil || len(points) == 0 {
				t.Errorf("%s: chart %+v, %v", source, points, err)
			}
			for _, point := range points {
				if point.ResponseTime != 100 {
					t.Errorf("%s: chart has %d ms, want only the checks at 100 ms", source, point.ResponseTime)
				}
			}
		}
		for _, tc := range []struct {
			monitor         *Monitor
			total, up, down int64
		}{{worked, 3, 2, 1}, {other, 3, 1, 1}} {
			days, err := s.GetDailyUptime(t.Context(), tc.monitor.ID, day, now)
			if err != nil || len(days) != 1 || days[0].TotalChecks != tc.total || days[0].UpChecks != tc.up || days[0].DownChecks != tc.down {
				t.Errorf("%s, %s: uptime from %+v, %v; want %d checks, %d up, %d down", source, tc.monitor.Name, days, err, tc.total, tc.up, tc.down)
			}
			if source == "days" {
				continue // The response time of an hour with failures needs its checks.
			}
			hours, err := s.GetMonitorHours(t.Context(), []int64{tc.monitor.ID}, day, now)
			got := hours[tc.monitor.ID]
			if err != nil || len(got) != 1 || got[0].Total != tc.total || got[0].Up != tc.up || got[0].ResponseTime == nil || *got[0].ResponseTime != 100 {
				t.Errorf("%s, %s: hours %+v, %v; want one with %d checks, %d up, at 100 ms", source, tc.monitor.Name, got, err, tc.total, tc.up)
			}
		}
	}
}
