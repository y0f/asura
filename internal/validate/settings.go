package validate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"strings"

	"github.com/y0f/asura/v4/internal/assertion"
	"github.com/y0f/asura/v4/internal/jsonutil"
	"github.com/y0f/asura/v4/internal/model"
	"github.com/y0f/asura/v4/internal/notifier"
	"github.com/y0f/asura/v4/internal/storage"
)

type heartbeatSettings struct {
	Grace int `json:"grace,omitempty"`
}

// DecodeMonitorSettings reads the settings of a type of monitor. Its error
// names the field at fault, never a value.
func DecodeMonitorSettings(kind string, raw json.RawMessage) (any, error) {
	var settings any
	switch kind {
	case "http":
		settings = new(storage.HTTPSettings)
	case "http_multi":
		settings = new(storage.MultiStepHTTPSettings)
	case "tcp":
		settings = new(storage.TCPSettings)
	case "udp":
		settings = new(storage.UDPSettings)
	case "dns":
		settings = new(storage.DNSSettings)
	case "tls":
		settings = new(storage.TLSSettings)
	case "websocket":
		settings = new(storage.WebSocketSettings)
	case "command":
		settings = new(storage.CommandSettings)
	case "docker":
		settings = new(storage.DockerSettings)
	case "domain":
		settings = new(storage.DomainSettings)
	case "grpc":
		settings = new(storage.GRPCSettings)
	case "mqtt":
		settings = new(storage.MQTTSettings)
	case "smtp":
		settings = new(storage.SMTPSettings)
	case "ssh":
		settings = new(storage.SSHSettings)
	case "redis":
		settings = new(storage.RedisSettings)
	case "postgresql":
		settings = new(storage.PostgreSQLSettings)
	case "heartbeat":
		settings = new(heartbeatSettings)
	default:
		settings = new(struct{})
	}
	return settings, decodeSettings(raw, settings)
}

