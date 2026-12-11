package storage

import (
	"context"
	"fmt"
	"time"
)

// ManualTransition is a recorded manual status. Monitor is the configuration it
// was authorized against. Incident is the open incident it continued, or the
// one it opened or resolved when Changed; nil if there is none.
type ManualTransition struct {
	Monitor  *Monitor
	Incident *Incident
	Changed  bool
}

// RecordManualStatus authorizes against the current monitor in the same write
// transaction as its check history, visible status and incident: no scheduled
// check would open an incident that a lost transition left out.
func (s *SQLStore) RecordManualStatus(ctx context.Context, monitorID int64, status, message string, access ...MonitorAccess) (*ManualTransition, error) {
	if status != "up" && status != "down" && status != "degraded" {
		return nil, fmt.Errorf("invalid manual status %q", status)
	}
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	clause, args := monitorAccessSQL("m", access)
	args = append([]any{monitorID}, args...)
	mon, err := s.scanMonitor(tx.QueryRowContext(ctx,
		selectMonitorSQL+` WHERE m.id=? AND m.type='manual'`+clause, args...))
	if err != nil {
		return nil, err
	}
	now := formatTime(time.Now())
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO check_results (monitor_id, status, message, created_at, observation_kind) VALUES (?, ?, ?, ?, 'manual')`,
		monitorID, status, message, now); err != nil {
		return nil, err
	}
	if err := setExplicitMonitorStatus(ctx, tx, monitorID, status, now, ObservationManual); err != nil {
		return nil, err
	}
	transition := &ManualTransition{Monitor: mon}
	if status == "up" {
		transition.Incident, transition.Changed, err = s.recoverIncidentTx(ctx, tx, monitorID)
	} else {
		transition.Incident, transition.Changed, err = s.failIncidentTx(ctx, tx, monitorID, SeverityForStatus(status), message)
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return transition, nil
}

// Explicit manual/heartbeat transitions bypass consecutive-check thresholds,
// while preserving unrelated runtime fields such as anomaly baselines.
func setExplicitMonitorStatus(ctx context.Context, tx *sqlTransaction, monitorID int64, status, now, kind string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO monitor_status
		(monitor_id, status, last_check_at, consec_fails, consec_successes, config_revision, observation_kind)
		SELECT id, ?, ?, CASE WHEN ?!='up' THEN failure_threshold ELSE 0 END,
			CASE WHEN ?='up' THEN success_threshold ELSE 0 END, config_revision, ? FROM monitors WHERE id=?
		ON CONFLICT(monitor_id) DO UPDATE SET status=excluded.status, last_check_at=excluded.last_check_at,
			consec_fails=excluded.consec_fails, consec_successes=excluded.consec_successes,
			config_revision=excluded.config_revision, observation_kind=excluded.observation_kind`,
		status, now, status, status, kind, monitorID)
	return err
}
