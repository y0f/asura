package views

import (
	"fmt"
	"strings"

	"github.com/y0f/asura/v4/internal/storage"
)

type DailyBar struct {
	Date      string
	UptimePct float64
	HasData   bool
	Label     string
}

type MonitorWithUptime struct {
	Monitor     *storage.Monitor
	DailyBars   []DailyBar
	Uptime90d   float64
	UptimeLabel string
	GroupName   string
}

type MonitorGroup struct {
	Name     string
	Monitors []MonitorWithUptime
}

// SubscriptionDraft is a rejected subscription and the reason.
type SubscriptionDraft struct {
	Type, Email, WebhookURL string
	Error                   string
}

// subscription is what the form starts from.
func (p PublicStatusPageParams) subscription() SubscriptionDraft {
	draft := SubscriptionDraft{}
	if p.Subscription != nil {
		draft = *p.Subscription
	}
	if draft.Type != "webhook" {
		draft.Type = "email"
	}
	return draft
}

type PublicStatusPageParams struct {
	Title                string
	BasePath             string
	Config               *storage.StatusPage
	Monitors             []MonitorWithUptime
	Groups               []MonitorGroup
	HasGroups            bool
	Overall              string
	Incidents            []*storage.Incident
	HasIncidents         bool
	SubscriptionsEnabled bool
	Message              string
	// Subscription is a rejected subscription, shown again in its form.
	Subscription *SubscriptionDraft
}

// SubscriberPageParams describes the page behind an emailed link. Action labels
// the button that follows the link, or is blank once it was.
type SubscriberPageParams struct {
	BasePath string
	Heading  string
	Message  string
	Action   string
}

type StatusPageAuthParams struct {
	Title    string
	BasePath string
	Slug     string
	Error    string
}

// Styles are sanitized when saved. Escape the HTML raw-text delimiter as CSS
// as well, so legacy values cannot close the style element during rendering.
func publicCustomStyle(css string) string {
	return "<style>" + strings.ReplaceAll(css, "</", `\3c /`) + "</style>"
}

// publicOverall turns the overall status into visitor-facing wording. A single
// failing monitor out of many is a partial outage, not a major one.
func publicOverall(p PublicStatusPageParams) (label, tone string) {
	switch p.Overall {
	case "unknown":
		return "Awaiting status data", "muted"
	case "operational":
		return "All systems operational", "ok"
	case "degraded":
		return "Degraded performance", "warn"
	}
	total, down := 0, 0
	for _, m := range p.allMonitors() {
		total++
		if m.Monitor.Status == "down" {
			down++
		}
	}
	if total > 0 && down*2 >= total {
		return "Major outage", "crit"
	}
	return "Partial outage", "major"
}

func (p PublicStatusPageParams) allMonitors() []MonitorWithUptime {
	if !p.HasGroups {
		return p.Monitors
	}
	var all []MonitorWithUptime
	for _, g := range p.Groups {
		all = append(all, g.Monitors...)
	}
	return all
}

// publicStatus is the visitor-facing wording for a monitor status.
func publicStatus(status string) (label, tone string) {
	switch status {
	case "up":
		return "Operational", "ok"
	case "degraded":
		return "Degraded", "warn"
	case "down":
		return "Outage", "crit"
	case "paused":
		return "Paused", "neutral"
	default:
		return "No data", "neutral"
	}
}

func publicIncidentStatus(status string) string {
	switch status {
	case "open":
		return "Investigating"
	case "acknowledged":
		return "Identified"
	case "resolved":
		return "Resolved"
	default:
		return capitalize(status)
	}
}

func publicServiceSummary(p PublicStatusPageParams) string {
	counts := [4]int{}
	for _, m := range p.allMonitors() {
		switch m.Monitor.Status {
		case "up":
			counts[0]++
		case "degraded":
			counts[1]++
		case "down":
			counts[2]++
		default:
			counts[3]++
		}
	}
	var parts []string
	for i, word := range []string{"operational", "degraded", "outage", "awaiting data"} {
		if count := counts[i]; count > 0 {
			if i == 2 && count > 1 {
				word = "outages"
			}
			parts = append(parts, fmt.Sprintf("%d %s", count, word))
		}
	}
	if len(parts) == 0 {
		return "Service status will appear here when monitors are published."
	}
	return strings.Join(parts, " \u00b7 ")
}

func uptimeSummary(mwu MonitorWithUptime) string {
	bad, measured := 0, 0
	for _, b := range mwu.DailyBars {
		if b.HasData {
			measured++
			if b.UptimePct < 99.9 {
				bad++
			}
		}
	}
	if measured == 0 {
		return "No check data for the last 90 days."
	}
	return fmt.Sprintf("%s uptime over the last 90 days; %s with checks, %d below 99.9%% uptime.", mwu.UptimeLabel, Count(int64(measured), "day", "days"), bad)
}
