package validate

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"math"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/y0f/asura/v4/internal/cron"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/y0f/asura/v4/internal/incident"
	"github.com/y0f/asura/v4/internal/storage"
)

var ValidMonitorTypes = map[string]bool{
	"http": true, "tcp": true, "dns": true,
	"icmp": true, "tls": true, "websocket": true, "command": true,
	"heartbeat": true, "docker": true, "domain": true,
	"grpc": true, "mqtt": true, "smtp": true, "ssh": true,
	"redis": true, "postgresql": true, "udp": true,
	"http_multi": true, "manual": true,
}

var ValidIncidentStatuses = map[string]bool{
	incident.StatusOpen: true, incident.StatusAcknowledged: true, incident.StatusResolved: true,
}

var _validNotificationTypes = map[string]bool{
	"webhook": true, "email": true, "telegram": true,
	"discord": true, "slack": true, "ntfy": true,
	"teams": true, "pagerduty": true, "opsgenie": true, "pushover": true,
	"googlechat": true, "matrix": true, "gotify": true,
}

// NotificationEventTypes lists selectable events in display order. Validation,
// channel forms and history filters share this contract. Test notifications are
// sent explicitly and do not participate in channel event filtering.
func NotificationEventTypes() []string {
	return []string{
		"incident.created", "incident.acknowledged", "incident.resolved",
		"incident.reminder", "incident.escalated", "content.changed",
		"cert.changed", "sla.breach", "maintenance.started", "maintenance.ended",
	}
}

// MaxName is the most characters a monitor's name may have.
const MaxName = 255

// longer reports whether s has more than limit characters.
func longer(s string, limit int) bool {
	return utf8.RuneCountInString(s) > limit
}

