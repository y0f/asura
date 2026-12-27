package redact

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestHostHeaderIsPartOfTheCredentialDestination(t *testing.T) {
	for _, tc := range []struct {
		name, kind, old, next string
		clear                 map[string]bool
		refused               bool
	}{
		{"added", "http", `{"bearer_token":"private"}`, `{"headers":{"Host":"other.test"}}`, nil, true},
		{"changed", "http", `{"body":"private","headers":{"Host":"one.test"}}`, `{"headers":{"host":"other.test"}}`, nil, true},
		{"removed", "http", `{"headers":{"Host":"one.test","X-Key":"private"}}`, `{"headers":{"X-Key":""}}`, nil, true},
		{"cleared", "http", `{"bearer_token":"private","headers":{"Host":"one.test"}}`, `{"headers":{"Host":""}}`, map[string]bool{"headers.Host": true}, true},
		{"websocket", "websocket", `{"send_message":"private"}`, `{"headers":{"Host":"other.test"}}`, nil, true},
		{"websocket header", "websocket", `{"headers":{"Authorization":"private"}}`, `{"headers":{"Authorization":"","HOST":"other.test"}}`, nil, true},
		{"kept", "http", `{"bearer_token":"private","headers":{"Host":"one.test"}}`, `{"headers":{"Host":""}}`, nil, false},
		{"typed again", "http", `{"bearer_token":"private","headers":{"Host":"one.test"}}`, `{"headers":{"Host":"ONE.test"}}`, nil, false},
		{"same as the target", "http", `{"bearer_token":"private"}`, `{"headers":{"Host":"example.test"}}`, nil, false},
		{"secret replaced", "http", `{"bearer_token":"private"}`, `{"bearer_token":"new","headers":{"Host":"other.test"}}`, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := &storage.Monitor{Type: tc.kind, Target: "https://example.test", Settings: json.RawMessage(tc.old)}
			for _, admin := range []bool{false, true} {
				next := &storage.Monitor{Type: tc.kind, Target: old.Target, Settings: json.RawMessage(tc.next)}
				err := MergeMonitorEdit(next, old, MonitorSecretKeys[tc.kind], tc.clear, admin)
				if refused := err != nil; refused != (tc.refused && !admin) {
					t.Errorf("super admin %v: %v", admin, err)
				}
			}
		})
	}
}

// Requests use a header as their Host when its name equals Host in Unicode, as it
// does with a long s.
func TestHostHeaderSpelledWithOtherLetters(t *testing.T) {
	const alias = "Ho\u017ft"
	saved := func(name string) string {
		return `{"bearer_token":"private","headers":{"` + name + `":"one.test"}}`
	}
	for _, tc := range []struct {
		name, old, next string
		clear           map[string]bool
		refused         bool
		host            any
	}{
		{"submitted blank", saved("Host"), `{"headers":{"` + alias + `":""}}`, nil, false, "one.test"},
		{"submitted other", saved("Host"), `{"headers":{"` + alias + `":"other.test"}}`, nil, true, nil},
		{"saved, blank", saved(alias), `{"headers":{"Host":""}}`, nil, false, "one.test"},
		{"saved, other", saved(alias), `{"headers":{"Host":"other.test"}}`, nil, true, nil},
		{"saved, removed", saved(alias), `{"headers":{}}`, nil, true, nil},
		{"saved, cleared", saved(alias), `{"headers":{"` + alias + `":""}}`, map[string]bool{"headers." + alias: true}, true, nil},
		{"saved, settings left out", saved(alias), "", nil, false, "one.test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := &storage.Monitor{Type: "http", Target: "https://example.test", Settings: json.RawMessage(tc.old)}
			next := &storage.Monitor{Type: "http", Target: old.Target, Settings: json.RawMessage(tc.next)}
			err := MergeMonitorEdit(next, old, MonitorSecretKeys["http"], tc.clear, false)
			if (err != nil) != tc.refused {
				t.Fatalf("%v, want refused %v", err, tc.refused)
			}
			if tc.refused {
				return
			}
			var got struct{ Headers map[string]any }
			if err := json.Unmarshal(next.Settings, &got); err != nil || len(got.Headers) != 1 || got.Headers["Host"] != tc.host {
				t.Errorf("saved %s, %v", next.Settings, err)
			}
		})
	}
}

