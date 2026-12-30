package monitor

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/y0f/asura/v4/internal/anomaly"
	"github.com/y0f/asura/v4/internal/assertion"
	"github.com/y0f/asura/v4/internal/checker"
	"github.com/y0f/asura/v4/internal/diff"
	"github.com/y0f/asura/v4/internal/escalation"
	"github.com/y0f/asura/v4/internal/incident"
	"github.com/y0f/asura/v4/internal/storage"
)

// Pipeline orchestrates the full monitoring flow:
// Scheduler -> Workers -> Result Processor -> Incident Manager -> Notifications
type Pipeline struct {
	store             storage.Store
	registry          *checker.Registry
	incMgr            *incident.Manager
	logger            *slog.Logger
	scheduler         *Scheduler
	jobs              chan Job
	results           chan WorkerResult
	notifyChan        chan NotificationEvent
	workers           int
	adaptiveIntervals bool
	lastNotified      sync.Map     // map[int64]time.Time — tracks last resend per monitor
	slaStates         sync.Map     // map[int64]slaAlertState — guarded by each monitor's status lock
	statusLocks       monitorLocks // serializes status read-modify-write per monitor
	sources           sync.Map     // map[int64]monitorSources — per-location result streaks (guarded by statusLocks)
	sourceCheckedAt   sync.Map     // map[int64]map[string]time.Time — newest applied checked_at per location (guarded by statusLocks)
	sourceRevision    sync.Map     // map[int64]int64 — configuration shared by source caches (guarded by statusLocks)
	sourceInherited   sync.Map     // map[int64]time.Time — when sourceRevision began, if during an outage (guarded by statusLocks)
	incidentOpen      sync.Map     // map[int64]bool — false once a recovery pass found no open incident; absent = unknown
	storedBodies      sync.Map     // map[int64]storedBody — newest body kept for change tracking (guarded by statusLocks)
}

type storedBody struct {
	hash string
	at   time.Time
}

// bodyRefresh is how long later checks rely on a stored body. It is shorter than
// the shortest retention, one day, which would otherwise delete the only copy.
const bodyRefresh = 12 * time.Hour

// emptyBodyHash belongs to a response without a body, which is never stored.
var emptyBodyHash = fmt.Sprintf("%x", sha256.Sum256(nil))

// lockMonitorStatus serializes the monitor_status read-modify-write for a
// single monitor so concurrent writers (the local worker and remote agent
// result handlers) cannot lose counter increments. It returns the unlock func.
func (p *Pipeline) lockMonitorStatus(monitorID int64) func() {
	return p.statusLocks.lock(monitorID)
}

// NotificationEvent tells open dashboards that something noteworthy happened.
// Alerts do not depend on it: they go through the notification outbox.
type NotificationEvent struct {
	EventType string
	MonitorID int64
	Incident  *storage.Incident
	Monitor   *storage.Monitor
	Change    *storage.ContentChange
}

func NewPipeline(store storage.Store, registry *checker.Registry, incMgr *incident.Manager, workers int, adaptiveIntervals bool, logger *slog.Logger) *Pipeline {
	jobs := make(chan Job, workers*2)
	results := make(chan WorkerResult, workers*2)
	notifyChan := make(chan NotificationEvent, 100)

	p := &Pipeline{
		store:             store,
		registry:          registry,
		incMgr:            incMgr,
		logger:            logger,
		scheduler:         NewScheduler(store, jobs, logger),
		jobs:              jobs,
		results:           results,
		notifyChan:        notifyChan,
		workers:           workers,
		adaptiveIntervals: adaptiveIntervals,
	}
	p.scheduler.afterLoad = p.pruneDeletedMonitorCaches
	return p
}

// NotifyChan returns the channel for live dashboard updates.
func (p *Pipeline) NotifyChan() <-chan NotificationEvent {
	return p.notifyChan
}

// ReloadMonitors also forgets which bodies are stored: a deletion that failed
// may have left a monitor without its history.
func (p *Pipeline) ReloadMonitors() {
	p.storedBodies.Clear()
	p.scheduler.TriggerReload()
}

// DroppedJobs returns how many scheduled runs never happened.
func (p *Pipeline) DroppedJobs() int64 {
	return p.scheduler.droppedJobs.Load()
}