func ValidateEscalationPolicy(ep *storage.EscalationPolicy) error {
	if ep == nil || strings.TrimSpace(ep.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if longer(ep.Name, 255) {
		return fmt.Errorf("name must be at most 255 characters")
	}
	if longer(ep.Description, 5000) {
		return fmt.Errorf("description must be at most 5000 characters")
	}
	if len(ep.Steps) == 0 {
		return fmt.Errorf("at least one step is required")
	}
	if len(ep.Steps) > 1000 {
		return fmt.Errorf("at most 1000 steps are allowed")
	}
	for i, step := range ep.Steps {
		if step == nil {
			return fmt.Errorf("step %d is required", i+1)
		}
		if step.DelayMinutes < 0 || int64(step.DelayMinutes) > int64(math.MaxInt64)/int64(time.Minute) {
			return fmt.Errorf("step %d: delay_minutes must be nonnegative and fit a duration", i+1)
		}
		if step.MinSeverity != "" && !incident.ValidSeverity(step.MinSeverity) {
			return fmt.Errorf("step %d: min_severity must be one of: critical, major, minor, warning", i+1)
		}
		if len(step.NotificationChannelIDs) == 0 {
			return fmt.Errorf("step %d: at least one notification channel is required", i+1)
		}
		seen := make(map[int64]bool, len(step.NotificationChannelIDs))
		for _, id := range step.NotificationChannelIDs {
			if id <= 0 || seen[id] {
				return fmt.Errorf("step %d: channel IDs must be unique and positive", i+1)
			}
			seen[id] = true
		}
	}
	return nil
}

func ValidateMonitor(m *storage.Monitor) error {
	if strings.TrimSpace(m.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if longer(m.Name, MaxName) {
		return fmt.Errorf("name must be at most 255 characters")
	}
	if longer(m.Description, 5000) {
		return fmt.Errorf("description must be at most 5000 characters")
	}
	if !ValidMonitorTypes[m.Type] {
		return fmt.Errorf("type must be one of: http, http_multi, tcp, dns, icmp, tls, websocket, command, heartbeat, docker, domain, grpc, mqtt, smtp, ssh, redis, postgresql, udp, manual")
	}
	if math.IsNaN(m.SLATarget) || math.IsInf(m.SLATarget, 0) || m.SLATarget < 0 || m.SLATarget > 100 {
		return fmt.Errorf("sla_target must be a finite percentage between 0 and 100")
	}
	if m.Type == "heartbeat" || m.Type == "manual" {
		return validateMonitorLimits(m)
	}
	if strings.TrimSpace(m.Target) == "" {
		return fmt.Errorf("target is required")
	}
	if longer(m.Target, 2048) {
		return fmt.Errorf("target must be at most 2048 characters")
	}
	return validateMonitorLimits(m)
}

// ValidateMonitorTargetChange refuses a new TCP or UDP target without a port.
// Earlier versions saved those, and such a monitor can still be edited.
func ValidateMonitorTargetChange(next, previous *storage.Monitor) error {
	if next.Type != "tcp" && next.Type != "udp" {
		return nil
	}
	if previous != nil && previous.Type == next.Type && previous.Target == next.Target {
		return nil
	}
	if _, port, err := net.SplitHostPort(next.Target); err != nil || port == "" || strings.Contains(port, "/") {
		return fmt.Errorf("target must include a port, such as example.com:443")
	}
	return nil
}

func validateMonitorLimits(m *storage.Monitor) error {
	if m.Interval < 5 {
		return fmt.Errorf("interval must be at least 5 seconds")
	}
	if m.Interval > 86400 {
		return fmt.Errorf("interval must be at most 86400 seconds")
	}
	if m.Timeout < 1 {
		return fmt.Errorf("timeout must be at least 1 second")
	}
	if m.Timeout > 300 {
		return fmt.Errorf("timeout must be at most 300 seconds")
	}
	if m.FailureThreshold < 1 {
		return fmt.Errorf("failure_threshold must be at least 1")
	}
	if m.SuccessThreshold < 1 {
		return fmt.Errorf("success_threshold must be at least 1")
	}
	if m.RetryInterval != 0 && (m.RetryInterval < 5 || m.RetryInterval > m.Interval) {
		return fmt.Errorf("retry_interval must be 0, or from 5 seconds up to the interval")
	}
	if m.ResendInterval < 0 {
		return fmt.Errorf("resend_interval must be non-negative")
	}
	if m.ResendInterval > 86400 {
		return fmt.Errorf("resend_interval must be at most 86400 seconds")
	}
	return validateMonitorConfiguration(m)
}

func validateHTTPSettings(s *storage.HTTPSettings) error {
	if s.AuthMethod == "oauth2" {
		if s.OAuth2TokenURL == "" {
			return fmt.Errorf("oauth2 token URL is required")
		}
		u, err := url.Parse(s.OAuth2TokenURL)
		if err != nil || u.Scheme != "https" {
			return fmt.Errorf("oauth2 token URL must be a valid HTTPS URL")
		}
		if s.OAuth2ClientID == "" {
			return fmt.Errorf("oauth2 client ID is required")
		}
		if longer(s.OAuth2ClientID, 1024) {
			return fmt.Errorf("oauth2 client ID must be at most 1024 characters")
		}
		if s.OAuth2ClientSecret == "" {
			return fmt.Errorf("oauth2 client secret is required")
		}
		if longer(s.OAuth2ClientSecret, 4096) {
			return fmt.Errorf("oauth2 client secret must be at most 4096 characters")
		}
		if longer(s.OAuth2Scopes, 1024) {
			return fmt.Errorf("oauth2 scopes must be at most 1024 characters")
		}
		if longer(s.OAuth2Audience, 1024) {
			return fmt.Errorf("oauth2 audience must be at most 1024 characters")
		}
	}

	if s.MTLSEnabled {
		if s.MTLSClientCert == "" {
			return fmt.Errorf("mTLS client certificate is required")
		}
		if s.MTLSClientKey == "" {
			return fmt.Errorf("mTLS client key is required")
		}
		if _, err := tls.X509KeyPair([]byte(s.MTLSClientCert), []byte(s.MTLSClientKey)); err != nil {
			return fmt.Errorf("mTLS cert/key pair invalid: %w", err)
		}
	}
	if s.MTLSCACert != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(s.MTLSCACert)) {
			return fmt.Errorf("CA certificate is not valid PEM")
		}
	}
	return nil
}

