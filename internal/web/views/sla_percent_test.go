package views

import (
	"strings"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/sla"
)

func TestSLAUptimeDoesNotReadAsMetWhenItIsNot(t *testing.T) {
	for _, tc := range []struct {
		up, total              int64
		target                 float64
		shownTarget, shownPart string
	}{
		{86396, 86400, 99.999, "99.999%", "99.995%"},
		{86400, 86400, 99.999, "99.999%", "100%"},
		{99995, 100000, 99.99, "99.99%", "99.99%"},
		{9994, 10000, 99.95, "99.95%", "99.94%"},
		{99899, 100000, 99.9, "99.90%", "99.89%"},
		{999, 1000, 99.9, "99.90%", "99.90%"},
		{57, 100, 57, "57.00%", "57.00%"},
		{0, 100, 99.9, "99.90%", "0.00%"},
	} {
		pct := float64(tc.up) / float64(tc.total) * 100
		report := textOf(render(t, SLAReportPage(SLAReportParams{Period: time.Now(), Entries: []*sla.ReportEntry{{
			MonitorID: 1, Target: tc.target, TotalChecks: tc.total, UptimePct: pct}}})))
		detail := textOf(render(t, monitorSLA(&SLAData{Target: tc.target, TotalChecks: tc.total, UptimeMonth: pct})))
		for page, text := range map[string]string{"report": report, "monitor": detail} {
			if !strings.Contains(text, tc.shownTarget) || !strings.Contains(text, tc.shownPart) {
				t.Errorf("%s, %d of %d for %v: want %s and %s in %q", page, tc.up, tc.total, tc.target, tc.shownTarget, tc.shownPart, text)
			}
		}
	}
}