func (p *Pipeline) Run(ctx context.Context) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var running sync.WaitGroup
	running.Go(func() { p.scheduler.Run(runCtx) })
	running.Go(func() { p.reconcilePendingAnnouncements(runCtx) })
	running.Go(func() { p.reconcileSLABudgets(runCtx) })

	pool := NewPool(p.workers, p.registry, p.jobs, p.results, p.logger)
	running.Go(func() { pool.Run(runCtx) })

	p.processResults(runCtx)
	cancel()
	running.Wait()
}

func (p *Pipeline) processResults(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case wr := <-p.results:
			p.handleResult(ctx, wr)
		}
	}
}

func (p *Pipeline) handleResult(ctx context.Context, wr WorkerResult) {
	mon := wr.Monitor
	defer p.scheduler.complete(mon.ID)

	if wr.Err != nil {
		p.logger.Error("check error", "monitor_id", mon.ID, "error", wr.Err)
		wr.Result = &checker.Result{
			Status:  "down",
			Message: wr.Err.Error(),
		}
	}

	result := wr.Result
	finalStatus := result.Status

	now := time.Now()
	unlock := p.lockMonitorStatus(mon.ID)
	defer unlock()

	status, err := p.loadMonitorStatus(ctx, mon)
	if err != nil {
		p.logger.Error("read monitor status", "monitor_id", mon.ID, "error", err)
		return
	}

	// The anomaly downgrade must happen before the check result is stored so
	// history, uptime and incident counting all see the same status.
	if finalStatus == "up" {
		if msg, ok := anomalyMessage(mon, status, result.ResponseTime); ok {
			finalStatus = "degraded"
			result.Message = msg
		}
	}

	cr := buildCheckResult(mon, result, finalStatus)
	if stored, ok := p.storedBodies.Load(mon.ID); ok && stored.(storedBody).hash == result.BodyHash &&
		now.Sub(stored.(storedBody).at) < bodyRefresh {
		cr.Body = ""
	}

	// Checks that failed without a body may lie between the two versions. The
	// (up to 1MB) body is only loaded when the hash actually changed.
	var effects storage.CheckEffects
	bodyChanged := mon.TrackChanges && result.BodyHash != "" &&
		status.LastBodyHash != "" && status.LastBodyHash != result.BodyHash
	if bodyChanged {
		var prevBody string
		if status.LastBodyHash != emptyBodyHash {
			prevBody, err = p.store.GetCheckBody(ctx, mon.ID, status.LastBodyHash)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				p.logger.Error("read previous body", "monitor_id", mon.ID, "error", err)
			}
		}
		effects.ContentChange = contentChange(status.LastBodyHash, result.BodyHash, prevBody, storage.CleanText(result.Body))
	}

	previous := *status
	prepared := p.prepareSourceResult(mon, status, localSource, finalStatus, cr.Message, now, now)
	held, err := p.holdRecovery(ctx, mon, &previous, status, prepared, now)
	if err != nil {
		p.logger.Error("read monitor locations", "monitor_id", mon.ID, "error", err)
		return
	}
	status.LastCheckAt = &now
	status.ResponseTime = cr.ResponseTime

	if result.BodyHash != "" {
		status.LastBodyHash = result.BodyHash
	}
	if err := p.store.RecordMonitorCheck(ctx, mon, cr, status, &effects); err != nil {
		if !errors.Is(err, storage.ErrStaleMonitorCheck) {
			p.logger.Error("record monitor check", "monitor_id", mon.ID, "error", err)
		}
		return
	}
	if cr.Body != "" && cr.BodyHash != "" {
		p.storedBodies.Store(mon.ID, storedBody{hash: cr.BodyHash, at: now})
	}
	p.commitSourceResult(mon, prepared)
	p.publishEffects(mon, &effects)

	if p.adaptiveIntervals {
		baseInterval := time.Duration(mon.Interval) * time.Second
		prevMultiplier := p.scheduler.GetMultiplier(mon.ID)
		newInterval, _ := computeAdaptiveInterval(baseInterval, status.ConsecSuccesses, status.ConsecFails, prevMultiplier)
		p.scheduler.UpdateInterval(mon.ID, newInterval)
	}
	if mon.RetryInterval > 0 && finalStatus != "up" && status.ConsecFails < mon.FailureThreshold {
		p.scheduler.RetryWithin(mon.ID, time.Duration(mon.RetryInterval)*time.Second)
	}

	if !held {
		p.processIncidents(ctx, mon, status.Status, status, prepared.message)
	}
}

