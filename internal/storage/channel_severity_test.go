package storage

import (
	"slices"
	"testing"
	"time"
)

func newMinSeverityChannel(t *testing.T, s *SQLStore, severity string) *NotificationChannel {
	t.Helper()
	ch, err := s.UpdateNotificationChannelWith(t.Context(), newTestChannel(t, s, severity).ID, func(ch *NotificationChannel) (*NotificationChannel, error) {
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
