package web

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/y0f/asura/v4/internal/assertion"
	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
)

// assembleSettings encodes the form's fields for one monitor type. Types
// without form fields have no settings.
func assembleSettings(r *http.Request, monitorType string) json.RawMessage {
	settings := monitorSettings(r, monitorType)
	if settings == nil {
		return nil
	}
	encoded, _ := json.Marshal(settings)
	return encoded
}

func monitorSettings(r *http.Request, monitorType string) any {
	field := func(name string) string { return r.FormValue("settings_" + name) }
	on := func(name string) bool { return formOn(r, "settings_"+name) }
	number := func(name string) int { return formInt(r, "settings_"+name) }
	switch monitorType {
	case "http":
		return assembleHTTPSettings(r)
	case "tcp":
		return storage.TCPSettings{SendData: field("send_data"), ExpectData: field("expect_data")}
	case "dns":
		return storage.DNSSettings{RecordType: field("record_type"), Server: field("dns_server")}
	case "tls":
		return storage.TLSSettings{WarnDaysBefore: number("warn_days_before")}
	case "websocket":
		return storage.WebSocketSettings{
			SendMessage: field("send_message"),
			ExpectReply: field("expect_reply"),
			Headers:     assembleHeaders(r, "settings_ws_header_key", "settings_ws_header_value"),
		}
	case "command":
		return storage.CommandSettings{Command: field("command"), Args: commaList(field("args"))}
	case "docker":
		return storage.DockerSettings{
			ContainerName: field("container_name"),
			SocketPath:    field("socket_path"),
			CheckHealth:   on("check_health"),
		}
	case "domain":
		return storage.DomainSettings{WarnDaysBefore: number("domain_warn_days")}
	case "grpc":
		return storage.GRPCSettings{
			ServiceName:   field("grpc_service"),
			UseTLS:        on("grpc_tls"),
			SkipTLSVerify: on("grpc_skip_verify"),
		}
	case "mqtt":
		return storage.MQTTSettings{
			ClientID:      field("mqtt_client_id"),
			Username:      field("mqtt_username"),
			Password:      field("mqtt_password"),
			Topic:         field("mqtt_topic"),
			ExpectMessage: field("mqtt_expect"),
			UseTLS:        on("mqtt_tls"),
		}
	case "smtp":
		return storage.SMTPSettings{
			Port:         number("smtp_port"),
			STARTTLS:     on("smtp_starttls"),
			ExpectBanner: field("smtp_expect_banner"),
		}
	case "ssh":
		return storage.SSHSettings{ExpectedFingerprint: field("ssh_fingerprint")}
	case "redis":
		return storage.RedisSettings{Password: field("redis_password")}
	case "postgresql":
		return storage.PostgreSQLSettings{Username: field("pg_username"), Database: field("pg_database")}
	case "udp":
		return storage.UDPSettings{SendData: field("udp_send"), ExpectData: field("udp_expect")}
	case "heartbeat":
		return map[string]int{"grace": formSeconds(r, "heartbeat_grace")}
	default:
		return nil
	}
}

// targetInSettings reports whether the settings of a type say what to check,
// so that the form does not ask for a target.
func targetInSettings(monitorType string) bool {
	return monitorType == "command" || monitorType == "http_multi"
}

func settingsTarget(m *storage.Monitor) string {
	if m.Type == "command" {
		var s storage.CommandSettings
		_ = json.Unmarshal(m.Settings, &s)
		return strings.TrimSpace(s.Command)
	}
	var s storage.MultiStepHTTPSettings
	if _ = json.Unmarshal(m.Settings, &s); len(s.Steps) == 0 {
		return ""
	}
	return redact.URLOrigin(s.Steps[0].URL)
}

// fillTarget sets the target that the form does not ask for. A saved one that
// does not come from the settings stays, because it may be a label.
func fillTarget(m, saved *storage.Monitor) {
	if m.Target != "" || !targetInSettings(m.Type) {
		return
	}
	target := settingsTarget(m)
	if saved == nil || saved.Type != m.Type {
		// The type passes for a target, so that the error is about the settings.
		m.Target = cmp.Or(target, m.Type)
		return
	}
	if from := settingsTarget(saved); from == saved.Target || from == redact.URLOrigin(saved.Target) {
		m.Target = target
	}
}

