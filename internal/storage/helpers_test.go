package storage

import (
	"context"
	"database/sql"
	"slices"
	"testing"
	"time"
)

func setMonitorChannels(t *testing.T, s *SQLStore, monitorID int64, channelIDs ...int64) {
	t.Helper()
	_, err := s.UpdateMonitorWithRelations(t.Context(), monitorID, func(m *Monitor) (*Monitor, MonitorRelationChanges, error) {
		m.NotificationChannelIDs = channelIDs
		return m, MonitorRelationChanges{Notifications: true}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func setMonitorTags(t *testing.T, s *SQLStore, monitorID int64, tags ...MonitorTag) {
	t.Helper()
	_, err := s.UpdateMonitorWithRelations(t.Context(), monitorID, func(m *Monitor) (*Monitor, MonitorRelationChanges, error) {
		m.MonitorTags = tags
		return m, MonitorRelationChanges{Tags: true}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func recordContentChange(t *testing.T, s *SQLStore, m *Monitor, check *CheckResult, change *ContentChange) *ContentChange {
	t.Helper()
	check.MonitorID, change.MonitorID = m.ID, m.ID
	effects := &CheckEffects{ContentChange: change}
	if err := s.RecordMonitorCheck(t.Context(), m, check, nil, effects); err != nil {
		t.Fatal(err)
	}
	return effects.ContentChange
}

func createHeartbeatMonitor(t *testing.T, s *SQLStore, m *Monitor, h *Heartbeat) {
	t.Helper()
	if err := s.CreateMonitorWithRelations(t.Context(), m, MonitorCreateOptions{Heartbeat: h}); err != nil {
		t.Fatal(err)
	}
}

func replaceProxy(ctx context.Context, s *SQLStore, p *Proxy) error {
	_, err := s.UpdateProxyWith(ctx, p.ID, nil, func(*Proxy) (*Proxy, error) { return p, nil })
	return err
}

func replaceMaintenanceWindow(ctx context.Context, s *SQLStore, mw *MaintenanceWindow, access MonitorAccess) error {
	_, err := s.UpdateMaintenanceWindowWithActions(ctx, mw.ID, func(*MaintenanceWindow) (*MaintenanceWindow, error) { return mw, nil },
		MaintenanceUpdateAccess{Update: []MonitorAccess{access}, Toggle: []MonitorAccess{access}})
	return err
}

func findTag(ctx context.Context, s *SQLStore, id int64) (*Tag, error) {
	tags, err := s.ListTags(ctx)
	if i := slices.IndexFunc(tags, func(tag *Tag) bool { return tag.ID == id }); i >= 0 {
		return tags[i], nil
	}
	if err == nil {
		err = sql.ErrNoRows
	}
	return nil, err
}

func uptimePercent(ctx context.Context, s *SQLStore, monitorID int64, from, to time.Time) (float64, error) {
	metrics, err := s.GetMonitorMetricsSnapshot(ctx, monitorID, from, to)
	if err != nil {
		return 0, err
	}
	if metrics.UptimePercent == nil {
		return 0, ErrNoMetricSamples
	}
	return *metrics.UptimePercent, nil
}

func saveEscalationPolicy(t *testing.T, s *SQLStore, policy *EscalationPolicy) *EscalationPolicy {
	t.Helper()
	saved, err := s.SaveEscalationPolicy(t.Context(), policy.ID, func(*EscalationPolicy) (*EscalationPolicy, error) { return policy, nil })
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// startEscalation starts the first chain of an incident.
func startEscalation(t *testing.T, s *SQLStore, incidentID, policyID int64, at time.Time) {
	t.Helper()
	if err := s.PrepareIncidentEscalation(t.Context(), incidentID, &EscalationState{PolicyID: policyID, NextFireAt: at}); err != nil {
		t.Fatal(err)
	}
}

func escalationState(ctx context.Context, s *SQLStore, incidentID int64) (*EscalationState, error) {
	states, err := s.ListPendingEscalationStates(ctx, time.Now().AddDate(1, 0, 0))
	if i := slices.IndexFunc(states, func(state *EscalationState) bool { return state.IncidentID == incidentID }); i >= 0 {
		return states[i], nil
	}
	if err == nil {
		err = sql.ErrNoRows
	}
	return nil, err
}
