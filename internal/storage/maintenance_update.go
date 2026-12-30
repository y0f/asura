package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// MaintenanceUpdate runs with the writer transaction held. It must be pure and
// must not perform I/O or call the store. Omitted fields can retain current data.
type MaintenanceUpdate func(current *MaintenanceWindow) (*MaintenanceWindow, error)

type MaintenanceUpdateAccess struct {
	Update []MonitorAccess
	Toggle []MonitorAccess
}

// UpdateMaintenanceWindowWithActions checks each action against the current and
// resulting targets. Changing active state needs toggle authority in addition to
// update authority and queues the matching alert; metadata-only changes do not.
func (s *SQLStore) UpdateMaintenanceWindowWithActions(ctx context.Context, id int64, prepare MaintenanceUpdate, access MaintenanceUpdateAccess) (*MaintenanceWindow, error) {
	if prepare == nil {
		return nil, fmt.Errorf("missing maintenance update")
	}
	if len(access.Update) == 0 {
		access.Update = []MonitorAccess{{}}
	}
	if len(access.Toggle) == 0 {
		access.Toggle = []MonitorAccess{{}}
	}
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	clause, args := s.readDB.dialect.maintenanceAccessSQL(access.Update)
	current, err := scanMaintenanceWindow(tx.QueryRowContext(ctx, "SELECT "+mwColumns+" FROM maintenance_windows WHERE id=?"+clause, append([]any{id}, args...)...).Scan)
	if err != nil {
		return nil, err
	}
	input := *current
	input.MonitorIDs = slices.Clone(current.MonitorIDs)
	candidate, err := prepare(&input)
	if err != nil {
		return nil, err
	}
	if candidate == nil {
		return nil, fmt.Errorf("missing prepared maintenance window")
	}
	next := *candidate
	next.ID = id
	next.MonitorIDs = slices.Clone(candidate.MonitorIDs)
	if err := checkMaintenanceTargets(ctx, tx, next.MonitorIDs, access.Update); err != nil {
		return nil, err
	}
	if next.Active != current.Active || next.switchedOn() != current.switchedOn() {
		if err := checkMaintenanceTargets(ctx, tx, current.MonitorIDs, access.Toggle); err != nil {
			return nil, err
		}
		if err := checkMaintenanceTargets(ctx, tx, next.MonitorIDs, access.Toggle); err != nil {
			return nil, err
		}
	}
	ids, err := json.Marshal(next.MonitorIDs)
	if err != nil {
		return nil, err
	}
	next.CreatedAt = current.CreatedAt
	next.UpdatedAt = parseTime(formatTime(time.Now()))
	result, err := tx.ExecContext(ctx, `UPDATE maintenance_windows SET name=?, monitor_ids=?, start_time=?, end_time=?, recurring=?, cron_expr=?, time_zone=?, active=?, show_on_status_pages=?, updated_at=? WHERE id=?`, next.Name, string(ids), formatTime(next.StartTime), formatTime(next.EndTime), next.Recurring, next.CronExpr, next.TimeZone, boolToInt(next.Active), boolToInt(next.ShowOnStatusPages), formatTime(next.UpdatedAt), id)
	if err != nil {
		return nil, err
	}
	if count, err := result.RowsAffected(); err != nil {
		return nil, err
	} else if count != 1 {
		return nil, sql.ErrNoRows
	}
	if next.switchedOn() != current.switchedOn() {
		if err := s.enqueueEvent(ctx, tx, maintenanceEvent(&next)); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &next, nil
}

// switchedOn reports whether someone started mw. The switch of a window with a
// schedule does nothing.
func (mw *MaintenanceWindow) switchedOn() bool { return mw.Recurring == "manual" && mw.Active }

func maintenanceEvent(mw *MaintenanceWindow) OutboxEvent {
	kind, action := EventMaintenanceEnded, "ended"
	if mw.switchedOn() {
		kind, action = EventMaintenanceStarted, "started"
	}
	return OutboxEvent{
		Key:  fmt.Sprintf("maintenance:%d:%s", mw.ID, newDeliveryID()),
		Type: kind, Payload: OutboxPayload{MaintenanceID: mw.ID, Message: fmt.Sprintf("[MAINTENANCE] %s %s", mw.Name, action)},
	}
}

// FlipMaintenanceWindow changes only active state and returns the current row
// committed by that transition. Empty access denies the operation.
func (s *SQLStore) FlipMaintenanceWindow(ctx context.Context, id int64, access []MonitorAccess) (*MaintenanceWindow, error) {
	return s.UpdateMaintenanceWindowWithActions(ctx, id, func(current *MaintenanceWindow) (*MaintenanceWindow, error) {
		current.Active = !current.Active
		return current, nil
	}, MaintenanceUpdateAccess{Update: access, Toggle: access})
}
