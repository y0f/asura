package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ErrChannelNeeded refuses to delete a channel that an escalation step or
// rotation cannot do without.
var ErrChannelNeeded = errors.New("give it another channel first")

// ChannelNeededError names what needs the channel. The caller may not be allowed
// to see these names.
type ChannelNeededError struct {
	Policies, Rotations []string
}

func (e *ChannelNeededError) Error() string { return e.Message(true, true) }
func (e *ChannelNeededError) Unwrap() error { return ErrChannelNeeded }

// Message is the error without the names that are not to be shown.
func (e *ChannelNeededError) Message(showPolicies, showRotations bool) string {
	var users []string
	list := func(kind, hidden string, names []string, show bool) {
		if len(names) > 0 && !show {
			users = append(users, hidden)
			return
		}
		for _, name := range names {
			users = append(users, fmt.Sprintf("%s %q", kind, name))
		}
	}
	list("escalation policy", "an escalation policy", e.Policies, showPolicies)
	list("on-call rotation", "an on-call rotation", e.Rotations, showRotations)
	return fmt.Sprintf("this channel is the only one in %s: %v", strings.Join(users, ", "), ErrChannelNeeded)
}

// CleanReferences removes IDs of deleted objects from the columns that have no
// foreign key. Earlier versions left them behind, and they block the export.
func (s *SQLStore) CleanReferences(ctx context.Context) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	missing := func(table string) (func(int64) bool, error) {
		rows, err := tx.QueryContext(ctx, "SELECT id FROM "+table)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		known := map[int64]bool{}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			known[id] = true
		}
		return func(id int64) bool { return !known[id] }, rows.Err()
	}
	if _, err := tx.ExecContext(ctx, `UPDATE monitors SET group_id=NULL
		WHERE group_id IS NOT NULL AND group_id NOT IN (SELECT id FROM monitor_groups)`); err != nil {
		return err
	}
	gone, err := missing("notification_channels")
	if err != nil {
		return err
	}
	if err := s.forgetChannels(ctx, tx, gone, true); err != nil {
		return err
	}
	if gone, err = missing("monitors"); err != nil {
		return err
	}
	if err := s.forgetMonitors(ctx, tx, gone); err != nil {
		return err
	}
	return tx.Commit()
}

// remainingIDs returns the distinct IDs that are not gone.
func remainingIDs(ids []int64, gone func(int64) bool) []int64 {
	kept := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id > 0 && !gone(id) && !slices.Contains(kept, id) {
			kept = append(kept, id)
		}
	}
	return kept
}

// forgetChannels refuses to leave an escalation step or a rotation without
// channels. With repair set it deletes them instead: they already reach nobody.
func (s *SQLStore) forgetChannels(ctx context.Context, tx *sqlTransaction, gone func(int64) bool, repair bool) error {
	policies, err := s.forgetStepChannels(ctx, tx, gone, repair)
	if err != nil {
		return err
	}
	rotations, err := s.forgetRotationChannels(ctx, tx, gone, repair)
	if err != nil {
		return err
	}
	if len(policies) == 0 && len(rotations) == 0 {
		return nil
	}
	return &ChannelNeededError{Policies: policies, Rotations: rotations}
}

// forgetStepChannels returns the policies with a step that needs a gone channel.
func (s *SQLStore) forgetStepChannels(ctx context.Context, tx *sqlTransaction, gone func(int64) bool, repair bool) (needed []string, err error) {
	policies, err := escalationPolicyNames(ctx, tx)
	if err != nil {
		return nil, err
	}
	steps, err := s.readableSteps(ctx, tx)
	if err != nil {
		return nil, err
	}
	position, dropped := map[int64]int{}, map[int64]bool{}
	for _, step := range steps {
		policy := step.PolicyID
		kept := remainingIDs(step.NotificationChannelIDs, gone)
		switch {
		case slices.Equal(kept, step.NotificationChannelIDs):
		case len(kept) > 0:
			list, _ := json.Marshal(kept)
			if _, err := tx.ExecContext(ctx, "UPDATE escalation_policy_steps SET notification_channel_ids=? WHERE id=?", string(list), step.ID); err != nil {
				return nil, err
			}
		case !repair:
			if name := policies[policy]; !slices.Contains(needed, name) {
				needed = append(needed, name)
			}
		default:
			if _, err := tx.ExecContext(ctx, "DELETE FROM escalation_policy_steps WHERE id=?", step.ID); err != nil {
				return nil, err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE escalation_states SET current_step=current_step-1 WHERE policy_id=? AND current_step>?", policy, position[policy]); err != nil {
				return nil, err
			}
			s.logCleaned("escalation step deleted: its channels no longer exist", "policy_id", policy, "policy", policies[policy])
			dropped[policy] = true
			continue
		}
		position[policy]++
	}
	for policy := range dropped {
		if position[policy] > 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM escalation_policies WHERE id=?", policy); err != nil {
			return nil, err
		}
		s.logCleaned("escalation policy deleted: none of its channels exist", "policy_id", policy, "policy", policies[policy])
	}
	return needed, nil
}

