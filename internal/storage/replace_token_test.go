package storage

import (
	"database/sql"
	"errors"
	"testing"
)

func TestReplaceAgentTokenChecksItsMonitors(t *testing.T) {
	s := testStore(t)
	agent, other := &Agent{Name: "eu", Enabled: true}, &Agent{Name: "us", Enabled: true}
	for _, a := range []*Agent{agent, other} {
		if err := s.CreateAgent(t.Context(), a); err != nil {
			t.Fatal(err)
		}
	}
	elsewhere, mon := newTestMonitor(t, s, "elsewhere"), newTestMonitor(t, s, "assigned")
	for id, agentID := range map[int64]int64{mon.ID: agent.ID, elsewhere.ID: other.ID} {
		if err := s.SetMonitorAgentIDs(t.Context(), id, []int64{agentID}); err != nil {
			t.Fatal(err)
		}
	}

	refused := errors.New("refused")
	var seen []int64
	_, err := s.ReplaceAgentToken(t.Context(), agent.ID, func(m *Monitor) error {
		seen = append(seen, m.ID)
		return refused
	})
	if !errors.Is(err, refused) || len(seen) != 1 || seen[0] != mon.ID {
		t.Fatalf("checked monitors %v: %v", seen, err)
	}
	if _, err := s.GetAgentByToken(t.Context(), agent.Token); err != nil {
		t.Fatalf("a refusal ended the token: %v", err)
	}
	replaced, err := s.ReplaceAgentToken(t.Context(), agent.ID, func(*Monitor) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if saved, err := s.GetAgentByToken(t.Context(), replaced.Token); err != nil || saved.ID != agent.ID || saved.Name != replaced.Name {
		t.Fatalf("new token: %+v, %v", saved, err)
	}
	if _, err := s.GetAgentByToken(t.Context(), agent.Token); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("old token: %v", err)
	}
}

func TestReplaceHeartbeatTokenChecksAccess(t *testing.T) {
	s := testStore(t)
	mon := &Monitor{Name: "job", Type: "heartbeat", Target: "heartbeat", Interval: 60, Timeout: 10}
	if err := s.CreateMonitorWithRelations(t.Context(), mon, MonitorCreateOptions{Heartbeat: &Heartbeat{Token: "old", Status: "pending"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReplaceHeartbeatToken(t.Context(), mon.ID, MonitorAccess{MonitorIDs: []int64{mon.ID + 1}}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("outside the scope: %v", err)
	}
	if _, err := s.GetHeartbeatByToken(t.Context(), "old"); err != nil {
		t.Fatalf("a refusal ended the token: %v", err)
	}
	token, err := s.ReplaceHeartbeatToken(t.Context(), mon.ID, MonitorAccess{MonitorIDs: []int64{mon.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if heartbeat, err := s.GetHeartbeatByToken(t.Context(), token); err != nil || heartbeat.MonitorID != mon.ID {
		t.Fatalf("new token: %+v, %v", heartbeat, err)
	}
	if _, err := s.GetHeartbeatByToken(t.Context(), "old"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("old token: %v", err)
	}
}
