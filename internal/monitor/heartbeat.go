package monitor

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

// minStartupGrace gives senders a chance to retry pings that failed while
// Asura was not running.
const minStartupGrace = time.Minute

const (
	heartbeatMissed = "heartbeat missed"
	heartbeatFailed = "job reported a failure"
)

// HeartbeatWatcher periodically checks for expired heartbeats and triggers incidents.
type HeartbeatWatcher struct {
	store    storage.Store
	pipeline *Pipeline
	interval time.Duration
	started  time.Time
	logger   *slog.Logger
}

// NewHeartbeatWatcher creates a watcher that scans for expired heartbeats.
func NewHeartbeatWatcher(store storage.Store, pipeline *Pipeline, interval time.Duration, logger *slog.Logger) *HeartbeatWatcher {
	return &HeartbeatWatcher{
		store:    store,
		pipeline: pipeline,
		interval: interval,
		started:  time.Now(),
		logger:   logger,
	}
}

// Run starts the heartbeat watcher loop.
func (w *HeartbeatWatcher) Run(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.check(ctx)
		}
	}
}

func (w *HeartbeatWatcher) check(ctx context.Context) {
	expired, err := w.store.ListExpiredHeartbeats(ctx)
	if err != nil {
		w.logger.Error("heartbeat watcher: list expired", "error", err)
		return
	}

	for _, hb := range expired {
		w.checkHeartbeat(ctx, hb.MonitorID)
	}
}

func (w *HeartbeatWatcher) checkHeartbeat(ctx context.Context, monitorID int64) {
	unlock := w.pipeline.lockMonitorStatus(monitorID)
	defer unlock()

	// The scan is only a candidate list. Both reminders and expiry use fresh
	// state under the same lock as pings, including their incident transitions.
	hb, err := w.store.GetHeartbeatByMonitorID(ctx, monitorID)
	if err != nil {
		w.logger.Error("heartbeat watcher: get heartbeat", "error", err)
		return
	}
	if hb.Status == "down" {
		w.resendIfNeeded(ctx, hb)
		return
	}
	// Pings could not arrive while Asura was not running.
	if time.Since(w.started) < max(time.Duration(hb.Grace)*time.Second, minStartupGrace) {
		return
	}
	mon, err := w.store.GetMonitor(ctx, monitorID)
	if err != nil {
		w.logger.Error("heartbeat watcher: get monitor", "error", err)
		return
	}
	expired, err := w.store.ExpireHeartbeat(ctx, monitorID)
	if err != nil {
		w.logger.Error("heartbeat watcher: mark down", "monitor_id", monitorID, "error", err)
		return
	}
	if !expired {
		return
	}
	w.logger.Info("heartbeat expired", "monitor_id", monitorID)
	w.pipeline.processFailure(ctx, mon, "down", heartbeatMissed)
}

func (w *HeartbeatWatcher) resendIfNeeded(ctx context.Context, hb *storage.Heartbeat) {
	mon, err := w.store.GetMonitor(ctx, hb.MonitorID)
	if err != nil || !mon.Enabled || mon.Type != "heartbeat" {
		return
	}
	// Expiry or a reported failure may have committed just before incident
	// creation failed or the process stopped. Retry that transition even when
	// reminders are disabled.
	inc, err := w.store.GetOpenIncident(ctx, mon.ID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && inc == nil) {
		status, err := w.store.GetMonitorStatus(ctx, mon.ID)
		if err != nil {
			w.logger.Error("heartbeat watcher: get status", "monitor_id", mon.ID, "error", err)
			return
		}
		// A report goes down at the time of the ping, a missed one later.
		cause := heartbeatMissed
		if status.LastCheckAt != nil && hb.LastPingAt != nil && status.LastCheckAt.Equal(*hb.LastPingAt) {
			cause = heartbeatFailed
		}
		w.pipeline.processFailure(ctx, mon, "down", cause)
		return
	}
	if err != nil {
		w.logger.Error("heartbeat watcher: get open incident", "monitor_id", mon.ID, "error", err)
		return
	}
	if inc.AnnouncementPending || inc.SeverityPending {
		w.pipeline.announceIncident(ctx, mon, inc)
	} else {
		w.pipeline.followUpIncident(ctx, mon, inc)
	}
}
