package storage

import (
	"slices"
	"testing"
	"time"
)

func TestMonitorHours(t *testing.T) {
	s, groups, monitors := accessFixture(t)
	from := time.Date(2026, 1, 2, 3, 30, 0, 0, time.UTC)
	to := from.Add(24 * time.Hour)
	busy, silent, down := monitors[0], monitors[1], monitors[2]
	for _, check := range []struct {
		monitor *Monitor
		at      time.Time
		status  string
		rt      int64
	}{
		{busy, from.Add(-time.Second), "up", 9000},
		{busy, from, "up", 100},
		{busy, from.Add(time.Minute), "degraded", 301},
		{busy, from.Add(2 * time.Minute), "down", 10000},
		{busy, from.Add(3 * time.Hour), "up", 0},
		{busy, to.Add(-time.Minute), "degraded", 71},
		{busy, to, "up", 9000},
		{down, from.Add(time.Hour), "down", 10000},
		{down, from.Add(5*time.Hour - time.Hour/2), "up", 50},
		{down, from.Add(5 * time.Hour), "down", 10000},
		{down, from.Add(5*time.Hour + time.Hour/2 - time.Second), "degraded", 53},
		{down, from.Add(5*time.Hour + time.Hour/2), "up", 900},
	} {
		insertRollupCheck(t, s, check.monitor.ID, check.at, check.status, check.rt)
	}

	type hour struct {
		hour, total, up, response int64 // response is -1 without one
	}
	cases := []struct {
		name   string
		access []MonitorAccess
		want   map[int64][]hour
	}{
		{"every monitor", nil, map[int64][]hour{busy.ID: {{3, 3, 1, 200}, {6, 1, 1, 0}, {27, 1, 0, 71}}, down.ID: {{4, 1, 0, -1}, {8, 3, 1, 51}, {9, 1, 1, 900}}}},
		{"one monitor", []MonitorAccess{{MonitorIDs: []int64{down.ID}}}, map[int64][]hour{down.ID: {{4, 1, 0, -1}, {8, 3, 1, 51}, {9, 1, 1, 900}}}},
		{"another group", []MonitorAccess{{GroupIDs: []int64{groups[1].ID}}}, nil},
		{"no monitor", []MonitorAccess{{}}, nil},
	}
	for _, source := range []string{"checks", "summaries"} {
		if source == "summaries" {
			if err := s.RollupPending(t.Context(), to); err != nil {
				t.Fatal(err)
			}
		}
		for _, tc := range cases {
			t.Run(source+"/"+tc.name, func(t *testing.T) {
				got, err := s.GetMonitorHours(t.Context(), []int64{busy.ID, silent.ID, down.ID}, from, to, tc.access...)
				if err != nil || len(got) != len(tc.want) {
					t.Fatalf("%d monitors, want %d: %v", len(got), len(tc.want), err)
				}
				for id, want := range tc.want {
					var hours []hour
					for _, h := range got[id] {
						response := int64(-1)
						if h.ResponseTime != nil {
							response = *h.ResponseTime
						}
						hours = append(hours, hour{int64(h.Hour.Sub(from.Truncate(24*time.Hour)) / time.Hour), h.Total, h.Up, response})
					}
					if !slices.Equal(hours, want) {
						t.Errorf("monitor %d: %v, want %v", id, hours, want)
					}
				}
			})
		}
	}
}

func TestMonitorsSortedByStatusStartWithProblems(t *testing.T) {
	s, _, monitors := accessFixture(t)
	for i, status := range []string{"up", "degraded", "down", "down", "pending"} {
		if err := s.UpsertMonitorStatus(t.Context(), &MonitorStatus{MonitorID: monitors[i].ID, Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	// A paused monitor keeps the status it had.
	if err := s.UpsertMonitorStatus(t.Context(), &MonitorStatus{MonitorID: monitors[5].ID, Status: "down"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMonitorEnabled(t.Context(), monitors[5].ID, false); err != nil {
		t.Fatal(err)
	}
	page, err := s.ListMonitors(t.Context(), MonitorListFilter{Sort: "status"}, Pagination{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range page.Data.([]*Monitor) {
		got = append(got, m.Name)
	}
	if want := []string{"monitor-2", "monitor-3", "monitor-1", "monitor-4", "monitor-0", "monitor-5"}; !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestIncidentListNamesTheMonitorStatus(t *testing.T) {
	s, _, monitors := accessFixture(t)
	m := monitors[0]
	if _, _, err := s.RecordIncidentFailure(t.Context(), m.ID, "critical", "refused"); err != nil {
		t.Fatal(err)
	}
	all, none := []MonitorAccess{{All: true}}, []MonitorAccess{{}}
	for _, tc := range []struct {
		name, status string
		enabled      bool
		read         []MonitorAccess
		want         string
	}{
		{"down", "down", true, all, "down"},
		{"recovering", "degraded", true, all, "degraded"},
		{"paused", "down", false, all, "paused"},
		{"unreadable monitor", "down", true, none, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := s.UpsertMonitorStatus(t.Context(), &MonitorStatus{MonitorID: m.ID, Status: tc.status}); err != nil {
				t.Fatal(err)
			}
			if err := s.SetMonitorEnabled(t.Context(), m.ID, tc.enabled); err != nil {
				t.Fatal(err)
			}
			page, err := s.ListIncidentsFiltered(t.Context(), IncidentListFilter{MonitorID: m.ID, Access: all, MonitorReadAccess: tc.read}, Pagination{Page: 1, PerPage: 10})
			if err != nil {
				t.Fatal(err)
			}
			if incidents := page.Data.([]*Incident); len(incidents) != 1 || incidents[0].MonitorStatus != tc.want {
				t.Errorf("incidents = %+v, want one with monitor status %q", incidents, tc.want)
			}
		})
	}
}
