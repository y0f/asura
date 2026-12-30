package storage

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestIncidentAnnouncementMigrationPreservesLegacyState(t *testing.T) {
	var id int64
	s := reopenAtVersion(t, 36, func(s *SQLStore) {
		mon := newTestMonitor(t, s, "legacy incident")
		result, err := s.writeDB.Exec("INSERT INTO incidents (monitor_id, status, cause) VALUES (?, 'open', 'legacy')", mon.ID)
		if err != nil {
			t.Fatal(err)
		}
		id, err = result.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
	})
	inc, err := s.GetIncident(context.Background(), id)
	if err != nil || inc.Cause != "legacy" || inc.AnnouncementPending || inc.EscalationPending {
		t.Fatalf("upgrade changed legacy announcement state: %+v %v", inc, err)
	}
}

func TestIncidentAnnouncementStateIsInternalAndPreservedByEdits(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	mon := newTestMonitor(t, s, "announcement")
	inc := &Incident{MonitorID: mon.ID, Status: "open", AnnouncementPending: true, EscalationPending: true}
	if err := s.CreateIncident(ctx, inc); err != nil {
		t.Fatal(err)
	}
	// Public edits cannot clear internal delivery state by omitting it.
	if _, err := s.TransitionIncident(ctx, inc.ID, IncidentTransition{Action: "severity", Severity: "minor"}); err != nil {
		t.Fatal(err)
	}
	stored, err := s.GetIncident(ctx, inc.ID)
	if err != nil || !stored.AnnouncementPending || !stored.EscalationPending {
		t.Fatalf("edit erased pending announcement: %+v %v", stored, err)
	}
	b, err := json.Marshal(stored)
	if err != nil || strings.Contains(string(b), `"announcement_pending"`) || strings.Contains(string(b), `"AnnouncementPending"`) || strings.Contains(string(b), `"EscalationPending"`) ||
		strings.Contains(string(b), `"AlertedSeverity"`) || strings.Contains(string(b), `"SeverityPending"`) || strings.Contains(string(b), `"SeverityRaised"`) {
		t.Fatalf("public JSON exposed internal delivery state: %s %v", b, err)
	}
	if announced, err := s.AnnounceIncident(ctx, inc.ID); err != nil || !announced {
		t.Fatalf("announce pending incident: %v %v", announced, err)
	}
	stored, err = s.GetIncident(ctx, inc.ID)
	if err != nil || stored.AnnouncementPending {
		t.Fatalf("acknowledgement did not persist: %+v %v", stored, err)
	}
}

func TestIncidentEscalationSetupIsAtomicAndDoesNotRestartCompletedChain(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	mon := newTestMonitor(t, s, "escalation")
	policy := &EscalationPolicy{Name: "policy", Enabled: true}
	policy = saveEscalationPolicy(t, s, policy)
	inc := &Incident{MonitorID: mon.ID, Status: "open", EscalationPending: true}
	if err := s.CreateIncident(ctx, inc); err != nil {
		t.Fatal(err)
	}
	state := &EscalationState{IncidentID: inc.ID, PolicyID: policy.ID, NextFireAt: time.Now()}
	restore := rejectWrites(t, s, "BEFORE UPDATE OF escalation_pending", "incidents", "")
	if err := s.PrepareIncidentEscalation(ctx, inc.ID, state); err == nil {
		t.Fatal("injected acknowledgement failure was ignored")
	}
	if pending, err := s.ListPendingEscalationStates(ctx, time.Now().Add(time.Hour)); err != nil || len(pending) != 0 {
		t.Fatalf("runner can see unacknowledged escalation state: %+v %v", pending, err)
	}
	stored, err := s.GetIncident(ctx, inc.ID)
	if err != nil || !stored.EscalationPending {
		t.Fatalf("failed setup erased retry state: %+v %v", stored, err)
	}
	restore()
	if err := s.PrepareIncidentEscalation(ctx, inc.ID, state); err != nil {
		t.Fatal(err)
	}
	active, err := escalationState(ctx, s, inc.ID)
	if err != nil {
		t.Fatal(err)
	}
	next := &EscalationState{CurrentStep: 1, NextFireAt: time.Now()}
	if fired, err := s.AdvanceEscalation(ctx, active, next, EscalationStepAlert{Number: 1, Total: 2}); err != nil || !fired {
		t.Fatalf("advance: %v %v", fired, err)
	}
	if err := s.PrepareIncidentEscalation(ctx, inc.ID, state); err != nil {
		t.Fatal(err)
	}
	active, err = escalationState(ctx, s, inc.ID)
	if err != nil || active.CurrentStep != 1 {
		t.Fatalf("retry reset active escalation: %+v %v", active, err)
	}
	// Completion deletes the runner's state; acknowledgement must still prevent
	// a retry from creating it again using an earlier incident snapshot.
	if err := s.DeleteEscalationStateByIncident(ctx, inc.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.PrepareIncidentEscalation(ctx, inc.ID, state); err != nil {
		t.Fatal(err)
	}
	if pending, err := s.ListPendingEscalationStates(ctx, time.Now().Add(time.Hour)); err != nil || len(pending) != 0 {
		t.Fatalf("retry restarted completed escalation: %+v %v", pending, err)
	}
}
