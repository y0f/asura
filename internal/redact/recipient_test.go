package redact

import (
	"encoding/json"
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
