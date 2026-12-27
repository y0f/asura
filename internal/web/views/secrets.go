package views

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
)

// NotificationRequiredSecrets lists the secret keys a channel cannot work
// without. They can be replaced but not removed.
var NotificationRequiredSecrets = map[string][]string{
	"webhook":    {"url"},
	"telegram":   {"bot_token"},
	"discord":    {"webhook_url"},
	"slack":      {"webhook_url"},
	"teams":      {"webhook_url"},
	"googlechat": {"webhook_url"},
	"pagerduty":  {"routing_key"},
	"opsgenie":   {"api_key"},
	"pushover":   {"user_key", "app_token"},
	"matrix":     {"access_token"},
	"gotify":     {"app_token"},
}

// MissingRequiredSecret returns the first required secret key that is empty in
// the channel's settings, or "" when all are present.
func MissingRequiredSecret(ch *storage.NotificationChannel) string {
	var m map[string]any
	if err := json.Unmarshal(ch.Settings, &m); err != nil {
		return ""
	}
	for _, k := range NotificationRequiredSecrets[ch.Type] {
		if v, _ := m[k].(string); v == "" {
			return k
		}
	}
	return ""
}

// channelEditData is what the notifications page hands to the edit dialog:
// the channel with its secrets blanked, plus which secrets are stored.
type channelEditData struct {
	*storage.NotificationChannel
	SecretsSet []string `json:"secrets_set"`
	// SettingsJSON reopens the JSON editor.
	SettingsJSON *string  `json:"settings_json,omitempty"`
	ClearSecrets []string `json:"clear_secrets,omitempty"`
}

// ChannelDraft is a rejected submission without its credentials. SettingsJSON
// is the text of the JSON editor, when that was used.
type ChannelDraft struct {
	storage.NotificationChannel
	SettingsJSON *string
	ClearSecrets []string
}

// ChannelEditJSON returns the channel as JSON for the edit dialog, without
// secret values.
func ChannelEditJSON(ch *storage.NotificationChannel) string {
	return channelDialogJSON(&ChannelDraft{NotificationChannel: *ch}, ch)
}

// ChannelDraftJSON is ChannelEditJSON for a rejected submission. channels are
// the stored channels, which decide what secrets the submission may leave out.
func ChannelDraftJSON(draft *ChannelDraft, channels []*storage.NotificationChannel) string {
	stored := &storage.NotificationChannel{}
	for _, ch := range channels {
		if ch.ID == draft.ID && ch.Type == draft.Type {
			stored = ch
		}
	}
	return channelDialogJSON(draft, stored)
}

func channelDialogJSON(draft *ChannelDraft, stored *storage.NotificationChannel) string {
	_, set := redact.RedactSettings(stored.Settings, redact.NotificationSecretKeys[stored.Type])
	keys := slices.AppendSeq([]string{}, maps.Keys(set))
	keys = append(keys, redact.NotificationURLPasswords(stored.Settings)...)
	return ToJSON(channelEditData{NotificationChannel: redact.Notification(&draft.NotificationChannel), SecretsSet: keys, SettingsJSON: draft.SettingsJSON, ClearSecrets: draft.ClearSecrets})
}
