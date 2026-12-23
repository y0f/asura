package views

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

func day(date string, total, up, down int64) *storage.DailyUptime {
	return &storage.DailyUptime{Date: date, TotalChecks: total, UpChecks: up, DownChecks: down}
}

func TestMonthlyUptimes(t *testing.T) {
	for _, tc := range []struct {
		name string
		days []*storage.DailyUptime
		want []string // month, uptime, problems, lowest day and its uptime
	}{
		{"no checks", nil, nil},
		{"a perfect month", []*storage.DailyUptime{day("2026-12-01", 10, 10, 0)},
			[]string{"Dec 100% 0 failed, 0 degraded, 2026-12-01 100%"}},
		{"weighted by checks, newest month first", []*storage.DailyUptime{
			day("2025-12-31", 100, 50, 50), day("2026-11-30", 4, 2, 1), day("2026-12-01", 90, 90, 0), day("2026-12-02", 10, 5, 0),
		}, []string{
			"Dec 95.00% 0 failed, 5 degraded, 2026-12-02 50.00%",
			"Nov 50.00% 1 failed, 1 degraded, 2026-11-30 50.00%",
			"Dec 2025 50.00% 50 failed, 0 degraded, 2025-12-31 50.00%",
		}},
		{"the latest of equal days", []*storage.DailyUptime{day("2026-12-01", 2, 1, 1), day("2026-12-05", 4, 2, 2), day("2026-12-09", 1, 1, 0)},
			[]string{"Dec 57.14% 3 failed, 0 degraded, 2026-12-05 50.00%"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			days := dailyUptimes(tc.days)
			var got []string
			for _, m := range monthlyUptimes(days) {
				got = append(got, m.label(days[0].Day)+" "+m.percent()+" "+m.problems()+", "+m.Lowest.Day.Format(time.DateOnly)+" "+m.Lowest.percent())
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDailyUptimesKeepDaysWithoutChecks(t *testing.T) {
	var got []string
	for _, d := range dailyUptimes([]*storage.DailyUptime{day("2026-02-27", 2, 1, 1), day("2026-03-02", 1, 1, 0)}) {
		got = append(got, d.Day.Format("01-02")+" "+d.percent())
	}
	if want := []string{"03-02 100%", "03-01 —", "02-28 —", "02-27 50.00%"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestResponseLine(t *testing.T) {
	now := time.Date(2026, 12, 23, 14, 32, 0, 0, time.UTC)
	hour := func(ago int, ms ...int64) *storage.MonitorHour {
		h := &storage.MonitorHour{Hour: now.Truncate(time.Hour).Add(-time.Duration(ago) * time.Hour)}
		if len(ms) > 0 {
			h.ResponseTime = &ms[0]
		}
		return h
	}
	for _, tc := range []struct {
		name      string
		hours     []*storage.MonitorHour
		drawn     bool
		path      string
		low, high int64
	}{
		{"no checks", nil, false, "", 0, 0},
		{"no answer", []*storage.MonitorHour{hour(1), hour(0)}, false, "", 0, 0},
		{"the whole window", []*storage.MonitorHour{hour(24, 100), hour(23, 200)}, true, "M1.0 11.4h0L6.0 5.8", 100, 200},
		{"measured zero", []*storage.MonitorHour{hour(0, 0)}, true, "M121.0 17.0h0", 0, 0},
		{"a gap", []*storage.MonitorHour{hour(3, 10), hour(2), hour(1, 10), hour(0, 10)}, true, "M106.0 5.8h0M116.0 5.8h0L121.0 5.8", 10, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line, drawn := newResponseLine(tc.hours, now)
			if drawn != tc.drawn || line.Path != tc.path || line.Low != tc.low || line.High != tc.high {
				t.Errorf("got %+v, %v", line, drawn)
			}
		})
	}
}

func TestDashboardRow(t *testing.T) {
	answered := int64(1812)
	hours := []*storage.MonitorHour{{Hour: time.Now().UTC().Truncate(time.Hour), Total: 4, Up: 3, ResponseTime: &answered}}
	for _, tc := range []struct {
		name, status  string
		limit         int64
		shows, colour string
		coloured      bool
	}{
		{"over its limit", "degraded", 1500, "1,812 ms", "text-warn font-medium", true},
		{"without a known limit", "degraded", 0, "1,812 ms", "text-warn font-medium", false},
		{"within its limit", "up", 2000, "1,812 ms", "text-warn font-medium", false},
		{"paused", "paused", 1500, "Paused", "text-warn font-medium", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := DashboardParams{
				Monitors:       []*storage.Monitor{{ID: 1, Name: "Search", Type: "http", Status: tc.status}},
				ResponseTimes:  map[int64]int64{1: 1812},
				ResponseLimits: map[int64]int64{1: tc.limit},
				Hours:          map[int64][]*storage.MonitorHour{1: hours},
			}
			doc := render(t, dashboardMonitors(p))
			text := textOf(doc)
			if !strings.Contains(text, tc.shows) || !strings.Contains(text, "75.00%") {
				t.Errorf("row lacks %q or its uptime: %s", tc.shows, text)
			}
			if tc.status == "paused" && strings.Contains(text, "1,812 ms") {
				t.Error("a paused monitor shows its last response time as current")
			}
			coloured := false
			for _, cell := range elements(doc, "td") {
				class, _ := attr(cell, "class")
				coloured = coloured || strings.Contains(class, tc.colour)
			}
			if coloured != tc.coloured {
				t.Errorf("response time coloured = %v, want %v", coloured, tc.coloured)
			}
		})
	}
}

func TestChartIncidents(t *testing.T) {
	start := time.Unix(1000, 0)
	end := time.Unix(1300, 0)
	for _, tc := range []struct {
		incident storage.Incident
		want     string
	}{
		{storage.Incident{Severity: "critical", StartedAt: start, ResolvedAt: &end, Cause: "private"}, `[{"start":1000,"end":1300,"status":"down"}]`},
		{storage.Incident{Severity: "warning", StartedAt: start}, `[{"start":1000,"status":"degraded"}]`},
	} {
		if got := chartIncidents([]*storage.Incident{&tc.incident}); got != tc.want {
			t.Errorf("got %s, want %s", got, tc.want)
		}
	}
	if got := chartIncidents(nil); got != "[]" {
		t.Errorf("no incidents = %s", got)
	}
}

func TestIncidentStatusMatchesTheSeverityItOpensWith(t *testing.T) {
	for _, status := range []string{"down", "degraded"} {
		if got := incidentStatus(&storage.Incident{Severity: storage.SeverityForStatus(status)}); got != status {
			t.Errorf("an incident for %s shows as %s", status, got)
		}
	}
}

func TestFormatInt(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", -999: "-999", -1000: "-1,000"} {
		if got := formatInt(n); got != want {
			t.Errorf("formatInt(%d) = %q, want %q", n, got, want)
		}
	}
}
