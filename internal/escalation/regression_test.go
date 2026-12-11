package escalation

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

func testChannel(t *testing.T, store storage.Store) *storage.NotificationChannel {
	t.Helper()
	ch := &storage.NotificationChannel{
		Name: "hook", Type: "webhook", Enabled: true,
		Settings: []byte(`{"url":"https://hooks.example"}`),
		Events:   []string{storage.EventIncidentEscalated},
	}
	if err := store.CreateNotificationChannel(t.Context(), ch); err != nil {
		t.Fatal(err)
	}
	return ch
}

func savePolicy(t *testing.T, store storage.Store, policy *storage.EscalationPolicy) *storage.EscalationPolicy {
	t.Helper()
	saved, err := store.SaveEscalationPolicy(t.Context(), policy.ID, func(*storage.EscalationPolicy) (*storage.EscalationPolicy, error) { return policy, nil })
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func editPolicy(t *testing.T, store storage.Store, id int64, edit func(*storage.EscalationPolicy)) {
	t.Helper()
	policy, err := store.GetEscalationPolicy(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	edit(policy)
	savePolicy(t, store, policy)
}

func testMonitor() *storage.Monitor {
	return &storage.Monitor{
		Name: "m", Type: "http", Target: "https://example.com",
		Interval: 60, Timeout: 10, Enabled: true,
		FailureThreshold: 1, SuccessThreshold: 1,
	}
}

func testIncident(t *testing.T, store storage.Store, mon *storage.Monitor) *storage.Incident {
	t.Helper()
	if err := store.CreateMonitorWithRelations(t.Context(), mon, storage.MonitorCreateOptions{}); err != nil {
		t.Fatal(err)
	}
	inc, created, err := store.RecordIncidentFailure(t.Context(), mon.ID, "critical", "down")
	if err != nil || !created {
		t.Fatalf("incident: %v %v", created, err)
	}
	return inc
}

func escalationState(ctx context.Context, store storage.Store, incidentID int64) (*storage.EscalationState, error) {
	states, err := store.ListPendingEscalationStates(ctx, time.Now().AddDate(1, 0, 0))
	for _, state := range states {
		if state.IncidentID == incidentID {
			return state, nil
		}
	}
	if err == nil {
		err = sql.ErrNoRows
	}
	return nil, err
}

// escalationFixture starts an escalation whose only step is due.
func escalationFixture(t *testing.T, store storage.Store, delay int, repeat bool) (*storage.Monitor, *storage.Incident) {
	t.Helper()
	policy := savePolicy(t, store, &storage.EscalationPolicy{Name: "p", Enabled: true, Repeat: repeat, Steps: []*storage.EscalationPolicyStep{
		{DelayMinutes: delay, NotificationChannelIDs: []int64{testChannel(t, store).ID}},
	}})
	mon := testMonitor()
	mon.EscalationPolicyID = &policy.ID
	inc := testIncident(t, store, mon)
	state := &storage.EscalationState{PolicyID: policy.ID, NextFireAt: time.Now().Add(-time.Minute)}
	if err := store.PrepareIncidentEscalation(t.Context(), inc.ID, state); err != nil {
		t.Fatal(err)
	}
	return mon, inc
}

// alerts settles and counts the queued deliveries.
func alerts(t *testing.T, store storage.Store) int {
	t.Helper()
	for count := 0; ; count++ {
		claimed, err := store.ClaimDeliveries(context.Background(), storage.OutboxChannels, 1, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if len(claimed) == 0 {
			return count
		}
		if err := store.FinishDelivery(context.Background(), claimed[0], storage.DeliverySent, ""); err != nil {
			t.Fatal(err)
		}
	}
}

// Escalation must not page while the monitor is in a maintenance window.
func TestEscalationHeldDuringMaintenance(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	logger := testLogger()
	mon, _ := escalationFixture(t, store, 0, false)

	now := time.Now()
	mw := &storage.MaintenanceWindow{
		Name: "mw", MonitorIDs: []int64{mon.ID},
		StartTime: now.Add(-time.Hour), EndTime: now.Add(time.Hour),
	}
	if err := store.CreateMaintenanceWindow(ctx, mw); err != nil {
		t.Fatal(err)
	}
	if in, _ := store.IsMonitorInMaintenance(ctx, mon.ID, time.Now()); !in {
		t.Fatal("setup: monitor should be in maintenance")
	}

	r := NewRunner(store, logger)
	r.Tick(ctx)
	if got := alerts(t, store); got != 0 {
		t.Errorf("escalation step dispatched %d notification(s) during maintenance", got)
	}
}

// A repeating single-step policy with delay 0 re-pages on every tick with no pause.
func TestEscalationRepeatPausesBetweenCycles(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	logger := testLogger()
	_, inc := escalationFixture(t, store, 0, true)

	r := NewRunner(store, logger)
	for i := 0; i < 5; i++ {
		r.Tick(ctx) // each real tick is 30s apart; NextFireAt = now+0 is always due
	}
	st, err := escalationState(ctx, store, inc.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := alerts(t, store)
	if got != 1 {
		t.Errorf("repeat policy with step-0 delay 0 paged %d times in 5 consecutive ticks (next_fire_at=%s, i.e. no pause)",
			got, time.Until(st.NextFireAt).Round(time.Second))
	}
}

// One unusable channel must not make a step page the others over and over.
func TestEscalationStepWithUnusableChannelPagesOnce(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	mon, inc := escalationFixture(t, store, 0, false)
	channels, err := store.ListNotificationChannels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	unusable := &storage.NotificationChannel{Name: "disabled", Type: "webhook", Settings: channels[0].Settings}
	if err := store.CreateNotificationChannel(ctx, unusable); err != nil {
		t.Fatal(err)
	}
	editPolicy(t, store, *mon.EscalationPolicyID, func(policy *storage.EscalationPolicy) {
		policy.Steps = []*storage.EscalationPolicyStep{
			{NotificationChannelIDs: []int64{unusable.ID, channels[0].ID}},
			{DelayMinutes: 60, NotificationChannelIDs: []int64{channels[0].ID}},
		}
	})
	r := NewRunner(store, testLogger())
	for range 3 {
		r.Tick(ctx)
	}
	if got := alerts(t, store); got != 1 {
		t.Fatalf("step paged its working channel %d times", got)
	}
	if state, err := escalationState(ctx, store, inc.ID); err != nil || state.CurrentStep != 1 {
		t.Fatalf("state: %+v %v", state, err)
	}
}
