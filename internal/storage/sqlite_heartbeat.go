package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// MaxHeartbeatGrace, a year, leaves room for jobs that run less often than
// the longest interval, a day.
const MaxHeartbeatGrace = 365 * 24 * 60 * 60

var errHeartbeatGrace = fmt.Errorf("heartbeat grace must be between 0 and %d seconds", MaxHeartbeatGrace)

// HeartbeatGrace reads the grace period from a heartbeat monitor's settings.
// Without one it is zero.
func HeartbeatGrace(settings json.RawMessage) (int, error) {
	grace, _, err := heartbeatGrace(settings)
	return grace, err
}

func heartbeatGrace(settings json.RawMessage) (grace int, found bool, err error) {
	var s struct {
		Grace *int `json:"grace"`
	}
	if len(settings) > 0 && json.Unmarshal(settings, &s) != nil {
		return 0, false, errHeartbeatGrace
	}
	if s.Grace == nil {
		return 0, false, nil
	}
	return *s.Grace, true, checkHeartbeatGrace(*s.Grace)
}

// withHeartbeatGrace adds the grace period to settings without one.
func withHeartbeatGrace(settings json.RawMessage, grace int) (json.RawMessage, error) {
	values := make(map[string]any)
	if err := json.Unmarshal(settings, &values); err != nil || values == nil {
		values = make(map[string]any)
	}
	values["grace"] = grace
	return json.Marshal(values)
}

func checkHeartbeatGrace(grace int) error {
	if grace < 0 || grace > MaxHeartbeatGrace {
		return errHeartbeatGrace
	}
	return nil
}

// setHeartbeatGrace keeps the deadline in step with a monitor's settings.
func setHeartbeatGrace(ctx context.Context, writer monitorWriteExecutor, m *Monitor) error {
	if m.Type != "heartbeat" {
		return nil
	}
	grace, err := HeartbeatGrace(m.Settings)
	if err != nil {
		return err
	}
	_, err = writer.ExecContext(ctx, "UPDATE heartbeats SET grace=? WHERE monitor_id=?", grace, m.ID)
	return err
}

