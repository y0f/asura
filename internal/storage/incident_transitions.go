package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var ErrIncidentConflict = errors.New("incident state does not permit this action")

type IncidentTransition struct {
	Action   string
	Actor    string
	Severity string
}

// SeverityForStatus is the severity of the incident a failing status opens.
func SeverityForStatus(status string) string {
	if status == "degraded" {
		return "warning"
	}
	return "critical"
}

// SeverityAtLeast reports whether an incident meets a notification threshold.
func SeverityAtLeast(severity, minimum string) bool {
	return incidentSeverityRank(severity) >= incidentSeverityRank(minimum)
}

func incidentSeverityRank(severity string) int {
	switch severity {
	case "warning":
		return 1
	case "minor":
		return 2
	case "major":
		return 3
	case "critical":
		return 4
	default:
		return 0
	}
}

func incidentByIDTx(ctx context.Context, tx *sqlTransaction, id int64, access ...MonitorAccess) (*Incident, error) {
	clause, args := monitorAccessSQL("m", access)
	return scanIncident(tx.QueryRowContext(ctx, `SELECT `+incidentColumnsWithName+` FROM incidents i LEFT JOIN monitors m ON m.id=i.monitor_id WHERE i.id=?`+clause, append([]any{id}, args...)...).Scan, true)
}

func openIncidentTx(ctx context.Context, tx *sqlTransaction, monitorID int64) (*Incident, error) {
	return scanIncident(tx.QueryRowContext(ctx, `SELECT `+incidentColumnsWithName+` FROM incidents i JOIN monitors m ON m.id=i.monitor_id WHERE i.monitor_id=? AND i.status IN ('open','acknowledged') ORDER BY i.started_at DESC,i.id DESC LIMIT 1`, monitorID).Scan, true)
}

func incidentEventTx(ctx context.Context, tx *sqlTransaction, id int64, kind, message, now string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO incident_events (incident_id,type,message,created_at) VALUES (?,?,?,?)`, id, kind, message, now)
	return err
}

// TransitionIncident checks current ownership and changes only the columns
// belonging to the requested action. Timeline and escalation state commit with
// the transition; a failed event insert cannot leave an unrecorded mutation.
func (s *SQLStore) TransitionIncident(ctx context.Context, id int64, change IncidentTransition, access ...MonitorAccess) (*Incident, error) {
	if change.Action != "acknowledge" && change.Action != "resolve" && change.Action != "severity" {
		return nil, fmt.Errorf("unsupported incident action")
	}
	if change.Action == "severity" && incidentSeverityRank(change.Severity) == 0 {
		return nil, fmt.Errorf("invalid incident severity")
	}
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	inc, err := incidentByIDTx(ctx, tx, id, access...)
	if err != nil {
		return nil, err
	}
	announced := !inc.AnnouncementPending
	if err := transitionIncidentTx(ctx, tx, inc, change, false); err != nil {
		return nil, err
	}
	switch {
	case change.Action == "acknowledge" && announced:
		var inMaintenance bool
		inMaintenance, err = monitorInMaintenance(ctx, tx, inc.MonitorID, time.Now())
		if err == nil && !inMaintenance {
			err = s.enqueueEvent(ctx, tx, incidentEvent(EventIncidentAcknowledged, "acknowledged", inc))
		}
	case change.Action == "resolve" && announced:
		err = s.enqueueEvent(ctx, tx, incidentEvent(EventIncidentResolved, "resolved", inc))
	case change.Action == "severity":
		err = s.announceRaiseTx(ctx, tx, inc)
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return inc, nil
}

func transitionIncidentTx(ctx context.Context, tx *sqlTransaction, inc *Incident, change IncidentTransition, recovery bool) error {
	now := formatTime(time.Now())
	var kind, message string
	switch change.Action {
	case "acknowledge":
		if inc.Status != "open" {
			return ErrIncidentConflict
		}
		if _, err := tx.ExecContext(ctx, `UPDATE incidents SET status='acknowledged',acknowledged_at=?,acknowledged_by=?,escalation_pending=0,
			alerted_severity=CASE WHEN announcement_pending=1 THEN severity ELSE alerted_severity END WHERE id=?`, now, change.Actor, inc.ID); err != nil {
			return err
		}
		if inc.AnnouncementPending {
			inc.AlertedSeverity = inc.Severity // Whoever acknowledged it has seen it.
		}
		at := parseTime(now)
		inc.Status, inc.AcknowledgedAt, inc.AcknowledgedBy, inc.EscalationPending = "acknowledged", &at, change.Actor, false
		kind, message = "acknowledged", "Acknowledged by "+change.Actor
	case "resolve":
		if inc.Status != "open" && inc.Status != "acknowledged" {
			return ErrIncidentConflict
		}
		if _, err := tx.ExecContext(ctx, `UPDATE incidents SET status='resolved',resolved_at=?,resolved_by=?,announcement_pending=0,escalation_pending=0,severity_pending=0 WHERE id=?`, now, change.Actor, inc.ID); err != nil {
			return err
		}
		at := parseTime(now)
		inc.Status, inc.ResolvedAt, inc.ResolvedBy = "resolved", &at, change.Actor
		inc.AnnouncementPending, inc.EscalationPending, inc.SeverityPending = false, false, false
		kind, message = "resolved", "Manually resolved by "+change.Actor
		if recovery {
			kind, message = "check_recovered", "Monitor recovered, incident auto-resolved"
		}
	case "severity":
		if inc.Severity == change.Severity {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE incidents SET severity=? WHERE id=?`, change.Severity, inc.ID); err != nil {
			return err
		}
		kind, message = "severity_changed", "Severity changed from "+inc.Severity+" to "+change.Severity+" by "+change.Actor
		inc.Severity = change.Severity
	}
	if change.Action == "acknowledge" || change.Action == "resolve" {
		if _, err := tx.ExecContext(ctx, "DELETE FROM escalation_states WHERE incident_id=?", inc.ID); err != nil {
			return err
		}
	}
	return incidentEventTx(ctx, tx, inc.ID, kind, message, now)
}

