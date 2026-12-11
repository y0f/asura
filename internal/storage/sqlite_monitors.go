package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"time"
)

func (s *SQLStore) CreateMonitor(ctx context.Context, m *Monitor, access ...MonitorAccess) error {
	return s.createMonitor(ctx, m, nil, access...)
}

func validateMonitorCreateOptions(m *Monitor, options MonitorCreateOptions) error {
	if m.Type == "heartbeat" {
		if options.Heartbeat == nil || options.Heartbeat.Token == "" || options.Heartbeat.Grace < 0 || options.Heartbeat.MonitorID != 0 || options.Heartbeat.ID != 0 {
			return fmt.Errorf("a new heartbeat credential and nonnegative grace period are required")
		}
	} else if options.Heartbeat != nil {
		return fmt.Errorf("heartbeat credentials require a heartbeat monitor")
	}
	return nil
}

func (s *SQLStore) CreateMonitorWithRelations(ctx context.Context, m *Monitor, options MonitorCreateOptions, access ...MonitorAccess) error {
	return s.createMonitor(ctx, m, &options, access...)
}

func (s *SQLStore) createMonitor(ctx context.Context, m *Monitor, options *MonitorCreateOptions, access ...MonitorAccess) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("create monitor begin: %w", err)
	}
	defer tx.Rollback()
	saved, heartbeat, err := s.insertMonitor(ctx, tx, m, options, access...)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("create monitor commit: %w", err)
	}
	*m = *saved
	if heartbeat != nil {
		*options.Heartbeat = *heartbeat
	}
	return nil
}

// insertMonitor is shared by creation and cloning; its caller owns the writer
// transaction and must not expose output values before committing it.
func (s *SQLStore) insertMonitor(ctx context.Context, tx *sqlTransaction, m *Monitor, options *MonitorCreateOptions, access ...MonitorAccess) (*Monitor, *Heartbeat, error) {
	if options != nil {
		if err := validateMonitorCreateOptions(m, *options); err != nil {
			return nil, nil, err
		}
	}
	if !allowedMonitorDestination(0, m.GroupID, access) {
		return nil, nil, sql.ErrNoRows
	}
	m = copyMonitorSnapshot(m)
	if m.Settings == nil {
		m.Settings = json.RawMessage("{}")
	}
	if m.Assertions == nil {
		m.Assertions = json.RawMessage("[]")
	}
	settings, err := s.encryptSettings(string(m.Settings))
	if err != nil {
		return nil, nil, fmt.Errorf("encrypt settings: %w", err)
	}
	return s.insertPreparedMonitor(ctx, tx, m, settings, options)
}

// insertPreparedMonitor writes a private, validated snapshot using ciphertext
// prepared before any configuration replacement. The caller owns the transaction
// and must expose neither the monitor nor fresh heartbeat token before commit.
func (s *SQLStore) insertPreparedMonitor(ctx context.Context, tx *sqlTransaction, m *Monitor, settings string, options *MonitorCreateOptions) (*Monitor, *Heartbeat, error) {
	if options != nil {
		if err := validateMonitorCreateOptions(m, *options); err != nil {
			return nil, nil, err
		}
	}
	if err := checkMonitorGroup(ctx, tx, m.GroupID); err != nil {
		return nil, nil, err
	}
	if err := checkMonitorProxy(ctx, tx, m); err != nil {
		return nil, nil, err
	}
	tags, _ := json.Marshal(m.Tags)
	now := formatTime(time.Now())

	var groupID any
	if m.GroupID != nil {
		groupID = *m.GroupID
	}
	var proxyID any
	if m.ProxyID != nil {
		proxyID = *m.ProxyID
	}
	var escalationPolicyID any
	if m.EscalationPolicyID != nil {
		escalationPolicyID = *m.EscalationPolicyID
	}
	id, err := insertID(ctx, tx,
		`INSERT INTO monitors (name, description, type, target, interval_secs, timeout_secs, enabled, tags, settings, assertions, track_changes, failure_threshold, success_threshold, upside_down, agent_enabled, resend_interval, sla_target, anomaly_sensitivity, group_id, proxy_id, escalation_policy_id, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.Name, m.Description, m.Type, m.Target, m.Interval, m.Timeout, boolToInt(m.Enabled),
		string(tags), settings, string(m.Assertions), boolToInt(m.TrackChanges),
		m.FailureThreshold, m.SuccessThreshold, boolToInt(m.UpsideDown), boolToInt(m.AgentEnabled), m.ResendInterval, m.SLATarget, m.AnomalySensitivity, groupID, proxyID, escalationPolicyID, now, now,
	)
	if err != nil {
		return nil, nil, monitorRelationError(err)
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO monitor_status (monitor_id, status) VALUES (?, 'pending')`, id); err != nil {
		return nil, nil, err
	}
	var heartbeat *Heartbeat
	if options != nil {
		created := *m
		created.ID = id
		if err := replaceMonitorRelations(ctx, tx, &created, MonitorRelationChanges{Notifications: true, Tags: true, Agents: true}); err != nil {
			return nil, nil, err
		}
		if options.Heartbeat != nil {
			copy := *options.Heartbeat
			heartbeat = &copy
			heartbeat.MonitorID, heartbeat.Status, heartbeat.LastPingAt = id, "pending", nil
			if err := createHeartbeat(ctx, tx, heartbeat); err != nil {
				return nil, nil, err
			}
		}
	}

	if err := tx.QueryRowContext(ctx, "SELECT config_revision FROM monitors WHERE id=?", id).Scan(&m.ConfigRevision); err != nil {
		return nil, nil, err
	}
	m.ID = id
	m.CreatedAt = parseTime(now)
	m.UpdatedAt = parseTime(now)
	m.LastCheckAt = nil
	m.ConsecFails, m.ConsecSuccesses = 0, 0
	m.Status = "pending"
	if !m.Enabled {
		m.Status = "paused"
	}
	return m, heartbeat, nil
}