func assembleHTTPSettings(r *http.Request) storage.HTTPSettings {
	s := storage.HTTPSettings{
		Method:       r.FormValue("settings_method"),
		Body:         r.FormValue("settings_body"),
		BodyEncoding: r.FormValue("settings_body_encoding"),
		AuthMethod:   r.FormValue("settings_auth_method"),
	}
	s.ExpectedStatus = formInt(r, "settings_expected_status")
	if r.FormValue("settings_max_redirects") != "" {
		s.MaxRedirects = formInt(r, "settings_max_redirects")
		if s.MaxRedirects == 0 {
			f := false
			s.FollowRedirects = &f
		}
	}
	s.SkipTLSVerify = formOn(r, "settings_skip_tls_verify")
	s.CacheBuster = formOn(r, "settings_cache_buster")
	s.Headers = assembleHeaders(r, "settings_header_key", "settings_header_value")
	switch s.AuthMethod {
	case "basic":
		s.BasicAuthUser = r.FormValue("settings_basic_auth_user")
		s.BasicAuthPass = r.FormValue("settings_basic_auth_pass")
	case "bearer":
		s.BearerToken = r.FormValue("settings_bearer_token")
	case "oauth2":
		s.OAuth2TokenURL = r.FormValue("settings_oauth2_token_url")
		s.OAuth2ClientID = r.FormValue("settings_oauth2_client_id")
		s.OAuth2ClientSecret = r.FormValue("settings_oauth2_client_secret")
		s.OAuth2Scopes = r.FormValue("settings_oauth2_scopes")
		s.OAuth2Audience = r.FormValue("settings_oauth2_audience")
	}
	s.MTLSEnabled = formOn(r, "settings_mtls_enabled")
	if s.MTLSEnabled {
		s.MTLSClientCert = r.FormValue("settings_mtls_client_cert")
		s.MTLSClientKey = r.FormValue("settings_mtls_client_key")
	}
	s.MTLSCACert = r.FormValue("settings_mtls_ca_cert")
	return s
}

func assembleHeaders(r *http.Request, keyField, valueField string) map[string]string {
	keys := r.Form[keyField+"[]"]
	values := r.Form[valueField+"[]"]
	if len(keys) == 0 {
		keys = r.Form[keyField]
		values = r.Form[valueField]
	}
	headers := make(map[string]string)
	for i, k := range keys {
		k = strings.TrimSpace(k)
		if k == "" || i >= len(values) {
			continue
		}
		headers[k] = values[i]
	}
	if len(headers) == 0 {
		return nil
	}
	return headers
}

// assembleAssertions reads one group and condition more than are allowed, for
// validation to reject.
func assembleAssertions(r *http.Request) json.RawMessage {
	set := assertion.ConditionSet{Operator: conditionOperator(r, "condition_set_operator")}
	for g := range min(formInt(r, "group_count"), assertion.MaxGroups+1) {
		if group := conditionGroup(r, fmt.Sprintf("group_%d_", g)); len(group.Conditions) > 0 {
			set.Groups = append(set.Groups, group)
		}
	}
	if len(set.Groups) == 0 {
		return nil
	}
	encoded, _ := json.Marshal(set)
	return encoded
}

func conditionGroup(r *http.Request, prefix string) assertion.ConditionGroup {
	group := assertion.ConditionGroup{Operator: conditionOperator(r, prefix+"operator")}
	for c := range min(formInt(r, prefix+"count"), assertion.MaxConditions+1) {
		field := func(name string) string { return fmt.Sprintf("%s%s_%d", prefix, name, c) }
		if r.FormValue(field("type")) == "" {
			continue
		}
		group.Conditions = append(group.Conditions, assertion.Assertion{
			Type:     r.FormValue(field("type")),
			Operator: r.FormValue(field("operator")),
			Target:   r.FormValue(field("target")),
			Value:    r.FormValue(field("value")),
			Degraded: formOn(r, field("degraded")),
		})
	}
	return group
}

func conditionOperator(r *http.Request, name string) string {
	if r.FormValue(name) == "or" {
		return "or"
	}
	return "and"
}

// activeMonitorSecretKeys returns the secret keys that the submitted settings
// still use, so only those are carried over from the stored monitor. Switching
// an HTTP monitor to another auth method, or turning mTLS off, drops the old
// secret instead of silently keeping it.
func activeMonitorSecretKeys(monType string, settings, stored json.RawMessage) []string {
	if monType != "http" {
		return redact.MonitorSecretKeys[monType]
	}
	var s storage.HTTPSettings
	if len(settings) > 0 {
		if err := json.Unmarshal(settings, &s); err != nil {
			return nil
		}
	}
	method := inferHTTPAuthMethod(s)
	if s.AuthMethod == "" && method == "none" {
		// Settings without an explicit auth_method (older monitors edited as
		// JSON) cannot imply a method from a blank secret. Keep the stored
		// method only when the submitted JSON still carries its secret key,
		// as the redacted editor content does; "{}" or another method's
		// fields drop it.
		var prev storage.HTTPSettings
		_ = json.Unmarshal(stored, &prev)
		var present map[string]json.RawMessage
		_ = json.Unmarshal(settings, &present)
		if k := httpAuthSecretKey(inferHTTPAuthMethod(prev)); k != "" {
			if _, ok := present[k]; ok {
				method = inferHTTPAuthMethod(prev)
			}
		}
	}
	var keys []string
	if k := httpAuthSecretKey(method); k != "" {
		keys = append(keys, k)
	}
	if s.MTLSEnabled {
		keys = append(keys, "mtls_client_key")
	}
	return keys
}

// httpAuthSecretKey is the settings key holding the secret for an auth method.
func httpAuthSecretKey(method string) string {
	switch method {
	case "basic":
		return "basic_auth_pass"
	case "bearer":
		return "bearer_token"
	case "oauth2":
		return "oauth2_client_secret"
	default:
		return ""
	}
}