// An incident waiting for its first alert will be announced at its latest
// severity. If someone acknowledged it first, only a worse failure needs an alert.
func (s *SQLStore) announceRaiseTx(ctx context.Context, tx *sqlTransaction, inc *Incident) error {
	if inc.Status == "resolved" || inc.AlertedSeverity == "" {
		return nil
	}
	raised := incidentSeverityRank(inc.Severity) > incidentSeverityRank(inc.AlertedSeverity)
	if raised {
		inMaintenance, err := monitorInMaintenance(ctx, tx, inc.MonitorID, time.Now())
		if err != nil {
			return err
		}
		if !inMaintenance {
			return s.queueAnnouncementTx(ctx, tx, inc)
		}
	}
	// A manual monitor may never have another check to retry this alert.
	// Cancel it if the severity falls back before maintenance ends.
	if raised == inc.SeverityPending {
		return nil
	}
	inc.SeverityPending = raised
	_, err := tx.ExecContext(ctx, "UPDATE incidents SET severity_pending=? WHERE id=?", boolToInt(raised), inc.ID)
	return err
}

func (s *SQLStore) queueAnnouncementTx(ctx context.Context, tx *sqlTransaction, inc *Incident) error {
	if _, err := tx.ExecContext(ctx, `UPDATE incidents SET announcement_pending=0,
		severity_pending=0,alerted_severity=severity WHERE id=?`, inc.ID); err != nil {
		return err
	}
	event := incidentEvent(EventIncidentCreated, "created", inc)
	if !inc.AnnouncementPending {
		event.Key = fmt.Sprintf("incident:%d:raised:%s", inc.ID, inc.Severity)
		event.channelsOnly = true
		event.Payload.Message = fmt.Sprintf("[ALERT] Incident #%d for %s is now %s", inc.ID, inc.MonitorName, inc.Severity)
	}
	inc.SeverityRaised = inc.AlertedSeverity != ""
	inc.AlertedSeverity = inc.Severity
	inc.AnnouncementPending, inc.SeverityPending = false, false
	return s.enqueueEvent(ctx, tx, event)
}

// maxFailedCheckEvents bounds the timeline of one incident. An outage can last
// for weeks, with a check every few seconds.
const maxFailedCheckEvents = 100