const selectMonitorSQL = `SELECT m.id, m.name, m.description, m.type, m.target, m.interval_secs, m.timeout_secs, m.enabled,
		        m.tags, m.settings, m.assertions, m.track_changes, m.failure_threshold, m.success_threshold,
		        m.upside_down, m.agent_enabled, m.resend_interval, m.sla_target, m.anomaly_sensitivity, m.group_id, m.proxy_id, m.escalation_policy_id, m.created_at, m.updated_at,
		        COALESCE(ms.status, 'pending'), ms.last_check_at, COALESCE(ms.consec_fails, 0), COALESCE(ms.consec_successes, 0), m.config_revision
		 FROM monitors m
		 LEFT JOIN monitor_status ms ON ms.monitor_id = m.id`

func (s *SQLStore) GetMonitor(ctx context.Context, id int64, access ...MonitorAccess) (*Monitor, error) {
	clause, args := monitorAccessSQL("m", access)
	args = append([]any{id}, args...)
	row := s.readDB.QueryRowContext(ctx, selectMonitorSQL+` WHERE m.id = ?`+clause, args...)
	m, err := s.scanMonitor(row)
	if err != nil {
		return nil, err
	}
	return m, nil
}

func (s *SQLStore) ListMonitors(ctx context.Context, f MonitorListFilter, p Pagination) (*PaginatedResult, error) {
	where := "1=1"
	clause, args := monitorAccessSQL("m", f.Access)
	where += clause

	if f.Type != "" {
		where += " AND m.type=?"
		args = append(args, f.Type)
	}
	if f.Search != "" {
		// Search only public names. Matching raw targets would let an ordinary
		// reader probe redacted URI credentials through result counts.
		where += " AND " + s.readDB.dialect.like("m.name", "'%' || ? || '%'")
		args = append(args, f.Search)
	}
	if f.GroupID != nil {
		where += " AND m.group_id=?"
		args = append(args, *f.GroupID)
	}
	if f.TagID != nil {
		where += " AND EXISTS (SELECT 1 FROM monitor_tags WHERE monitor_id=m.id AND tag_id=?)"
		args = append(args, *f.TagID)
	}
	if f.Status == "paused" {
		where += " AND m.enabled=0"
	} else if f.Status != "" {
		where += " AND m.enabled=1 AND COALESCE(ms.status, 'pending')=?"
		args = append(args, f.Status)
	}

	nameOrder := s.readDB.dialect.noCase("m.name") + " ASC"
	orderBy := nameOrder
	switch f.Sort {
	case "status":
		orderBy = "COALESCE(ms.status, 'pending') ASC, " + nameOrder
	case "last_check":
		orderBy = "ms.last_check_at DESC NULLS LAST, " + nameOrder
	case "response_time":
		orderBy = "CASE WHEN m.type NOT IN ('manual','heartbeat') AND ms.observation_kind='probe' AND ms.last_check_at IS NOT NULL THEN ms.last_response_time END DESC NULLS LAST, " + nameOrder
	}

	var total int64
	countArgs := make([]any, len(args))
	copy(countArgs, args)
	err := s.readDB.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM monitors m LEFT JOIN monitor_status ms ON ms.monitor_id = m.id WHERE "+where, countArgs...).Scan(&total)
	if err != nil {
		return nil, err
	}

	offset := (p.Page - 1) * p.PerPage
	args = append(args, p.PerPage, offset)
	rows, err := s.readDB.QueryContext(ctx,
		selectMonitorSQL+` WHERE `+where+`
		 ORDER BY `+orderBy+`
		 LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var monitors []*Monitor
	for rows.Next() {
		m, err := s.scanMonitor(rows)
		if err != nil {
			return nil, err
		}
		monitors = append(monitors, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if monitors == nil {
		monitors = []*Monitor{}
	}

	return &PaginatedResult{
		Data:       monitors,
		Total:      total,
		Page:       p.Page,
		PerPage:    p.PerPage,
		TotalPages: int(math.Ceil(float64(total) / float64(p.PerPage))),
	}, nil
}

func (s *SQLStore) UpdateMonitor(ctx context.Context, m *Monitor, access ...MonitorAccess) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	copy := copyMonitorSnapshot(m)
	if err := s.updateMonitor(ctx, tx, copy, access...); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, "SELECT config_revision FROM monitors WHERE id=?", copy.ID).Scan(&copy.ConfigRevision); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	*m = *copy
	return nil
}

func (s *SQLStore) updateMonitor(ctx context.Context, writer *sqlTransaction, m *Monitor, access ...MonitorAccess) error {
	tags, _ := json.Marshal(m.Tags)
	now := formatTime(time.Now())
	var groupID any
	if m.GroupID != nil {
		groupID = *m.GroupID
	}
	var proxyID any
	if m.ProxyID != nil {
		proxyID = *m.ProxyID
	}
	var escalationPolicyID any
	if m.EscalationPolicyID != nil {
		escalationPolicyID = *m.EscalationPolicyID
	}
	settings, err := s.encryptSettings(string(m.Settings))
	if err != nil {
		return fmt.Errorf("encrypt settings: %w", err)
	}
	clause, accessArgs := monitorAccessSQL("", access)
	destinationClause, destinationArgs := monitorDestinationSQL(&monitorDestination{groupID: m.GroupID}, access)
	clause += destinationClause
	accessArgs = append(accessArgs, destinationArgs...)
	if m.GroupID != nil || m.ProxyID != nil {
		if len(access) > 0 {
			// Preserve scoped not-found behavior before reporting an invalid
			// destination; the transaction prevents either decision going stale.
			var id int64
			if err := writer.QueryRowContext(ctx, "SELECT id FROM monitors WHERE id=?"+clause, append([]any{m.ID}, accessArgs...)...).Scan(&id); err != nil {
				return err
			}
		}
		if err := checkMonitorGroup(ctx, writer, m.GroupID); err != nil {
			return err
		}
		if err := checkMonitorProxy(ctx, writer, m); err != nil {
			return err
		}
	}
	if m.Enabled {
		if err := resumeHeartbeats(ctx, writer, "id=?"+clause, append([]any{m.ID}, accessArgs...)); err != nil {
			return err
		}
	}
	changed, err := s.responseChanged(ctx, writer, m)
	if err != nil {
		return err
	}
	args := []any{
		m.Name, m.Description, m.Type, m.Target, m.Interval, m.Timeout, boolToInt(m.Enabled),
		string(tags), settings, string(m.Assertions), boolToInt(m.TrackChanges),
		m.FailureThreshold, m.SuccessThreshold, boolToInt(m.UpsideDown), boolToInt(m.AgentEnabled), m.ResendInterval, m.SLATarget, m.AnomalySensitivity, groupID, proxyID, escalationPolicyID, now, m.ID,
	}
	result, err := writer.ExecContext(ctx,
		`UPDATE monitors SET name=?, description=?, type=?, target=?, interval_secs=?, timeout_secs=?, enabled=?,
		 tags=?, settings=?, assertions=?, track_changes=?, failure_threshold=?, success_threshold=?,
		 upside_down=?, agent_enabled=?, resend_interval=?, sla_target=?, anomaly_sensitivity=?, group_id=?, proxy_id=?, escalation_policy_id=?, updated_at=?
		 WHERE id=?`+clause, append(args, accessArgs...)...)
	if err := scopedMutationResult(result, err, access); err != nil {
		return monitorRelationError(err)
	}
	if changed {
		for _, statement := range []string{"DELETE FROM monitor_certificates WHERE monitor_id=?", "UPDATE monitor_status SET last_body_hash='' WHERE monitor_id=?"} {
			if _, err := writer.ExecContext(ctx, statement, m.ID); err != nil {
				return err
			}
		}
	}
	if err := setHeartbeatGrace(ctx, writer, m); err != nil {
		return err
	}
	m.UpdatedAt = parseTime(now)
	return nil
}

// responseChanged reports whether saving m may lead its checks to another
// certificate or response, which makes comparing with the last one pointless.
// Any setting may: the method, headers, body and credentials all can.
func (s *SQLStore) responseChanged(ctx context.Context, tx *sqlTransaction, m *Monitor) (bool, error) {
	var kind, target, settings string
	var proxyID sql.NullInt64
	err := tx.QueryRowContext(ctx, "SELECT type, target, settings, proxy_id FROM monitors WHERE id=?", m.ID).Scan(&kind, &target, &settings, &proxyID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	sameProxy := proxyID.Valid == (m.ProxyID != nil) && (m.ProxyID == nil || proxyID.Int64 == *m.ProxyID)
	if kind != m.Type || target != m.Target || !sameProxy {
		return true, nil
	}
	settings, err = s.decryptSettings(settings)
	return err != nil || !sameJSON([]byte(settings), m.Settings), nil
}

// sameJSON ignores formatting, as a form may save what it shows in another order.
func sameJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return bytes.Equal(a, b)
	}
	return reflect.DeepEqual(x, y)
}

func (s *SQLStore) DeleteMonitor(ctx context.Context, id int64, access ...MonitorAccess) error {
	if err := s.deleteMonitorHistory(ctx, []int64{id}, access); err != nil {
		return err
	}
	_, err := s.deleteMonitors(ctx, []int64{id}, access)
	if len(access) == 0 && errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func (s *SQLStore) deleteMonitors(ctx context.Context, ids []int64, access []MonitorAccess) (int64, error) {
	forget := func(ctx context.Context, tx *sqlTransaction, _ string, _ []any) error {
		return s.forgetMonitors(ctx, tx, func(id int64) bool { return slices.Contains(ids, id) })
	}
	return s.mutateMonitorSet(ctx, ids, access, nil, forget, "DELETE FROM monitors", nil)
}

func (s *SQLStore) SetMonitorEnabled(ctx context.Context, id int64, enabled bool, access ...MonitorAccess) error {
	_, err := s.BulkSetMonitorsEnabled(ctx, []int64{id}, enabled, access...)
	if len(access) == 0 && errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func (s *SQLStore) BulkSetMonitorsEnabled(ctx context.Context, ids []int64, enabled bool, access ...MonitorAccess) (int64, error) {
	var prepare monitorSetPreparation
	if enabled {
		prepare = resumeHeartbeats
	}
	return s.mutateMonitorSet(ctx, ids, access, nil, prepare, "UPDATE monitors SET enabled=?, updated_at=?", []any{boolToInt(enabled), formatTime(time.Now())})
}

func (s *SQLStore) BulkDeleteMonitors(ctx context.Context, ids []int64, access ...MonitorAccess) (int64, error) {
	if err := s.deleteMonitorHistory(ctx, ids, access); err != nil {
		return 0, err
	}
	return s.deleteMonitors(ctx, ids, access)
}

// deleteMonitorHistory deletes what grows with every check in small writes,
// so that deleting the monitors next does not hold up everything else. After a
// failure part of the history is gone and deleting again finishes the job.
func (s *SQLStore) deleteMonitorHistory(ctx context.Context, ids []int64, access []MonitorAccess) error {
	for _, id := range ids {
		if ok, err := s.MonitorMatchesAccess(ctx, id, access...); err != nil {
			return err
		} else if !ok && len(access) > 0 {
			return sql.ErrNoRows
		}
	}
	for _, id := range ids {
		for _, table := range []string{"check_results", "content_changes"} {
			if _, err := s.deleteInBatches(ctx, table, "monitor_id=?", id); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *SQLStore) BulkSetMonitorGroup(ctx context.Context, ids []int64, groupID *int64, access ...MonitorAccess) (int64, error) {
	var gid any
	if groupID != nil {
		gid = *groupID
	}
	return s.mutateMonitorSet(ctx, ids, access, &monitorDestination{groupID: groupID}, nil, "UPDATE monitors SET group_id=?, updated_at=?", []any{gid, formatTime(time.Now())})
}

func bulkArgs(ids []int64) (string, []any) {
	placeholders := make([]byte, 0, len(ids)*2)
	args := make([]any, len(ids))
	for i, id := range ids {
		if i > 0 {
			placeholders = append(placeholders, ',')
		}
		placeholders = append(placeholders, '?')
		args[i] = id
	}
	return string(placeholders), args
}

func (s *SQLStore) GetAllEnabledMonitors(ctx context.Context) ([]*Monitor, error) {
	rows, err := s.readDB.QueryContext(ctx,
		selectMonitorSQL+` WHERE m.enabled = 1 ORDER BY m.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var monitors []*Monitor
	for rows.Next() {
		m, err := s.scanMonitor(rows)
		if err != nil {
			if m != nil && s.skipUnreadable(m.ID, err) {
				continue
			}
			return nil, err
		}
		monitors = append(monitors, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return monitors, nil
}

func (s *SQLStore) GetMonitorStatus(ctx context.Context, monitorID int64) (*MonitorStatus, error) {
	var ms MonitorStatus
	var lastCheck, baselineUpdated sql.NullString
	err := s.readDB.QueryRowContext(ctx,
		`SELECT monitor_id, status, last_check_at, consec_fails, consec_successes, last_body_hash,
		        last_response_time, baseline_avg, baseline_stddev, baseline_updated_at, config_revision, observation_kind
		 FROM monitor_status WHERE monitor_id=?`, monitorID).
		Scan(&ms.MonitorID, &ms.Status, &lastCheck, &ms.ConsecFails, &ms.ConsecSuccesses, &ms.LastBodyHash,
			&ms.ResponseTime, &ms.BaselineAvg, &ms.BaselineStddev, &baselineUpdated, &ms.ConfigRevision, &ms.ObservationKind)
	if err != nil {
		return nil, err
	}
	ms.LastCheckAt = parseTimePtr(lastCheck)
	ms.BaselineUpdatedAt = parseTimePtr(baselineUpdated)
	return &ms, nil
}

func (s *SQLStore) UpsertMonitorStatus(ctx context.Context, st *MonitorStatus) error {
	return upsertMonitorStatus(ctx, s.writeDB, st)
}

func upsertMonitorStatus(ctx context.Context, writer monitorWriteExecutor, st *MonitorStatus) error {
	kind := st.ObservationKind
	if kind == "" {
		kind = ObservationUnknown
	}
	var lastCheck string
	if st.LastCheckAt != nil {
		lastCheck = formatTime(*st.LastCheckAt)
	}
	_, err := writer.ExecContext(ctx,
		`INSERT INTO monitor_status (monitor_id, status, last_check_at, consec_fails, consec_successes, last_body_hash, last_response_time, config_revision, observation_kind)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(monitor_id) DO UPDATE SET
		   status=excluded.status, last_check_at=excluded.last_check_at,
		   consec_fails=excluded.consec_fails, consec_successes=excluded.consec_successes,
		   last_body_hash=excluded.last_body_hash,
		   baseline_avg=CASE WHEN monitor_status.observation_kind!='probe' AND excluded.observation_kind='probe' THEN 0 ELSE monitor_status.baseline_avg END,
		   baseline_stddev=CASE WHEN monitor_status.observation_kind!='probe' AND excluded.observation_kind='probe' THEN 0 ELSE monitor_status.baseline_stddev END,
		   baseline_updated_at=CASE WHEN monitor_status.observation_kind!='probe' AND excluded.observation_kind='probe' THEN NULL ELSE monitor_status.baseline_updated_at END,
		   last_response_time=excluded.last_response_time, config_revision=excluded.config_revision, observation_kind=excluded.observation_kind`,
		st.MonitorID, st.Status, nullStr(lastCheck), st.ConsecFails, st.ConsecSuccesses, st.LastBodyHash, st.ResponseTime, st.ConfigRevision, kind)
	return err
}

func (s *SQLStore) UpdateBaseline(ctx context.Context, monitorID int64, avg, stddev float64) error {
	_, err := s.writeDB.ExecContext(ctx,
		`UPDATE monitor_status SET baseline_avg=?, baseline_stddev=?, baseline_updated_at=?
		 WHERE monitor_id=?`,
		avg, stddev, formatTime(time.Now().UTC()), monitorID)
	return err
}

func (s *SQLStore) GetResponseTimeStats(ctx context.Context, monitorID int64, from time.Time) (avg, stddev float64, count int64, err error) {
	err = s.readDB.QueryRowContext(ctx,
		`SELECT COALESCE(AVG(response_time), 0), COALESCE(
			CASE WHEN COUNT(*) > 1 THEN
				SQRT(SUM((response_time - sub.a) * (response_time - sub.a)) / (COUNT(*) - 1))
			ELSE 0 END, 0), COUNT(*)
		 FROM check_results,
		      (SELECT AVG(response_time) AS a FROM check_results WHERE monitor_id=? AND observation_kind='probe' AND status='up' AND created_at>=?) sub
		 WHERE monitor_id=? AND observation_kind='probe' AND status='up' AND created_at>=?`,
		monitorID, formatTime(from), monitorID, formatTime(from)).
		Scan(&avg, &stddev, &count)
	return
}

// InsertCheckResult is a trusted probe-fixture insertion path. Runtime checks
// use RecordMonitorCheck; manual transitions have a separate insertion method.
// Incoming observation kinds are never trusted.
func (s *SQLStore) InsertCheckResult(ctx context.Context, r *CheckResult) error {
	return insertCheckResult(ctx, s.writeDB, r)
}

func insertCheckResult(ctx context.Context, writer monitorWriteExecutor, r *CheckResult) error {
	var certExpiry string
	if r.CertExpiry != nil {
		certExpiry = formatTime(*r.CertExpiry)
	}
	now := formatTime(time.Now())
	id, err := insertID(ctx, writer,
		`INSERT INTO check_results (monitor_id, status, response_time, status_code, message, headers, body, body_hash, cert_expiry, cert_fingerprint, dns_records, agent_id, created_at, observation_kind)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'probe')`,
		r.MonitorID, r.Status, r.ResponseTime, r.StatusCode, r.Message, r.Headers,
		r.Body, r.BodyHash, nullStr(certExpiry), r.CertFingerprint, r.DNSRecords, r.AgentID, now)
	if err != nil {
		return err
	}
	r.ID = id
	r.CreatedAt = parseTime(now)
	r.ObservationKind = ObservationProbe
	return nil
}

func (s *SQLStore) GetMonitorSparklines(ctx context.Context, monitorIDs []int64, n int, access ...MonitorAccess) (map[int64][]*SparklinePoint, error) {
	result := make(map[int64][]*SparklinePoint, len(monitorIDs))
	if len(monitorIDs) == 0 || n <= 0 {
		return result, nil
	}

	// One indexed LIMIT query per monitor reads only the n newest rows. A single
	// ROW_NUMBER() query over all monitors would number every retained row.
	clause, args := monitorOwnerAccessSQL("monitor_id", access)
	stmt, err := s.readDB.PrepareContext(ctx,
		`SELECT status, response_time FROM check_results
		 WHERE monitor_id=? AND observation_kind='probe' AND EXISTS (SELECT 1 FROM monitors m WHERE m.id=check_results.monitor_id AND m.type NOT IN ('manual','heartbeat'))`+clause+` ORDER BY created_at DESC, id DESC LIMIT ?`)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()

	for _, id := range monitorIDs {
		if _, done := result[id]; done {
			continue
		}
		rows, err := stmt.QueryContext(ctx, append(append([]any{id}, args...), n)...)
		if err != nil {
			return nil, err
		}
		var points []*SparklinePoint
		for rows.Next() {
			var p SparklinePoint
			if err := rows.Scan(&p.Status, &p.ResponseTime); err != nil {
				rows.Close()
				return nil, err
			}
			points = append(points, &p)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		if len(points) == 0 {
			continue
		}
		slices.Reverse(points) // oldest first
		result[id] = points
	}
	return result, nil
}

func (s *SQLStore) GetMonitorNotificationChannelIDs(ctx context.Context, monitorID int64, access ...MonitorAccess) ([]int64, error) {
	reader, release, err := s.monitorReader(ctx, monitorID, access...)
	if err != nil {
		return nil, err
	}
	defer release()
	rows, err := reader.QueryContext(ctx,
		`SELECT channel_id FROM monitor_notifications WHERE monitor_id=? ORDER BY channel_id`, monitorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