func validateMonitorConfiguration(m *storage.Monitor) error {
	if !slices.Contains([]string{"", "off", "low", "medium", "high"}, m.AnomalySensitivity) {
		return fmt.Errorf("invalid anomaly_sensitivity")
	}
	if longer(m.Target, 2048) || len(m.Tags) > 1000 || len(m.Settings) > 1<<20 || len(m.Assertions) > 1<<20 {
		return fmt.Errorf("target, tags, settings or assertions exceed size limits")
	}
	if err := ValidateMonitorTags(m.MonitorTags); err != nil {
		return err
	}
	if err := validateAssertions(m.Assertions); err != nil {
		return err
	}
	settings, err := DecodeMonitorSettings(m.Type, m.Settings)
	if err != nil {
		return err
	}
	switch s := settings.(type) {
	case *storage.HTTPSettings:
		if !validURL(m.Target, "http", "https") {
			return fmt.Errorf("HTTP target must be a full address, starting with https:// or http://")
		}
		if _, err := http.NewRequest(s.Method, m.Target, nil); err != nil {
			return fmt.Errorf("HTTP target and method must form a valid HTTP(S) request")
		}
		if s.ExpectedStatus < 0 || s.ExpectedStatus > 599 || s.ExpectedStatus > 0 && s.ExpectedStatus < 100 || s.MaxRedirects < 0 || s.MaxRedirects > 100 {
			return fmt.Errorf("invalid HTTP status or redirect limit")
		}
		if !slices.Contains([]string{"", "none", "basic", "bearer", "oauth2"}, s.AuthMethod) || !slices.Contains([]string{"", "json", "xml", "form", "raw"}, s.BodyEncoding) {
			return fmt.Errorf("invalid HTTP authentication or body encoding")
		}
		return validateHTTPSettings(s)
	case *storage.DockerSettings:
		return validateDockerSettings(m.Target, s)
	case *storage.MultiStepHTTPSettings:
		if len(s.Steps) == 0 || len(s.Steps) > 5 {
			return fmt.Errorf("multi-step HTTP requires 1 to 5 steps")
		}
		variables := map[string]bool{}
		for _, step := range s.Steps {
			if _, err := http.NewRequest(step.Method, "https://example.test", nil); err != nil || !validStepURL(step.URL, variables) {
				return fmt.Errorf("multi-step HTTP requires valid HTTP(S) URLs and methods")
			}
			if step.ExpectedStatus < 0 || step.ExpectedStatus > 599 || step.ExpectedStatus > 0 && step.ExpectedStatus < 100 {
				return fmt.Errorf("invalid step expected_status")
			}
			if step.ExtractRegex != "" {
				if _, err := assertion.CompilePattern(step.ExtractRegex); err != nil {
					return fmt.Errorf("invalid or too large step extraction expression")
				}
			}
			if step.ExtractVar != "" {
				variables[step.ExtractVar] = true
			}
		}
	case *storage.DNSSettings:
		if !slices.Contains([]string{"", "A", "AAAA", "CNAME", "MX", "TXT", "NS", "SOA"}, s.RecordType) {
			return fmt.Errorf("unsupported DNS record type")
		}
	case *storage.TLSSettings:
		if s.WarnDaysBefore < 0 || s.WarnDaysBefore > 36500 {
			return fmt.Errorf("invalid TLS expiry warning days")
		}
	case *storage.DomainSettings:
		if s.WarnDaysBefore < 0 || s.WarnDaysBefore > 36500 {
			return fmt.Errorf("invalid domain expiry warning days")
		}
	case *storage.SMTPSettings:
		if s.Port < 0 || s.Port > 65535 {
			return fmt.Errorf("invalid SMTP port")
		}
	case *storage.MQTTSettings:
		if err := model.ValidateMQTTSettings(*s); err != nil {
			return err
		}
	case *storage.WebSocketSettings:
		if !validURL(m.Target, "ws", "wss") {
			return fmt.Errorf("websocket target must use ws or wss")
		}
	case *storage.CommandSettings:
		if strings.TrimSpace(s.Command) == "" {
			return fmt.Errorf("command settings require a command")
		}
	case *heartbeatSettings:
		if _, err := storage.HeartbeatGrace(m.Settings); err != nil {
			return err
		}
	}
	return nil
}

func validStepURL(raw string, variables map[string]bool) bool {
	if longer(raw, 2048) || strings.ContainsAny(raw, "\r\n") {
		return false
	}
	remaining := raw
	var substituted strings.Builder
	for {
		start := strings.Index(remaining, "{{")
		if start < 0 {
			break
		}
		end := strings.Index(remaining[start+2:], "}}")
		if end < 0 || !variables[remaining[start+2:start+2+end]] {
			return false
		}
		substituted.WriteString(remaining[:start])
		substituted.WriteString("value")
		remaining = remaining[start+2+end+2:]
	}
	substituted.WriteString(remaining)
	// An earlier response may supply an entire URL. Otherwise the literal
	// scheme and host must already form an HTTP(S) URL; a placeholder in a
	// path or query cannot make an unsupported literal scheme acceptable.
	return strings.HasPrefix(raw, "{{") || validURL(substituted.String(), "http", "https")
}

func decodeSettings(raw json.RawMessage, value any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = json.RawMessage(`{}`)
	}
	return jsonutil.DecodeObject(raw, value, 1<<20)
}

func validURL(raw string, schemes ...string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Hostname() != "" && slices.Contains(schemes, u.Scheme)
}

func validateAssertions(raw json.RawMessage) error {
	_, err := assertion.Parse(raw)
	return err
}

// ntfyDefaultPriority is what ntfy uses when a message names none.
const ntfyDefaultPriority = 3

