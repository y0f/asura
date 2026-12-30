package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrStaleMonitorCheck means a job no longer describes an enabled, authorized
// check of the current monitor. Its result must not enter history or incidents.
var ErrStaleMonitorCheck = errors.New("monitor check configuration is no longer current")

// CheckEffects carries what a check changed besides the monitor's status.
// Their alerts are queued in the transaction that records the check.
type CheckEffects struct {
	// ContentChange is stored with the check; its ID is set on success.
	ContentChange *ContentChange
	// CertChanged reports that this location saw a different certificate than
	// on its previous check.
	CertChanged bool
}

// RecordMonitorCheck commits history and its optional visible state together,
// after rechecking the job revision and current delegation under the writer
// transaction. A nil status records an out-of-order observation without applying
// its state. Caller-owned result/status fields change only after a successful
// commit. Trusted probe fixtures use InsertCheckResult instead.
func (s *SQLStore) RecordMonitorCheck(ctx context.Context, expected *Monitor, result *CheckResult, status *MonitorStatus, effects *CheckEffects) error {
	if effects == nil {
		effects = &CheckEffects{}
	}
	if expected == nil || result == nil || expected.ConfigRevision <= 0 || expected.ID <= 0 ||
		result.MonitorID != expected.ID || (status != nil && status.MonitorID != expected.ID) {
		return ErrStaleMonitorCheck
	}
	if result.AgentID != nil && *result.AgentID <= 0 {
		return ErrStaleMonitorCheck
	}
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	query := `SELECT settings FROM monitors WHERE id=? AND config_revision=? AND type=?
		AND enabled=1 AND type NOT IN ('manual','heartbeat')`
	args := []any{expected.ID, expected.ConfigRevision, expected.Type}
	if result.AgentID != nil {
		query += ` AND agent_enabled=1 AND type NOT IN ('docker','command') AND ` + agentMayCheck
		args = append(args, *result.AgentID)
	}
	var settings string
	if err := tx.QueryRowContext(ctx, query, args...).Scan(&settings); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrStaleMonitorCheck
		}
		return err
	}
	if result.AgentID != nil {
		settings, err = s.decryptSettings(settings)
		if err != nil {
			return fmt.Errorf("validate delegated check settings: %w", err)
		}
		if !agentMayReceiveSettings(settings, true) {
			return ErrStaleMonitorCheck
		}
	}
	// Marked here, so a later edit of the window does not change past uptime.
	checkedAt := time.Now()
	if !result.CreatedAt.IsZero() && result.CreatedAt.Before(checkedAt) {
		checkedAt = result.CreatedAt // An agent can report it after the window.
	}
	maintenance, err := monitorInMaintenance(ctx, tx, expected.ID, checkedAt)
	if err != nil {
		return fmt.Errorf("check maintenance: %w", err)
	}
	saved := *result
	if err := insertCheckResult(ctx, tx, &saved, maintenance); err != nil {
		return err
	}
	var savedStatus MonitorStatus
	if status != nil {
		savedStatus = *status
		savedStatus.ConfigRevision = expected.ConfigRevision
		savedStatus.ObservationKind = ObservationProbe
		if err := upsertMonitorStatus(ctx, tx, &savedStatus); err != nil {
			return err
		}
	}
	change, err := s.recordContentChangeTx(ctx, tx, expected, effects.ContentChange)
	if err != nil {
		return err
	}
	certChanged := false
	if status != nil {
		certChanged, err = s.recordCertificateTx(ctx, tx, expected, &saved)
		if err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	effects.ContentChange, effects.CertChanged = change, certChanged
	*result = saved
	if status != nil {
		*status = savedStatus
	}
	return nil
}

func (s *SQLStore) recordContentChangeTx(ctx context.Context, tx *sqlTransaction, mon *Monitor, change *ContentChange) (*ContentChange, error) {
	if change == nil {
		return nil, nil
	}
	saved := *change
	saved.MonitorID = mon.ID
	if err := insertContentChange(ctx, tx, &saved); err != nil {
		return nil, fmt.Errorf("record content change: %w", err)
	}
	return &saved, s.enqueueEvent(ctx, tx, OutboxEvent{
		Key:  fmt.Sprintf("content:%d", saved.ID),
		Type: EventContentChanged, MonitorID: mon.ID,
		Payload: OutboxPayload{MonitorName: mon.Name, ChangeID: saved.ID},
	})
}

// recordCertificateTx compares the certificate with the one the same location
// saw last. Locations behind a CDN or split DNS legitimately see different
// certificates, so they are never compared with each other.
func (s *SQLStore) recordCertificateTx(ctx context.Context, tx *sqlTransaction, mon *Monitor, result *CheckResult) (bool, error) {
	if result.CertFingerprint == "" {
		return false, nil
	}
	var location int64
	if result.AgentID != nil {
		location = *result.AgentID
	}
	var previous string
	err := tx.QueryRowContext(ctx, "SELECT fingerprint FROM monitor_certificates WHERE monitor_id=? AND agent_id=?", mon.ID, location).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("read certificate: %w", err)
	}
	if previous == result.CertFingerprint {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO monitor_certificates (monitor_id, agent_id, fingerprint) VALUES (?, ?, ?)
		ON CONFLICT (monitor_id, agent_id) DO UPDATE SET fingerprint=excluded.fingerprint`, mon.ID, location, result.CertFingerprint); err != nil {
		return false, fmt.Errorf("record certificate: %w", err)
	}
	if previous == "" {
		return false, nil
	}
	return true, s.enqueueEvent(ctx, tx, OutboxEvent{
		Key:  fmt.Sprintf("cert:%d:%d", mon.ID, result.ID),
		Type: EventCertChanged, MonitorID: mon.ID,
		Payload: OutboxPayload{MonitorName: mon.Name},
	})
}
