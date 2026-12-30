package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// EscalationStepAlert is the escalation step to announce, numbered from one.
type EscalationStepAlert struct {
	Number, Total int
	ChannelIDs    []int64
	MinSeverity   string
}

func (s *SQLStore) ListPendingIncidentIDs(ctx context.Context, afterID int64, limit int) ([]int64, error) {
	// Match the partial index, then exclude acknowledged incidents unless they got worse.
	rows, err := s.readDB.QueryContext(ctx, `SELECT id FROM incidents
		WHERE status IN ('open','acknowledged')
		AND (announcement_pending=1 OR escalation_pending=1 OR severity_pending=1)
		AND (status='open' OR severity_pending=1)
		AND id>? ORDER BY id LIMIT ?`, afterID, limit)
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

// AdvanceEscalation advances or ends the chain and reports whether the step
// fired. A step below its minimum severity advances silently. A paused monitor
// or stale state leaves the chain unchanged.
func (s *SQLStore) AdvanceEscalation(ctx context.Context, state, next *EscalationState, step EscalationStepAlert) (bool, error) {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	inc, err := incidentByIDTx(ctx, tx, state.IncidentID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if inc.Status != "open" {
		return false, nil
	}
	var watched bool
	if err := tx.QueryRowContext(ctx, "SELECT enabled=1 FROM monitors WHERE id=?", inc.MonitorID).Scan(&watched); err != nil || !watched {
		return false, err
	}
	const unchanged = " WHERE id=? AND current_step=? AND next_fire_at=?"
	guard := []any{state.ID, state.CurrentStep, formatTime(state.NextFireAt)}
	var result sql.Result
	if next == nil {
		result, err = tx.ExecContext(ctx, "DELETE FROM escalation_states"+unchanged, guard...)
	} else {
		result, err = tx.ExecContext(ctx, "UPDATE escalation_states SET current_step=?, next_fire_at=?"+unchanged,
			append([]any{next.CurrentStep, formatTime(next.NextFireAt)}, guard...)...)
	}
	if err != nil {
		return false, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	// Use the severity read under the writer lock. It may have changed since
	// the runner looked up the incident.
	if !SeverityAtLeast(inc.Severity, step.MinSeverity) {
		return false, tx.Commit()
	}
	event := incidentEvent(EventIncidentEscalated, fmt.Sprintf("escalated:%d:%s", step.Number, formatTime(state.NextFireAt)), inc)
	event.supersedes = fmt.Sprintf("incident:%d:escalated:%d:", inc.ID, step.Number)
	event.Payload.EscalationStep, event.Payload.EscalationTotal = step.Number, step.Total
	event.Payload.EscalationMinSeverity = step.MinSeverity
	event.ChannelIDs = append([]int64{}, step.ChannelIDs...)
	if err := s.enqueueEvent(ctx, tx, event); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// PrepareIncidentEscalation acknowledges pending setup in the same transaction
// that creates its state. A nil state means the monitor has no enabled steps.
// A retry cannot restart a chain that has already completed and been removed.
func (s *SQLStore) PrepareIncidentEscalation(ctx context.Context, incidentID int64, state *EscalationState) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var pending bool
	if err := tx.QueryRowContext(ctx, "SELECT escalation_pending FROM incidents WHERE id=?", incidentID).Scan(&pending); err != nil {
		return err
	}
	if !pending {
		return nil
	}
	if state != nil {
		_, err := tx.ExecContext(ctx, `INSERT INTO escalation_states
			(incident_id, policy_id, current_step, next_fire_at, started_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(incident_id) DO NOTHING`, incidentID, state.PolicyID, state.CurrentStep,
			formatTime(state.NextFireAt), formatTime(time.Now()))
		if err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE incidents SET escalation_pending=0 WHERE id=?", incidentID); err != nil {
		return err
	}
	return tx.Commit()
}
