package views

import (
	"encoding/json"
	"fmt"
	"github.com/a-h/templ"
	"html"
	"slices"
	"strings"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

// Passive types use their type name as a form placeholder, not a destination.
// Other targets have already passed the handler's read projection.
func monitorTargetLabel(m *storage.Monitor) string {
	if !m.HasSampledMetrics() && m.Target == m.Type {
		return ""
	}
	return m.Target
}

// StatusTone maps any monitor, incident or event status onto one of the
// semantic tones defined in tokens.css (ok, warn, crit, neutral).
func StatusTone(status string) string {
	switch status {
	case "up", "resolved", "operational", "sent":
		return "ok"
	case "down", "open", "created", "major_outage", "failed":
		return "crit"
	case "degraded", "acknowledged":
		return "warn"
	default:
		return "neutral"
	}
}

// StatusLabel is the human wording for a status value.
func StatusLabel(status string) string {
	switch status {
	case "up":
		return "Up"
	case "down":
		return "Down"
	case "degraded":
		return "Degraded"
	case "paused":
		return "Paused"
	case "pending", "":
		return "Pending"
	case "open":
		return "Open"
	case "acknowledged":
		return "Acknowledged"
	case "resolved":
		return "Resolved"
	default:
		return capitalize(status)
	}
}

func StatusColor(status string) string {
	if t := StatusTone(status); t != "neutral" {
		return "text-" + t
	}
	return "text-muted"
}

func StatusDot(status string) string {
	if t := StatusTone(status); t != "neutral" {
		return "bg-" + t
	}
	return "bg-muted"
}

func TimeAgo(t any) string {
	var tm time.Time
	switch v := t.(type) {
	case time.Time:
		tm = v
	case *time.Time:
		if v == nil {
			return "never"
		}
		tm = *v
	default:
		return ""
	}
	d := time.Since(tm)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func FormatMs(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return fmt.Sprintf("%.1fs", float64(ms)/1000)
}

// responseTime is a dash for a check that got no response to time.
func responseTime(ms int64, status string) string {
	if ms == 0 && status == "down" {
		return "—"
	}
	return FormatMs(ms)
}

func IncidentDuration(started time.Time, resolved *time.Time) string {
	end := time.Now()
	if resolved != nil {
		end = *resolved
	}
	d := end.Sub(started)
	if d < time.Minute {
		return "< 1m"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd %dh", int(d.Hours()/24), int(d.Hours())%24)
}

func UptimeFmt(pct float64) string {
	if pct >= 99.995 {
		return "100%"
	}
	return fmt.Sprintf("%.2f%%", pct)
}

// UptimeTone is the single uptime threshold scale used by every chart,
// legend and number: >=99.9 ok, >=99 warn, >=95 major, below that crit.
func UptimeTone(pct float64) string {
	switch {
	case pct >= 99.9:
		return "ok"
	case pct >= 99:
		return "warn"
	case pct >= 95:
		return "major"
	default:
		return "crit"
	}
}

func UptimeColor(pct float64) string {
	return "text-" + UptimeTone(pct)
}

func UptimeBarFill(pct float64, hasData bool) string {
	if !hasData {
		return "var(--color-chart-empty)"
	}
	return "var(--fill-" + UptimeTone(pct) + ")"
}

func UptimeBarsSVG(bars []DailyBar) string {
	const (
		barW  = 4
		gap   = 1
		h     = 28
		total = 90
	)
	vw := total*barW + (total-1)*gap
	var b strings.Builder
	fmt.Fprintf(&b, `<svg aria-hidden="true" focusable="false" viewBox="0 0 %d %d" preserveAspectRatio="none" class="w-full" style="height:28px;display:block">`, vw, h)
	for i, bar := range bars {
		x := i * (barW + gap)
		fill := UptimeBarFill(bar.UptimePct, bar.HasData)
		tooltip := UptimeBarTooltip(bar.UptimePct, bar.HasData, bar.Label)
		fmt.Fprintf(&b, `<rect x="%d" y="0" width="%d" height="%d" rx="1" fill="%s" opacity="0.85" data-label="%s"/>`, x, barW, h, fill, html.EscapeString(tooltip))
	}
	b.WriteString(`</svg>`)
	return b.String()
}

func UptimeBarTooltip(pct float64, hasData bool, label string) string {
	if !hasData {
		return label + ": no data"
	}
	if pct >= 99.995 {
		return label + ": 100% uptime"
	}
	return fmt.Sprintf("%s: %.2f%% uptime", label, pct)
}

func HttpStatusColor(code int) string {
	switch {
	case code >= 200 && code < 300:
		return "text-ok"
	case code >= 300 && code < 400:
		return "text-info"
	case code >= 400 && code < 500:
		return "text-warn"
	case code >= 500:
		return "text-crit"
	default:
		return "text-muted"
	}
}

func CertDays(t *time.Time) int {
	if t == nil {
		return -1
	}
	return int(time.Until(*t).Hours() / 24)
}

func CertColor(t *time.Time) string {
	if t == nil {
		return "text-muted"
	}
	days := int(time.Until(*t).Hours() / 24)
	if days < 7 {
		return "text-crit"
	}
	if days < 30 {
		return "text-warn"
	}
	return "text-ok"
}

func TypeLabel(t string) string {
	switch t {
	case "http":
		return "HTTP"
	case "http_multi":
		return "HTTP Multi"
	case "tcp":
		return "TCP"
	case "dns":
		return "DNS"
	case "icmp":
		return "ICMP"
	case "tls":
		return "TLS"
	case "websocket":
		return "WebSocket"
	case "command":
		return "Command"
	case "heartbeat":
		return "Heartbeat"
	case "docker":
		return "Docker"
	case "domain":
		return "Domain"
	case "grpc":
		return "gRPC"
	case "mqtt":
		return "MQTT"
	case "smtp":
		return "SMTP"
	case "ssh":
		return "SSH"
	case "redis":
		return "Redis"
	case "postgresql":
		return "PostgreSQL"
	case "udp":
		return "UDP"
	case "manual":
		return "Manual"
	default:
		return t
	}
}

func FormatFloat(f float64) string {
	if f == 0 {
		return "-"
	}
	if f < 1000 {
		return fmt.Sprintf("%.0fms", f)
	}
	return fmt.Sprintf("%.1fs", f/1000)
}

// ToJSON encodes v for a data attribute or a form field.
func ToJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func InSlice(needle int64, haystack []int64) bool {
	return slices.Contains(haystack, needle)
}

func ParseDNS(s string) []string {
	if s == "" {
		return nil
	}
	var records []string
	_ = json.Unmarshal([]byte(s), &records)
	return records
}

func SeverityBg(severity string) string {
	switch severity {
	case "critical":
		return "badge-red"
	case "major":
		return "badge-orange"
	case "minor", "warning":
		return "badge-yellow"
	default:
		return ""
	}
}

type HeatmapDay struct {
	Date      string
	UptimePct float64
	HasData   bool
	Label     string
	Weekday   int
	Week      int
}

func heatmapColor(pct float64, hasData bool) string {
	return UptimeBarFill(pct, hasData)
}

func heatmapDailyBars(days []HeatmapDay) []DailyBar {
	bars := make([]DailyBar, len(days))
	for i, day := range days {
		bars[i] = DailyBar{Date: day.Date, Label: day.Label, UptimePct: day.UptimePct, HasData: day.HasData}
	}
	return bars
}

func HeatmapSVG(days []HeatmapDay) string {
	if len(days) == 0 {
		return ""
	}
	const cellSize = 11
	const cellGap = 2
	const step = cellSize + cellGap

	maxWeek := 0
	for _, d := range days {
		if d.Week > maxWeek {
			maxWeek = d.Week
		}
	}
	w := (maxWeek + 1) * step
	h := 7 * step

	var b strings.Builder
	fmt.Fprintf(&b, `<svg aria-hidden="true" focusable="false" viewBox="0 0 %d %d" preserveAspectRatio="xMidYMid meet" style="width:100%%;height:auto;display:block" xmlns="http://www.w3.org/2000/svg">`, w, h)
	for _, d := range days {
		x := d.Week * step
		y := d.Weekday * step
		color := heatmapColor(d.UptimePct, d.HasData)
		tooltip := d.Label
		if d.HasData {
			tooltip += fmt.Sprintf(": %.2f%%", d.UptimePct)
		} else {
			tooltip += ": no data"
		}
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="%d" rx="2" fill="%s"><title>%s</title></rect>`,
			x, y, cellSize, cellSize, color, html.EscapeString(tooltip))
	}
	b.WriteString(`</svg>`)
	return b.String()
}

func isoTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

// utcTime is the text of a timestamp until times.js localizes it. The format
// names match that script's.
func utcTime(t time.Time, format string) string {
	layouts := map[string]string{
		"date":     "2006-01-02",
		"time":     "15:04 UTC",
		"minute":   "Jan 2, 15:04 UTC",
		"second":   "Jan 2, 15:04:05 UTC",
		"full":     "2006-01-02 15:04:05 UTC",
		"weekday":  "Monday",
		"monthday": "2",
	}
	return t.UTC().Format(layouts[format])
}

// refreshAttrs makes an element replace itself with a fresh copy from href on
// server events and every 30 seconds. refreshRegion tracks failed refreshes.
func refreshAttrs(id, href string) templ.Attributes {
	return templ.Attributes{
		"id":          id,
		"x-data":      "refreshRegion",
		"x-bind":      "region",
		"hx-get":      href,
		"hx-trigger":  "sse:refresh, every 30s",
		"hx-select":   "#" + id,
		"hx-swap":     "outerHTML",
		"hx-push-url": "false",
	}
}

// Count is a number of things, such as "1 monitor".
func Count(n int64, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
