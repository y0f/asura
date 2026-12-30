package web

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/mail"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/notifier"
	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

// notificationInput turns a submitted channel into the edit the service
// applies, or reports what the form itself rejects.
func notificationInput(r *http.Request, channel *storage.NotificationChannel) (app.NotificationInput, error) {
	if err := notificationEventSelectionError(r, channel.Events); err != nil {
		return app.NotificationInput{}, app.InvalidInput(err.Error())
	}
	if err := notificationJSONError(r); err != nil {
		return app.NotificationInput{}, app.InvalidInput(err.Error())
	}
	events, err := json.Marshal(channel.Events)
	if err != nil {
		return app.NotificationInput{}, fmt.Errorf("encode events: %w", err)
	}
	var minimum *string
	if r.PostForm.Has("min_severity") {
		minimum = &channel.MinSeverity
	}
	return app.NotificationInput{
		Name:         &channel.Name,
		Type:         &channel.Type,
		Enabled:      &channel.Enabled,
		Settings:     channel.Settings,
		Events:       events,
		MinSeverity:  minimum,
		ClearSecrets: r.Form["clear_secrets"],
		Check:        requireChannelSecret,
	}, nil
}

// requireChannelSecret rejects a channel without the secret it needs to
// deliver.
func requireChannelSecret(channel *storage.NotificationChannel) error {
	if key := views.MissingRequiredSecret(channel); key != "" {
		return fmt.Errorf("%s is required for this type of channel", key)
	}
	return nil
}

// notificationJSONError rejects an empty or invalid "Edit as JSON" submission,
// which parseNotificationForm would otherwise turn into empty settings.
func notificationJSONError(r *http.Request) error {
	if r.FormValue("notif_settings_mode") != "json" {
		return nil
	}
	raw := strings.TrimSpace(r.FormValue("settings_json"))
	if raw == "" {
		return fmt.Errorf("settings JSON is required")
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil || obj == nil {
		return fmt.Errorf("settings JSON must be a valid JSON object")
	}
	return nil
}

func (h *Handler) parseNotificationForm(r *http.Request) (*storage.NotificationChannel, error) {
	if err := parseForm(r); err != nil {
		return nil, err
	}

	ch := &storage.NotificationChannel{
		Name:        r.FormValue("name"),
		Type:        r.FormValue("type"),
		Enabled:     formOn(r, "enabled"),
		Events:      parseNotificationEvents(r),
		MinSeverity: r.FormValue("min_severity"),
	}

	if r.FormValue("notif_settings_mode") == "json" {
		if raw := strings.TrimSpace(r.FormValue("settings_json")); raw != "" && json.Valid([]byte(raw)) {
			ch.Settings = json.RawMessage(raw)
		}
		return ch, nil
	}
	settings, err := assembleNotificationSettings(r, ch.Type)
	ch.Settings = settings
	return ch, err
}

// parseNotificationEvents returns no events for a channel that takes all of
// them. It keeps values it does not know, for validation to reject.
func parseNotificationEvents(r *http.Request) []string {
	if r.FormValue("event_mode") == "all" {
		return nil
	}
	return r.Form["event_types"]
}

func notificationEventSelectionError(r *http.Request, events []string) error {
	if r.FormValue("event_mode") != "all" && len(events) == 0 {
		return fmt.Errorf("select at least one event or choose all events")
	}
	return nil
}

// assembleNotificationSettings also returns the settings when their number is
// rejected, so that the form can be shown again.
func assembleNotificationSettings(r *http.Request, chType string) (json.RawMessage, error) {
	number, invalid := notificationFormNumber(r, chType)
	settings, err := json.Marshal(notificationSettings(r, chType, number))
	if err != nil {
		return nil, fmt.Errorf("encode settings: %w", err)
	}
	return settings, invalid
}

// Parse only the active provider's numeric field. Blank fields keep their
// existing defaults; malformed or overflowing values must never become zero.
func notificationFormNumber(r *http.Request, chType string) (int, error) {
	key, fallback := "priority", 0
	switch chType {
	case "email":
		key = "port"
	case "ntfy", "pushover":
	case "gotify":
		fallback = 5
	default:
		return 0, nil
	}
	raw := strings.TrimSpace(r.FormValue("notif_" + chType + "_" + key))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be a whole number", key)
	}
	return value, nil
}

