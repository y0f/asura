package storage

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

func newMinSeverityChannel(t *testing.T, s *SQLStore, severity string) *NotificationChannel {
	t.Helper()
	return setChannelMinimum(t, s, newTestChannel(t, s, severity), severity)
}

func setChannelMinimum(t *testing.T, s *SQLStore, channel *NotificationChannel, severity string) *NotificationChannel {
	t.Helper()
	ch, err := s.UpdateNotificationChannelWith(t.Context(), channel.ID, func(ch *NotificationChannel) (*NotificationChannel, error) {
		ch.MinSeverity = severity
		return ch, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

// laneEvents lists what one channel is told.
func laneEvents(t *testing.T, s *SQLStore, ch *NotificationChannel) []string {
	t.Helper()
	events := []string{}
	for _, row := range outboxRows(t, s) {
		if row.Lane == channelLane(ch) {
			events = append(events, row.Type)
		}
	}
	return events
}

func wantLane(t *testing.T, s *SQLStore, ch *NotificationChannel, want ...string) {
	t.Helper()
	if got := laneEvents(t, s, ch); !slices.Equal(got, want) {
		t.Fatalf("%s channel got %v, want %v", ch.Name, got, want)
	}
}

func TestChannelMinimumSeverity(t *testing.T) {
	s := testStore(t)
	mon := newTestMonitor(t, s, "site")
	all, critical := newTestChannel(t, s, "all"), newMinSeverityChannel(t, s, "critical")

	// A warning that never got worse stays out of the critical channel.
	acknowledge(t, s, degrade(t, s, mon))
	mustRecover(t, s, mon)
	wantLane(t, s, all, EventIncidentCreated, EventIncidentAcknowledged, EventIncidentResolved)
	wantLane(t, s, critical)

	// One that did is announced there, and its end too, even when lowered.
	degrade(t, s, mon)
	setSeverity(t, s, mustFail(t, s, mon), "minor")
	mustRecover(t, s, mon)
	wantLane(t, s, critical, EventIncidentCreated, EventIncidentResolved)
}

func TestRaisingASeverityByHandAlertsNewChannels(t *testing.T) {
	s := testStore(t)
	mon := newTestMonitor(t, s, "site")
	critical := newMinSeverityChannel(t, s, "critical")
	inc := degrade(t, s, mon)
	setSeverity(t, s, inc, "major")
	wantLane(t, s, critical)
	setSeverity(t, s, inc, "critical")
	mustFail(t, s, mon)
	wantLane(t, s, critical, EventIncidentCreated)
}

func TestMinimumSeverityLeavesOtherEventsAndEscalationAlone(t *testing.T) {
	s := testStore(t)
	mon := newTestMonitor(t, s, "site")
	critical := newMinSeverityChannel(t, s, "critical")
	if err := s.EnqueueNotification(t.Context(), SLABreachEvent(mon, "2026-12", SLABudgetLow)); err != nil {
		t.Fatal(err)
	}
	escalated := incidentEvent(EventIncidentEscalated, "escalated:1", degrade(t, s, mon))
	escalated.ChannelIDs = []int64{critical.ID}
	if err := s.EnqueueNotification(t.Context(), escalated); err != nil {
		t.Fatal(err)
	}
	wantLane(t, s, critical, EventSLABreach, EventIncidentEscalated)
}

func TestWarningEscalationKeepsItsRecipientsUntilRecovery(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	mon := newTestMonitor(t, s, "site")
	pager := newMinSeverityChannel(t, s, "critical")
	other := newMinSeverityChannel(t, s, "major")
	filtered := newTestChannel(t, s, "steps only", EventIncidentEscalated)
	inc := degrade(t, s, mon)
	policy := saveEscalationPolicy(t, s, &EscalationPolicy{Name: "policy", Enabled: true})
	startEscalation(t, s, inc.ID, policy.ID, time.Now())
	state, err := escalationState(ctx, s, inc.ID)
	if err != nil {
		t.Fatal(err)
	}
	step := EscalationStepAlert{Number: 1, Total: 1, ChannelIDs: []int64{pager.ID, filtered.ID}}
	if fired, err := s.AdvanceEscalation(ctx, state, nil, step); err != nil || !fired {
		t.Fatalf("fire step: %v %v", fired, err)
	}
	for _, delivery := range claim(t, s, 2) {
		finish(t, s, delivery)
	}
	// An outage can outlast both the outbox and notification history.
	later := time.Now().Add(time.Hour)
	if n, err := s.PurgeOutbox(ctx, later); err != nil || n != 2 {
		t.Fatalf("purge outbox: %d %v", n, err)
	}
	if _, err := s.PurgeOldData(ctx, later); err != nil {
		t.Fatal(err)
	}
	acknowledge(t, s, inc)
	mustRecover(t, s, mon)
	// The same monitor's next warning never reached the pager.
	acknowledge(t, s, degrade(t, s, mon))
	mustRecover(t, s, mon)
	wantLane(t, s, pager, EventIncidentAcknowledged, EventIncidentResolved)
	wantLane(t, s, other)
	wantLane(t, s, filtered)
}

func TestRecoveryWhileEscalationIsInFlight(t *testing.T) {
	s := testStore(t)
	mon := newTestMonitor(t, s, "site")
	pager := newMinSeverityChannel(t, s, "critical")
	event := incidentEvent(EventIncidentEscalated, "escalated:1", degrade(t, s, mon))
	event.ChannelIDs = []int64{pager.ID}
	if err := s.EnqueueNotification(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	inFlight := claim(t, s, 1)
	if len(inFlight) != 1 {
		t.Fatal("expected one escalation")
	}
	mustRecover(t, s, mon)
	finish(t, s, inFlight[0])
	wantLane(t, s, pager, EventIncidentEscalated, EventIncidentResolved)
}

func TestRecoveryWhileSupersededEscalationIsInFlight(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	mon := newTestMonitor(t, s, "site")
	pager := newMinSeverityChannel(t, s, "critical")
	unattempted := newMinSeverityChannel(t, s, "major")
	inc := degrade(t, s, mon)
	enqueue := func(key string, ids ...int64) {
		t.Helper()
		event := incidentEvent(EventIncidentEscalated, key, inc)
		event.supersedes = fmt.Sprintf("incident:%d:escalated:1:", inc.ID)
		event.ChannelIDs = ids
		if err := s.EnqueueNotification(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	enqueue("escalated:1:first", pager.ID)
	inFlight := claim(t, s, 1)
	if len(inFlight) != 1 {
		t.Fatal("expected one escalation")
	}
	enqueue("escalated:1:repeat", pager.ID, unattempted.ID)
	mustRecover(t, s, mon)
	finish(t, s, inFlight[0])
	wantLane(t, s, pager, EventIncidentEscalated, EventIncidentEscalated, EventIncidentResolved)
	wantLane(t, s, unattempted, EventIncidentEscalated)
}

func TestUpgradeFromV42KeepsOnlySentEscalationRecipients(t *testing.T) {
	ctx := t.Context()
	var mon *Monitor
	var pager, failed *NotificationChannel
	s := reopenAtVersion(t, 42, func(s *SQLStore) {
		mon = newTestMonitor(t, s, "site")
		pager = newTestChannel(t, s, "pager", EventIncidentResolved)
		failed = newTestChannel(t, s, "failed", EventIncidentResolved)
		event := incidentEvent(EventIncidentEscalated, "escalated:1", degrade(t, s, mon))
		event.ChannelIDs = []int64{pager.ID, failed.ID}
		if err := s.EnqueueNotification(ctx, event); err != nil {
			t.Fatal(err)
		}
		for _, d := range claim(t, s, 2) {
			if d.ChannelID == pager.ID {
				finish(t, s, d)
			} else if err := s.FinishDelivery(ctx, d, DeliveryFailed, "unreachable"); err != nil {
				t.Fatal(err)
			}
		}
		if n, err := s.PurgeOutbox(ctx, time.Now().Add(time.Hour)); err != nil || n != 2 {
			t.Fatalf("purge outbox: %d %v", n, err)
		}
	})
	setChannelMinimum(t, s, pager, "critical")
	setChannelMinimum(t, s, failed, "critical")
	mustRecover(t, s, mon)
	wantLane(t, s, pager, EventIncidentResolved)
	wantLane(t, s, failed)
}

func TestReminderFollowsTheCurrentSeverity(t *testing.T) {
	s := testStore(t)
	mon := newTestMonitor(t, s, "site")
	critical := newMinSeverityChannel(t, s, "critical")
	remind := func(inc *Incident) {
		t.Helper()
		if err := s.EnqueueNotification(t.Context(), ReminderEvent(inc, time.Minute, time.Now())); err != nil {
			t.Fatal(err)
		}
	}
	remind(degrade(t, s, mon))
	wantLane(t, s, critical)
	remind(mustFail(t, s, mon))
	wantLane(t, s, critical, EventIncidentCreated, EventIncidentReminder)
}

func TestAcknowledgedWarningReachesCriticalChannelOnOutage(t *testing.T) {
	s := testStore(t)
	mon := newTestMonitor(t, s, "site")
	critical := newMinSeverityChannel(t, s, "critical")
	unassigned := newTestChannel(t, s, "unassigned")
	resolutions := newTestChannel(t, s, "resolutions", EventIncidentResolved)
	setMonitorChannels(t, s, mon.ID, critical.ID, resolutions.ID)
	inc := degrade(t, s, mon)
	acknowledge(t, s, inc)
	wantOutboxEvents(t, s)
	if got := mustFail(t, s, mon); got.ID != inc.ID || got.Status != "acknowledged" {
		t.Fatalf("the acknowledged incident was replaced: %+v", got)
	}
	mustFail(t, s, mon)
	mustRecover(t, s, mon)
	wantLane(t, s, critical, EventIncidentCreated, EventIncidentResolved)
	wantLane(t, s, resolutions, EventIncidentResolved)
	wantLane(t, s, unassigned)
}
