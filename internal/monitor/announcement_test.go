package monitor

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/checker"
	"github.com/y0f/asura/v4/internal/incident"
	"github.com/y0f/asura/v4/internal/storage"
)

func TestMaintenanceAnnouncementSurvivesRestart(t *testing.T) {
	for _, kind := range []string{"http", "manual", "heartbeat"} {
		for _, recoverBeforeAnnouncement := range []bool{false, true} {
			name := kind + "/continued-outage"
			if recoverBeforeAnnouncement {
				name = kind + "/silent-recovery"
			}
			t.Run(name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "restart.db")
				db, err := storage.NewSQLiteStore(path, 1)
				if err != nil {
					t.Fatal(err)
				}
				s := &countingStore{SQLStore: db}
				t.Cleanup(func() { s.SQLStore.Close() })
				setMaintenance(t, s, true)
				ctx := context.Background()
				policyID := createTestPolicy(t, s)
				mon := &storage.Monitor{Type: kind, ResendInterval: 0, EscalationPolicyID: &policyID}
				if kind != "heartbeat" {
					createTestMonitor(t, s, mon)
				} else {
					createTestHeartbeat(t, s, mon, &storage.Heartbeat{Token: "restart-heartbeat", Status: "down"})
					last := time.Now().Add(-time.Hour)
					s.expired = []*storage.Heartbeat{{MonitorID: mon.ID, Status: "down", LastPingAt: &last}}
				}
				logger := discardLogger()
				newPipeline := func() *Pipeline {
					return NewPipeline(s, checker.NewRegistry(), incident.NewManager(s, logger), 1, false, logger)
				}
				apply := func(p *Pipeline, status string) {
					t.Helper()
					switch kind {
					case "manual":
						if err := p.ProcessManualStatus(ctx, mon, status, "manual transition"); err != nil {
							t.Fatal(err)
						}
					case "heartbeat":
						if status == "up" {
							if err := p.ProcessHeartbeatPing(ctx, mon.ID, "restart-heartbeat", "up"); err != nil {
								t.Fatal(err)
							}
						} else {
							NewHeartbeatWatcher(s, p, time.Second, logger).check(ctx)
						}
					default:
						p.handleResult(ctx, WorkerResult{Monitor: mon, Result: &checker.Result{Status: status, Message: "checked transition"}})
					}
				}
				p := newPipeline()
				apply(p, "down")
				inc, err := s.GetOpenIncident(ctx, mon.ID)
				if err != nil || !inc.AnnouncementPending || !inc.EscalationPending || len(drainEvents(p)) != 0 {
					t.Fatalf("maintenance did not persist a silent incident: %+v %v", inc, err)
				}
				if err := s.SQLStore.Close(); err != nil {
					t.Fatal(err)
				}
				db, err = storage.NewSQLiteStore(path, 1)
				if err != nil {
					t.Fatal(err)
				}
				s.SQLStore = db
				setMaintenance(t, s, false)
				p = newPipeline()
				if recoverBeforeAnnouncement {
					apply(p, "up")
					stored, err := s.GetIncident(ctx, inc.ID)
					if err != nil || stored.Status != "resolved" || stored.AnnouncementPending || stored.EscalationPending || len(drainEvents(p)) != 0 {
						t.Fatalf("silent recovery announced or remained pending: %+v %v", stored, err)
					}
					return
				}
				if kind == "manual" {
					// Manual monitors receive no scheduled check or second user write.
					p.reconcilePendingBatch(ctx, 0)
				} else {
					apply(p, "down")
				}
				stored, err := s.GetIncident(ctx, inc.ID)
				if err != nil || stored.AnnouncementPending || stored.EscalationPending || countEvents(drainEvents(p), "incident.created") != 1 {
					t.Fatalf("restart lost deferred announcement: %+v %v", stored, err)
				}
				if _, err := escalationState(ctx, s, inc.ID); err != nil {
					t.Fatalf("deferred announcement did not start escalation: %v", err)
				}
				p = newPipeline()
				apply(p, "down")
				if events := drainEvents(p); len(events) != 0 {
					t.Fatalf("restart repeated an acknowledged announcement: %v", events)
				}
			})
		}
	}
}

