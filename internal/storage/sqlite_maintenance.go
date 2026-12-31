package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/y0f/asura/v4/internal/cron"
)

func (s *SQLStore) CreateMaintenanceWindow(ctx context.Context, mw *MaintenanceWindow, access ...MonitorAccess) error {
	monitorIDs, _ := json.Marshal(mw.MonitorIDs)
	now := formatTime(time.Now())
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := checkMaintenanceTargets(ctx, tx, mw.MonitorIDs, access); err != nil {
		return err
	}
	id, err := insertID(ctx, tx,
		`INSERT INTO maintenance_windows (name, monitor_ids, start_time, end_time, recurring, cron_expr, time_zone, active, show_on_status_pages, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		mw.Name, string(monitorIDs), formatTime(mw.StartTime), formatTime(mw.EndTime), mw.Recurring, mw.CronExpr, mw.TimeZone, boolToInt(mw.Active), boolToInt(mw.ShowOnStatusPages), now, now)
	if err != nil {
		return err
	}
	if mw.switchedOn() {
		created := *mw
		created.ID = id
		if err := s.enqueueEvent(ctx, tx, maintenanceEvent(&created)); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	mw.ID = id
	mw.CreatedAt = parseTime(now)
	mw.UpdatedAt = parseTime(now)
	return nil
}

func scanMaintenanceWindow(scan func(dest ...any) error) (*MaintenanceWindow, error) {
	var mw MaintenanceWindow
	var monitorIDsStr, startTime, endTime, createdAt, updatedAt string
	if err := scan(&mw.ID, &mw.Name, &monitorIDsStr, &startTime, &endTime, &mw.Recurring, &mw.CronExpr, &mw.TimeZone, &mw.Active, &mw.ShowOnStatusPages, &createdAt, &updatedAt); err != nil {
		return nil, err
	}
	mw.StartTime = parseTime(startTime)
	mw.EndTime = parseTime(endTime)
	mw.CreatedAt = parseTime(createdAt)
	mw.UpdatedAt = parseTime(updatedAt)
	if err := json.Unmarshal([]byte(monitorIDsStr), &mw.MonitorIDs); err != nil {
		return nil, fmt.Errorf("decode maintenance monitor IDs: %w", err)
	}
	return &mw, nil
}

const mwColumns = `id, name, monitor_ids, start_time, end_time, recurring, cron_expr, time_zone, active, show_on_status_pages, created_at, updated_at`

func (s *SQLStore) GetMaintenanceWindow(ctx context.Context, id int64, access ...MonitorAccess) (*MaintenanceWindow, error) {
	clause, args := s.readDB.dialect.maintenanceAccessSQL(access)
	row := s.readDB.QueryRowContext(ctx,
		`SELECT `+mwColumns+` FROM maintenance_windows WHERE id=?`+clause, append([]any{id}, args...)...)
	return scanMaintenanceWindow(row.Scan)
}

func (s *SQLStore) ListMaintenanceWindows(ctx context.Context, access ...MonitorAccess) ([]*MaintenanceWindow, error) {
	clause, args := s.readDB.dialect.maintenanceAccessSQL(access)
	rows, err := s.readDB.QueryContext(ctx,
		`SELECT `+mwColumns+` FROM maintenance_windows WHERE 1=1`+clause+` ORDER BY start_time DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var windows []*MaintenanceWindow
	for rows.Next() {
		mw, err := scanMaintenanceWindow(rows.Scan)
		if err != nil {
			return nil, err
		}
		windows = append(windows, mw)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if windows == nil {
		windows = []*MaintenanceWindow{}
	}
	return windows, nil
}

func (s *SQLStore) DeleteMaintenanceWindow(ctx context.Context, id int64, access ...MonitorAccess) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	clause, args := s.readDB.dialect.maintenanceAccessSQL(access)
	err = s.deleteMaintenance(ctx, tx, "id=?"+clause, append([]any{id}, args...))
	if errors.Is(err, sql.ErrNoRows) && len(access) == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// deleteMaintenance also ends a window that is switched on, so an alert about
// its start does not stay open.
func (s *SQLStore) deleteMaintenance(ctx context.Context, tx *sqlTransaction, where string, args []any) error {
	var mw MaintenanceWindow
	var active int
	if err := tx.QueryRowContext(ctx, "DELETE FROM maintenance_windows WHERE "+where+" RETURNING id,name,recurring,active", args...).
		Scan(&mw.ID, &mw.Name, &mw.Recurring, &active); err != nil {
		return err
	}
	mw.Active = active != 0
	if !mw.switchedOn() {
		return nil
	}
	mw.Active = false
	return s.enqueueEvent(ctx, tx, maintenanceEvent(&mw))
}

func (s *SQLStore) IsMonitorInMaintenance(ctx context.Context, monitorID int64, at time.Time) (bool, error) {
	return monitorInMaintenance(ctx, s.readDB, monitorID, at)
}

func monitorInMaintenance(ctx context.Context, reader monitorReadQuery, monitorID int64, at time.Time) (bool, error) {
	rows, err := reader.QueryContext(ctx,
		`SELECT `+mwColumns+` FROM maintenance_windows
		 WHERE recurring != '' OR end_time > ? OR active = 1`,
		formatTime(at))
	if err != nil {
		return false, err
	}
	defer rows.Close()

	for rows.Next() {
		mw, err := scanMaintenanceWindow(rows.Scan)
		if err != nil {
			return false, err
		}
		if len(mw.MonitorIDs) > 0 {
			found := false
			for _, id := range mw.MonitorIDs {
				if id == monitorID {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		if isInWindow(mw, at) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// recurringPeriod is period for a window that repeats at mw.StartTime's time of
// day in zone, on each day accepted by onDay. Occurrences that began on earlier
// days are included, so a window that runs past midnight still matches after
// midnight. It also ends at the same time of day, unless a clock that skips an
// hour would shorten it.
func recurringPeriod(mw *MaintenanceWindow, zone *time.Location, at time.Time, notice time.Duration, onDay func(time.Time) bool) (start, end time.Time, ok bool) {
	first := wallTime(mw.StartTime.Truncate(time.Second), zone)
	dur := wallTime(mw.EndTime, zone).Sub(first)
	if dur <= 0 { // Short enough to end in the hour that the clock repeats.
		dur = mw.EndTime.Sub(mw.StartTime)
	}
	if dur <= 0 {
		return start, end, false
	}
	today := wallTime(at, zone)
	h, m, sec := first.Clock()
	occ := time.Date(today.Year(), today.Month(), today.Day(), h, m, sec, 0, time.UTC)
	// One more day back, because a skipped hour can make an occurrence end later.
	for d := -int(dur/(24*time.Hour)) - 2; ; d++ {
		day := occ.AddDate(0, 0, d)
		start, end = fromWallTime(day, zone), fromWallTime(day.Add(dur), zone)
		if end.Sub(start) < dur {
			end = start.Add(dur)
		}
		if day.Equal(first) { // Its times say which pass of a repeated hour is meant.
			start, end = mw.StartTime.Truncate(time.Second), mw.EndTime
		}
		if start.After(at.Add(notice)) {
			return start, end, false
		}
		if end.After(at) && !day.Before(first) && onDay(day) {
			return start, end, true
		}
	}
}

// wallTime returns what a clock in zone shows at t, as a time in UTC.
func wallTime(t time.Time, zone *time.Location) time.Time {
	_, offset := t.In(zone).Zone()
	return t.UTC().Add(time.Duration(offset) * time.Second)
}

// fromWallTime is the reverse of wallTime. A time that the clock shows twice is
// the first of them, and one that it skips is as much later as the clock jumps.
func fromWallTime(wall time.Time, zone *time.Location) time.Time {
	_, before := wall.AddDate(0, 0, -1).In(zone).Zone()
	_, after := wall.AddDate(0, 0, 1).In(zone).Zone()
	early := wall.Add(-time.Duration(before) * time.Second)
	late := wall.Add(-time.Duration(after) * time.Second)
	if !wallTime(early, zone).Equal(wall) && wallTime(late, zone).Equal(wall) {
		return late
	}
	return early
}

func lastDayOfMonth(t time.Time) int {
	return time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func isInWindow(mw *MaintenanceWindow, at time.Time) bool {
	_, _, ok := mw.period(at, 0)
	return ok
}

// zones keeps time zones by name: every check asks for them, and reading one is slow.
var zones sync.Map // map[string]*time.Location

func loadZone(name string) (*time.Location, error) {
	if zone, ok := zones.Load(name); ok {
		return zone.(*time.Location), nil
	}
	zone, err := time.LoadLocation(name)
	if err == nil {
		zones.Store(name, zone)
	}
	return zone, err
}

// occurrenceNotice is longer than the time between two monthly occurrences.
const occurrenceNotice = 63 * 24 * time.Hour

// Occurrence returns the daily, weekly or monthly maintenance in progress, or
// else the next one, to show when it repeats.
func (mw *MaintenanceWindow) Occurrence(at time.Time) (start, end time.Time) {
	if start, end, ok := mw.period(at, occurrenceNotice); ok {
		return start, end
	}
	return mw.StartTime, mw.EndTime
}

// UsualDay returns a start on the usual day of monthly maintenance when the
// given occurrence is on the last day of a shorter month instead.
func (mw *MaintenanceWindow) UsualDay(start, end time.Time) (time.Time, bool) {
	zone, err := loadZone(mw.TimeZone)
	if err != nil || mw.Recurring != "monthly" || start.In(zone).Day() >= mw.StartTime.In(zone).Day() {
		return time.Time{}, false
	}
	usual, _, ok := mw.period(end, occurrenceNotice)
	return usual, ok
}

// period returns the maintenance in progress at the given time, or else the next
// one that starts within notice. Manual maintenance has no start and end.
func (mw *MaintenanceWindow) period(at time.Time, notice time.Duration) (start, end time.Time, ok bool) {
	zone, err := loadZone(mw.TimeZone)
	if err != nil {
		return start, end, false
	}
	switch mw.Recurring {
	case "manual":
		return start, end, mw.Active
	case "cron":
		if mw.CronExpr == "" {
			return start, end, false
		}
		expr, err := cron.Parse(mw.CronExpr)
		if err != nil {
			return start, end, false
		}
		if mw.TimeZone == "" {
			zone = time.Local
		}
		at = at.In(zone)
		// The window covers [fire minute, fire minute + duration).
		dur := mw.EndTime.Sub(mw.StartTime)
		start, ok = expr.Previous(at, dur)
		for next := at.Truncate(time.Minute).Add(time.Minute); !ok && !next.After(at.Add(notice)); next = next.Add(time.Minute) {
			start, ok = next, expr.Matches(next)
		}
		return start, start.Add(dur), ok
	case "daily":
		return recurringPeriod(mw, zone, at, notice, func(time.Time) bool { return true })
	case "weekly":
		wd := mw.StartTime.In(zone).Weekday()
		return recurringPeriod(mw, zone, at, notice, func(d time.Time) bool { return d.Weekday() == wd })
	case "monthly":
		// A month without the day of the first window uses its last day.
		md := mw.StartTime.In(zone).Day()
		return recurringPeriod(mw, zone, at, notice, func(d time.Time) bool { return d.Day() == min(md, lastDayOfMonth(d)) })
	default:
		return mw.StartTime, mw.EndTime, !at.Add(notice).Before(mw.StartTime) && at.Before(mw.EndTime)
	}
}
