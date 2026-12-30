package app

import (
	"encoding/json"
	"testing"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
)

func TestReplacingAnAgentTokenNeedsAuthorityOverItsMonitors(t *testing.T) {
	services, store := newTestApp(t)
	agent := &storage.Agent{Name: "eu", Enabled: true}
	if err := store.CreateAgent(t.Context(), agent); err != nil {
		t.Fatal(err)
	}
	assign := func(enabled bool, settings string) int64 {
		t.Helper()
		m := &storage.Monitor{Name: "site", Type: "http", Target: "https://example.test", Interval: 60, Timeout: 10, AgentEnabled: enabled, AgentIDs: []int64{agent.ID}, Settings: json.RawMessage(settings)}
		if err := store.CreateMonitorWithRelations(t.Context(), m, storage.MonitorCreateOptions{}); err != nil {
			t.Fatal(err)
		}
		return m.ID
	}
	replace := func(actor Actor, want Kind) {
		t.Helper()
		_, err := services.Agents.ReplaceToken(t.Context(), actor, agent.ID)
		if err == nil || AsError(err).Kind != want {
			t.Errorf("got %v, want kind %d", err, want)
		}
		if _, err := store.GetAgentByToken(t.Context(), agent.Token); err != nil {
			t.Errorf("a refusal ended the token: %v", err)
		}
	}
	succeed := func(actor Actor) {
		t.Helper()
		replaced, err := services.Agents.ReplaceToken(t.Context(), actor, agent.ID)
		if err != nil {
			t.Fatal(err)
		}
		agent = replaced
	}

	first := assign(true, `{"method":"GET"}`)
	scope := config.MonitorAccess{MonitorIDs: []int64{first}}
	scoped := Actor{Key: relationKey(t, []string{"agents.update"},
		config.RoleBindingConfig{Role: "update", Scope: scope}, config.RoleBindingConfig{Role: "assign", Scope: scope})}
	editor := Actor{Key: relationKey(t, []string{"agents.update", "monitors.update", "monitors.assign"})}
	replace(Actor{Key: relationKey(t, []string{"agents.update", "monitors.update"})}, Forbidden)
	succeed(scoped)
	assign(true, `{"method":"GET"}`)
	replace(scoped, Forbidden)
	succeed(editor)
	assign(false, `{"headers":{"X-Key":"saved"}}`)
	succeed(editor)
	assign(true, `{"headers":{"X-Key":"saved"}}`)
	replace(editor, Invalid)
	succeed(admin)
}
