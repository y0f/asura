package redact

import (
	"encoding/json"
	"errors"
	"net/url"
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
	"ntfy":     {"server_url", "topic"},
}

var errDestinationChanged = errors.New("changing the credential destination requires replacing or clearing saved credentials")

// notificationURLs are the visible addresses that may hold a user name and
// password, which stay hidden.
var notificationURLs = []string{"server_url", "homeserver", "click_url"}

// shownURL is a saved address without its user name and password. Nothing is
// shown of an address in which they cannot be told apart.
func shownURL(saved string) string {
	u, err := url.Parse(saved)
	if err != nil || u.Host == "" && (u.Scheme == "http" || u.Scheme == "https") {
		return ""
	}
	return SubmittedURL(saved)
}

// NotificationURLPasswords lists the addresses in settings of which a part is
// not shown.
func NotificationURLPasswords(raw json.RawMessage) []string {
	settings, err := settingsObject(raw, true)
	if err != nil {
		return nil
	}
	var keys []string
	for _, key := range notificationURLs {
		if saved, _ := settings[key].(string); shownURL(saved) != saved {
			keys = append(keys, key)
		}
	}
	return keys
}

// mergeURLPasswords keeps the saved user name and password of an address that
// was sent back as it was shown, unless they are cleared. It reports whether it
// kept any.
func mergeURLPasswords(merged, old json.RawMessage, clear map[string]bool) (json.RawMessage, bool, error) {
	next, err := settingsObject(merged, false)
	if err != nil {
		return nil, false, err
	}
	previous, err := settingsObject(old, true)
	if err != nil {
		return nil, false, err
	}
	changed, kept := false, false
	for _, key := range notificationURLs {
		saved, _ := previous[key].(string)
		shown := shownURL(saved)
		if shown == saved {
			continue
		}
		if submitted, _ := next[key].(string); clear[key] && submitted == saved {
			next[key], changed = shown, true
		} else if !clear[key] && strings.TrimRight(submitted, "/") == strings.TrimRight(shown, "/") {
			next[key], changed, kept = saved, true, true
		}
	}
	if !changed {
		return merged, false, nil
	}
	merged, err = json.Marshal(next)
	return merged, kept, err
}

// MergeNotificationSecrets merges a redacted edit and prevents an ordinary
// writer from reusing hidden credentials with a different destination.
func MergeNotificationSecrets(kind string, submitted, old json.RawMessage, clear map[string]bool, canRetarget bool) (json.RawMessage, error) {
	keys := NotificationSecretKeys[kind]
	merged, err := MergeSecrets(submitted, old, keys, clear)
	keptPassword := false
	if err == nil {
		merged, keptPassword, err = mergeURLPasswords(merged, old, clear)
	}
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
	if keptPassword {
		return nil, errDestinationChanged
	}
	input, err := settingsObject(submitted, false)
	if err != nil {
		return nil, err
	}
	for _, key := range keys {
		stored, _ := previous[key].(string)
		replacement, _ := input[key].(string)
		if stored != "" && replacement == "" && !clear[key] {
			return nil, errDestinationChanged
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
	case "ntfy.server_url":
		if value == nil {
			return "https://ntfy.sh"
		}
		fallthrough
	case "matrix.homeserver", "gotify.server_url":
		if address, ok := value.(string); ok {
			return strings.TrimRight(SubmittedURL(address), "/")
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
