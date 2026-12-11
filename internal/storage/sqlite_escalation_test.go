package storage

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestEscalationPolicyCRUD(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()

	ep := &EscalationPolicy{
		Name:        "Test Policy",
		Description: "test desc",
		Enabled:     true,
		Repeat:      false,
	}
	ep = saveEscalationPolicy(t, store, ep)
	if ep.ID == 0 {
		t.Fatal("expected non-zero ID")
	}

	got, err := store.GetEscalationPolicy(ctx, ep.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Test Policy" {
		t.Fatalf("expected 'Test Policy', got %q", got.Name)
	}
	if got.Description != "test desc" {
		t.Fatalf("expected 'test desc', got %q", got.Description)
	}
	if !got.Enabled {
		t.Fatal("expected enabled")
	}

	policies, err := store.ListEscalationPolicies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(policies) != 1 {
		t.Fatalf("expected 1 policy, got %d", len(policies))
	}

	ep.Name = "Updated Policy"
	ep.Repeat = true
	saveEscalationPolicy(t, store, ep)
	got, err = store.GetEscalationPolicy(ctx, ep.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Updated Policy" {
		t.Fatalf("expected 'Updated Policy', got %q", got.Name)
	}
	if !got.Repeat {
		t.Fatal("expected repeat=true")
	}

	if err := store.DeleteEscalationPolicy(ctx, ep.ID); err != nil {
		t.Fatal(err)
	}
	policies, err = store.ListEscalationPolicies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(policies) != 0 {
		t.Fatalf("expected 0 policies after delete, got %d", len(policies))
	}
}

func TestEscalationPolicyStepsAreReplacedInOrder(t *testing.T) {
	store, channels := escalationMutationFixture(t)
	first, second := channels[0].ID, channels[1].ID
	policy := saveEscalationPolicy(t, store, &EscalationPolicy{Name: "steps", Enabled: true})
	for _, steps := range [][]*EscalationPolicyStep{
		{
			{NotificationChannelIDs: []int64{first, second}},
			{DelayMinutes: 5, NotificationChannelIDs: []int64{second}},
			{DelayMinutes: 15, NotificationChannelIDs: []int64{first}},
		},
		{{DelayMinutes: 10, NotificationChannelIDs: []int64{second}}},
	} {
		policy.Steps = steps
		saveEscalationPolicy(t, store, policy)
		got, err := store.GetEscalationPolicy(t.Context(), policy.ID)
		if err != nil || len(got.Steps) != len(steps) {
			t.Fatalf("stored %+v, %v", got, err)
		}
		for i, step := range got.Steps {
			if step.StepOrder != i || step.DelayMinutes != steps[i].DelayMinutes || !slices.Equal(step.NotificationChannelIDs, steps[i].NotificationChannelIDs) {
				t.Errorf("step %d: %+v, want %+v", i, step, steps[i])
			}
		}
	}
}

func TestPendingEscalationStates(t *testing.T) {
	store := testStore(t)
	ctx := t.Context()
	policy := saveEscalationPolicy(t, store, &EscalationPolicy{Name: "policy", Enabled: true})
	inc := mustFail(t, store, newTestMonitor(t, store, "monitor"))
	now := time.Now()
	startEscalation(t, store, inc.ID, policy.ID, now)
	due := func(at time.Time, want int) {
		t.Helper()
		states, err := store.ListPendingEscalationStates(ctx, at)
		if err != nil || len(states) != want {
			t.Fatalf("pending: %+v %v, want %d", states, err, want)
		}
		for _, state := range states {
			if state.IncidentID != inc.ID || state.PolicyID != policy.ID || state.CurrentStep != 0 {
				t.Fatalf("pending: %+v", state)
			}
		}
	}
	due(now.Add(-time.Hour), 0)
	due(now.Add(time.Second), 1)
	if err := store.DeleteEscalationStateByIncident(ctx, inc.ID); err != nil {
		t.Fatal(err)
	}
	due(now.Add(time.Hour), 0)
}

func TestMonitorEscalationPolicyAssignment(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()

	ep := &EscalationPolicy{Name: "Assign Test", Enabled: true}
	ep = saveEscalationPolicy(t, store, ep)

	mon := &Monitor{
		Name: "Test Mon", Type: "http", Target: "https://example.com",
		Interval: 60, Timeout: 10, Enabled: true,
		FailureThreshold: 3, SuccessThreshold: 1,
		EscalationPolicyID: &ep.ID,
	}
	if err := store.CreateMonitor(ctx, mon); err != nil {
		t.Fatal(err)
	}

	got, err := store.GetMonitor(ctx, mon.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.EscalationPolicyID == nil {
		t.Fatal("expected escalation policy ID to be set")
	}
	if *got.EscalationPolicyID != ep.ID {
		t.Fatalf("expected escalation policy ID %d, got %d", ep.ID, *got.EscalationPolicyID)
	}

	// Update to remove
	mon.EscalationPolicyID = nil
	if err := store.UpdateMonitor(ctx, mon); err != nil {
		t.Fatal(err)
	}
	got, err = store.GetMonitor(ctx, mon.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.EscalationPolicyID != nil {
		t.Fatal("expected escalation policy ID to be nil after update")
	}
}
