package storage

import (
	"fmt"
	"testing"
	"time"
)

func degrade(t *testing.T, s *SQLStore, mon *Monitor) *Incident {
	t.Helper()
	inc, _, err := s.RecordIncidentFailure(t.Context(), mon.ID, SeverityForStatus("degraded"), "slow")
	if err != nil {
		t.Fatal(err)
	}
	return inc
}

func setSeverity(t *testing.T, s *SQLStore, inc *Incident, severity string) {
	t.Helper()
	if _, err := s.TransitionIncident(t.Context(), inc.ID, IncidentTransition{Action: "severity", Actor: "bob", Severity: severity}); err != nil {
		t.Fatal(err)
	}
}

func acknowledge(t *testing.T, s *SQLStore, inc *Incident) {
	t.Helper()
	if _, err := s.TransitionIncident(t.Context(), inc.ID, IncidentTransition{Action: "acknowledge", Actor: "bob"}); err != nil {
		t.Fatal(err)
	}
}

func TestIncidentSeverityIncreaseAlertsOnce(t *testing.T) {
	for _, acknowledged := range []bool{false, true} {
		s := testStore(t)
		mon := newTestMonitor(t, s, "site")
		newTestChannel(t, s, "chosen", EventIncidentCreated)
		inc := degrade(t, s, mon)
		if acknowledged {
			acknowledge(t, s, inc)
		}
		mustFail(t, s, mon)
		mustFail(t, s, mon) // Still down: nothing new.
		wantOutboxEvents(t, s, EventIncidentCreated, EventIncidentCreated)

		first := claim(t, s, 1)
		if len(first) != 1 || first[0].Payload.Incident.Severity != "warning" {
			t.Fatalf("opening alert: %+v", first)
		}
		finish(t, s, first[0])
		second := claim(t, s, 1)
		if len(second) != 1 {
			t.Fatalf("severity alerts = %d, want 1", len(second))
		}
		event := second[0].Payload
		if event.Incident.ID != inc.ID || event.Incident.Severity != "critical" ||
			event.Message != fmt.Sprintf("[ALERT] Incident #%d for site is now critical", inc.ID) {
			t.Fatalf("payload = %+v", event)
		}
	}
}

// Escalation steps look at the severity, so the next failing check must not
// undo that someone lowered it.
func TestLoweredSeverityStaysLowered(t *testing.T) {
	s := testStore(t)
	mon := newTestMonitor(t, s, "site")
	newTestChannel(t, s, "all", EventIncidentCreated, EventIncidentResolved)
	inc := mustFail(t, s, mon)
	setSeverity(t, s, inc, "minor")
	if inc = mustFail(t, s, mon); inc.Severity != "minor" {
		t.Errorf("the next failure raised the severity to %s", inc.Severity)
	}
	wantOutboxEvents(t, s, EventIncidentCreated)
}

func TestMaintenanceDefersSeverityIncrease(t *testing.T) {
	s := testStore(t)
	mon := newTestMonitor(t, s, "site")
	newTestChannel(t, s, "all", EventIncidentCreated, EventIncidentResolved)
	degrade(t, s, mon)
	window := startMaintenance(t, s)
	mustFail(t, s, mon)
	wantOutboxEvents(t, s, EventIncidentCreated)
	if _, err := s.FlipMaintenanceWindow(t.Context(), window.ID, []MonitorAccess{{All: true}}); err != nil {
		t.Fatal(err)
	}
	mustFail(t, s, mon)
	wantOutboxEvents(t, s, EventIncidentCreated, EventIncidentCreated)
}

// Acknowledging a warning during maintenance does not cover a later outage.
func TestIncidentAcknowledgedDuringMaintenanceAlertsWhenWorse(t *testing.T) {
	s := testStore(t)
	mon := newTestMonitor(t, s, "site")
	newTestChannel(t, s, "all", EventIncidentCreated, EventIncidentResolved)
	window := startMaintenance(t, s)
	acknowledge(t, s, degrade(t, s, mon))
	if _, err := s.FlipMaintenanceWindow(t.Context(), window.ID, []MonitorAccess{{All: true}}); err != nil {
		t.Fatal(err)
	}
	degrade(t, s, mon)
	wantOutboxEvents(t, s)
	mustFail(t, s, mon)
	mustRecover(t, s, mon)
	wantOutboxEvents(t, s, EventIncidentCreated, EventIncidentResolved)
}

func TestSeverityIncreaseSkipsSubscribers(t *testing.T) {
	s := testStore(t)
	s.notifySubscribers = true
	mon := newTestMonitor(t, s, "site")
	newSubscribers(t, s, newStatusPage(t, s, "public", true, mon.ID))
	degrade(t, s, mon)
	mustFail(t, s, mon)
	wantOutboxEvents(t, s, EventIncidentCreated, EventIncidentCreated) // One for each subscriber.
}