// SyncHeartbeatGraces repairs the heartbeats of monitors that were edited
// before an edit changed the deadline too. A grace period that the settings
// lack is added to them, so that the next edit keeps it. Settings may be
// encrypted, which a migration cannot read.
func (s *SQLStore) SyncHeartbeatGraces(ctx context.Context) error {
	rows, err := s.readDB.QueryContext(ctx, `SELECT m.id, m.settings, h.grace
		FROM heartbeats h JOIN monitors m ON m.id=h.monitor_id WHERE m.type='heartbeat'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	changed, missing := make(map[int64]int), make(map[int64]string)
	for rows.Next() {
		var id int64
		var settings string
		var current int
		if err := rows.Scan(&id, &settings, &current); err != nil {
			return err
		}
		if settings, err = s.decryptSettings(settings); err != nil {
			continue
		}
		grace, found, err := heartbeatGrace(json.RawMessage(settings))
		switch {
		case err != nil || grace == current:
		case found:
			changed[id] = grace
		default:
			added, err := withHeartbeatGrace(json.RawMessage(settings), current)
			if err != nil {
				return err
			}
			if missing[id], err = s.encryptSettings(string(added)); err != nil {
				return err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for id, grace := range changed {
		if _, err := s.writeDB.ExecContext(ctx, "UPDATE heartbeats SET grace=? WHERE monitor_id=?", grace, id); err != nil {
			return err
		}
	}
	for id, settings := range missing {
		if _, err := s.writeDB.ExecContext(ctx, "UPDATE monitors SET settings=? WHERE id=?", settings, id); err != nil {
			return err
		}
	}
	return nil
}

func createHeartbeat(ctx context.Context, writer monitorWriteExecutor, h *Heartbeat) error {
	id, err := insertID(ctx, writer,
		`INSERT INTO heartbeats (monitor_id, token, grace, status) VALUES (?, ?, ?, ?)`,
		h.MonitorID, sha256Hex(h.Token), h.Grace, h.Status)
	if err != nil {
		return err
	}
	h.ID = id
	return nil
}

func (s *SQLStore) GetHeartbeatByToken(ctx context.Context, token string) (*Heartbeat, error) {
	var h Heartbeat
	var lastPing sql.NullString
	err := s.readDB.QueryRowContext(ctx,
		`SELECT id, monitor_id, token, grace, last_ping_at, status FROM heartbeats WHERE token=?`, sha256Hex(token)).
		Scan(&h.ID, &h.MonitorID, &h.Token, &h.Grace, &lastPing, &h.Status)
	if err != nil {
		return nil, err
	}
	h.LastPingAt = parseTimePtr(lastPing)
	return &h, nil
}

func (s *SQLStore) GetHeartbeatByMonitorID(ctx context.Context, monitorID int64, access ...MonitorAccess) (*Heartbeat, error) {
	reader, release, err := s.monitorReader(ctx, monitorID, access...)
	if err != nil {
		return nil, err
	}
	defer release()
	var h Heartbeat
	var lastPing sql.NullString
	err = reader.QueryRowContext(ctx,
		`SELECT id, monitor_id, token, grace, last_ping_at, status FROM heartbeats WHERE monitor_id=?`, monitorID).
		Scan(&h.ID, &h.MonitorID, &h.Token, &h.Grace, &lastPing, &h.Status)
	if err != nil {
		return nil, err
	}
	h.LastPingAt = parseTimePtr(lastPing)
	return &h, nil
}

// ReplaceHeartbeatToken ends the ping token of a heartbeat monitor and returns
// a new one.
func (s *SQLStore) ReplaceHeartbeatToken(ctx context.Context, monitorID int64, access ...MonitorAccess) (string, error) {
	token, err := generateToken()
	if err != nil {
		return "", err
	}
	clause, args := monitorOwnerAccessSQL("monitor_id", access)
	err = s.writeDB.QueryRowContext(ctx, "UPDATE heartbeats SET token=? WHERE monitor_id=?"+clause+" RETURNING monitor_id",
		append([]any{sha256Hex(token), monitorID}, args...)...).Scan(&monitorID)
	if err != nil {
		return "", err
	}
	return token, nil
}

// UpdateHeartbeatPing records the ping and its status, up or down, in one transaction.
// Binding the token to the expected monitor also protects a lookup racing deletion
// and recreation of a heartbeat.
func (s *SQLStore) UpdateHeartbeatPing(ctx context.Context, monitorID int64, token, status string) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := formatTime(time.Now())
	var id int64
	err = tx.QueryRowContext(ctx,
		`UPDATE heartbeats SET last_ping_at=?, status=? WHERE monitor_id=? AND token=?
		AND EXISTS (SELECT 1 FROM monitors m WHERE m.id=heartbeats.monitor_id AND m.type='heartbeat')
		RETURNING monitor_id`,
		now, status, monitorID, sha256Hex(token)).Scan(&id)
	if err != nil {
		return err
	}
	if err := setExplicitMonitorStatus(ctx, tx, id, status, now, ObservationHeartbeat); err != nil {
		return err
	}
	return tx.Commit()
}

// heartbeatOverdue needs the current time twice. Until a heartbeat is down, its
// deadline counts from the last ping or from when the monitor was resumed,
// which resumeHeartbeats keeps in monitor_status.
func heartbeatOverdue(dialect sqlDialect, heartbeat string) string {
	delay := "m.interval_secs + " + heartbeat + ".grace"
	return dialect.heartbeatExpired(heartbeat+".last_ping_at", delay, "?") +
		" AND (" + heartbeat + ".status='down' OR st.last_check_at IS NULL OR " + dialect.heartbeatExpired("st.last_check_at", delay, "?") + ")"
}

// resumeHeartbeats gives the paused heartbeats among the monitors matching
// where a full deadline. Call it before enabling them.
func resumeHeartbeats(ctx context.Context, tx *sqlTransaction, where string, args []any) error {
	resumed := " monitor_id IN (SELECT id FROM monitors WHERE enabled=0 AND type='heartbeat' AND " + where + ")"
	if _, err := tx.ExecContext(ctx, "UPDATE heartbeats SET status='pending' WHERE status='down' AND"+resumed, args...); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE monitor_status SET last_check_at=? WHERE"+resumed, append([]any{formatTime(time.Now())}, args...)...)
	return err
}

// ExpireHeartbeat rechecks the current deadline in the same write transaction as
// the transition. A ping after the watcher's scan cannot be overwritten, even
// when two pings have the same stored timestamp.
func (s *SQLStore) ExpireHeartbeat(ctx context.Context, monitorID int64) (bool, error) {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	now := formatTime(time.Now())
	res, err := tx.ExecContext(ctx, `UPDATE heartbeats SET status='down'
		WHERE monitor_id=? AND status!='down' AND last_ping_at IS NOT NULL
		AND EXISTS (SELECT 1 FROM monitors m LEFT JOIN monitor_status st ON st.monitor_id=m.id
			WHERE m.id=heartbeats.monitor_id AND m.enabled=1 AND m.type='heartbeat' AND `+heartbeatOverdue(tx.dialect, "heartbeats")+`)`,
		monitorID, now, now)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	if err := setExplicitMonitorStatus(ctx, tx, monitorID, "down", now, ObservationHeartbeat); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// ListExpiredHeartbeats returns the heartbeats that are overdue or whose job
// reported a failure: a report goes down at the time of the ping, a missed one later.
func (s *SQLStore) ListExpiredHeartbeats(ctx context.Context) ([]*Heartbeat, error) {
	now := formatTime(time.Now())
	rows, err := s.readDB.QueryContext(ctx,
		`SELECT h.id, h.monitor_id, h.token, h.grace, h.last_ping_at, h.status
		 FROM heartbeats h
		 JOIN monitors m ON m.id = h.monitor_id
		 LEFT JOIN monitor_status st ON st.monitor_id = h.monitor_id
		 WHERE m.enabled = 1 AND m.type = 'heartbeat'
		   AND h.last_ping_at IS NOT NULL
		   AND ((h.status='down' AND st.last_check_at=h.last_ping_at) OR (`+heartbeatOverdue(s.readDB.dialect, "h")+`))`, now, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var heartbeats []*Heartbeat
	for rows.Next() {
		var h Heartbeat
		var lastPing sql.NullString
		if err := rows.Scan(&h.ID, &h.MonitorID, &h.Token, &h.Grace, &lastPing, &h.Status); err != nil {
			return nil, err
		}
		h.LastPingAt = parseTimePtr(lastPing)
		heartbeats = append(heartbeats, &h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return heartbeats, nil
}
