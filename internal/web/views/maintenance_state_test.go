package views

import (
	"strings"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestRecurringMaintenanceIsScheduledUntilItsFirstWindow(t *testing.T) {
	for _, tc := range []struct {
		recurring string
		start     time.Duration
		want      string
	}{
		{"daily", time.Hour, "Scheduled"},
		{"weekly", time.Hour, "Scheduled"},
		{"monthly", time.Hour, "Scheduled"},
		{"weekly", -time.Hour, "Recurring"},
		{"cron", time.Hour, "Recurring"},
	} {
		start := time.Now().Add(tc.start)
		window := &storage.MaintenanceWindow{Recurring: tc.recurring, StartTime: start, EndTime: start.Add(time.Minute)}
		if got, _ := maintenanceState(window); got != tc.want {
			t.Errorf("%s from %s: %q, want %q", tc.recurring, tc.start, got, tc.want)
		}
		var page strings.Builder
		if err := MaintenanceListPage(MaintenanceListParams{Windows: []*storage.MaintenanceWindow{window}}).Render(t.Context(), &page); err != nil {
			t.Fatal(err)
		}
		if got, want := strings.Contains(page.String(), ", from "), tc.want == "Scheduled"; got != want {
			t.Errorf("%s from %s: shows the first date = %v, want %v", tc.recurring, tc.start, got, want)
		}
	}
}
