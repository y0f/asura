package views

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestMonitorTablesStackOnAPhone(t *testing.T) {
	now := time.Now().UTC()
	expires := now.Add(30*24*time.Hour + time.Hour)
	resolved := now.Add(-time.Hour)
	doc := render(t, MonitorDetailPage(MonitorDetailParams{
		LayoutParams: testLayout("API", true),
		Monitor:      fixtureMonitor(),
		Incidents:    []*storage.Incident{{ID: 2, MonitorID: 1, Status: "resolved", Cause: "slow", StartedAt: resolved.Add(-150 * time.Minute), ResolvedAt: &resolved}},
		Checks: &storage.PaginatedResult{Data: []*storage.CheckResult{
			{ObservationKind: storage.ObservationProbe, Status: "up", ResponseTime: 840, StatusCode: 204, CertExpiry: &expires, CreatedAt: now},
		}},
	}))
	tables := elements(doc, "table")
	if len(tables) != 2 {
		t.Fatalf("monitor page has %d tables, want incidents and checks", len(tables))
	}
	for i, table := range tables {
		if class, _ := attr(table, "class"); !slices.Contains(strings.Fields(class), "table-stacked") {
			t.Errorf("table %d scrolls sideways on a phone: class %q", i, class)
		}
	}
	// A stacked row has no column headings, so its figures carry their own.
	for label, want := range map[string]string{
		"Duration": "2h 30m",
		"Response": "840 ms",
		"Code":     "204",
		"Cert":     "30d",
		"Source":   "Server",
	} {
		if got := labelled(doc, label); got != want {
			t.Errorf("%s = %q, want %q", label, got, want)
		}
	}
	// Only a cell with nothing in it, not even a space, is left out of a stacked row.
	cells := elements(tables[1], "td")
	if message := cells[len(cells)-2]; message.FirstChild != nil {
		t.Errorf("a check without a message has %q in that cell", textOf(message))
	}
}
