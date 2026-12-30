package redact

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNotificationCredentialDestinationAndCosmeticChanges(t *testing.T) {
	for _, tc := range []struct {
		kind, old, edit string
		blocked         bool
	}{
		{"email", `{"host":"smtp.test","password":"saved-secret"}`, `{"host":"other.test","password":""}`, true},
		{"email", `{"host":"smtp.test","password":"saved-secret","username":"first"}`, `{"host":"smtp.test","username":"second"}`, true},
		{"email", `{"host":"smtp.test","password":"saved-secret","tls_mode":"starttls_required"}`, `{"host":"smtp.test","tls_mode":"none"}`, true},
		{"email", `{"host":"smtp.test","password":"saved-secret","to":["one@test.example"]}`, `{"host":"smtp.test","to":["other@test.example"]}`, true},
		{"matrix", `{"homeserver":"https://matrix.test","access_token":"saved-secret","room_id":"old"}`, `{"homeserver":"https://other.test","room_id":"old"}`, true},
		{"matrix", `{"homeserver":"https://matrix.test","access_token":"saved-secret","room_id":"old"}`, `{"homeserver":"https://matrix.test","room_id":"new"}`, true},
		{"gotify", `{"server_url":"https://gotify.test","app_token":"saved-secret","priority":1}`, `{"server_url":"https://gotify.test","priority":2}`, false},
		{"gotify", `{"server_url":"https://gotify.test","app_token":"saved-secret"}`, `{"server_url":"https://other.test"}`, true},
		{"telegram", `{"bot_token":"saved-secret","chat_id":"one"}`, `{"chat_id":"two"}`, true},
		{"slack", `{"webhook_url":"https://secret.test","channel":"one"}`, `{"channel":"two"}`, true},
		{"opsgenie", `{"api_key":"saved-secret","region":"us"}`, `{"region":"eu"}`, true},
		{"pushover", `{"app_token":"saved-secret","user_key":"user-secret","device":"one"}`, `{"device":"two"}`, true},
		{"webhook", `{"url":"https://hook.test","secret":"saved-secret"}`, `{"url":"https://other.test"}`, true},
		{"webhook", `{"url":"https://hook.test","secret":"saved-secret"}`, `{"url":"","secret":""}`, false},
		{"email", `{"host":"smtp.test","password":"saved-secret"}`, `{"host":"smtp.test","port":587,"tls_mode":"starttls","username":"","cc":[]}`, false},
		{"email", `{"host":"smtp.test","password":"saved-secret","tls_mode":"smtps"}`, `{"host":"smtp.test","port":465,"tls_mode":"smtps"}`, false},
		{"email", `{"host":"smtp.test","password":"saved-secret"}`, `{"host":"smtp.test","port":25,"tls_mode":"starttls"}`, true},
		{"email", `{"host":"smtp.test","password":"saved-secret"}`, `{"host":"smtp.test","tls_mode":"starttls_required"}`, true},
		{"email", `{"host":"smtp.test","password":"saved-secret","tls_mode":"smtps"}`, `{"host":"smtp.test","port":587,"tls_mode":"smtps"}`, true},
		{"email", `{"host":"smtp.test","password":"saved-secret"}`, `{"host":"smtp.test","cc":["one@test.example"]}`, true},
		{"opsgenie", `{"api_key":"saved-secret","region":"us"}`, `{"region":""}`, false},
		{"gotify", `{"server_url":"https://gotify.test/","app_token":"saved-secret"}`, `{"server_url":"https://gotify.test"}`, false},
		{"email", `{"HOST":"smtp.test","PASSWORD":"saved-secret"}`, `{"host":"other.test"}`, true},
		{"email", `{"host":"smtp.test","password":"saved-secret"}`, `{"host":"other.test","password":"new-secret"}`, false},
		{"ntfy", `{"topic":"ops","click_url":"https://admin:saved-secret@dash.test"}`, `{"server_url":"https://other.test","topic":"ops","click_url":"https://dash.test"}`, true},
		{"ntfy", `{"topic":"ops","click_url":"https://admin:saved-secret@dash.test"}`, `{"topic":"other","click_url":"https://dash.test"}`, true},
		{"ntfy", `{"server_url":"https://user:saved-secret@ntfy.test","topic":"ops"}`, `{"server_url":"https://ntfy.test","topic":"other"}`, true},
		{"ntfy", `{"server_url":"https://user:saved-secret@ntfy.test","topic":"ops"}`, `{"server_url":"https://ntfy.test/","topic":"ops","priority":5}`, false},
		{"ntfy", `{"server_url":"https://user:saved-secret@ntfy.test","topic":"ops"}`, `{"server_url":"https://user:new@ntfy.test","topic":"other"}`, false},
		{"ntfy", `{"topic":"ops","click_url":"https://admin:saved-secret@dash.test"}`, `{"server_url":"https://ntfy.sh","topic":"ops","click_url":"https://dash.test"}`, false},
		{"ntfy", `{"topic":"ops","click_url":"https://admin:saved-secret@dash.test"}`, `{"topic":"other","click_url":"https://status.test"}`, false},
		{"ntfy", `{"topic":"ops"}`, `{"server_url":"https://other.test","topic":"other"}`, false},
	} {
		t.Run(tc.kind+tc.edit, func(t *testing.T) {
			merged, err := MergeNotificationSecrets(tc.kind, json.RawMessage(tc.edit), json.RawMessage(tc.old), nil, false)
			if (err != nil) != tc.blocked {
				t.Fatalf("destination check: %v", err)
			}
			if err != nil && (merged != nil || strings.Contains(err.Error(), "saved-secret")) {
				t.Fatal("rejected edit returned credentials")
			}
			if _, err := MergeNotificationSecrets(tc.kind, json.RawMessage(tc.edit), json.RawMessage(tc.old), nil, true); err != nil {
				t.Fatalf("super administrator retarget rejected: %v", err)
			}
		})
	}
	got, err := MergeNotificationSecrets("email", json.RawMessage(`{"host":"other.test"}`), json.RawMessage(`{"host":"smtp.test","password":"saved-secret"}`), map[string]bool{"password": true}, false)
	if err != nil || strings.Contains(string(got), "saved-secret") {
		t.Fatal("explicit clearing did not allow a new destination")
	}
	got, err = MergeNotificationSecrets("ntfy", json.RawMessage(`{"topic":"other","click_url":"https://dash.test"}`),
		json.RawMessage(`{"topic":"ops","click_url":"https://admin:saved-secret@dash.test"}`), map[string]bool{"click_url": true}, false)
	if err != nil || strings.Contains(string(got), "saved-secret") {
		t.Fatal("clearing the password of an address did not allow a new destination")
	}
}
