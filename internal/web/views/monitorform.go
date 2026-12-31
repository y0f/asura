package views

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/a-h/templ"
	"github.com/y0f/asura/v4/internal/assertion"
	"github.com/y0f/asura/v4/internal/storage"
)

type MonitorFormParams struct {
	LayoutParams
	Monitor              *storage.Monitor
	HTTP                 storage.HTTPSettings
	TCP                  storage.TCPSettings
	DNS                  storage.DNSSettings
	TLS                  storage.TLSSettings
	WS                   storage.WebSocketSettings
	Cmd                  storage.CommandSettings
	Docker               storage.DockerSettings
	Domain               storage.DomainSettings
	GRPC                 storage.GRPCSettings
	MQTT                 storage.MQTTSettings
	SMTP                 storage.SMTPSettings
	SSH                  storage.SSHSettings
	Redis                storage.RedisSettings
	PostgreSQL           storage.PostgreSQLSettings
	UDP                  storage.UDPSettings
	MultiStep            storage.MultiStepHTTPSettings
	HeartbeatGrace       int
	FollowRedirects      bool
	MaxRedirects         int
	HeadersJSON          string
	WsHeadersJSON        string
	AssertionsJSON       string
	SettingsJSON         string
	AssertionsRaw        string
	Groups               []*storage.MonitorGroup
	NotificationChannels []*storage.NotificationChannel
	SelectedChannelIDs   []int64
	Agents               []*storage.Agent
	Proxies              []*storage.Proxy
	EscalationPolicies   []*storage.EscalationPolicy
	AllTags              []*storage.Tag
	SelectedTags         []storage.MonitorTag
	// SecretsStored lists the secret settings keys that already have a value on
	// the server. Their values are never rendered; see SettingPassword.
	SecretsStored map[string]bool
	Rejection     Rejection
	// Defaults holds the configured schedule, shown where Monitor has none.
	Defaults storage.Monitor
	// SettingsAsJSON and ConditionsAsJSON open the JSON editors.
	SettingsAsJSON   bool
	ConditionsAsJSON bool
	// ConditionsNeedJSON is set when the form cannot show the conditions as
	// they are.
	ConditionsNeedJSON bool
}

func (p MonitorFormParams) canAssign(resource string) bool {
	creating := p.Monitor == nil || p.Monitor.ID == 0
	if creating && resource == "groups" {
		return p.HasCapability("monitors.create")
	}
	if !p.Can(resource + ".read") {
		return false
	}
	if creating {
		return p.HasCapability("monitors.assign")
	}
	return p.CanMonitor("monitors.assign", p.Monitor.ID, p.Monitor.GroupID)
}

func (p MonitorFormParams) canUseGroup(groupID *int64) bool {
	if p.Monitor == nil || p.Monitor.ID == 0 {
		return p.CanMonitor("monitors.create", 0, groupID)
	}
	current := p.Monitor.GroupID
	if (current == nil && groupID == nil) || (current != nil && groupID != nil && *current == *groupID) {
		return true
	}
	return p.canAssign("groups") && p.CanMonitor("monitors.update", 0, groupID) && p.CanMonitor("monitors.assign", 0, groupID)
}

func (p MonitorFormParams) isTagSelected(tagID int64) bool {
	for _, t := range p.SelectedTags {
		if t.TagID == tagID {
			return true
		}
	}
	return false
}

func (p MonitorFormParams) tagValue(tagID int64) string {
	for _, t := range p.SelectedTags {
		if t.TagID == tagID {
			return t.Value
		}
	}
	return ""
}

func (p MonitorFormParams) cmdArgsStr() string {
	return strings.Join(p.Cmd.Args, ", ")
}

func (p MonitorFormParams) monitorTypeOrDefault() string {
	if p.Monitor.Type != "" {
		return p.Monitor.Type
	}
	return "http"
}

func (p MonitorFormParams) httpMethodOrDefault() string {
	if p.HTTP.Method != "" {
		return p.HTTP.Method
	}
	return "GET"
}

// storedSecret reports whether a secret key is stored for monitorType. Stored
// secrets belong to the monitor's saved type (MQTT and Redis share the
// "password" key), and are only kept on save while the type is unchanged, so
// another type's field never claims to be saved.
func (p MonitorFormParams) storedSecret(monitorType, key string) bool {
	return p.Monitor != nil && p.Monitor.Type == monitorType && p.SecretsStored[key]
}

