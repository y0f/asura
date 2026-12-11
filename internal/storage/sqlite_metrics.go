package storage

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"time"
)

func insertContentChange(ctx context.Context, writer insertIDExecutor, c *ContentChange) error {
	now := formatTime(time.Now())
	id, err := insertID(ctx, writer,
		`INSERT INTO content_changes (monitor_id, old_hash, new_hash, diff, old_body, new_body, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		c.MonitorID, c.OldHash, c.NewHash, c.Diff, c.OldBody, c.NewBody, now)
	if err != nil {
		return err
	}
	c.ID = id
	c.CreatedAt = parseTime(now)
	return nil
}

func (s *SQLStore) ListContentChanges(ctx context.Context, monitorID int64, p Pagination, access ...MonitorAccess) (*PaginatedResult, error) {
	return s.listContentChanges(ctx, monitorID, p, true, access...)
}

func (s *SQLStore) ListContentChangeSummaries(ctx context.Context, monitorID int64, p Pagination, access ...MonitorAccess) (*PaginatedResult, error) {
	return s.listContentChanges(ctx, monitorID, p, false, access...)
}

func (s *SQLStore) listContentChanges(ctx context.Context, monitorID int64, p Pagination, diagnostics bool, access ...MonitorAccess) (*PaginatedResult, error) {
	reader, release, err := s.monitorReader(ctx, monitorID, access...)
	if err != nil {
		return nil, err
	}
	defer release()
	var total int64
	err = reader.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM content_changes WHERE monitor_id=?", monitorID).Scan(&total)
	if err != nil {
		return nil, err
	}

	offset := (p.Page - 1) * p.PerPage
	privateColumns := "old_hash, new_hash, diff"
	if !diagnostics {
		privateColumns = "'', '', ''"
	}
	rows, err := reader.QueryContext(ctx,
		`SELECT id, monitor_id, `+privateColumns+`, created_at
		 FROM content_changes WHERE monitor_id=? ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`,
		monitorID, p.PerPage, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var changes []*ContentChange
	for rows.Next() {
		var c ContentChange
		var createdAt string
		if err := rows.Scan(&c.ID, &c.MonitorID, &c.OldHash, &c.NewHash, &c.Diff, &createdAt); err != nil {
			return nil, err
		}
		c.CreatedAt = parseTime(createdAt)
		changes = append(changes, &c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if changes == nil {
		changes = []*ContentChange{}
	}

	return &PaginatedResult{
		Data:       changes,
		Total:      total,
		Page:       p.Page,
		PerPage:    p.PerPage,
		TotalPages: int(math.Ceil(float64(total) / float64(p.PerPage))),
	}, nil
}

func (s *SQLStore) GetResponseTimeSeries(ctx context.Context, monitorID int64, from, to time.Time, maxPoints int, access ...MonitorAccess) ([]*TimeSeriesPoint, error) {
	rollups := s.GetTimeSeriesFromHourly
	switch span := to.Sub(from); {
	case span <= 7*24*time.Hour:
		return s.rawTimeSeries(ctx, monitorID, from, to, maxPoints, access...)
	case span > 90*24*time.Hour:
		rollups = s.GetTimeSeriesFromDaily
	}
	points, err := rollups(ctx, monitorID, from, to, access...)
	if err != nil || len(points) > 0 {
		return points, err
	}

	// Rollups hold completed hours and days only, so a new monitor has none yet.
	// Its results span a small part of the range: divide only that into points.
	var first string
	if err := s.readDB.QueryRowContext(ctx, `SELECT COALESCE(MIN(created_at), '') FROM check_results
		WHERE monitor_id=? AND observation_kind='probe' AND created_at >= ? AND created_at < ?`,
		monitorID, formatTime(from), formatTime(to)).Scan(&first); err != nil {
		return nil, fmt.Errorf("first check of time series: %w", err)
	}
	if first == "" {
		return []*TimeSeriesPoint{}, nil
	}
	return s.rawTimeSeries(ctx, monitorID, parseTime(first), to, maxPoints, access...)
}

func (s *SQLStore) rawTimeSeries(ctx context.Context, monitorID int64, from, to time.Time, maxPoints int, access ...MonitorAccess) ([]*TimeSeriesPoint, error) {
	reader, release, err := s.monitorReader(ctx, monitorID, access...)
	if err != nil {
		return nil, err
	}
	defer release()
	fromStr := formatTime(from)
	toStr := formatTime(to)
	sampled, err := sampledMonitor(ctx, reader, monitorID)
	if err != nil {
		return nil, err
	}
	if !sampled {
		return []*TimeSeriesPoint{}, nil
	}

	var count int64
	err = reader.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM check_results WHERE monitor_id=? AND observation_kind='probe' AND created_at >= ? AND created_at < ?`,
		monitorID, fromStr, toStr).Scan(&count)
	if err != nil {
		return nil, fmt.Errorf("count time series: %w", err)
	}

	var rows *sql.Rows
	if count <= int64(maxPoints) {
		rows, err = reader.QueryContext(ctx,
			`SELECT created_at, response_time, status
			 FROM check_results
			 WHERE monitor_id=? AND observation_kind='probe' AND created_at >= ? AND created_at < ?
			 ORDER BY created_at ASC, id ASC`,
			monitorID, fromStr, toStr)
	} else {
		bucketSecs := int64(to.Sub(from).Seconds()) / int64(maxPoints)
		if bucketSecs < 1 {
			bucketSecs = 1
		}
		rows, err = reader.QueryContext(ctx,
			`SELECT MIN(created_at) as created_at,
			        `+s.readDB.dialect.integer("AVG(response_time)")+` as response_time,
			        CASE
			            WHEN SUM(CASE WHEN status='down' THEN 1 ELSE 0 END) > 0 THEN 'down'
			            WHEN SUM(CASE WHEN status='degraded' THEN 1 ELSE 0 END) > 0 THEN 'degraded'
			            ELSE 'up'
			        END as status
			 FROM check_results
			 WHERE monitor_id=? AND observation_kind='probe' AND created_at >= ? AND created_at < ?
			 GROUP BY (`+s.readDB.dialect.epochSeconds("created_at")+` / ?)
			 ORDER BY created_at ASC`,
			monitorID, fromStr, toStr, bucketSecs)
	}
	if err != nil {
		return nil, fmt.Errorf("query time series: %w", err)
	}
	defer rows.Close()

	var points []*TimeSeriesPoint
	for rows.Next() {
		var createdAt string
		var rt int64
		var status string
		if err := rows.Scan(&createdAt, &rt, &status); err != nil {
			return nil, fmt.Errorf("scan time series: %w", err)
		}
		t := parseTime(createdAt)
		points = append(points, &TimeSeriesPoint{
			Timestamp:    t.Unix(),
			ResponseTime: rt,
			Status:       status,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate time series: %w", err)
	}
	if points == nil {
		points = []*TimeSeriesPoint{}
	}
	return points, nil
}

func (s *SQLStore) GetLatestResponseTimes(ctx context.Context, access ...MonitorAccess) (map[int64]int64, error) {
	clause, args := monitorAccessSQL("m", access)
	rows, err := s.readDB.QueryContext(ctx,
		`SELECT ms.monitor_id, ms.last_response_time FROM monitor_status ms
		 JOIN monitors m ON m.id = ms.monitor_id WHERE m.type NOT IN ('manual','heartbeat') AND ms.last_check_at IS NOT NULL AND ms.observation_kind='probe'`+clause, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[int64]int64)
	for rows.Next() {
		var monitorID, rt int64
		if err := rows.Scan(&monitorID, &rt); err != nil {
			return nil, err
		}
		result[monitorID] = rt
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *SQLStore) CountMonitorsByStatus(ctx context.Context, access ...MonitorAccess) (up, down, degraded, paused, pending int64, err error) {
	clause, args := monitorAccessSQL("m", access)
	err = s.readDB.QueryRowContext(ctx,
		`SELECT
		   COALESCE(SUM(CASE WHEN m.enabled=1 AND ms.status='up' THEN 1 ELSE 0 END), 0),
		   COALESCE(SUM(CASE WHEN m.enabled=1 AND ms.status='down' THEN 1 ELSE 0 END), 0),
		   COALESCE(SUM(CASE WHEN m.enabled=1 AND ms.status='degraded' THEN 1 ELSE 0 END), 0),
		   COALESCE(SUM(CASE WHEN m.enabled=0 THEN 1 ELSE 0 END), 0),
		   COALESCE(SUM(CASE WHEN m.enabled=1 AND COALESCE(ms.status,'') NOT IN ('up','down','degraded') THEN 1 ELSE 0 END), 0)
		 FROM monitors m
		 LEFT JOIN monitor_status ms ON ms.monitor_id = m.id WHERE 1=1`+clause, args...).
		Scan(&up, &down, &degraded, &paused, &pending)
	return
}