// ProcessAgentResult handles a check result submitted by a remote agent.
// The raw agent status goes through the same assertion, upside_down and
// anomaly evaluation as local results (cr.Status and cr.Message are updated
// in place) before it is stored, so history, uptime and incidents all see the
// same status. It is tracked as its own location so it cannot reset the
// streaks of the local worker or of other agents.
//
// cr.CreatedAt is when the agent ran the check (zero or a future time means
// now). A result checked before the newest one already applied from the same
// agent is stored but does not change the monitor's status or incidents, and
// one checked at the same time is rejected as a repetition.
// There is no absolute age limit, so an agent with a long cycle that posts
// minutes after checking is still applied.
func (p *Pipeline) ProcessAgentResult(ctx context.Context, mon *storage.Monitor, cr *storage.CheckResult) error {
	if mon == nil || cr == nil || cr.AgentID == nil || *cr.AgentID <= 0 {
		return storage.ErrStaleMonitorCheck
	}
	unlock := p.lockMonitorStatus(mon.ID)
	defer unlock()
	now := time.Now()
	checkedAt := cr.CreatedAt
	dated := !checkedAt.IsZero() && !checkedAt.After(now)
	if !dated {
		checkedAt = now
	}

	status, err := p.loadMonitorStatus(ctx, mon)
	if err != nil {
		return err
	}
	// Assertions and anomaly evaluation must not mutate caller-owned output
	// when the commit is rejected or any database write fails.
	saved := *cr
	finalStatus := evaluateAgentResult(mon, &saved, status)

	source := agentSource(*cr.AgentID)
	last := p.lastSourceResult(mon, source)
	if dated && checkedAt.Equal(last) {
		return storage.ErrStaleMonitorCheck // The same result again.
	}
	if dated && checkedAt.Before(last) {
		if err := p.store.RecordMonitorCheck(ctx, mon, &saved, nil, nil); err != nil {
			return err
		}
		*cr = saved
		return nil
	}

	previous := *status
	prepared := p.prepareSourceResult(mon, status, source, finalStatus, saved.Message, checkedAt, now)
	held, err := p.holdRecovery(ctx, mon, &previous, status, prepared, now)
	if err != nil {
		return err
	}
	status.LastCheckAt = &now
	status.ResponseTime = saved.ResponseTime
	var effects storage.CheckEffects
	if err := p.store.RecordMonitorCheck(ctx, mon, &saved, status, &effects); err != nil {
		return err
	}
	*cr = saved
	p.commitSourceResult(mon, prepared)
	p.publishEffects(mon, &effects)
	if !held {
		p.processIncidents(ctx, mon, status.Status, status, prepared.message)
	}
	return nil
}

func (p *Pipeline) loadMonitorStatus(ctx context.Context, mon *storage.Monitor) (*storage.MonitorStatus, error) {
	status, err := p.store.GetMonitorStatus(ctx, mon.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return &storage.MonitorStatus{MonitorID: mon.ID, ConfigRevision: mon.ConfigRevision}, nil
	}
	if err != nil {
		return nil, err
	}
	if status == nil {
		return nil, errors.New("monitor status returned no row without an error")
	}
	copy := *status
	if copy.ObservationKind != storage.ObservationProbe {
		// Legacy and passive state cannot seed comparisons against a new probe.
		// Keep these changes staged until the result transaction succeeds.
		copy.LastBodyHash = ""
		copy.BaselineAvg, copy.BaselineStddev, copy.BaselineUpdatedAt = 0, 0, nil
	}
	if copy.ConfigRevision > 0 && copy.ConfigRevision != mon.ConfigRevision {
		copy.ConsecFails, copy.ConsecSuccesses = 0, 0
	}
	copy.ConfigRevision = mon.ConfigRevision
	return &copy, nil
}

