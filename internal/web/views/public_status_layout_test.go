package views

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestPublicOverviewCountsCurrentStatesWithoutDuplicatingGroups(t *testing.T) {
	monitors := []MonitorWithUptime{
		{Monitor: &storage.Monitor{Name: "Healthy", Status: "up"}},
		{Monitor: &storage.Monitor{Name: "Slow", Status: "degraded"}},
		{Monitor: &storage.Monitor{Name: "Unavailable", Status: "down"}},
		{Monitor: &storage.Monitor{Name: "Waiting", Status: "pending"}},
	}
	p := PublicStatusPageParams{Monitors: monitors, HasGroups: true, Groups: []MonitorGroup{
		{Name: "Platform", Monitors: monitors[:2]},
		{Name: "Other services", Monitors: monitors[2:]},
	}}
	if got := publicServiceSummary(p); got != "1 operational · 1 degraded · 1 outage · 1 awaiting data" {
		t.Fatalf("current-state summary = %q", got)
	}
	if got := publicServiceSummary(PublicStatusPageParams{}); strings.Contains(got, "operational") {
		t.Fatalf("empty page claimed healthy services: %q", got)
	}
}

func TestPublicStatusUsesLabelsAndEscapesServiceIdentity(t *testing.T) {
	row := MonitorWithUptime{Monitor: &storage.Monitor{Name: `<script>private()</script>`, Type: "manual", Status: "degraded"}}
	doc := render(t, statusServices([]MonitorWithUptime{row}, time.Now()))
	if !strings.Contains(textOf(doc), row.Monitor.Name) {
		t.Fatal("service identity was not escaped")
	}
	if !strings.Contains(textOf(doc), "Degraded") || !strings.Contains(textOf(doc), "Reported status") {
		t.Fatal("status meaning depends on colour instead of text")
	}
}

func TestPublicPageShowsMaintenance(t *testing.T) {
	start := time.Date(2026, 12, 11, 10, 30, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	text := textOf(render(t, PublicStatusPage(PublicStatusPageParams{Maintenance: []storage.PublicMaintenance{
		{Name: "Move <1>", Active: true}, {Name: "Upgrade", StartTime: &start, EndTime: &end},
	}})))
	for _, want := range []string{"Move <1>", "In progress", "Until further notice", "Upgrade", "Scheduled", "Dec 11, 10:30 UTC", "Dec 11, 11:30 UTC"} {
		if !strings.Contains(text, want) {
			t.Errorf("the page omits %q", want)
		}
	}
	if text := textOf(render(t, PublicStatusPage(PublicStatusPageParams{}))); strings.Contains(text, "maintenance") {
		t.Error("a page without maintenance mentions it")
	}
}

func TestPublicUptimeCoversItsPeriod(t *testing.T) {
	now := time.Date(2026, 12, 23, 14, 0, 0, 0, time.UTC)
	m := MonitorWithUptime{Monitor: &storage.Monitor{Name: "API", Type: "http"}, Days: []*storage.DailyUptime{
		day("2026-10-01", 100, 0, 100), day("2026-12-01", 100, 50, 50), day("2026-12-16", 100, 50, 50), day("2026-12-23", 100, 100, 0),
	}}
	for period, want := range map[int]string{7: "100%", 30: "66.67%", publicDays: "50.00%"} {
		if got := SumUptime(m.daysSince(now, period)).percent(); got != want {
			t.Errorf("%d days = %s, want %s", period, got, want)
		}
	}
	if got := m.firstDay(now); got != "Oct 1, 2026" {
		t.Errorf("incomplete period starts on %q", got)
	}
	m.Days = m.Days[:1]
	if got := SumUptime(m.daysSince(now, 7)).percent(); got != "—" {
		t.Errorf("a period without checks = %s", got)
	}
	m.Days = []*storage.DailyUptime{day("2026-09-25", 1, 1, 0)}
	if got := m.firstDay(now); got != "" {
		t.Errorf("complete period starts on %q", got)
	}
}

func TestPublicHistoryListsDaysWithProblems(t *testing.T) {
	service := func(name string, days ...*storage.DailyUptime) MonitorWithUptime {
		for _, d := range days {
			d.UptimePct, _ = storage.SummarizeUptime([]*storage.DailyUptime{d})
		}
		return MonitorWithUptime{Monitor: &storage.Monitor{Name: name, Type: "http"}, Days: days}
	}
	p := PublicStatusPageParams{Now: time.Date(2026, 12, 4, 14, 0, 0, 0, time.UTC), Monitors: []MonitorWithUptime{
		service("Web <1>", day("2026-09-05", 100, 0, 100), day("2026-12-01", 100, 100, 0), day("2026-12-02", 100, 99, 1), day("2026-12-03", 0, 0, 0)),
		service("API", day("2026-12-02", 4, 2, 0), day("2026-12-04", 4, 3, 1)),
	}}
	want := []problemDay{
		{"2026-12-04", []serviceUptime{{"API", "75.00%"}}},
		{"2026-12-02", []serviceUptime{{"Web <1>", "99.00%"}, {"API", "50.00%"}}},
	}
	days := p.problemDays()
	if !reflect.DeepEqual(days, want) {
		t.Fatalf("problem days = %v, want %v", days, want)
	}
	text := textOf(render(t, statusHistory(days)))
	for _, part := range []string{"Dec 4, 2026", "Web <1>", "99.00%"} {
		if !strings.Contains(text, part) {
			t.Errorf("history omits %q", part)
		}
	}
	if text := textOf(render(t, statusHistory(nil))); !strings.Contains(text, "No service was below 100%") {
		t.Errorf("history without problems = %q", text)
	}
}