func TestPipelineReconcilesManualAnnouncementAtStartup(t *testing.T) {
	s, p := newCountingPipeline(t)
	mon := createTestMonitor(t, s, &storage.Monitor{Type: "manual"})
	ctx := context.Background()
	setMaintenance(t, s, true)
	if err := p.ProcessManualStatus(ctx, mon, "down", "maintenance outage"); err != nil {
		t.Fatal(err)
	}
	setMaintenance(t, s, false)
	logger := discardLogger()
	restarted := NewPipeline(s, checker.NewRegistry(), incident.NewManager(s, logger), 1, false, logger)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	go func() { restarted.Run(runCtx); close(done) }()
	select {
	case event := <-restarted.NotifyChan():
		if event.EventType != "incident.created" {
			t.Errorf("startup event = %s", event.EventType)
		}
	case <-time.After(2 * time.Second):
		t.Error("startup did not announce manual outage without another status write")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pipeline did not join pending-announcement worker")
	}
}

func TestPendingReconciliationSkipsBusyMonitor(t *testing.T) {
	s, p := newCountingPipeline(t)
	ctx := context.Background()
	mon := createTestMonitor(t, s, &storage.Monitor{Type: "manual"})
	setMaintenance(t, s, true)
	if err := p.ProcessManualStatus(ctx, mon, "down", "outage"); err != nil {
		t.Fatal(err)
	}
	setMaintenance(t, s, false)
	unlock := p.lockMonitorStatus(mon.ID)
	done := make(chan struct{})
	go func() { p.reconcilePendingBatch(ctx, 0); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		unlock()
		<-done
		t.Fatal("reconciliation waited on an in-flight monitor transition")
	}
	unlock()
	if events := drainEvents(p); len(events) != 0 {
		t.Fatalf("busy monitor was announced: %v", events)
	}
	p.reconcilePendingBatch(ctx, 0)
	if events := drainEvents(p); countEvents(events, "incident.created") != 1 {
		t.Fatalf("later batch did not retry skipped monitor: %v", events)
	}
}

type announcementFailureStore struct {
	*storage.SQLStore
	failAnnounce, failEscalation bool
}

func (s *announcementFailureStore) AnnounceIncident(ctx context.Context, id int64) (bool, error) {
	if s.failAnnounce {
		return false, errors.New("injected announcement write failure")
	}
	return s.SQLStore.AnnounceIncident(ctx, id)
}

func (s *announcementFailureStore) PrepareIncidentEscalation(ctx context.Context, id int64, state *storage.EscalationState) error {
	if s.failEscalation {
		return errors.New("injected escalation write failure")
	}
	return s.SQLStore.PrepareIncidentEscalation(ctx, id, state)
}

func TestAnnouncementFailuresLeaveRetryableState(t *testing.T) {
	for _, failure := range []string{"announce", "escalation"} {
		t.Run(failure, func(t *testing.T) {
			s := &announcementFailureStore{SQLStore: testStore(t), failAnnounce: failure == "announce", failEscalation: failure == "escalation"}
			ctx := context.Background()
			policyID := createTestPolicy(t, s)
			mon := createTestMonitor(t, s, &storage.Monitor{EscalationPolicyID: &policyID})
			logger := discardLogger()
			p := NewPipeline(s, checker.NewRegistry(), incident.NewManager(s, logger), 1, false, logger)
			setMaintenance(t, s, true)
			p.processFailure(ctx, mon, "down", "failure")
			setMaintenance(t, s, false)
			p.processFailure(ctx, mon, "down", "failure")
			stored, err := s.GetOpenIncident(ctx, mon.ID)
			if err != nil || stored.AnnouncementPending != s.failAnnounce || !stored.EscalationPending {
				t.Fatalf("failed announcement lost its retry marker: %+v %v", stored, err)
			}
			wantEvents := 1
			if failure == "escalation" {
				wantEvents = 0 // Retrying escalation must not resend the initial alert.
			}
			drainEvents(p)
			s.failAnnounce, s.failEscalation = false, false
			p.processFailure(ctx, mon, "down", "still down")
			stored, err = s.GetIncident(ctx, stored.ID)
			if err != nil || stored.AnnouncementPending || stored.EscalationPending || countEvents(drainEvents(p), "incident.created") != wantEvents {
				t.Fatalf("retry did not finish announcement: %+v %v", stored, err)
			}
			if _, err := escalationState(ctx, s, stored.ID); err != nil {
				t.Fatalf("retry failed to preserve/start escalation: %v", err)
			}
		})
	}
}

