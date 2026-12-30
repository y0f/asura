package views

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestDashboardTablesStackOnAPhone(t *testing.T) {
	now := time.Now().UTC()
	monitor := &storage.Monitor{ID: 1, Name: "Checkout", Type: "http", Target: "https://example.com", Status: "degraded"}
	incident := &storage.Incident{ID: 2, MonitorID: 1, MonitorName: "Checkout", MonitorStatus: "degraded", Status: "open", Cause: "slow", StartedAt: now.Add(-150 * time.Minute)}
	doc := render(t, DashboardPage(DashboardParams{
		LayoutParams:  testLayout("Dashboard", true),
		Monitors:      []*storage.Monitor{monitor},
		Incidents:     []*storage.Incident{incident},
		ResponseTimes: map[int64]int64{1: 840},
		Hours:         map[int64][]*storage.MonitorHour{1: {{Total: 4, Up: 3}}},
		Total:         1,
		Degraded:      1,
	}))
	tables := elements(doc, "table")
	if len(tables) != 2 {
		t.Fatalf("dashboard has %d tables, want incidents and monitors", len(tables))
	}
	for i, table := range tables {
		if class, _ := attr(table, "class"); !slices.Contains(strings.Fields(class), "table-stacked") {
			t.Errorf("table %d scrolls sideways on a phone: class %q", i, class)
		}
	}
	// A stacked row has no column headings, so its figures carry their own.
	for label, want := range map[string]string{
		"Opened":            utcTime(incident.StartedAt, "minute"),
		"Duration":          "2h 30m",
		"Response":          "840 ms",
		"Uptime 24h":        "75.00%",
		"Response time 24h": "—",
		"Last check":        "—",
	} {
		if got := labelled(doc, label); got != want {
			t.Errorf("%s = %q, want %q", label, got, want)
		}
	}
}