func (p *Pipeline) publishEffects(mon *storage.Monitor, effects *storage.CheckEffects) {
	if effects.ContentChange != nil {
		p.publish(NotificationEvent{EventType: storage.EventContentChanged, MonitorID: mon.ID, Monitor: mon, Change: effects.ContentChange})
	}
	if effects.CertChanged {
		p.publish(NotificationEvent{EventType: storage.EventCertChanged, MonitorID: mon.ID, Monitor: mon})
	}
}

// applyUpsideDown inverts the status of upside-down monitors.
func applyUpsideDown(mon *storage.Monitor, status string, result *checker.Result) string {
	if !mon.UpsideDown {
		return status
	}
	if status == "up" {
		return "down"
	}
	result.Message = ""
	return "up"
}

// anomalyMessage reports whether responseTime is anomalous against the
// monitor's stored baseline, with a human-readable explanation.
func anomalyMessage(mon *storage.Monitor, status *storage.MonitorStatus, responseTime int64) (string, bool) {
	if mon.AnomalySensitivity == "" || mon.AnomalySensitivity == "off" || status.BaselineAvg <= 0 {
		return "", false
	}
	if !anomaly.IsAnomaly(responseTime, status.BaselineAvg, status.BaselineStddev, mon.AnomalySensitivity) {
		return "", false
	}
	return fmt.Sprintf("response time %dms exceeds baseline %.0fms (%.1fσ)",
		responseTime, status.BaselineAvg, (float64(responseTime)-status.BaselineAvg)/status.BaselineStddev), true
}

// evaluate applies the monitor's conditions to a finished check. Asura could not
// check at all after an error, which says nothing about a target that should be
// down, so that result does not come here.
func evaluate(mon *storage.Monitor, result *checker.Result) {
	result.Status = applyUpsideDown(mon, evaluateAssertions(mon, result), result)
}

func evaluateAssertions(mon *storage.Monitor, result *checker.Result) string {
	return evaluateAssertionSet(mon.Assertions, result)
}

func evaluateAssertionSet(assertions json.RawMessage, result *checker.Result) string {
	finalStatus := result.Status
	if len(assertions) == 0 || string(assertions) == "[]" {
		return finalStatus
	}
	assertionResult := assertion.Evaluate(assertions, result.StatusCode, result.Body,
		result.Headers, result.ResponseTime, result.CertExpiry, result.DNSRecords)
	if !assertionResult.Pass {
		// A failing "degraded" assertion must not soften a hard failure.
		if assertionResult.Degraded && finalStatus != "down" {
			finalStatus = "degraded"
		} else {
			finalStatus = "down"
		}
		if result.Message == "" {
			result.Message = assertionResult.Message
		} else {
			result.Message += "; " + assertionResult.Message
		}
	}
	return finalStatus
}

const (
	maxMessageBytes      = 2 << 10
	maxStoredHeaderBytes = 16 << 10 // as JSON, which can be six times the size received
)

// clipMessage bounds text that can quote what a target or an agent sent.
func clipMessage(message string) string {
	if len(message) <= maxMessageBytes {
		return message
	}
	return strings.ToValidUTF8(message[:maxMessageBytes], "")
}

// storedHeaders keeps the first value of the headers that fit, in alphabetical
// order.
func storedHeaders(headers map[string][]string) string {
	kept, size := make(map[string]string), 0
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		if len(headers[name]) == 0 {
			continue
		}
		value := headers[name][0]
		encoded, _ := json.Marshal(map[string]string{name: value})
		if size+len(encoded) <= maxStoredHeaderBytes {
			kept[name] = value
			size += len(encoded)
		}
	}
	encoded, _ := json.Marshal(kept)
	return string(encoded)
}

func buildCheckResult(mon *storage.Monitor, result *checker.Result, finalStatus string) *storage.CheckResult {
	dnsJSON, _ := json.Marshal(result.DNSRecords)

	var certExpiry *time.Time
	if result.CertExpiry != nil {
		t := time.Unix(*result.CertExpiry, 0)
		certExpiry = &t
	}

	// Persist the body only for change-tracking monitors; otherwise it grows
	// check_results unbounded with data nothing reads. The diff path relies on
	// the stored body, which remains available for tracking monitors.
	body := ""
	if mon.TrackChanges {
		body = result.Body
	}

	return &storage.CheckResult{
		MonitorID:       mon.ID,
		Status:          finalStatus,
		ResponseTime:    result.ResponseTime,
		StatusCode:      result.StatusCode,
		Message:         clipMessage(result.Message),
		Headers:         storedHeaders(result.Headers),
		Body:            body,
		BodyHash:        result.BodyHash,
		CertExpiry:      certExpiry,
		CertFingerprint: result.CertFingerprint,
		DNSRecords:      string(dnsJSON),
	}
}