// Upgrading must not announce the open incidents again.
func TestUpgradeFromV42KeepsSeverities(t *testing.T) {
	var mon *Monitor
	s := reopenAtVersion(t, 42, func(s *SQLStore) {
		mon = newTestMonitor(t, s, "site")
		newTestChannel(t, s, "all", EventIncidentCreated, EventIncidentResolved)
		if err := s.CreateIncident(t.Context(), &Incident{MonitorID: mon.ID, Status: "open", Severity: "critical"}); err != nil {
			t.Fatal(err)
		}
	})
	channels, err := s.ListNotificationChannels(t.Context())
	if err != nil || len(channels) != 1 || channels[0].MinSeverity != "warning" {
		t.Fatalf("migrated channels = %+v, %v", channels, err)
	}
	mustFail(t, s, mon)
	mustRecover(t, s, mon)
	wantOutboxEvents(t, s, EventIncidentResolved)
}

func TestUpgradeFromV42KeepsOpeningSeverityAfterDowngrade(t *testing.T) {
	for _, purge := range []bool{false, true} {
		t.Run(fmt.Sprintf("purged=%t", purge), func(t *testing.T) {
			var mon *Monitor
			s := reopenAtVersion(t, 42, func(s *SQLStore) {
				mon = newTestMonitor(t, s, "site")
				newTestChannel(t, s, "all")
				inc := mustFail(t, s, mon)
				setSeverity(t, s, inc, "minor")
				if purge {
					finish(t, s, claim(t, s, 1)[0])
					if _, err := s.writeDB.Exec("UPDATE notification_history SET sent_at=?", formatTime(time.Now().Add(-time.Hour))); err != nil {
						t.Fatal(err)
					}
					if _, err := s.PurgeOutbox(t.Context(), time.Now().Add(time.Hour)); err != nil {
						t.Fatal(err)
					}
				}
			})
			pager := newMinSeverityChannel(t, s, "critical")
			if purge {
				mustFail(t, s, mon) // The original critical alert must not repeat.
			}
			mustRecover(t, s, mon)
			wantLane(t, s, pager, EventIncidentResolved)
		})
	}
}

func TestUpgradeFromV42IgnoresSeverityBeforeOpeningAlert(t *testing.T) {
	var mon *Monitor
	var ch *NotificationChannel
	s := reopenAtVersion(t, 42, func(s *SQLStore) {
		mon = newTestMonitor(t, s, "site")
		ch = newTestChannel(t, s, "pager", EventIncidentCreated)
		window := startMaintenance(t, s)
		inc := mustFail(t, s, mon)
		setSeverity(t, s, inc, "warning")
		if _, err := s.FlipMaintenanceWindow(t.Context(), window.ID, []MonitorAccess{{All: true}}); err != nil {
			t.Fatal(err)
		}
		if sent, err := s.AnnounceIncident(t.Context(), inc.ID); err != nil || !sent {
			t.Fatalf("opening alert: %v %v", sent, err)
		}
		got := claim(t, s, 1)
		if len(got) != 1 || got[0].Payload.Incident.Severity != "warning" {
			t.Fatalf("expected warning opening alert, got %+v", got)
		}
		finish(t, s, got[0])
		if _, err := s.PurgeOutbox(t.Context(), time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	})
	mustFail(t, s, mon)
	wantLane(t, s, ch, EventIncidentCreated)
}

func TestSeverityAlertRollsBackWithTransition(t *testing.T) {
	s := testStore(t)
	mon := newTestMonitor(t, s, "site")
	newTestChannel(t, s, "all")
	inc := degrade(t, s, mon)
	restore := rejectWrites(t, s, "BEFORE INSERT", "notification_outbox", "")
	if _, err := s.TransitionIncident(t.Context(), inc.ID, IncidentTransition{Action: "severity", Severity: "major"}); err == nil {
		t.Fatal("outbox failure was ignored")
	}
	restore()
	got, err := s.GetIncident(t.Context(), inc.ID)
	if err != nil || got.Severity != "warning" {
		t.Fatalf("severity changed without an alert: %+v %v", got, err)
	}
	setSeverity(t, s, inc, "major")
	setSeverity(t, s, inc, "minor")
	setSeverity(t, s, inc, "major")
	wantOutboxEvents(t, s, EventIncidentCreated, EventIncidentCreated)
}

func TestLowerSeverityCancelsDeferredAlert(t *testing.T) {
	s := testStore(t)
	mon := newTestMonitor(t, s, "site")
	newTestChannel(t, s, "all", EventIncidentCreated)
	inc := degrade(t, s, mon)
	window := startMaintenance(t, s)
	setSeverity(t, s, inc, "critical")
	setSeverity(t, s, inc, "warning")
	if _, err := s.FlipMaintenanceWindow(t.Context(), window.ID, []MonitorAccess{{All: true}}); err != nil {
		t.Fatal(err)
	}
	if sent, err := s.AnnounceIncident(t.Context(), inc.ID); err != nil || sent {
		t.Fatalf("announced a withdrawn change: %v %v", sent, err)
	}
	wantOutboxEvents(t, s, EventIncidentCreated)
}
