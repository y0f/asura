package redact

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
)

// Notification routing includes the credential's server, account and recipients.
// Cosmetic settings such as priority or sound do not change its destination.
var notificationDestinations = map[string][]string{
	"webhook":  {"url"},
	"telegram": {"chat_id"},
	"slack":    {"webhook_url", "channel"},
	"email":    {"host", "port", "username", "tls_mode", "from", "to", "cc", "bcc"},
	"opsgenie": {"region"},
	"pushover": {"user_key", "device"},
	"matrix":   {"homeserver", "room_id"},
	"gotify":   {"server_url"},
}

// MergeNotificationSecrets merges a redacted edit and prevents an ordinary
// writer from reusing hidden credentials with a different destination.
func MergeNotificationSecrets(kind string, submitted, old json.RawMessage, clear map[string]bool, canRetarget bool) (json.RawMessage, error) {
	keys := NotificationSecretKeys[kind]
	merged, err := MergeSecrets(submitted, old, keys, clear)
	if err != nil || canRetarget || len(notificationDestinations[kind]) == 0 {
		return merged, err
	}
	previous, err := settingsObject(old, true)
	if err != nil {
		return nil, err
	}
	next, err := settingsObject(merged, false)
	if err != nil {
		return nil, err
	}
	changed := false
	for _, field := range notificationDestinations[kind] {
		if !reflect.DeepEqual(destinationValue(kind, field, previous), destinationValue(kind, field, next)) {
			changed = true
			break
		}
	}
	if !changed {
		return merged, nil
	}
	input, err := settingsObject(submitted, false)
	if err != nil {
		return nil, err
	}
	for _, key := range keys {
		stored, _ := previous[key].(string)
		replacement, _ := input[key].(string)
		if stored != "" && replacement == "" && !clear[key] {
			return nil, errors.New("changing the credential destination requires replacing or clearing saved credentials")
		}
	}
	return merged, nil
}

// destinationValue is a field as its sender reads it, so that filling in a
// default is not a change of destination.
func destinationValue(kind, field string, settings map[string]any) any {
	value := settings[field]
	switch list := value.(type) {
	case string:
		if list == "" {
			value = nil
		}
	case []any:
		if len(list) == 0 {
			value = nil
		}
	}
	switch kind + "." + field {
	case "email.tls_mode":
		if value == nil {
			return "starttls"
		}
	case "email.port":
		if value == nil || value == json.Number("0") {
			return emailPort(destinationValue(kind, "tls_mode", settings))
		}
	case "opsgenie.region":
		if value == nil {
			return "us"
		}
	case "matrix.homeserver", "gotify.server_url":
		if address, ok := value.(string); ok {
			return strings.TrimRight(address, "/")
		}
	}
	return value
}

func emailPort(tlsMode any) json.Number {
	switch tlsMode {
	case "smtps":
		return "465"
	case "none":
		return "25"
	}
	return "587"
}