func (p *Pipeline) processIncidents(ctx context.Context, mon *storage.Monitor, finalStatus string, status *storage.MonitorStatus, message string) {
	switch {
	case finalStatus != "up" && status.ConsecFails >= mon.FailureThreshold:
		p.processFailure(ctx, mon, finalStatus, message)
	case finalStatus == "up" && status.ConsecSuccesses >= mon.SuccessThreshold && p.mayHaveOpenIncident(mon.ID):
		_ = p.processRecovery(ctx, mon) // Logged; the next check tries again.
	}
}

// mayHaveOpenIncident lets steady healthy checks skip the recovery queries
// once a recovery pass found no open incident for the monitor.
func (p *Pipeline) mayHaveOpenIncident(monitorID int64) bool {
	v, ok := p.incidentOpen.Load(monitorID)
	return !ok || v.(bool)
}

// processFailure only logs a failure to store the incident: the next check, or
// for heartbeats the next scan, tries again.
func (p *Pipeline) processFailure(ctx context.Context, mon *storage.Monitor, monitorStatus, message string) {
	inc, created, err := p.incMgr.ProcessFailure(ctx, mon.ID, monitorStatus, message)
	if err != nil {
		p.logger.Error("process failure", "error", err)
		return
	}
	p.incidentFailed(ctx, mon, inc, created)
}

// incidentFailed follows up on a failure whose incident is stored. Whatever is
// lost on the way, reconcilePendingAnnouncements makes up for.
func (p *Pipeline) incidentFailed(ctx context.Context, mon *storage.Monitor, inc *storage.Incident, created bool) {
	p.incidentOpen.Store(mon.ID, true)
	switch {
	case inc.SeverityRaised || (created && !inc.AnnouncementPending):
		p.incidentAnnounced(ctx, mon, inc)
	case inc.AnnouncementPending || inc.SeverityPending:
		p.announceIncident(ctx, mon, inc)
	default:
		p.followUpIncident(ctx, mon, inc)
	}
}

// announceIncident retries an alert held back by maintenance.
func (p *Pipeline) announceIncident(ctx context.Context, mon *storage.Monitor, inc *storage.Incident) {
	announced, err := p.store.AnnounceIncident(ctx, inc.ID)
	if err != nil {
		p.logger.Error("announce incident", "incident_id", inc.ID, "error", err)
		return
	}
	if announced {
		p.incidentAnnounced(ctx, mon, inc)
	}
}

func (p *Pipeline) incidentAnnounced(ctx context.Context, mon *storage.Monitor, inc *storage.Incident) {
	p.publish(NotificationEvent{EventType: storage.EventIncidentCreated, MonitorID: mon.ID, Incident: inc, Monitor: mon})
	p.lastNotified.Store(mon.ID, time.Now())
	p.prepareEscalation(ctx, mon, inc)
	p.checkSLABreach(ctx, mon)
}

// followUpIncident handles an incident that continues after its announcement.
func (p *Pipeline) followUpIncident(ctx context.Context, mon *storage.Monitor, inc *storage.Incident) {
	inMaintenance, err := p.store.IsMonitorInMaintenance(ctx, mon.ID, time.Now())
	if err != nil {
		p.logger.Error("check maintenance", "monitor_id", mon.ID, "error", err)
	}
	if err != nil || inMaintenance {
		return
	}
	p.prepareEscalation(ctx, mon, inc)
	p.remind(ctx, mon, inc)
	p.checkSLABreach(ctx, mon)
}

