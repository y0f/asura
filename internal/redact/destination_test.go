package redact

import (
	"encoding/json"
	"testing"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestMonitorCredentialDestination(t *testing.T) {
	old := &storage.Monitor{Type: "http", Target: "https://old.example", Settings: json.RawMessage(`{"bearer_token":"stored-token","headers":{"X-Token":"stored-header"}}`)}
	for _, tc := range []struct {
		name, target, settings string
		proxy                  bool
		clear                  map[string]bool
		blocked                bool
	}{
		{"same recipient", old.Target, `{"bearer_token":"","headers":{"X-Token":""}}`, false, nil, false},
		{"new target", "https://new.example", `{"bearer_token":"","headers":{"X-Token":""}}`, false, nil, true},
		{"omitted settings", "https://new.example", "", false, nil, true},
		{"new proxy", old.Target, `{"bearer_token":"","headers":{"X-Token":""}}`, true, nil, true},
		{"explicit replacement", "https://new.example", `{"bearer_token":"new-token","headers":{"X-Token":"new-header"}}`, false, nil, false},
		{"explicit clear", "https://new.example", `{"bearer_token":"","headers":{"X-Token":""}}`, false, map[string]bool{"bearer_token": true, "headers.x-token": true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := &storage.Monitor{Type: old.Type, Target: tc.target, Settings: json.RawMessage(tc.settings)}
			if tc.proxy {
				id := int64(2)
				next.ProxyID = &id
			}
			if err := MergeMonitorEdit(next, old, MonitorSecretKeys[old.Type], tc.clear, false); (err != nil) != tc.blocked {
				t.Fatalf("destination check = %v, blocked=%t", err, tc.blocked)
			}
		})
	}
	old.Settings = json.RawMessage(`{"oauth2_token_url":"https://old.example/token","oauth2_client_secret":"stored-secret"}`)
	next := *old
	next.Settings = json.RawMessage(`{"oauth2_token_url":"https://new.example/token","oauth2_client_secret":""}`)
	if err := MergeMonitorEdit(&next, old, MonitorSecretKeys[old.Type], nil, false); err == nil {
		t.Fatal("OAuth credential was retained for changed issuer")
	}
	old.Type = "http_multi"
	old.Settings = json.RawMessage(`{"steps":[{"name":"step","url":"https://same.example","headers":{"X-Token":"stored-secret"}}]}`)
	next = *old
	id := int64(2)
	next.ProxyID = &id
	next.Settings = json.RawMessage(`{"steps":[{"name":"step","url":"https://same.example","headers":{"X-Token":""}}]}`)
	if err := MergeMonitorEdit(&next, old, nil, nil, false); err == nil {
		t.Fatal("multi-step credential was retained through a new proxy")
	}
	if err := MergeMonitorEdit(&next, old, nil, map[string]bool{"steps.0.headers.x-token": true}, false); err != nil {
		t.Fatalf("explicit multi-step clear blocked: %v", err)
	}
}

func TestHoldsCredentials(t *testing.T) {
	conditions := json.RawMessage(`{"groups":[{"conditions":[{"type":"status_code","value":"200"}]}]}`)
	for name, tc := range map[string]struct {
		target, settings string
		want             bool
	}{
		"nothing private": {"https://example.test", `{"method":"POST","expected_status":204}`, false},
		"no settings":     {"https://example.test", ``, false},
		"path":            {"https://example.test/token", `{}`, true},
		"bearer token":    {"https://example.test", `{"bearer_token":"private"}`, true},
		"header":          {"https://example.test", `{"headers":{"X-Token":"private"}}`, true},
		"body":            {"https://example.test", `{"body":"private"}`, true},
		"client key":      {"https://example.test", `{"mtls_client_key":"private"}`, true},
		"unreadable":      {"https://example.test", `{"headers":[]}`, true},
	} {
		m := &storage.Monitor{Type: "http", Target: tc.target, Settings: json.RawMessage(tc.settings), Assertions: conditions}
		if got := HoldsCredentials(m); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
		wantAgent := tc.want && name != "bearer token" && name != "client key" // Agents never receive these.
		if got := HoldsAgentCredentials(m); got != wantAgent {
			t.Errorf("%s: %v for an agent, want %v", name, got, wantAgent)
		}
	}
}