func escalationPolicyNames(ctx context.Context, tx *sqlTransaction) (map[int64]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,name FROM escalation_policies")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := map[int64]string{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		names[id] = name
	}
	return names, rows.Err()
}

// readableSteps counts a step whose list cannot be read as one to leave alone,
// so that a damaged row neither stops the server nor blocks a delete.
func (s *SQLStore) readableSteps(ctx context.Context, tx *sqlTransaction) ([]*EscalationPolicyStep, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,policy_id,notification_channel_ids FROM escalation_policy_steps ORDER BY policy_id,step_order,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var steps []*EscalationPolicyStep
	for rows.Next() {
		var step EscalationPolicyStep
		var list string
		if err := rows.Scan(&step.ID, &step.PolicyID, &list); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(list), &step.NotificationChannelIDs); err != nil {
			step.NotificationChannelIDs = nil
			s.logCleaned("escalation step skipped: its channel list cannot be read", "step_id", step.ID)
		}
		steps = append(steps, &step)
	}
	return steps, rows.Err()
}

// forgetRotationChannels returns the rotations that need a gone channel.
func (s *SQLStore) forgetRotationChannels(ctx context.Context, tx *sqlTransaction, gone func(int64) bool, repair bool) (needed []string, err error) {
	rotations, err := s.readableRotations(ctx, tx)
	if err != nil {
		return nil, err
	}
	for _, r := range rotations {
		kept := remainingIDs(r.ChannelIDs, gone)
		override := r.OverrideChannelID
		if override != nil && gone(*override) {
			override = nil
		}
		// An override still reaches someone.
		if repair && len(kept) == 0 && override != nil {
			kept = []int64{*override}
		}
		switch {
		case slices.Equal(kept, r.ChannelIDs) && override == r.OverrideChannelID:
			continue
		case len(kept) > 0 || len(r.ChannelIDs) == 0:
		case !repair:
			needed = append(needed, r.Name)
			continue
		default:
			if _, err := tx.ExecContext(ctx, "DELETE FROM on_call_rotations WHERE id=?", r.ID); err != nil {
				return nil, err
			}
			s.logCleaned("on-call rotation deleted: none of its channels exist", "rotation_id", r.ID, "rotation", r.Name)
			continue
		}
		// Whoever is on call stays on call; a removed one hands over to the next.
		index := 0
		if len(kept) > 0 {
			index = len(remainingIDs(r.ChannelIDs[:r.CurrentIndex], gone)) % len(kept)
		}
		if override == nil {
			r.OverrideUntil = nil
		}
		list, _ := json.Marshal(kept)
		if _, err := tx.ExecContext(ctx, `UPDATE on_call_rotations SET channel_ids=?, current_index=?, period_started_at=?,
			override_channel_id=?, override_until=? WHERE id=?`,
			string(list), index, formatTime(r.PeriodStartedAt), override, rotationOverrideUntil(r), r.ID); err != nil {
			return nil, err
		}
	}
	return needed, nil
}

func (s *SQLStore) readableRotations(ctx context.Context, tx *sqlTransaction) ([]*OnCallRotation, error) {
	rows, err := tx.QueryContext(ctx, "SELECT "+rotationColumns+" FROM on_call_rotations ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := time.Now()
	var rotations []*OnCallRotation
	for rows.Next() {
		r, err := scanRotation(rows, now)
		if err != nil {
			s.logCleaned("on-call rotation skipped: it cannot be read")
			continue
		}
		rotations = append(rotations, r)
	}
	return rotations, rows.Err()
}

// forgetMonitors deletes a maintenance window with its last monitor, because an
// empty list would cover every monitor.
func (s *SQLStore) forgetMonitors(ctx context.Context, tx *sqlTransaction, gone func(int64) bool) error {
	type window struct {
		id         int64
		name, list string
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,name,monitor_ids FROM maintenance_windows ORDER BY id")
	if err != nil {
		return err
	}
	defer rows.Close()
	var windows []window
	for rows.Next() {
		var w window
		if err := rows.Scan(&w.id, &w.name, &w.list); err != nil {
			return err
		}
		windows = append(windows, w)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, w := range windows {
		var ids []int64
		if err := json.Unmarshal([]byte(w.list), &ids); err != nil {
			s.logCleaned("maintenance window skipped: its monitor list cannot be read", "window_id", w.id)
			continue
		}
		kept := remainingIDs(ids, gone)
		if slices.Equal(kept, ids) {
			continue
		}
		if len(kept) == 0 {
			if err := s.deleteMaintenance(ctx, tx, "id=?", []any{w.id}); err != nil {
				return err
			}
			s.logCleaned("maintenance window deleted with its last monitor", "window_id", w.id, "window", w.name)
			continue
		}
		list, _ := json.Marshal(kept)
		if _, err := tx.ExecContext(ctx, "UPDATE maintenance_windows SET monitor_ids=? WHERE id=?", string(list), w.id); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLStore) logCleaned(message string, args ...any) {
	if s.logger != nil {
		s.logger.Warn(message, args...)
	}
}