func TestEscalationFailureDoesNotSuppressRecovery(t *testing.T) {
	s := &announcementFailureStore{SQLStore: testStore(t), failEscalation: true}
	ctx := context.Background()
	policyID := createTestPolicy(t, s)
	mon := createTestMonitor(t, s, &storage.Monitor{EscalationPolicyID: &policyID})
	logger := discardLogger()
	p := NewPipeline(s, checker.NewRegistry(), incident.NewManager(s, logger), 1, false, logger)
	p.handleResult(ctx, WorkerResult{Monitor: mon, Result: &checker.Result{Status: "down"}})
	if events := drainEvents(p); countEvents(events, "incident.created") != 1 {
		t.Fatalf("expected initial announcement: %v", events)
	}
	p.handleResult(ctx, WorkerResult{Monitor: mon, Result: &checker.Result{Status: "up"}})
	if events := drainEvents(p); countEvents(events, "incident.resolved") != 1 {
		t.Fatalf("failed escalation suppressed recovery for announced incident: %v", events)
	}
}

func TestRemindersStopAtAcknowledgement(t *testing.T) {
	s, p := newCountingPipeline(t)
	ctx := context.Background()
	mon := createTestMonitor(t, s, &storage.Monitor{ResendInterval: 1})
	fail := func() []string {
		t.Helper()
		// The last alert was sent long ago.
		p.lastNotified.Store(mon.ID, time.Now().Add(-time.Hour))
		p.processFailure(ctx, mon, "down", "failure")
		return drainEvents(p)
	}
	fail()
	if events := fail(); countEvents(events, "incident.reminder") != 1 {
		t.Fatalf("open incident: %v", events)
	}
	inc, err := s.GetOpenIncident(ctx, mon.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.TransitionIncident(ctx, inc.ID, storage.IncidentTransition{Action: "acknowledge", Actor: "op"}); err != nil {
		t.Fatal(err)
	}
	if events := fail(); len(events) != 0 {
		t.Fatalf("acknowledged incident still reminds: %v", events)
	}
}

// Dashboards that stop reading must not hold up checks or the alerts they cause.
func TestFullLiveUpdateChannelDoesNotBlockAlerts(t *testing.T) {
	s, p := newCountingPipeline(t)
	ctx := context.Background()
	mon := createTestMonitor(t, s, &storage.Monitor{})
	if err := s.CreateNotificationChannel(ctx, &storage.NotificationChannel{Name: "hook", Type: "webhook", Enabled: true, Settings: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	for len(p.notifyChan) < cap(p.notifyChan) {
		p.notifyChan <- NotificationEvent{}
	}
	started := time.Now()
	p.handleResult(ctx, WorkerResult{Monitor: mon, Result: &checker.Result{Status: "down"}})
	if took := time.Since(started); took > 2*time.Second {
		t.Fatalf("result processing waited %v", took)
	}
	queued, err := s.ClaimDeliveries(ctx, storage.OutboxChannels, 10, time.Minute)
	if err != nil || len(queued) != 1 || queued[0].EventType != storage.EventIncidentCreated {
		t.Fatalf("queued alerts: %+v %v", queued, err)
	}
}

func TestSeverityIncreaseReplacesDueReminder(t *testing.T) {
	s, p := newCountingPipeline(t)
	mon := createTestMonitor(t, s, &storage.Monitor{ResendInterval: 60})
	p.processFailure(t.Context(), mon, "degraded", "slow")
	drainEvents(p)
	p.lastNotified.Store(mon.ID, time.Now().Add(-time.Hour))
	p.processFailure(t.Context(), mon, "down", "offline")
	p.processFailure(t.Context(), mon, "down", "still offline")
	if events := drainEvents(p); len(events) != 1 || events[0] != storage.EventIncidentCreated {
		t.Fatalf("severity increase and another failure: %v", events)
	}
}

func TestManualSeverityIncreaseSurvivesMaintenance(t *testing.T) {
	s, p := newCountingPipeline(t)
	mon := createTestMonitor(t, s, &storage.Monitor{Type: "manual"})
	ctx := t.Context()
	if err := p.ProcessManualStatus(ctx, mon, "degraded", "slow"); err != nil {
		t.Fatal(err)
	}
	drainEvents(p)
	setMaintenance(t, s, true)
	if err := p.ProcessManualStatus(ctx, mon, "down", "offline"); err != nil {
		t.Fatal(err)
	}
	p.reconcilePendingBatch(ctx, 0)
	if events := drainEvents(p); len(events) != 0 {
		t.Fatalf("during maintenance: %v", events)
	}
	setMaintenance(t, s, false)
	p.reconcilePendingBatch(ctx, 0)
	p.reconcilePendingBatch(ctx, 0)
	if events := drainEvents(p); len(events) != 1 || events[0] != storage.EventIncidentCreated {
		t.Fatalf("after maintenance without another check: %v", events)
	}
}