// monitorFormConfig is the editor's starting state, read by monitorForm in
// web/static/monitors.js. It must never carry a stored secret.
type monitorFormConfig struct {
	Type               string              `json:"type"`
	HTTPMethod         string              `json:"http_method"`
	AuthMethod         string              `json:"auth_method"`
	HasBody            bool                `json:"has_body"`
	MTLS               bool                `json:"mtls"`
	HTTPHeaders        json.RawMessage     `json:"http_headers"`
	WSHeaders          json.RawMessage     `json:"ws_headers"`
	Conditions         json.RawMessage     `json:"conditions"`
	Operators          map[string][]string `json:"operators"`
	ConditionTypes     []conditionType     `json:"condition_types"`
	DNSServer          string              `json:"dns_server"`
	SLATarget          string              `json:"sla_target"`
	SavedSLA           float64             `json:"saved_sla"`
	KeepsInactiveSLA   bool                `json:"keeps_inactive_sla"`
	ShowAdvanced       bool                `json:"show_advanced"`
	SettingsAsJSON     bool                `json:"settings_as_json"`
	ConditionsAsJSON   bool                `json:"conditions_as_json"`
	ConditionsNeedJSON bool                `json:"conditions_need_json"`
}

// httpMethods includes a method that only the API can set.
func (p MonitorFormParams) httpMethods() []string {
	methods := []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}
	if saved := p.httpMethodOrDefault(); !slices.Contains(methods, saved) {
		methods = append(methods, saved)
	}
	return methods
}

func (p MonitorFormParams) config() string {
	return ToJSON(monitorFormConfig{
		Type:               p.monitorTypeOrDefault(),
		HTTPMethod:         p.httpMethodOrDefault(),
		AuthMethod:         p.HTTP.AuthMethod,
		HasBody:            p.HTTP.Body != "" || p.storedSecret("http", "body"),
		MTLS:               p.HTTP.MTLSEnabled,
		HTTPHeaders:        rawJSON(p.HeadersJSON, "[]"),
		WSHeaders:          rawJSON(p.WsHeadersJSON, "[]"),
		Conditions:         rawJSON(p.AssertionsJSON, `{"operator":"and","groups":[]}`),
		Operators:          assertion.Operators,
		ConditionTypes:     conditionTypes,
		DNSServer:          p.DNS.Server,
		SLATarget:          p.slaTargetValue(),
		SavedSLA:           p.Monitor.SLATarget,
		KeepsInactiveSLA:   p.keepsInactiveSLA(),
		ShowAdvanced:       p.hasAdvanced(),
		SettingsAsJSON:     p.SettingsAsJSON,
		ConditionsAsJSON:   p.ConditionsAsJSON || p.ConditionsNeedJSON,
		ConditionsNeedJSON: p.ConditionsNeedJSON,
	})
}

func rawJSON(value, fallback string) json.RawMessage {
	if !json.Valid([]byte(value)) {
		return json.RawMessage(fallback)
	}
	return json.RawMessage(value)
}

type conditionType struct {
	Value string `json:"value"`
	Label string `json:"label"`
	// MonitorTypes have a checker that fills what the condition looks at when
	// the target is up. Without any, all do.
	MonitorTypes []string `json:"monitor_types"`
}

var conditionTypes = []conditionType{
	{"status_code", "Status code", []string{"http", "http_multi", "grpc", "command"}},
	{"body_contains", "Body contains", []string{"http", "command", "domain"}},
	{"body_regex", "Body matches regex", []string{"http", "command", "domain"}},
	{"json_path", "JSON path", []string{"http", "command", "domain"}},
	{"header", "Header", []string{"http"}},
	{"response_time", "Response time (ms)", nil},
	{"cert_expiry", "Certificate expiry (days)", []string{"http", "tls"}},
	{"dns_record", "DNS record", []string{"dns"}},
}

type tagChoice struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Value    string `json:"value"`
	Selected bool   `json:"selected"`
}

func (p MonitorFormParams) tagChoices() string {
	choices := make([]tagChoice, len(p.AllTags))
	for i, tag := range p.AllTags {
		choices[i] = tagChoice{ID: tag.ID, Name: tag.Name, Value: p.tagValue(tag.ID), Selected: p.isTagSelected(tag.ID)}
	}
	return ToJSON(choices)
}

// hasAdvanced reports whether a saved monitor uses any of the advanced
// settings, or whether one is to be corrected. They are otherwise collapsed.
func (p MonitorFormParams) hasAdvanced() bool {
	if slices.Contains([]string{"sla_target", "resend_interval", "proxy_id", "anomaly_sensitivity"}, p.Rejection.Field) {
		return true
	}
	m := p.Monitor
	if m.ID == 0 {
		return false
	}
	return m.ProxyID != nil || len(m.AgentIDs) > 0 || m.SLATarget != 0 || m.ResendInterval != 0 ||
		(m.AnomalySensitivity != "" && m.AnomalySensitivity != "off") ||
		m.TrackChanges || m.UpsideDown
}