func validateDockerSettings(target string, ds *storage.DockerSettings) error {
	name := ds.ContainerName
	if name == "" {
		name = target
	}
	if strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
		return fmt.Errorf("container name contains invalid characters")
	}
	if ds.SocketPath != "" {
		if strings.Contains(ds.SocketPath, "..") {
			return fmt.Errorf("socket path must not contain path traversal")
		}
		if !strings.HasPrefix(ds.SocketPath, "/") {
			return fmt.Errorf("socket path must be an absolute path")
		}
	}
	return nil
}

func ValidateNotificationChannel(ch *storage.NotificationChannel) error {
	if strings.TrimSpace(ch.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if longer(ch.Name, 255) {
		return fmt.Errorf("name must be at most 255 characters")
	}
	if !_validNotificationTypes[ch.Type] {
		return fmt.Errorf("type must be one of: webhook, email, telegram, discord, slack, ntfy, teams, pagerduty, opsgenie, pushover, googlechat, matrix, gotify")
	}
	if len(ch.Settings) == 0 {
		return fmt.Errorf("settings is required")
	}
	for _, ev := range ch.Events {
		if !slices.Contains(NotificationEventTypes(), ev) {
			return fmt.Errorf("invalid event: %s", ev)
		}
	}
	if ch.MinSeverity != "" && !incident.ValidSeverity(ch.MinSeverity) {
		return fmt.Errorf("min_severity must be one of: critical, major, minor, warning")
	}
	return validateNotificationSettings(ch)
}

var _hexColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func ValidateTag(t *storage.Tag) error {
	if strings.TrimSpace(t.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if longer(t.Name, 50) {
		return fmt.Errorf("name must be at most 50 characters")
	}
	if t.Color == "" {
		t.Color = "#808080"
	}
	if !_hexColorPattern.MatchString(t.Color) {
		return fmt.Errorf("color must be a valid hex color (e.g. #ff0000)")
	}
	return nil
}

func ValidateMonitorTags(tags []storage.MonitorTag) error {
	if len(tags) > 20 {
		return fmt.Errorf("at most 20 tags allowed")
	}
	for _, t := range tags {
		if longer(t.Value, 50) {
			return fmt.Errorf("tag value must be at most 50 characters")
		}
	}
	return nil
}

func ValidateMonitorGroup(g *storage.MonitorGroup) error {
	if strings.TrimSpace(g.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if longer(g.Name, 255) {
		return fmt.Errorf("name must be at most 255 characters")
	}
	if g.SortOrder < 0 {
		return fmt.Errorf("sort_order must be nonnegative")
	}
	return nil
}

// ValidateStatusPage checks the page and cleans its branding. Branding that
// saved holds already may be longer than the limit, which it was not checked
// against after cleaning; saved is nil for a new page.
func ValidateStatusPage(sp, saved *storage.StatusPage) error {
	if strings.TrimSpace(sp.Title) == "" {
		return fmt.Errorf("title is required")
	}
	if longer(sp.Title, 200) {
		return fmt.Errorf("title must be at most 200 characters")
	}
	if strings.TrimSpace(sp.Slug) == "" {
		return fmt.Errorf("slug is required")
	}
	slug, err := ValidateSlug(sp.Slug)
	if err != nil {
		return err
	}
	sp.Slug = slug
	if longer(sp.Description, 1000) {
		return fmt.Errorf("description must be at most 1000 characters")
	}
	if sp.SortOrder < 0 {
		return fmt.Errorf("sort_order must be nonnegative")
	}
	if saved == nil {
		saved = &storage.StatusPage{}
	}
	return cleanBranding(sp, saved)
}

// maxCleaningGrowth bounds what cleaning can make of a value: at worst one
// character of an image URL becomes twelve.
const maxCleaningGrowth = 12

func cleanBranding(sp, saved *storage.StatusPage) error {
	for _, field := range []struct {
		name  string
		value *string
		saved string
		limit int
		clean func(string) (string, error)
	}{
		{"custom_css", &sp.CustomCSS, saved.CustomCSS, 10000, always(sanitizeCSS)},
		{"logo_url", &sp.LogoURL, saved.LogoURL, 2048, cleanImageURL},
		{"favicon_url", &sp.FaviconURL, saved.FaviconURL, 2048, cleanImageURL},
		{"custom_header_html", &sp.CustomHeaderHTML, saved.CustomHeaderHTML, 5000, always(sanitizeHTML)},
		{"analytics_script", &sp.AnalyticsScript, saved.AnalyticsScript, 5000, always(sanitizeAnalyticsScript)},
	} {
		raw := *field.value
		value, err := field.clean(raw)
		if err != nil {
			return fmt.Errorf("%s: %w", field.name, err)
		}
		limit := field.limit
		if sameText(raw, field.saved) {
			limit *= maxCleaningGrowth
		}
		if longer(raw, limit) || longer(value, limit) {
			return fmt.Errorf("%s must be at most %d characters, including what cleaning it adds", field.name, field.limit)
		}
		*field.value = value
	}
	return nil
}

// sameText ignores what a browser changes in text it submits.
func sameText(a, b string) bool {
	plain := func(text string) string { return strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")) }
	return plain(a) == plain(b)
}

func always(clean func(string) string) func(string) (string, error) {
	return func(value string) (string, error) { return clean(value), nil }
}

func cleanImageURL(raw string) (string, error) {
	value, _, err := StatusPageImageURL(raw)
	return value, err
}

func ValidateProxy(p *storage.Proxy) error {
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if longer(p.Name, 255) {
		return fmt.Errorf("name must be at most 255 characters")
	}
	if p.Protocol != "http" && p.Protocol != "socks5" {
		return fmt.Errorf("protocol must be http or socks5")
	}
	if strings.TrimSpace(p.Host) == "" {
		return fmt.Errorf("host is required")
	}
	if longer(p.Host, 255) {
		return fmt.Errorf("host must be at most 255 characters")
	}
	if !validProxyHost(p.Host) {
		return fmt.Errorf("host must be a host name or IP address, without a scheme, port or path")
	}
	if p.Port < 1 || p.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	if longer(p.AuthUser, 1024) || longer(p.AuthPass, 16384) {
		return fmt.Errorf("proxy credentials exceed the supported length")
	}
	return nil
}

func validProxyHost(host string) bool {
	if address := strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"); net.ParseIP(address) != nil {
		return true
	}
	return !strings.ContainsFunc(host, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("-._", r)
	})
}

func ValidateAgent(a *storage.Agent) error {
	if strings.TrimSpace(a.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if longer(a.Name, 255) {
		return fmt.Errorf("name must be at most 255 characters")
	}
	if longer(a.Location, 255) {
		return fmt.Errorf("location must be at most 255 characters")
	}
	return nil
}

func ValidateOnCallRotation(r *storage.OnCallRotation) error {
	if strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if longer(r.Name, 255) {
		return fmt.Errorf("name must be at most 255 characters")
	}
	return nil
}

func ValidateMaintenanceWindow(mw *storage.MaintenanceWindow) error {
	if strings.TrimSpace(mw.Name) == "" {
		return fmt.Errorf("name is required")
	}
	if longer(mw.Name, 255) {
		return fmt.Errorf("name must be at most 255 characters")
	}
	if longer(mw.CronExpr, 255) {
		return fmt.Errorf("cron_expr must be at most 255 characters")
	}
	seenIDs := make(map[int64]bool, len(mw.MonitorIDs))
	for _, id := range mw.MonitorIDs {
		if id <= 0 {
			return fmt.Errorf("monitor_ids must contain positive monitor IDs")
		}
		if seenIDs[id] {
			return fmt.Errorf("monitor_ids contains duplicate monitor ID %d", id)
		}
		seenIDs[id] = true
	}
	if mw.Recurring != "manual" {
		if mw.StartTime.IsZero() {
			return fmt.Errorf("start_time is required")
		}
		if mw.EndTime.IsZero() {
			return fmt.Errorf("end_time is required")
		}
		if !mw.EndTime.After(mw.StartTime) {
			return fmt.Errorf("end_time must be after start_time")
		}
	}
	validRecurring := map[string]bool{"": true, "manual": true, "cron": true, "daily": true, "weekly": true, "monthly": true}
	if !validRecurring[mw.Recurring] {
		return fmt.Errorf("recurring must be one of: manual, cron, daily, weekly, monthly")
	}
	if mw.Recurring == "cron" {
		if mw.CronExpr == "" {
			return fmt.Errorf("cron_expr is required when recurring is cron")
		}
		if _, err := cron.Parse(mw.CronExpr); err != nil {
			return fmt.Errorf("invalid cron expression: %w", err)
		}
	}
	if _, err := time.LoadLocation(mw.TimeZone); err != nil || mw.TimeZone == "Local" {
		return fmt.Errorf("time_zone must be a name such as Europe/Amsterdam")
	}
	return nil
}

var _slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*[a-z0-9]$|^[a-z0-9]$`)

var _reservedSlugs = map[string]bool{
	"login": true, "logout": true, "monitors": true, "incidents": true,
	"notifications": true, "maintenance": true, "logs": true,
	"status-settings": true, "status-pages": true, "static": true, "api": true,
	"groups": true, "settings": true, "metrics": true, "events": true,
	"proxies": true, "agents": true, "on-call": true, "tags": true,
	"sla": true, "audit": true, "escalation-policies": true, "totp": true,
	"health": true, "badge": true,
}

// ValidateSlug returns the canonical form of a status page slug.
func ValidateSlug(slug string) (string, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	if longer(slug, 50) {
		return "", fmt.Errorf("slug must be at most 50 characters")
	}
	if !_slugPattern.MatchString(slug) {
		return "", fmt.Errorf("slug must contain only lowercase letters, digits and hyphens, and start and end with a letter or digit")
	}
	if _reservedSlugs[slug] {
		return "", fmt.Errorf("slug %q is reserved", slug)
	}
	return slug, nil
}

var _safeCSSProperties = map[string]bool{
	"color": true, "background": true, "background-color": true,
	"border": true, "border-color": true, "border-style": true,
	"border-width": true, "border-radius": true,
	"border-top": true, "border-right": true, "border-bottom": true, "border-left": true,
	"outline": true, "outline-color": true, "outline-style": true, "outline-width": true,
	"margin": true, "margin-top": true, "margin-right": true, "margin-bottom": true, "margin-left": true,
	"padding": true, "padding-top": true, "padding-right": true, "padding-bottom": true, "padding-left": true,
	"width": true, "height": true, "max-width": true, "max-height": true, "min-width": true, "min-height": true,
	"font-size": true, "font-weight": true, "font-family": true, "font-style": true,
	"text-align": true, "text-decoration": true, "text-transform": true,
	"line-height": true, "letter-spacing": true, "word-spacing": true,
	"display": true, "flex": true, "flex-direction": true, "flex-wrap": true,
	"justify-content": true, "align-items": true, "align-self": true, "gap": true,
	"grid-template-columns": true, "grid-template-rows": true, "grid-gap": true,
	"opacity": true, "visibility": true, "overflow": true, "overflow-x": true, "overflow-y": true,
	"position": true, "top": true, "right": true, "bottom": true, "left": true, "z-index": true,
	"box-shadow": true, "text-shadow": true,
	"transition": true, "transform": true,
	"cursor": true, "white-space": true, "word-break": true, "word-wrap": true,
	"list-style": true, "list-style-type": true,
	"vertical-align": true, "text-overflow": true,
	"content": true, "box-sizing": true, "float": true, "clear": true,
}

var _dangerousValuePattern = regexp.MustCompile(`(?i)(javascript|vbscript|expression\s*\(|behavior\s*:|@import|@charset|-moz-binding|url\s*\(|\b(image|image-set|cross-fade|src|element|paint)\(|data\s*:)`)

var _cssCommentPattern = regexp.MustCompile(`/\*[\s\S]*?\*/`)

func sanitizeCSS(css string) string {
	css = strings.ReplaceAll(css, "<", "")
	css = strings.ReplaceAll(css, ">", "")
	css = strings.ReplaceAll(css, "\\", "")
	css = _cssCommentPattern.ReplaceAllString(css, "")

	var result strings.Builder
	rules := splitCSSRules(css)

	for _, rule := range rules {
		rule = strings.TrimSpace(rule)
		if rule == "" {
			continue
		}

		if strings.HasPrefix(rule, "@") {
			continue
		}

		braceIdx := strings.Index(rule, "{")
		if braceIdx == -1 {
			continue
		}

		selector := strings.TrimSpace(rule[:braceIdx])
		body := strings.TrimSpace(rule[braceIdx+1:])
		body = strings.TrimSuffix(body, "}")
		body = strings.TrimSpace(body)

		if selector == "" || body == "" {
			continue
		}

		sanitized := sanitizeCSSDeclarations(body)
		if sanitized == "" {
			continue
		}

		if result.Len() > 0 {
			result.WriteString("\n")
		}
		result.WriteString(selector)
		result.WriteString(" { ")
		result.WriteString(sanitized)
		result.WriteString(" }")
	}

	return result.String()
}

func splitCSSRules(css string) []string {
	var rules []string
	depth := 0
	start := 0
	for i, ch := range css {
		switch ch {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				rules = append(rules, css[start:i+1])
				start = i + 1
			}
		}
	}
	return rules
}

// sanitizeHTML strips dangerous tags and attributes from HTML, allowing only
// safe structural elements. Used for CustomHeaderHTML on public status pages.
func sanitizeHTML(input string) string {
	if input == "" {
		return ""
	}
	tokenizer := html.NewTokenizer(strings.NewReader(input))
	var buf strings.Builder
	skipDepth := 0
	for {
		tt := tokenizer.Next()
		switch tt {
		case html.ErrorToken:
			return buf.String()
		case html.TextToken:
			if skipDepth == 0 {
				buf.WriteString(html.EscapeString(tokenizer.Token().Data))
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			t := tokenizer.Token()
			tag := t.DataAtom
			if !_safeHTMLTags[tag] {
				if tt == html.StartTagToken && !_voidHTMLTags[tag] {
					skipDepth++
				}
				continue
			}
			if skipDepth > 0 {
				continue
			}
			buf.WriteByte('<')
			buf.WriteString(t.Data)
			for _, a := range t.Attr {
				key := strings.ToLower(a.Key)
				if strings.HasPrefix(key, "on") {
					continue
				}
				if !_safeHTMLAttrs[key] {
					continue
				}
				val := strings.TrimSpace(a.Val)
				valLower := strings.ToLower(val)
				if (key == "href" || key == "src" || key == "action") &&
					!strings.HasPrefix(valLower, "http://") &&
					!strings.HasPrefix(valLower, "https://") &&
					!strings.HasPrefix(valLower, "/") &&
					!strings.HasPrefix(valLower, "#") {
					continue
				}
				if key == "style" {
					val = sanitizeCSSDeclarations(val)
					if val == "" {
						continue
					}
				}
				if key == "src" {
					imageURL, _, err := StatusPageImageURL(val)
					if err != nil {
						continue
					}
					val = imageURL
				}
				buf.WriteByte(' ')
				buf.WriteString(key)
				buf.WriteString(`="`)
				buf.WriteString(html.EscapeString(val))
				buf.WriteByte('"')
			}
			if tt == html.SelfClosingTagToken {
				buf.WriteString("/>")
			} else {
				buf.WriteByte('>')
			}
		case html.EndTagToken:
			t := tokenizer.Token()
			if !_safeHTMLTags[t.DataAtom] {
				if skipDepth > 0 && !_voidHTMLTags[t.DataAtom] {
					skipDepth--
				}
				continue
			}
			if skipDepth > 0 {
				continue
			}
			buf.WriteString("</")
			buf.WriteString(t.Data)
			buf.WriteByte('>')
		}
	}
}

var _safeHTMLTags = map[atom.Atom]bool{
	atom.Div: true, atom.Span: true, atom.P: true, atom.A: true,
	atom.Img: true, atom.Br: true, atom.Hr: true,
	atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
	atom.Strong: true, atom.Em: true, atom.B: true, atom.I: true, atom.U: true, atom.Small: true,
	atom.Ul: true, atom.Ol: true, atom.Li: true,
	atom.Blockquote: true, atom.Code: true, atom.Pre: true,
	atom.Table: true, atom.Thead: true, atom.Tbody: true, atom.Tr: true, atom.Th: true, atom.Td: true,
	atom.Figure: true, atom.Figcaption: true,
}

// _voidHTMLTags have no content and no end tag, so a dropped one must not
// drop what follows it.
var _voidHTMLTags = map[atom.Atom]bool{
	atom.Area: true, atom.Base: true, atom.Col: true, atom.Embed: true, atom.Input: true,
	atom.Link: true, atom.Meta: true, atom.Param: true, atom.Source: true, atom.Track: true, atom.Wbr: true,
}

var _safeHTMLAttrs = map[string]bool{
	"class": true, "id": true, "style": true, "title": true, "alt": true,
	"href": true, "src": true, "target": true, "rel": true,
	"width": true, "height": true, "loading": true,
	"colspan": true, "rowspan": true, "align": true,
}

// sanitizeAnalyticsScript allows only <script> tags with a src attribute
// pointing to https URLs. Inline script bodies are stripped.
func sanitizeAnalyticsScript(input string) string {
	if input == "" {
		return ""
	}
	tokenizer := html.NewTokenizer(strings.NewReader(input))
	var buf strings.Builder
	for {
		tt := tokenizer.Next()
		switch tt {
		case html.ErrorToken:
			return buf.String()
		case html.StartTagToken, html.SelfClosingTagToken:
			t := tokenizer.Token()
			if t.DataAtom != atom.Script {
				continue
			}
			var src string
			var safeAttrs []html.Attribute
			for _, a := range t.Attr {
				key := strings.ToLower(a.Key)
				if strings.HasPrefix(key, "on") {
					continue
				}
				if key == "src" {
					val := strings.TrimSpace(a.Val)
					if strings.HasPrefix(strings.ToLower(val), "https://") {
						src = val
						safeAttrs = append(safeAttrs, html.Attribute{Key: "src", Val: val})
					}
				} else if key == "async" || key == "defer" || key == "type" ||
					key == "crossorigin" || key == "integrity" ||
					key == "data-domain" || key == "data-website-id" ||
					key == "data-host-url" || key == "data-do-not-track" ||
					key == "data-api" || key == "data-exclude" {
					safeAttrs = append(safeAttrs, html.Attribute{Key: key, Val: a.Val})
				}
			}
			if src == "" {
				continue
			}
			buf.WriteString("<script")
			for _, a := range safeAttrs {
				buf.WriteByte(' ')
				buf.WriteString(a.Key)
				buf.WriteString(`="`)
				buf.WriteString(html.EscapeString(a.Val))
				buf.WriteByte('"')
			}
			buf.WriteString("></script>\n")
		case html.EndTagToken:
			// script end tags handled inline above
		}
	}
}

func sanitizeCSSDeclarations(body string) string {
	body = strings.ReplaceAll(body, "\\", "") // escapes can spell a blocked name
	declarations := strings.Split(body, ";")
	var safe []string

	for _, decl := range declarations {
		decl = strings.TrimSpace(decl)
		if decl == "" {
			continue
		}

		parts := strings.SplitN(decl, ":", 2)
		if len(parts) != 2 {
			continue
		}

		prop := strings.TrimSpace(strings.ToLower(parts[0]))
		value := strings.TrimSpace(parts[1])

		if !_safeCSSProperties[prop] {
			continue
		}

		if _dangerousValuePattern.MatchString(value) {
			continue
		}

		safe = append(safe, prop+": "+value)
	}

	return strings.Join(safe, "; ")
}
