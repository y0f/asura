package app

import (
	"encoding/json"
	"testing"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestMovingAProxyKeepsSavedCredentialsInPlace(t *testing.T) {
	services, store := newTestApp(t)
	proxy := &storage.Proxy{Name: "egress", Protocol: "http", Host: "proxy.test", Port: 8080, Enabled: true}
	if err := store.CreateProxy(t.Context(), proxy); err != nil {
		t.Fatal(err)
	}
	m := &storage.Monitor{Name: "site", Type: "http", Target: "https://example.test", Interval: 60, Timeout: 10, ProxyID: &proxy.ID}
	if err := store.CreateMonitorWithRelations(t.Context(), m, storage.MonitorCreateOptions{}); err != nil {
		t.Fatal(err)
	}
	editor := Actor{Key: relationKey(t, []string{"proxies.update", "monitors.update", "monitors.assign"})}
	host, port, protocol, name := "other.test", 9090, "socks5", "renamed"
	moves := map[string]ProxyInput{"host": {Host: &host}, "port": {Port: &port}, "protocol": {Protocol: &protocol}}

	if _, err := services.Proxies.Update(t.Context(), editor, proxy.ID, moves["host"]); err != nil {
		t.Fatalf("no monitor has saved credentials: %v", err)
	}
	host = "third.test"
	m = &storage.Monitor{Name: "private", Type: "http", Target: "https://example.test", Interval: 60, Timeout: 10, ProxyID: &proxy.ID, Settings: json.RawMessage(`{"bearer_token":"saved-token"}`)}
	if err := store.CreateMonitorWithRelations(t.Context(), m, storage.MonitorCreateOptions{}); err != nil {
		t.Fatal(err)
	}
	for field, in := range moves {
		if _, err := services.Proxies.Update(t.Context(), editor, proxy.ID, in); AsError(err) == nil || AsError(err).Kind != Invalid {
			t.Errorf("%s: %v, want a refusal", field, err)
		}
	}
	if _, err := services.Proxies.Update(t.Context(), editor, proxy.ID, ProxyInput{Name: &name}); err != nil {
		t.Errorf("rename: %v", err)
	}
	for field, in := range moves {
		if _, err := services.Proxies.Update(t.Context(), admin, proxy.ID, in); err != nil {
			t.Errorf("%s by a super administrator: %v", field, err)
		}
	}
}
