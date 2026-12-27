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

// The long s in this name makes it equal to Host only in Unicode.
func TestHostHeaderNameIsPlain(t *testing.T) {
	old := &storage.Monitor{Type: "http", Target: "https://example.test", Settings: json.RawMessage(`{"headers":{"Host":"one.test","Authorization":"private"}}`)}
	for _, value := range []string{"", "other.test"} {
		next := &storage.Monitor{Type: "http", Target: old.Target, Settings: json.RawMessage(`{"headers":{"Hoſt":"` + value + `","Authorization":""}}`)}
		if err := MergeMonitorEdit(next, old, MonitorSecretKeys["http"], nil, true); err == nil {
			t.Errorf("accepted %s", next.Settings)
		}
	}
}