func (p MonitorFormParams) hasAlertFields() bool {
	return (p.canAssign("groups") && len(p.Groups) > 0) ||
		(p.canAssign("escalation_policies") && len(p.EscalationPolicies) > 0) ||
		(p.canAssign("notifications") && len(p.NotificationChannels) > 0) ||
		p.canAssign("tags")
}

func (p MonitorFormParams) hasURLTarget() bool {
	switch p.Monitor.Type {
	case "http", "http_multi", "websocket":
		return true
	}
	return false
}

func (p MonitorFormParams) slaAttrs() templ.Attributes {
	return templ.Attributes{
		"value": p.slaTargetValue(), "min": "0", "max": "100", "step": "any", "list": "sla-target-presets",
		"x-model": "slaTarget", ":disabled": "slaLocked",
		"x-effect": "monitorType; slaTarget; $nextTick(() => checkSLA($el))",
	}
}

type monitorTypeGroup struct {
	Label   string
	Options []selectOption
}

type selectOption struct{ Value, Label string }

var monitorTypeGroups = []monitorTypeGroup{
	{"Network", []selectOption{{"http", "HTTP(S)"}, {"http_multi", "HTTP multi-step"}, {"tcp", "TCP port"}, {"icmp", "Ping (ICMP)"}, {"dns", "DNS lookup"}, {"smtp", "SMTP server"}, {"ssh", "SSH server"}}},
	{"Security", []selectOption{{"tls", "TLS certificate"}, {"domain", "Domain expiry"}}},
	{"Database", []selectOption{{"redis", "Redis"}, {"postgresql", "PostgreSQL"}}},
	{"Application", []selectOption{{"websocket", "WebSocket"}, {"grpc", "gRPC health"}, {"mqtt", "MQTT broker"}, {"udp", "UDP"}, {"docker", "Docker container"}, {"command", "Command or script"}}},
	{"Passive", []selectOption{{"heartbeat", "Heartbeat (push)"}, {"manual", "Manual status"}}},
}

func (p MonitorFormParams) header() PageHeaderParams {
	h := PageHeaderParams{Title: "New monitor", Subtitle: "Pick what to check and how often.", BackHref: p.cancelHref(), BackLabel: "Back"}
	switch {
	case p.Monitor.ID != 0:
		h.Title, h.Subtitle, h.BackLabel = "Edit monitor", "", p.Monitor.Name
	case p.HasCapability("monitors.read"):
		h.BackLabel = "Monitors"
	}
	return h
}

// defaultHeartbeatInterval is what the form offers for a new heartbeat.
const defaultHeartbeatInterval = 3600

func (p MonitorFormParams) heartbeatInterval() int {
	if p.Monitor.Type == "heartbeat" {
		return p.Monitor.Interval
	}
	return defaultHeartbeatInterval
}

func (p MonitorFormParams) retryInterval() string {
	if p.Monitor.RetryInterval == 0 {
		return ""
	}
	return fmt.Sprint(p.Monitor.RetryInterval)
}

func intOrDefault(v, def int) string {
	if v != 0 {
		return fmt.Sprint(v)
	}
	return fmt.Sprint(def)
}

// cancelHref is where leaving the form without saving goes.
func (p MonitorFormParams) cancelHref() string {
	switch {
	case p.Monitor.ID != 0:
		return fmt.Sprintf("%s/monitors/%d", p.BasePath, p.Monitor.ID)
	case p.HasCapability("monitors.read"):
		return p.BasePath + "/monitors"
	default:
		return p.HomePath()
	}
}

func (p MonitorFormParams) submitLabel() string {
	if p.Monitor.ID != 0 {
		return "Save changes"
	}
	return "Create monitor"
}

func (p MonitorFormParams) action() string {
	if p.Monitor.ID != 0 {
		return fmt.Sprintf("%s/monitors/%d", p.BasePath, p.Monitor.ID)
	}
	return p.BasePath + "/monitors"
}

func (p MonitorFormParams) expectedStatusAttrs() templ.Attributes {
	attrs := templ.Attributes{"min": "100", "max": "599", "placeholder": "Any 2xx or 3xx"}
	if p.HTTP.ExpectedStatus != 0 {
		attrs["value"] = fmt.Sprint(p.HTTP.ExpectedStatus)
	}
	return attrs
}

func (p MonitorFormParams) smtpPortAttrs() templ.Attributes {
	attrs := templ.Attributes{"min": "1", "max": "65535", "placeholder": "25"}
	if p.SMTP.Port != 0 {
		attrs["value"] = fmt.Sprint(p.SMTP.Port)
	}
	return attrs
}

func (p MonitorFormParams) clientKeyAttrs() templ.Attributes {
	attrs := templ.Attributes{"rows": "4", "placeholder": "-----BEGIN PRIVATE KEY-----"}
	if p.storedSecret("http", "mtls_client_key") {
		attrs["placeholder"] = "Saved. Leave blank to keep it."
	}
	return attrs
}
