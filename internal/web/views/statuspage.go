package views

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

// publicDays is how far back a public page looks.
const publicDays = 90

type MonitorWithUptime struct {
	Monitor   *storage.Monitor
	Days      []*storage.DailyUptime // the last 90 days, oldest first
	GroupName string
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
	if !p.SendsEmail {
		draft.Type = "webhook"
	} else if draft.Type != "webhook" {
		draft.Type = "email"
	}
	return draft
}

type PublicStatusPageParams struct {
	Title                string
	BasePath             string
	Now                  time.Time
	Config               *storage.StatusPage
	Monitors             []MonitorWithUptime
	Groups               []MonitorGroup
	HasGroups            bool
	Overall              string
	Maintenance          []storage.PublicMaintenance
	Incidents            []*storage.Incident
	HasIncidents         bool
	SubscriptionsEnabled bool
	SendsEmail           bool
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

// daysSince returns the last days of the period, today included.
func (m MonitorWithUptime) daysSince(now time.Time, period int) []*storage.DailyUptime {
	first := now.AddDate(0, 0, 1-period).Format(time.DateOnly)
	start := slices.IndexFunc(m.Days, func(day *storage.DailyUptime) bool { return day.Date >= first })
	if start < 0 {
		return nil
	}
	return m.Days[start:]
}

// firstDay is when the data starts, or "" when it covers the whole period.
func (m MonitorWithUptime) firstDay(now time.Time) string {
	if len(m.Days) == 0 || m.Days[0].Date <= now.AddDate(0, 0, 1-publicDays).Format(time.DateOnly) {
		return ""
	}
	return publicDay(m.Days[0].Date)
}

// publicDay is a stored date as visitors read it.
func publicDay(date string) string {
	day, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return date
	}
	return day.Format("Jan 2, 2006")
}

type serviceUptime struct{ Name, Uptime string }

// problemDay is a day on which at least one service was below 100%.
type problemDay struct {
	Date     string
	Services []serviceUptime
}

// problemDays returns the newest day first, with its services in page order.
func (p PublicStatusPageParams) problemDays() []problemDay {
	byDate := make(map[string][]serviceUptime)
	for _, m := range p.allMonitors() {
		for _, day := range m.daysSince(p.Now, publicDays) {
			if day.TotalChecks == 0 || UptimeFmt(day.UptimePct) == "100%" {
				continue
			}
			byDate[day.Date] = append(byDate[day.Date], serviceUptime{m.Monitor.Name, UptimeFmt(day.UptimePct)})
		}
	}
	days := make([]problemDay, 0, len(byDate))
	for date, services := range byDate {
		days = append(days, problemDay{date, services})
	}
	slices.SortFunc(days, func(a, b problemDay) int { return strings.Compare(b.Date, a.Date) })
	return days
}

func (p PublicStatusPageParams) measured() bool {
	return slices.ContainsFunc(p.allMonitors(), func(m MonitorWithUptime) bool { return len(m.Days) > 0 })
}
