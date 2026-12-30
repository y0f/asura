package escalation

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

func testStore(t *testing.T) storage.Store {
	t.Helper()
	tmpFile, err := os.CreateTemp("", "asura-esc-test-*.db")
	if err != nil {
		t.Fatal(err)
	}
	tmpFile.Close()
	t.Cleanup(func() { os.Remove(tmpFile.Name()) })

	store, err := storage.NewSQLiteStore(tmpFile.Name(), 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
}

func TestStartEscalation(t *testing.T) {
	for _, tt := range []struct {
		name            string
		policy, enabled bool
		steps           int
		started         bool
	}{
		{"policy", true, true, 2, true},
		{"no policy", false, false, 0, false},
		{"disabled policy", true, false, 1, false},
		{"policy without steps", true, true, 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := testStore(t)
			ctx := t.Context()
			mon := testMonitor()
			if tt.policy {
				ch := testChannel(t, store)
				policy := &storage.EscalationPolicy{Name: "policy", Enabled: tt.enabled}
				for range tt.steps {
					policy.Steps = append(policy.Steps, &storage.EscalationPolicyStep{DelayMinutes: 5, NotificationChannelIDs: []int64{ch.ID}})
				}
				mon.EscalationPolicyID = &savePolicy(t, store, policy).ID
			}
			inc := testIncident(t, store, mon)
			before := time.Now()
			if err := StartEscalation(ctx, store, mon, inc.ID); err != nil {
				t.Fatal(err)
			}
			state, err := escalationState(ctx, store, inc.ID)
			if tt.started {
				if err != nil || state.PolicyID != *mon.EscalationPolicyID || state.CurrentStep != 0 || state.NextFireAt.Before(before.Add(4*time.Minute)) {
					t.Fatalf("state: %+v %v", state, err)
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("started: %+v %v", state, err)
			}
			stored, err := store.GetIncident(ctx, inc.ID)
			if err != nil || stored.EscalationPending {
				t.Fatalf("setup remained pending: %+v %v", stored, err)
			}
		})
	}
}

func TestTickProcessesState(t *testing.T) {
	store := testStore(t)
	mon, inc := escalationFixture(t, store, 0, false)
	ch := testChannel(t, store)
	editPolicy(t, store, *mon.EscalationPolicyID, func(policy *storage.EscalationPolicy) {
		policy.Steps = []*storage.EscalationPolicyStep{
			{NotificationChannelIDs: []int64{ch.ID}},
			{DelayMinutes: 5, NotificationChannelIDs: []int64{ch.ID}},
		}
	})
	NewRunner(store, testLogger()).Tick(t.Context())
	state, err := escalationState(t.Context(), store, inc.ID)
	if err != nil || state.CurrentStep != 1 {
		t.Fatalf("state: %+v %v", state, err)
	}
}

func TestTickDeletesStateOnResolvedIncident(t *testing.T) {
	store := testStore(t)
	_, inc := escalationFixture(t, store, 0, false)
	stale, err := escalationState(t.Context(), store, inc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.TransitionIncident(t.Context(), inc.ID, storage.IncidentTransition{Action: "resolve", Actor: "test"}); err != nil {
		t.Fatal(err)
	}
	NewRunner(&staleStateStore{Store: store, state: stale}, testLogger()).Tick(t.Context())
	if state, err := escalationState(t.Context(), store, inc.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("state: %+v %v", state, err)
	}
	if got := alerts(t, store); got != 0 {
		t.Fatalf("resolved incident escalated %d times", got)
	}
}

// staleStateStore returns a state read before its incident was resolved.
type staleStateStore struct {
	storage.Store
	state *storage.EscalationState
}

func (s *staleStateStore) ListPendingEscalationStates(context.Context, time.Time) ([]*storage.EscalationState, error) {
	return []*storage.EscalationState{s.state}, nil
}

func TestTickDeletesStateOnDisabledPolicy(t *testing.T) {
	store := testStore(t)
	mon, inc := escalationFixture(t, store, 0, false)
	editPolicy(t, store, *mon.EscalationPolicyID, func(policy *storage.EscalationPolicy) { policy.Enabled = false })
	NewRunner(store, testLogger()).Tick(t.Context())
	if state, err := escalationState(t.Context(), store, inc.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("state: %+v %v", state, err)
	}
}

func TestTickChecksSeverityAtEachStep(t *testing.T) {
	for _, severity := range []string{"warning", "minor", "major", "critical"} {
		t.Run(severity, func(t *testing.T) {
			ctx := t.Context()
			store := testStore(t)
			ch := testChannel(t, store)
			policy := savePolicy(t, store, &storage.EscalationPolicy{Name: "Ops", Enabled: true, Steps: []*storage.EscalationPolicyStep{
				{MinSeverity: "major", NotificationChannelIDs: []int64{ch.ID}},
				{NotificationChannelIDs: []int64{ch.ID}},
			}})
			mon := testMonitor()
			mon.EscalationPolicyID = &policy.ID
			if err := store.CreateMonitorWithRelations(ctx, mon, storage.MonitorCreateOptions{}); err != nil {
				t.Fatal(err)
			}
			inc, _, err := store.RecordIncidentFailure(ctx, mon.ID, severity, "slow")
			if err != nil {
				t.Fatal(err)
			}
			if err := StartEscalation(ctx, store, mon, inc.ID); err != nil {
				t.Fatal(err)
			}
			runner := NewRunner(store, testLogger())
			runner.Tick(ctx)
			want := 0
			if severity == "major" || severity == "critical" {
				want = 1
			}
			if got := alerts(t, store); got != want {
				t.Fatalf("first step sent %d alerts, want %d", got, want)
			}
			runner.Tick(ctx)
			if got := alerts(t, store); got != 1 {
				t.Fatalf("second step sent %d alerts, want 1", got)
			}
			if _, err := escalationState(ctx, store, inc.ID); !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("completed policy still scheduled: %v", err)
			}
		})
	}
}

func TestSkippedStepRepeatsAtTheUsualTime(t *testing.T) {
	ctx := t.Context()
	store := testStore(t)
	mon, inc := escalationFixture(t, store, 0, true)
	editPolicy(t, store, *mon.EscalationPolicyID, func(policy *storage.EscalationPolicy) {
		policy.Steps[0].MinSeverity = "critical"
	})
	if _, err := store.TransitionIncident(ctx, inc.ID, storage.IncidentTransition{Action: "severity", Severity: "warning"}); err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	NewRunner(store, testLogger()).Tick(ctx)
	if got := alerts(t, store); got != 0 {
		t.Fatalf("lowered incident escalated %d times", got)
	}
	state, err := escalationState(ctx, store, inc.ID)
	if err != nil || state.CurrentStep != 0 || state.NextFireAt.Before(before.Add(minRepeatInterval-time.Second)) {
		t.Fatalf("skipped step did not schedule the next cycle: %+v %v", state, err)
	}
}
