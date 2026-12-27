package views

import (
	"encoding/json"
	"fmt"
	"github.com/a-h/templ"
	"slices"
	"strconv"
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

// StatusColor is the text colour of a status. An incident's is neutral: its
// severity and its monitor carry the colour.
func StatusColor(status string) string {
	switch status {
	case "open", "acknowledged":
		return "text-white"
	}
	if t := StatusTone(status); t != "neutral" {
		return "text-" + t
	}
	return "text-muted"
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
	case d < time.Second:
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// FormatMs keeps the unit, so that a column of response times compares at a glance.
func FormatMs(ms int64) string {
	return formatInt(ms) + " ms"
}

// formatInt groups the digits of n by thousands.
func formatInt(n int64) string {
	digits := strconv.FormatInt(n, 10)
	for i := len(digits) - 3; i > 0 && digits[i-1] != '-'; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return digits
}

// responseTime is a dash for a check that got no response to time.
func responseTime(ms int64, status string) string {
	if ms == 0 && status == "down" {
		return "—"
	}
	return FormatMs(ms)
}

// limitColor marks a response time that is over its limit.
func limitColor(ms, limit int64) string {
	if limit > 0 && ms > limit {
		return "text-warn font-medium"
	}
	return ""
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

// slaDecimals is how many decimals it takes to write a target, at least two.
func slaDecimals(target float64) int {
	_, decimals, _ := strings.Cut(strconv.FormatFloat(target, 'f', -1, 64), ".")
	return max(2, len(decimals))
}

func slaTargetFmt(target float64) string {
	return strconv.FormatFloat(target, 'f', slaDecimals(target), 64) + "%"
}

// slaUptimeFmt is as precise as the target and rounds down, so that uptime
// below the target never reads as if it met it.
func slaUptimeFmt(pct, target float64) string {
	if pct >= 100 {
		return "100%"
	}
	// Twelve decimals absorb the error of the division behind pct.
	shown := slaDecimals(target)
	whole, decimals, _ := strings.Cut(strconv.FormatFloat(pct, 'f', max(12, shown), 64), ".")
	return whole + "." + decimals[:shown] + "%"
}

func HttpStatusColor(code int) string {
	switch {
	case code >= 200 && code < 300:
		return "text-ok"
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
	return formatInt(n) + " " + many
}
