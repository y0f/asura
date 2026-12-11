package views

import (
	"testing"

	"github.com/y0f/asura/v4/internal/sla"
)

func TestSLAState(t *testing.T) {
	for _, tc := range []struct {
		name             string
		checks           int64
		atRisk, breached bool
		want             string
	}{
		{"no samples", 0, false, false, "No checks"},
		{"within budget", 5, false, false, "Within budget"},
		{"at risk", 5, true, false, "Budget low"},
		{"breached", 5, false, true, "Budget spent"},
		{"breached after being at risk", 5, true, true, "Budget spent"},
	} {
		if label, _ := slaState(tc.checks, tc.atRisk, tc.breached); label != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, label, tc.want)
		}
	}
	p := SLAReportParams{Entries: []*sla.ReportEntry{{TotalChecks: 0}, {TotalChecks: 10}, {TotalChecks: 10, Breached: true}}}
	if p.withinBudget() != 1 {
		t.Fatal("unmeasured or breached entries counted as within budget")
	}
}