// remind repeats the alert of an incident nobody has acknowledged yet.
func (p *Pipeline) remind(ctx context.Context, mon *storage.Monitor, inc *storage.Incident) {
	if inc.Status != incident.StatusOpen || !p.shouldResend(mon) {
		return
	}
	now := time.Now()
	event := storage.ReminderEvent(inc, time.Duration(mon.ResendInterval)*time.Second, now)
	if err := p.store.EnqueueNotification(ctx, event); err != nil {
		p.logger.Error("queue incident reminder", "incident_id", inc.ID, "error", err)
		return
	}
	p.lastNotified.Store(mon.ID, now)
	p.publish(NotificationEvent{EventType: event.Type, MonitorID: mon.ID, Incident: inc, Monitor: mon})
}

func (p *Pipeline) prepareEscalation(ctx context.Context, mon *storage.Monitor, inc *storage.Incident) {
	if inc.EscalationPending {
		if err := escalation.StartEscalation(ctx, p.store, mon, inc.ID); err != nil {
			p.logger.Error("start incident escalation", "incident_id", inc.ID, "error", err)
		}
	}
}

func (p *Pipeline) processRecovery(ctx context.Context, mon *storage.Monitor) error {
	inc, resolved, err := p.incMgr.ProcessRecovery(ctx, mon.ID)
	if err != nil {
		p.logger.Error("process recovery", "error", err)
		return err
	}
	p.incidentRecovered(mon, inc, resolved)
	return nil
}

func (p *Pipeline) incidentRecovered(mon *storage.Monitor, inc *storage.Incident, resolved bool) {
	p.incidentOpen.Store(mon.ID, false)
	if resolved && !inc.AnnouncementPending {
		p.publish(NotificationEvent{EventType: storage.EventIncidentResolved, MonitorID: mon.ID, Incident: inc, Monitor: mon})
	}
	p.lastNotified.Delete(mon.ID)
}

func (p *Pipeline) shouldResend(mon *storage.Monitor) bool {
	if mon.ResendInterval <= 0 {
		return false
	}
	// Without a record, as after a restart, the interval starts now.
	v, _ := p.lastNotified.LoadOrStore(mon.ID, time.Now())
	return time.Since(v.(time.Time)) >= time.Duration(mon.ResendInterval)*time.Second
}

func contentChange(oldHash, newHash, oldBody, newBody string) *storage.ContentChange {
	return &storage.ContentChange{
		OldHash: oldHash,
		NewHash: newHash,
		Diff:    diff.Compute(oldBody, newBody),
	}
}

// publish never waits: a busy dashboard must not hold up checks.
func (p *Pipeline) publish(event NotificationEvent) {
	select {
	case p.notifyChan <- event:
	default:
		p.logger.Debug("live update dropped", "event", event.EventType)
	}
}

// ProcessHeartbeatPing serializes ping/recovery with expiry and incident creation.
// Every accepted ping updates the dashboard, including the first pending ping.
// A ping with status "down" reports that the job failed.
func (p *Pipeline) ProcessHeartbeatPing(ctx context.Context, monitorID int64, token, status string) error {
	unlock := p.lockMonitorStatus(monitorID)
	defer unlock()
	mon, err := p.store.GetMonitor(ctx, monitorID)
	if err != nil {
		return err
	}
	if err := p.store.UpdateHeartbeatPing(ctx, monitorID, token, status); err != nil {
		return err
	}
	if status == "down" {
		if mon.Enabled {
			p.processFailure(ctx, mon, status, heartbeatFailed)
		}
		return nil
	}
	if p.mayHaveOpenIncident(mon.ID) {
		return p.processRecovery(ctx, mon)
	}
	return nil
}

// ProcessManualStatus handles a user-set status change for a manual monitor.
func (p *Pipeline) ProcessManualStatus(ctx context.Context, mon *storage.Monitor, newStatus, message string, access ...storage.MonitorAccess) error {
	unlock := p.lockMonitorStatus(mon.ID)
	defer unlock()
	transition, err := p.incMgr.ProcessManualStatus(ctx, mon.ID, newStatus, message, access...)
	if err != nil {
		return err
	}
	if newStatus == "up" {
		p.incidentRecovered(transition.Monitor, transition.Incident, transition.Changed)
	} else {
		p.incidentFailed(ctx, transition.Monitor, transition.Incident, transition.Changed)
	}
	return nil
}
