package api_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
)

func TestPrometheusHTTPIncludesMonitorsBeyondFirstPage(t *testing.T) {
	env := newTestEnv(t, headless, false, nil)
	const count = 1001
	for i := 0; i < count; i++ {
		m := &storage.Monitor{Name: fmt.Sprintf("fixture-%04d", i), Type: "http", Target: "https://example.invalid", Enabled: true, Interval: 60, Timeout: 10}
		if err := env.store.CreateMonitor(context.Background(), m); err != nil {
			t.Fatal(err)
		}
	}
	w := env.do(http.MethodGet, "/metrics", "", admin)
	if w.Code != http.StatusOK {
		t.Fatalf("scrape: %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if got := strings.Count(body, "\nasura_monitor_up{"); got != count {
		t.Errorf("scrape silently truncated: got %d, want %d monitors", got, count)
	}
	if !strings.Contains(body, `asura_monitors_by_type{type="http"} 1001`+"\n") {
		t.Error("type count does not cover the entire inventory")
	}
	if !strings.Contains(body, `asura_monitors_total{status="pending"} 1001`+"\n") {
		t.Error("unobserved monitors were reported as healthy")
	}
	if strings.Contains(body, "\nasura_monitor_response_time_ms{") {
		t.Error("unobserved monitors were assigned a measured duration")
	}
}

func TestPrometheusReportsAgentsOnlyToKeysThatMayReadThem(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) {
		headless(c)
		c.Auth.APIKeys = append(c.Auth.APIKeys,
			config.APIKeyConfig{Name: "metrics", Hash: config.HashAPIKey("metrics-key"), Permissions: []string{"metrics.read"}},
			config.APIKeyConfig{Name: "agents", Hash: config.HashAPIKey("agents-key"), Permissions: []string{"metrics.read", "agents.read"}})
	}, false, nil)
	ctx := context.Background()
	for _, name := range []string{"online", "silent", "never connected"} {
		if err := env.store.CreateAgent(ctx, &storage.Agent{Name: name, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := env.store.UpdateAgentHeartbeat(ctx, 1); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+env.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE agents SET last_heartbeat=? WHERE id=2`, time.Now().Add(-3*time.Minute).UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}

	w := env.do(http.MethodGet, "/metrics", "", map[string]string{"X-API-Key": "agents-key"})
	if w.Code != http.StatusOK {
		t.Fatalf("scrape: %d %s", w.Code, w.Body.String())
	}
	for _, want := range []string{
		`asura_agent_up{id="1",name="online"} 1`,
		`asura_agent_up{id="2",name="silent"} 0`,
		`asura_agent_up{id="3",name="never connected"} 0`,
	} {
		if !strings.Contains(w.Body.String(), want+"\n") {
			t.Errorf("missing %s in:\n%s", want, w.Body.String())
		}
	}

	w = env.do(http.MethodGet, "/metrics", "", map[string]string{"X-API-Key": "metrics-key"})
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "asura_agent_up") {
		t.Errorf("scrape without agents.read: %d %s", w.Code, w.Body.String())
	}
}

func TestPrometheusFailsWhenAgentsCannotBeRead(t *testing.T) {
	env := newTestEnv(t, headless, false, nil)
	db, err := sql.Open("sqlite", "file:"+env.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`ALTER TABLE agents RENAME TO unreadable`); err != nil {
		t.Fatal(err)
	}
	w := env.do(http.MethodGet, "/metrics", "", admin)
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "asura_") {
		t.Fatalf("partial success: %d %s", w.Code, w.Body.String())
	}
}