// recordFailedCheckTx adds a failing check to the timeline when its cause
// differs from the previous one.
func recordFailedCheckTx(ctx context.Context, tx *sqlTransaction, inc *Incident, cause, now string) error {
	var recorded int
	var lastCause string
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE((SELECT message FROM incident_events
			WHERE incident_id=? AND type='check_failed' ORDER BY id DESC LIMIT 1), '')
		FROM incident_events WHERE incident_id=? AND type='check_failed'`, inc.ID, inc.ID).Scan(&recorded, &lastCause); err != nil {
		return err
	}
	if recorded == 0 {
		lastCause = inc.Cause
	}
	if recorded >= maxFailedCheckEvents || lastCause == CleanText(cause) {
		return nil
	}
	return incidentEventTx(ctx, tx, inc.ID, "check_failed", cause, now)
}

// RecordIncidentFailure serializes current-open lookup, creation or severity
// promotion, and timeline persistence. A failure after a manual resolution
// creates a new incident; it cannot restore a stale copy of the resolved row.
func (s *SQLStore) RecordIncidentFailure(ctx context.Context, monitorID int64, severity, cause string) (*Incident, bool, error) {
	if incidentSeverityRank(severity) == 0 {
		return nil, false, fmt.Errorf("invalid incident severity")
	}
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	inc, created, err := s.failIncidentTx(ctx, tx, monitorID, severity, cause)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return inc, created, nil
}

func (s *SQLStore) failIncidentTx(ctx context.Context, tx *sqlTransaction, monitorID int64, severity, cause string) (*Incident, bool, error) {
	inc, err := openIncidentTx(ctx, tx, monitorID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}
	created := errors.Is(err, sql.ErrNoRows)
	now := formatTime(time.Now())
	if created {
		inMaintenance, err := monitorInMaintenance(ctx, tx, monitorID, time.Now())
		if err != nil {
			return nil, false, err
		}
		alerted := severity
		if inMaintenance {
			alerted = ""
		}
		id, err := insertID(ctx, tx, `INSERT INTO incidents (monitor_id,status,severity,cause,started_at,announcement_pending,escalation_pending,alerted_severity) VALUES (?,'open',?,?,?,?,1,?)`, monitorID, severity, cause, now, boolToInt(inMaintenance), alerted)
		if err != nil {
			return nil, false, err
		}
		if err := incidentEventTx(ctx, tx, id, "created", "Incident created: "+cause, now); err != nil {
			return nil, false, err
		}
		inc, err = incidentByIDTx(ctx, tx, id)
		if err != nil {
			return nil, false, err
		}
		if !inMaintenance {
			if err := s.enqueueEvent(ctx, tx, incidentEvent(EventIncidentCreated, "created", inc)); err != nil {
				return nil, false, err
			}
		}
	} else {
		if err := recordFailedCheckTx(ctx, tx, inc, cause, now); err != nil {
			return nil, false, err
		}
		// A severity that was announced and then lowered by hand stays lowered.
		if incidentSeverityRank(severity) > max(incidentSeverityRank(inc.Severity), incidentSeverityRank(inc.AlertedSeverity)) {
			if _, err := tx.ExecContext(ctx, "UPDATE incidents SET severity=? WHERE id=?", severity, inc.ID); err != nil {
				return nil, false, err
			}
			if err := incidentEventTx(ctx, tx, inc.ID, "severity_changed", "Severity raised from "+inc.Severity+" to "+severity, now); err != nil {
				return nil, false, err
			}
			inc.Severity = severity
		}
		if err := s.announceRaiseTx(ctx, tx, inc); err != nil {
			return nil, false, err
		}
	}
	return inc, created, nil
}

// RecordIncidentRecovery resolves the current open incident under the writer
// lock. No open incident is a successful no-op, including a prior manual resolve.
// The returned event snapshot retains the prior AnnouncementPending decision so
// callers suppress recovery for an incident never announced. The stored resolved
// row clears both pending flags atomically with the timeline and cancellation.
func (s *SQLStore) RecordIncidentRecovery(ctx context.Context, monitorID int64) (*Incident, bool, error) {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	inc, resolved, err := s.recoverIncidentTx(ctx, tx, monitorID)
	if err != nil || !resolved {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return inc, true, nil
}

func (s *SQLStore) recoverIncidentTx(ctx context.Context, tx *sqlTransaction, monitorID int64) (*Incident, bool, error) {
	inc, err := openIncidentTx(ctx, tx, monitorID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	wasUnannounced := inc.AnnouncementPending
	if err := transitionIncidentTx(ctx, tx, inc, IncidentTransition{Action: "resolve", Actor: "auto"}, true); err != nil {
		return nil, false, err
	}
	if !wasUnannounced {
		if err := s.enqueueEvent(ctx, tx, incidentEvent(EventIncidentResolved, "resolved", inc)); err != nil {
			return nil, false, err
		}
	}
	inc.AnnouncementPending = wasUnannounced
	return inc, true, nil
}

// AnnounceIncident retries the initial alert or a severity increase held
// back by maintenance. The writer lock serializes it with checks and edits.
func (s *SQLStore) AnnounceIncident(ctx context.Context, id int64) (bool, error) {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	inc, err := incidentByIDTx(ctx, tx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	opening := inc.AnnouncementPending && inc.Status == "open"
	if !opening && !inc.SeverityPending {
		return false, nil
	}
	inMaintenance, err := monitorInMaintenance(ctx, tx, inc.MonitorID, time.Now())
	if err != nil || inMaintenance {
		return false, err
	}
	if err := s.queueAnnouncementTx(ctx, tx, inc); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
