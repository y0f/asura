package web

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/y0f/asura/v4/internal/assertion"
	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

// defaultMaxRedirects is what the form offers; its zero turns redirects off.
const defaultMaxRedirects = 10

type headerPair struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// defaultHeartbeatGrace is the grace period, in seconds, that the form offers
// for a new heartbeat.
const defaultHeartbeatGrace = 300

// monitorToFormData builds a retry form from caller-submitted values. Stored
// monitors must go through storedMonitorFormData before reaching this function.
func monitorToFormData(mon *storage.Monitor) *views.MonitorFormParams {
	fd := &views.MonitorFormParams{Monitor: mon, HeartbeatGrace: defaultHeartbeatGrace}
	if mon == nil {
		fd.Monitor = &storage.Monitor{}
		fd.FollowRedirects = true
		fd.MaxRedirects = defaultMaxRedirects
		fd.HTTP.AuthMethod = "none"
		fd.HTTP.BodyEncoding = "json"
		fd.HeadersJSON = "[]"
		fd.WsHeadersJSON = "[]"
		fd.AssertionsJSON = `{"operator":"and","groups":[]}`
		fd.SettingsJSON = "{}"
		fd.AssertionsRaw = "{}"
		return fd
	}

	fd.SettingsJSON = "{}"
	if len(mon.Settings) > 0 {
		redacted, _ := redact.MonitorSettings(mon.Settings)
		fd.SettingsJSON = string(redacted)
	}
	fd.AssertionsRaw = "{}"
	if len(mon.Assertions) > 0 {
		fd.AssertionsRaw = string(mon.Assertions)
	}

	unmarshalMonitorSettings(fd, mon)
	applyHTTPDefaults(fd)

	fd.HeadersJSON = headersToJSON(fd.HTTP.Headers)
	fd.WsHeadersJSON = headersToJSON(fd.WS.Headers)
	fd.AssertionsJSON = assertionsToJSON(mon.Assertions)
	fd.ConditionsNeedJSON = conditionsNeedJSON(mon.Assertions)
	return fd
}

func storedMonitorFormData(mon *storage.Monitor, diagnostics bool) *views.MonitorFormParams {
	safe := redact.MonitorWithDiagnostics(mon, diagnostics)
	fd := monitorToFormData(safe)
	if len(safe.Settings) > 0 {
		fd.SettingsJSON = string(safe.Settings)
	}
	fd.SecretsStored = redact.MonitorStoredSecrets(mon)
	var saved storage.HTTPSettings
	_ = json.Unmarshal(safe.Settings, &saved)
	if saved.BodyEncoding == "" && fd.SecretsStored["body"] {
		fd.HTTP.BodyEncoding = "raw"
	}
	return fd
}

var _settingsTargets = map[string]func(*views.MonitorFormParams) any{
	"http":       func(fd *views.MonitorFormParams) any { return &fd.HTTP },
	"tcp":        func(fd *views.MonitorFormParams) any { return &fd.TCP },
	"dns":        func(fd *views.MonitorFormParams) any { return &fd.DNS },
	"tls":        func(fd *views.MonitorFormParams) any { return &fd.TLS },
	"websocket":  func(fd *views.MonitorFormParams) any { return &fd.WS },
	"command":    func(fd *views.MonitorFormParams) any { return &fd.Cmd },
	"docker":     func(fd *views.MonitorFormParams) any { return &fd.Docker },
	"domain":     func(fd *views.MonitorFormParams) any { return &fd.Domain },
	"grpc":       func(fd *views.MonitorFormParams) any { return &fd.GRPC },
	"mqtt":       func(fd *views.MonitorFormParams) any { return &fd.MQTT },
	"smtp":       func(fd *views.MonitorFormParams) any { return &fd.SMTP },
	"ssh":        func(fd *views.MonitorFormParams) any { return &fd.SSH },
	"redis":      func(fd *views.MonitorFormParams) any { return &fd.Redis },
	"postgresql": func(fd *views.MonitorFormParams) any { return &fd.PostgreSQL },
	"udp":        func(fd *views.MonitorFormParams) any { return &fd.UDP },
	"http_multi": func(fd *views.MonitorFormParams) any { return &fd.MultiStep },
}

func unmarshalMonitorSettings(fd *views.MonitorFormParams, mon *storage.Monitor) {
	if mon.Type == "heartbeat" {
		fd.HeartbeatGrace, _ = storage.HeartbeatGrace(mon.Settings)
	}
	if fn, ok := _settingsTargets[mon.Type]; ok {
		_ = json.Unmarshal(mon.Settings, fn(fd))
	}
}

// applyHTTPDefaults fills in what a check does without a setting, so that
// saving the form does not change the check.
func applyHTTPDefaults(fd *views.MonitorFormParams) {
	fd.FollowRedirects = fd.HTTP.FollowRedirects == nil || *fd.HTTP.FollowRedirects
	fd.MaxRedirects = 0
	if fd.FollowRedirects {
		fd.MaxRedirects = cmp.Or(fd.HTTP.MaxRedirects, defaultMaxRedirects)
	}
	if fd.HTTP.AuthMethod == "" {
		fd.HTTP.AuthMethod = "none"
		if fd.HTTP.BasicAuthUser != "" {
			fd.HTTP.AuthMethod = "basic"
		}
	}
	if fd.HTTP.BodyEncoding == "" {
		fd.HTTP.BodyEncoding = "json"
		if fd.HTTP.Body != "" {
			fd.HTTP.BodyEncoding = "raw"
		}
	}
}

func inferHTTPAuthMethod(h storage.HTTPSettings) string {
	if h.AuthMethod != "" {
		return h.AuthMethod
	}
	if h.BasicAuthUser != "" {
		return "basic"
	}
	if h.BearerToken != "" {
		return "bearer"
	}
	if h.OAuth2TokenURL != "" {
		return "oauth2"
	}
	return "none"
}

func headersToJSON(headers map[string]string) string {
	if len(headers) == 0 {
		return "[]"
	}
	pairs := make([]headerPair, 0, len(headers))
	for _, key := range slices.Sorted(maps.Keys(headers)) {
		pairs = append(pairs, headerPair{Key: key, Value: headers[key]})
	}
	return views.ToJSON(pairs)
}

// conditionsNeedJSON reports whether the form would change the conditions: its
// inputs hold a single line, and it leaves out groups without conditions.
func conditionsNeedJSON(raw json.RawMessage) bool {
	var set assertion.ConditionSet
	_ = json.Unmarshal(raw, &set)
	return slices.ContainsFunc(set.Groups, func(group assertion.ConditionGroup) bool {
		return len(group.Conditions) == 0 || slices.ContainsFunc(group.Conditions, func(c assertion.Assertion) bool {
			return strings.ContainsAny(c.Target+c.Value, "\r\n")
		})
	})
}

func assertionsToJSON(raw json.RawMessage) string {
	var cs assertion.ConditionSet
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &cs)
	}
	if cs.Operator == "" {
		cs.Operator = "and"
	}
	if cs.Groups == nil {
		cs.Groups = []assertion.ConditionGroup{}
	}
	return views.ToJSON(cs)
}