func notificationSettings(r *http.Request, chType string, number int) any {
	field := func(name string) string { return r.FormValue("notif_" + chType + "_" + name) }
	switch chType {
	case "webhook":
		return notifier.WebhookSettings{URL: field("url"), Secret: field("secret")}
	case "telegram":
		return notifier.TelegramSettings{BotToken: field("bot_token"), ChatID: field("chat_id")}
	case "discord":
		return notifier.DiscordSettings{WebhookURL: field("webhook_url")}
	case "slack":
		return notifier.SlackSettings{WebhookURL: field("webhook_url"), Channel: field("channel")}
	case "email":
		return notifier.EmailSettings{
			Host:     field("host"),
			Port:     number,
			Username: field("username"),
			Password: field("password"),
			From:     field("from"),
			To:       addressList(field("to")),
			CC:       addressList(field("cc")),
			BCC:      addressList(field("bcc")),
			TLSMode:  field("tls_mode"),
		}
	case "ntfy":
		return notifier.NtfySettings{
			ServerURL: field("server_url"),
			Topic:     field("topic"),
			Tags:      field("tags"),
			ClickURL:  field("click_url"),
			Priority:  number,
		}
	case "teams":
		return notifier.TeamsSettings{WebhookURL: field("webhook_url")}
	case "pagerduty":
		return notifier.PagerDutySettings{RoutingKey: field("routing_key")}
	case "opsgenie":
		return notifier.OpsgenieSettings{APIKey: field("api_key"), Region: field("region")}
	case "pushover":
		return notifier.PushoverSettings{
			UserKey:  field("user_key"),
			AppToken: field("app_token"),
			Sound:    field("sound"),
			Device:   field("device"),
			Priority: number,
		}
	case "googlechat":
		return notifier.GoogleChatSettings{WebhookURL: field("webhook_url")}
	case "matrix":
		return notifier.MatrixSettings{Homeserver: field("homeserver"), AccessToken: field("access_token"), RoomID: field("room_id")}
	case "gotify":
		return notifier.GotifySettings{ServerURL: field("server_url"), AppToken: field("app_token"), Priority: number}
	default:
		return struct{}{}
	}
}

// channelDraft is a rejected channel as its form shows it again, and the keys
// of the credentials that were left out of it. Settings that the type does not
// have are left out too: they can be misspelt credentials.
func channelDraft(r *http.Request, channel *storage.NotificationChannel) (*views.ChannelDraft, []string) {
	draft := &views.ChannelDraft{NotificationChannel: *channel, ClearSecrets: r.Form["clear_secrets"]}
	typed, asJSON := string(channel.Settings), r.FormValue("notif_settings_mode") == "json"
	if asJSON {
		typed = r.FormValue("settings_json")
		draft.SettingsJSON = &typed
	}
	var settings map[string]any
	if json.Unmarshal([]byte(typed), &settings) != nil {
		var blanked []string
		typed, blanked = redact.SubmittedText(typed)
		draft.Settings = nil
		return draft, blanked
	}
	keys := channelSettingKeys(r, channel.Type)
	maps.DeleteFunc(settings, func(key string, _ any) bool { return !slices.Contains(keys, key) })
	var blanked []string
	for _, key := range redact.NotificationSecretKeys[channel.Type] {
		if value := settings[key]; value != nil && value != "" {
			settings[key] = ""
			blanked = append(blanked, key)
		}
	}
	known, err := json.Marshal(settings)
	if err != nil {
		known = nil
	}
	clean, nested := redact.Submitted(known)
	draft.Settings, typed = clean, string(clean)
	return draft, append(blanked, nested...)
}

// channelSettingKeys lists the settings of a type of channel.
func channelSettingKeys(r *http.Request, kind string) []string {
	settings := reflect.TypeOf(notificationSettings(r, kind, 0))
	keys := make([]string, settings.NumField())
	for i := range keys {
		keys[i], _, _ = strings.Cut(settings.Field(i).Tag.Get("json"), ",")
	}
	return keys
}

// channelRejection points at the setting at fault in the editor that was used.
func channelRejection(r *http.Request, kind string, err error) views.Rejection {
	rejected := rejection(err)
	switch {
	case rejected.Field == "name", rejected.Field == "min_severity":
	case r.FormValue("notif_settings_mode") == "json":
		rejected.Field = "settings_json"
	case slices.Contains(channelSettingKeys(r, kind), rejected.Field):
		rejected.Field = "notif_" + kind + "_" + rejected.Field
	}
	return rejected
}

// addressList splits a list of email addresses. One that cannot be read is
// split at every comma, for validation to reject.
func addressList(value string) []string {
	addresses, err := mail.ParseAddressList(strings.Trim(value, ", "))
	if err != nil {
		return commaList(value)
	}
	list := make([]string, len(addresses))
	for i, address := range addresses {
		list[i] = address.Address
		if address.Name != "" {
			list[i] = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(address.Name) + `" <` + address.Address + `>`
		}
	}
	return list
}

// commaList splits a comma-separated field and drops blank entries.
func commaList(value string) []string {
	var items []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}