// DecodeNotificationSettings reads the settings of a type of channel. Its error
// names the field at fault, never a value.
func DecodeNotificationSettings(kind string, raw json.RawMessage) (any, error) {
	var settings any
	switch kind {
	case "webhook":
		settings = new(notifier.WebhookSettings)
	case "email":
		settings = new(notifier.EmailSettings)
	case "telegram":
		settings = new(notifier.TelegramSettings)
	case "discord":
		settings = new(notifier.DiscordSettings)
	case "slack":
		settings = new(notifier.SlackSettings)
	case "ntfy":
		settings = new(notifier.NtfySettings)
	case "teams":
		settings = new(notifier.TeamsSettings)
	case "pagerduty":
		settings = new(notifier.PagerDutySettings)
	case "opsgenie":
		settings = new(notifier.OpsgenieSettings)
	case "pushover":
		settings = new(notifier.PushoverSettings)
	case "googlechat":
		settings = new(notifier.GoogleChatSettings)
	case "matrix":
		settings = new(notifier.MatrixSettings)
	case "gotify":
		settings = new(notifier.GotifySettings)
	default:
		return nil, fmt.Errorf("unsupported notification type")
	}
	return settings, decodeSettings(raw, settings)
}

func validateNotificationSettings(ch *storage.NotificationChannel) error {
	settings, err := DecodeNotificationSettings(ch.Type, ch.Settings)
	if err != nil {
		return err
	}
	var invalid string
	require := func(ok bool, key string) {
		if !ok && invalid == "" {
			invalid = key
		}
	}
	webURL := func(value string) bool { return validURL(value, "http", "https") }
	addresses := func(values ...string) bool {
		return !slices.ContainsFunc(values, func(value string) bool {
			_, err := mail.ParseAddress(value)
			return err != nil
		})
	}
	switch s := settings.(type) {
	case *notifier.WebhookSettings:
		require(webURL(s.URL), "url")
	case *notifier.DiscordSettings:
		require(webURL(s.WebhookURL), "webhook_url")
	case *notifier.SlackSettings:
		require(webURL(s.WebhookURL), "webhook_url")
	case *notifier.TeamsSettings:
		require(webURL(s.WebhookURL), "webhook_url")
	case *notifier.GoogleChatSettings:
		require(webURL(s.WebhookURL), "webhook_url")
	case *notifier.TelegramSettings:
		require(s.BotToken != "", "bot_token")
		require(s.ChatID != "", "chat_id")
	case *notifier.PagerDutySettings:
		require(s.RoutingKey != "", "routing_key")
	case *notifier.OpsgenieSettings:
		require(s.APIKey != "", "api_key")
		require(slices.Contains([]string{"", "us", "eu"}, s.Region), "region")
	case *notifier.PushoverSettings:
		require(s.UserKey != "", "user_key")
		require(s.AppToken != "", "app_token")
		require(s.Priority >= -2 && s.Priority <= 2, "priority")
	case *notifier.MatrixSettings:
		require(webURL(s.Homeserver), "homeserver")
		require(s.AccessToken != "", "access_token")
		require(s.RoomID != "", "room_id")
	case *notifier.GotifySettings:
		require(webURL(s.ServerURL), "server_url")
		require(s.AppToken != "", "app_token")
		require(s.Priority >= 0, "priority")
	case *notifier.NtfySettings:
		require(s.ServerURL == "" || webURL(s.ServerURL), "server_url")
		require(s.Topic != "", "topic")
		require(s.Priority >= 0 && s.Priority <= 5, "priority")
		if s.Priority == 0 {
			s.Priority = ntfyDefaultPriority
			normalized, err := json.Marshal(s)
			if err != nil {
				return err
			}
			ch.Settings = normalized
		}
	case *notifier.EmailSettings:
		require(s.Host != "", "host")
		require(s.Port >= 0 && s.Port <= 65535, "port")
		require(slices.Contains([]string{"", "none", "starttls", "starttls_required", "smtps"}, s.TLSMode), "tls_mode")
		require(addresses(s.From), "from")
		require(len(s.To) > 0 && len(s.To)+len(s.CC)+len(s.BCC) <= 1000 && addresses(s.To...), "to")
		require(addresses(s.CC...), "cc")
		require(addresses(s.BCC...), "bcc")
	}
	if invalid != "" {
		return fmt.Errorf("%s is missing or invalid", invalid)
	}
	return nil
}