func TestNewAgentIsACredentialDestination(t *testing.T) {
	for _, tc := range []struct {
		name, kind, target, old, next string
		oldAgents, nextAgents         []int64
		wasOff, refused               bool
	}{
		{"header", "http", "https://example.test", `{"headers":{"X-Key":"private"}}`, `{"headers":{"X-Key":""}}`, []int64{1}, []int64{1, 2}, false, true},
		{"body", "http", "https://example.test", `{"body":"private"}`, `{}`, nil, []int64{2}, false, true},
		{"path", "http", "https://example.test/private", `{}`, `{}`, nil, []int64{2}, false, true},
		{"step", "http_multi", "https://example.test", `{"steps":[{"name":"a","url":"https://example.test","body":"private"}]}`, `{"steps":[{"name":"a","url":"https://example.test","body":""}]}`, nil, []int64{2}, false, true},
		{"extraction rule", "http_multi", "https://example.test", `{"steps":[{"name":"a","url":"https://example.test","extract_regex":"private(.*)"}]}`, `{"steps":[{"name":"a","url":"https://example.test","extract_regex":""}]}`, nil, []int64{2}, false, true},
		{"switched on", "http", "https://example.test", `{"body":"private"}`, `{}`, []int64{1}, []int64{1}, true, true},
		{"same agent", "http", "https://example.test/private", `{"body":"private"}`, `{}`, []int64{1, 2}, []int64{2}, false, false},
		{"replaced", "http", "https://example.test", `{"body":"private"}`, `{"body":"new"}`, nil, []int64{2}, false, false},
		{"nothing private", "http", "https://example.test", `{"method":"GET"}`, `{"method":"GET"}`, nil, []int64{2}, false, false},
		{"never sent to agents", "http", "https://example.test", `{"bearer_token":"private"}`, `{}`, nil, []int64{2}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := &storage.Monitor{Type: tc.kind, Target: tc.target, Settings: json.RawMessage(tc.old), AgentIDs: tc.oldAgents, AgentEnabled: len(tc.oldAgents) > 0 && !tc.wasOff}
			for _, admin := range []bool{false, true} {
				next := &storage.Monitor{Type: tc.kind, Target: MonitorTarget(tc.kind, tc.target), Settings: json.RawMessage(tc.next), AgentIDs: tc.nextAgents, AgentEnabled: true}
				err := MergeMonitorEdit(next, old, MonitorSecretKeys[tc.kind], nil, admin)
				if refused := err != nil; refused != (tc.refused && !admin) {
					t.Errorf("super admin %v: %v", admin, err)
				}
			}
		})
	}
}

func TestNotificationURLPasswordIsHiddenAndKept(t *testing.T) {
	for kind, key := range map[string]string{"ntfy": "server_url", "gotify": "server_url", "matrix": "homeserver"} {
		const saved = "https://user:private@push.test/base"
		channel := &storage.NotificationChannel{Type: kind, Settings: json.RawMessage(`{"` + key + `":"` + saved + `","priority":3}`)}
		read := Notification(channel)
		if text := string(read.Settings); strings.Contains(text, "private") || !strings.Contains(text, "https://push.test/base") {
			t.Errorf("%s: read %s", kind, text)
		}
		for submitted, want := range map[string]string{
			"https://push.test/base":          saved,
			"https://push.test/base/":         saved,
			"https://other.test/base":         "https://other.test/base",
			"https://new:pass@push.test/base": "https://new:pass@push.test/base",
		} {
			merged, err := MergeNotificationSecrets(kind, json.RawMessage(`{"`+key+`":"`+submitted+`"}`), channel.Settings, nil, false)
			var got map[string]any
			if err != nil || json.Unmarshal(merged, &got) != nil || got[key] != want {
				t.Errorf("%s: %s became %s, %v; want %s", kind, submitted, merged, err, want)
			}
		}
		merged, err := MergeNotificationSecrets(kind, json.RawMessage(`{"`+key+`":"https://push.test/base"}`), channel.Settings, map[string]bool{key: true}, false)
		if err != nil || strings.Contains(string(merged), "private") {
			t.Errorf("%s: cleared to %s, %v", kind, merged, err)
		}
	}
	for _, address := range []string{"https://user:pa%zz@push.test", " https://user:private@push.test", "https:/user:private@push.test"} {
		settings, _ := json.Marshal(map[string]string{"click_url": address})
		if read := string(Notification(&storage.NotificationChannel{Type: "ntfy", Settings: settings}).Settings); strings.Contains(read, "user") {
			t.Errorf("%q read as %s", address, read)
		}
	}
	// Removing the password does not send the app token anywhere else.
	merged, err := MergeNotificationSecrets("gotify", json.RawMessage(`{"server_url":"https://push.test"}`), json.RawMessage(`{"server_url":"https://user:private@push.test","app_token":"token"}`), map[string]bool{"server_url": true}, false)
	if err != nil || strings.Contains(string(merged), "private") || !strings.Contains(string(merged), "token\"") {
		t.Errorf("cleared to %s, %v", merged, err)
	}
	click := Notification(&storage.NotificationChannel{Type: "ntfy", Settings: json.RawMessage(`{"click_url":"https://user:private@push.test"}`)})
	if strings.Contains(string(click.Settings), "private") {
		t.Errorf("read %s", click.Settings)
	}
}
