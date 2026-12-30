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

// ErrChannelNeeded refuses to delete a channel that an escalation step, rotation
// or monitor cannot do without.
var ErrChannelNeeded = errors.New("give it another channel first")

// These keep the message short enough for the cookie that carries it to the next
// page. A character takes up to 12 of the 4096 bytes that a browser accepts.
const (
	maxNamesShown = 5
	maxNameShown  = 50
)

// ChannelNeededError names what needs the channel. The caller may not be allowed
// to see the policies and rotations. Monitors holds only those that the caller
// may see; HiddenMonitors says that there are others.
type ChannelNeededError struct {
	Policies, Rotations, Monitors []string
	HiddenMonitors                bool
}

func (e *ChannelNeededError) Error() string { return e.Message(true, true) }
func (e *ChannelNeededError) Unwrap() error { return ErrChannelNeeded }

// Message is the error without the names that are not to be shown.
func (e *ChannelNeededError) Message(showPolicies, showRotations bool) string {
	var users []string
	left := maxNamesShown
	list := func(kind, plural string, names []string) {
		named := min(len(names), left)
		left -= named
		for _, name := range names[:named] {
			if runes := []rune(name); len(runes) > maxNameShown {
				name = string(runes[:maxNameShown-1]) + "…"
			}
			users = append(users, fmt.Sprintf("%s %q", kind, name))
		}
		more := ""
		if named > 0 {
			more = "more "
		}
		switch count := len(names) - named; {
		case count == 1:
			users = append(users, "1 "+more+kind)
		case count > 1:
			users = append(users, fmt.Sprintf("%d %s%s", count, more, plural))
		}
	}
	if showPolicies {
		list("escalation policy", "escalation policies", e.Policies)
	} else if len(e.Policies) > 0 {
		users = append(users, "an escalation policy")
	}
	if showRotations {
		list("on-call rotation", "on-call rotations", e.Rotations)
	} else if len(e.Rotations) > 0 {
		users = append(users, "an on-call rotation")
	}
	list("monitor", "monitors", e.Monitors)
	if e.HiddenMonitors {
		users = append(users, "a monitor you may not see")
	}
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
	if _, err := s.forgetStepChannels(ctx, tx, gone, true); err != nil {
		return err
	}
	if _, err := s.forgetRotationChannels(ctx, tx, gone, true); err != nil {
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

// forgetChannel refuses to leave an escalation step, a rotation or a monitor's
// selection without channels. It runs before the channel is deleted, because
// that also deletes it from the selections.
func (s *SQLStore) forgetChannel(ctx context.Context, tx *sqlTransaction, id int64, access []MonitorAccess) error {
	gone := func(channel int64) bool { return channel == id }
	var needed ChannelNeededError
	var err error
	if needed.Policies, err = s.forgetStepChannels(ctx, tx, gone, false); err != nil {
		return err
	}
	if needed.Rotations, err = s.forgetRotationChannels(ctx, tx, gone, false); err != nil {
		return err
	}
	if needed.Monitors, needed.HiddenMonitors, err = monitorsNeedingChannel(ctx, tx, id, access); err != nil {
		return err
	}
	if len(needed.Policies) == 0 && len(needed.Rotations) == 0 && len(needed.Monitors) == 0 && !needed.HiddenMonitors {
		return nil
	}
	return &needed
}

// monitorsNeedingChannel returns the visible monitors that alert only this
// channel, and whether there are others. An empty selection would alert every
// channel.
func monitorsNeedingChannel(ctx context.Context, tx *sqlTransaction, id int64, access []MonitorAccess) (names []string, hidden bool, err error) {
	clause, args := monitorAccessSQL("m", access)
	rows, err := tx.QueryContext(ctx, `SELECT m.name, CASE WHEN TRUE`+clause+` THEN 1 ELSE 0 END FROM monitors m
		WHERE m.id IN (SELECT monitor_id FROM monitor_notifications WHERE channel_id=?)
		AND NOT EXISTS (SELECT 1 FROM monitor_notifications WHERE monitor_id=m.id AND channel_id<>?)
		ORDER BY m.id`, append(args, id, id)...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var visible bool
		if err := rows.Scan(&name, &visible); err != nil {
			return nil, false, err
		}
		if visible {
			names = append(names, name)
		} else {
			hidden = true
		}
	}
	return names, hidden, rows.Err()
}

// forgetStepChannels returns the policies with a step that needs a gone channel.
// With repair set it deletes such a step instead: it already reaches nobody.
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

// forgetRotationChannels returns the rotations that need a gone channel, or
// deletes them with repair set.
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
