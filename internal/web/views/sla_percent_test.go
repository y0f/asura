package views

import (
	"strings"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/sla"
	"golang.org/x/net/html"
)

// labelled returns the text of the table cell with a label.
func labelled(n *html.Node, label string) string {
	if got, _ := attr(n, "data-label"); got == label {
		return strings.TrimSpace(textOf(n))
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if text := labelled(child, label); text != "" {
			return text
		}
	}
	return ""
}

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
		{1, 7, 14.285714285714285, "14.285714285714285%", "14.285714285714285%"},
		{0, 100, 99.9, "99.90%", "0.00%"},
	} {
		pct := float64(tc.up) / float64(tc.total) * 100
		report := render(t, SLAReportPage(SLAReportParams{Period: time.Now(), Entries: []*sla.ReportEntry{{
			MonitorID: 1, Target: tc.target, TotalChecks: tc.total, UptimePct: pct}}}))
		detail := textOf(render(t, monitorSLA(&SLAData{Target: tc.target, TotalChecks: tc.total, UptimeMonth: pct})))
		if target, uptime := labelled(report, "Target"), labelled(report, "Uptime"); target != tc.shownTarget || uptime != tc.shownPart {
			t.Errorf("report, %d of %d: target %s, uptime %s; want %s and %s", tc.up, tc.total, target, uptime, tc.shownTarget, tc.shownPart)
		}
		if want := "Target" + tc.shownTarget + "Uptime" + tc.shownPart + "Budget"; !strings.Contains(detail, want) {
			t.Errorf("monitor, %d of %d: want %q in %q", tc.up, tc.total, want, detail)
		}
	}
}
