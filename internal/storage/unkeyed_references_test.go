package storage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func testChannels(t *testing.T, s *SQLStore, n int) []int64 {
	t.Helper()
	var ids []int64
	for i := range n {
		ch := &NotificationChannel{Name: fmt.Sprintf("channel %d", i), Type: "webhook", Settings: json.RawMessage(`{"url":"https://example.test"}`)}
		if err := s.CreateNotificationChannel(t.Context(), ch); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, ch.ID)
	}
	return ids
}

func savePolicy(t *testing.T, s *SQLStore, name string, steps ...[]int64) *EscalationPolicy {
	t.Helper()
	policy := &EscalationPolicy{Name: name, Enabled: true}
	for _, ids := range steps {
		policy.Steps = append(policy.Steps, &EscalationPolicyStep{NotificationChannelIDs: ids})
	}
	saved, err := s.SaveEscalationPolicy(t.Context(), 0, func(*EscalationPolicy) (*EscalationPolicy, error) { return policy, nil })
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func saveWindow(t *testing.T, s *SQLStore, name string, ids ...int64) int64 {
	t.Helper()
	mw := &MaintenanceWindow{Name: name, MonitorIDs: append([]int64{}, ids...), StartTime: time.Now(), EndTime: time.Now().Add(time.Hour)}
	if err := s.CreateMaintenanceWindow(t.Context(), mw); err != nil {
		t.Fatal(err)
	}
	return mw.ID
}

func stepChannels(t *testing.T, s *SQLStore, id int64) (lists [][]int64) {
	t.Helper()
	policy, err := s.GetEscalationPolicy(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range policy.Steps {
		lists = append(lists, step.NotificationChannelIDs)
	}
	return lists
}

func assertExports(t *testing.T, s *SQLStore) *ConfigurationSnapshot {
	t.Helper()
	snapshot, err := s.SnapshotConfiguration(t.Context())
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	return snapshot
}

func TestDeletedChannelLeavesNoReference(t *testing.T) {
	s, ctx := testStore(t), t.Context()
	ch := testChannels(t, s, 3)
	policy := savePolicy(t, s, "Ops", []int64{ch[0], ch[1]}, []int64{ch[1]})
	until := time.Now().Add(time.Hour)
	rotation := &OnCallRotation{Name: "Week", ChannelIDs: ch, Period: "weekly", CurrentIndex: 1, OverrideChannelID: &ch[0], OverrideUntil: &until}
	if err := s.CreateOnCallRotation(ctx, rotation); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNotificationChannel(ctx, ch[0]); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(stepChannels(t, s, policy.ID)); got != fmt.Sprint([][]int64{{ch[1]}, {ch[1]}}) {
		t.Fatalf("steps = %s", got)
	}
	got, err := s.GetOnCallRotation(ctx, rotation.ID)
	if err != nil || !slices.Equal(got.ChannelIDs, ch[1:]) || got.OverrideChannelID != nil || got.OverrideUntil != nil || got.CurrentOnCallChannelID() != ch[1] {
		t.Fatalf("rotation = %+v, %v", got, err)
	}
	assertExports(t, s)
	if _, err := s.UpdateOnCallRotation(ctx, rotation.ID, func(r *OnCallRotation) error { r.Name = "Renamed"; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveEscalationPolicy(ctx, policy.ID, func(p *EscalationPolicy) (*EscalationPolicy, error) {
		p.Steps[0].DelayMinutes = 5
		return p, nil
	}); err != nil {
		t.Fatal(err)
	}

	err = s.DeleteNotificationChannel(ctx, ch[1])
	if !errors.Is(err, ErrChannelNeeded) || strings.Count(err.Error(), `escalation policy "Ops"`) != 1 {
		t.Fatalf("deleting the only channel of a step: %v", err)
	}
	if _, err := s.GetNotificationChannel(ctx, ch[1]); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteEscalationPolicy(ctx, policy.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNotificationChannel(ctx, ch[1]); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNotificationChannel(ctx, ch[2]); !errors.Is(err, ErrChannelNeeded) || !strings.Contains(err.Error(), `on-call rotation "Renamed"`) {
		t.Fatalf("deleting the only channel of a rotation: %v", err)
	}
	assertExports(t, s)
}

// Without a selection a monitor alerts every channel.
func TestDeletingTheOnlySelectedChannelIsRefused(t *testing.T) {
	s, ctx := testStore(t), t.Context()
	own, second, other := newTestChannel(t, s, "own"), newTestChannel(t, s, "second"), newTestChannel(t, s, "other")
	private, shared := newTestMonitor(t, s, "private"), newTestMonitor(t, s, "shared")
	newTestMonitor(t, s, "without a selection")
	setMonitorChannels(t, s, private.ID, own.ID)
	setMonitorChannels(t, s, shared.ID, own.ID, second.ID)

	err := s.DeleteNotificationChannel(ctx, own.ID)
	if !errors.Is(err, ErrChannelNeeded) || err.Error() != `this channel is the only one in monitor "private": give it another channel first` {
		t.Fatalf("deleting the only channel of a monitor: %v", err)
	}
	for id, want := range map[int64][]int64{private.ID: {own.ID}, shared.ID: {own.ID, second.ID}} {
		if got, err := s.GetMonitorNotificationChannelIDs(ctx, id); err != nil || !slices.Equal(got, want) {
			t.Errorf("channels of monitor %d = %v, %v; want %v", id, got, err, want)
		}
	}
	mustFail(t, s, private)
	if got := claim(t, s, 10); len(got) != 1 || got[0].ChannelID != own.ID {
		t.Fatalf("deliveries = %+v, want only channel %d", got, own.ID)
	}

	setMonitorChannels(t, s, private.ID, second.ID)
	if err := s.DeleteNotificationChannel(ctx, own.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNotificationChannel(ctx, other.ID); err != nil {
		t.Fatalf("deleting a channel that no monitor selects: %v", err)
	}
	if err := s.DeleteNotificationChannel(ctx, own.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleting it again: %v", err)
	}
}

func TestNeededChannelNamesOnlyVisibleMonitors(t *testing.T) {
	s, ctx := testStore(t), t.Context()
	ch := testChannels(t, s, 1)[0]
	group := &MonitorGroup{Name: "team"}
	if err := s.CreateMonitorGroup(ctx, group); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i := range 7 {
		m := newTestMonitor(t, s, fmt.Sprintf("m%d", i))
		setMonitorChannels(t, s, m.ID, ch)
		ids = append(ids, m.ID)
	}
	if _, err := s.BulkSetMonitorGroup(ctx, ids[6:], &group.ID); err != nil {
		t.Fatal(err)
	}
	savePolicy(t, s, "Ops", []int64{ch})
	for _, tt := range []struct {
		access []MonitorAccess
		want   string
	}{
		{nil, `monitor "m0", monitor "m1", monitor "m2", monitor "m3", 3 more monitors`},
		{[]MonitorAccess{{All: true}}, `monitor "m0", monitor "m1", monitor "m2", monitor "m3", 3 more monitors`},
		{[]MonitorAccess{{MonitorIDs: ids[:6]}}, `monitor "m0", monitor "m1", monitor "m2", monitor "m3", 2 more monitors, a monitor you may not see`},
		{[]MonitorAccess{{MonitorIDs: ids[1:2], GroupIDs: []int64{group.ID}}}, `monitor "m1", monitor "m6", a monitor you may not see`},
		{[]MonitorAccess{{}}, `a monitor you may not see`},
	} {
		err := s.DeleteNotificationChannel(ctx, ch, tt.access...)
		if want := `this channel is the only one in escalation policy "Ops", ` + tt.want + ": give it another channel first"; err == nil || err.Error() != want {
			t.Errorf("access %+v:\n got %v\nwant %s", tt.access, err, want)
		}
	}
}

func TestNeededChannelNamesAtMostFive(t *testing.T) {
	names := func(n int) []string { return []string{"a", "b", "c", "d", "e", "f", "g"}[:n] }
	for want, e := range map[string]ChannelNeededError{
		`escalation policy "a", escalation policy "b", on-call rotation "a", monitor "a", monitor "b", 1 more monitor`:                                                                  {Policies: names(2), Rotations: names(1), Monitors: names(3)},
		`escalation policy "a", escalation policy "b", escalation policy "c", escalation policy "d", escalation policy "e", 2 more escalation policies, 1 on-call rotation, 3 monitors`: {Policies: names(7), Rotations: names(1), Monitors: names(3)},
	} {
		if got := e.Error(); got != "this channel is the only one in "+want+": give it another channel first" {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

func TestDeletedMonitorLeavesNoReference(t *testing.T) {
	for name, remove := range map[string]func(*SQLStore, []int64) error{
		"single": func(s *SQLStore, ids []int64) error {
			return errors.Join(s.DeleteMonitor(t.Context(), ids[0]), s.DeleteMonitor(t.Context(), ids[1], MonitorAccess{All: true}))
		},
		"bulk": func(s *SQLStore, ids []int64) error {
			_, err := s.BulkDeleteMonitors(t.Context(), ids)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, ctx := testStore(t), t.Context()
			var ids []int64
			for i := range 3 {
				ids = append(ids, newTestMonitor(t, s, fmt.Sprintf("m%d", i)).ID)
			}
			shared, last, all := saveWindow(t, s, "shared", ids...), saveWindow(t, s, "last", ids[:2]...), saveWindow(t, s, "all")
			if err := remove(s, ids[:2]); err != nil {
				t.Fatal(err)
			}
			if mw, err := s.GetMaintenanceWindow(ctx, shared); err != nil || !slices.Equal(mw.MonitorIDs, ids[2:]) {
				t.Fatalf("shared window = %+v, %v", mw, err)
			}
			if _, err := s.GetMaintenanceWindow(ctx, last); !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("window without monitors: %v", err)
			}
			if mw, err := s.GetMaintenanceWindow(ctx, all); err != nil || len(mw.MonitorIDs) != 0 {
				t.Fatalf("window of every monitor = %+v, %v", mw, err)
			}
			assertExports(t, s)
			mw, _ := s.GetMaintenanceWindow(ctx, shared)
			if err := replaceMaintenanceWindow(ctx, s, mw, MonitorAccess{All: true}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRefusedMonitorDeleteKeepsWindows(t *testing.T) {
	s := testStore(t)
	m := newTestMonitor(t, s, "m")
	id := saveWindow(t, s, "w", m.ID)
	if err := s.DeleteMonitor(t.Context(), m.ID, MonitorAccess{}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	if _, err := s.GetMaintenanceWindow(t.Context(), id); err != nil {
		t.Fatal(err)
	}
}

func TestCleanReferencesRepairsOlderDatabases(t *testing.T) {
	for name, open := range map[string]func(*testing.T) *SQLStore{
		"current": testStore,
		"v3":      func(t *testing.T) *SQLStore { return reopenAtVersion(t, 41, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			s, ctx := open(t), t.Context()
			ch := testChannels(t, s, 2)
			a, b := ch[0], ch[1]
			m := newTestMonitor(t, s, "m")
			mixed := savePolicy(t, s, "mixed", []int64{a}, []int64{a, b}, []int64{b})
			dead := savePolicy(t, s, "dead", []int64{a})
			rotations := map[string]int64{}
			for _, name := range []string{"mixed", "dead", "covered"} {
				r := &OnCallRotation{Name: name, ChannelIDs: ch, Period: "daily"}
				if err := s.CreateOnCallRotation(ctx, r); err != nil {
					t.Fatal(err)
				}
				rotations[name] = r.ID
			}
			shared, gone, all := saveWindow(t, s, "shared", m.ID), saveWindow(t, s, "gone", m.ID), saveWindow(t, s, "all")
			damaged := saveWindow(t, s, "damaged")
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := s.writeDB.ExecContext(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			// What an earlier version left behind.
			exec("UPDATE escalation_policy_steps SET notification_channel_ids=? WHERE notification_channel_ids=?", "[991]", fmt.Sprintf("[%d]", a))
			exec("UPDATE escalation_policy_steps SET notification_channel_ids=? WHERE notification_channel_ids=?", fmt.Sprintf("[991,%d]", b), fmt.Sprintf("[%d,%d]", a, b))
			exec("UPDATE on_call_rotations SET channel_ids=?, override_channel_id=992, override_until='2999-01-01T00:00:00Z' WHERE id=?", fmt.Sprintf("[991,%d]", b), rotations["mixed"])
			exec("UPDATE on_call_rotations SET channel_ids='[991,992]' WHERE id=?", rotations["dead"])
			exec("UPDATE on_call_rotations SET channel_ids='[991]', override_channel_id=?, override_until='2999-01-01T00:00:00Z' WHERE id=?", b, rotations["covered"])
			exec("UPDATE maintenance_windows SET monitor_ids=? WHERE id=?", fmt.Sprintf("[991,%d]", m.ID), shared)
			exec("UPDATE maintenance_windows SET monitor_ids='[991]' WHERE id=?", gone)
			exec("UPDATE monitors SET group_id=993, escalation_policy_id=? WHERE id=?", dead.ID, m.ID)
			if _, err := s.SnapshotConfiguration(ctx); err == nil {
				t.Fatal("the fixture has no dead references")
			}
			exec("UPDATE maintenance_windows SET monitor_ids='{}' WHERE id=?", damaged)
			exec("INSERT INTO on_call_rotations (name,channel_ids,period,period_started_at) VALUES ('damaged','{}','daily','2026-01-01T00:00:00Z')")
			exec("INSERT INTO escalation_policy_steps (policy_id,step_order,delay_minutes,notification_channel_ids) VALUES (?,9,1,'{}')", mixed.ID)
			if err := s.CleanReferences(ctx); err != nil {
				t.Fatal(err)
			}
			exec("DELETE FROM maintenance_windows WHERE id=?", damaged)
			exec("DELETE FROM on_call_rotations WHERE channel_ids='{}'")
			exec("DELETE FROM escalation_policy_steps WHERE notification_channel_ids='{}'")

			snapshot := assertExports(t, s)
			if len(snapshot.EscalationPolicies) != 1 || len(snapshot.Rotations) != 2 || len(snapshot.Maintenance) != 2 {
				t.Fatalf("snapshot = %+v", snapshot)
			}
			if got := fmt.Sprint(stepChannels(t, s, mixed.ID)); got != fmt.Sprint([][]int64{{b}, {b}}) {
				t.Fatalf("steps = %s", got)
			}
			if r := snapshot.Rotations[0]; r.ID != rotations["mixed"] || !slices.Equal(r.ChannelIDs, []int64{b}) || r.OverrideChannelID != nil {
				t.Fatalf("rotation = %+v", r)
			}
			if r := snapshot.Rotations[1]; r.ID != rotations["covered"] || !slices.Equal(r.ChannelIDs, []int64{b}) || r.OverrideChannelID == nil || *r.OverrideChannelID != b {
				t.Fatalf("overridden rotation = %+v", r)
			}
			if mw, err := s.GetMaintenanceWindow(ctx, shared); err != nil || !slices.Equal(mw.MonitorIDs, []int64{m.ID}) {
				t.Fatalf("window = %+v, %v", mw, err)
			}
			if mw, err := s.GetMaintenanceWindow(ctx, all); err != nil || len(mw.MonitorIDs) != 0 {
				t.Fatalf("window of every monitor = %+v, %v", mw, err)
			}
			if got := snapshot.Monitors[0]; got.GroupID != nil || got.EscalationPolicyID != nil {
				t.Fatalf("monitor = %+v", got)
			}
		})
	}
}

func TestDroppedStepKeepsARunningEscalationInPlace(t *testing.T) {
	s, ctx := testStore(t), t.Context()
	ch := testChannels(t, s, 1)
	policy := savePolicy(t, s, "p", ch, ch, ch)
	m := newTestMonitor(t, s, "m")
	var incident int64
	if err := s.writeDB.QueryRowContext(ctx, "INSERT INTO incidents (monitor_id,status,cause,started_at) VALUES (?,'open','x','2026-01-01T00:00:00Z') RETURNING id", m.ID).Scan(&incident); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		fmt.Sprintf("INSERT INTO escalation_states (incident_id,policy_id,current_step,next_fire_at,started_at) VALUES (%d,%d,2,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')", incident, policy.ID),
		fmt.Sprintf("UPDATE escalation_policy_steps SET notification_channel_ids='[991]' WHERE id IN (%d,%d)", policy.Steps[0].ID, policy.Steps[1].ID),
	} {
		if _, err := s.writeDB.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CleanReferences(ctx); err != nil {
		t.Fatal(err)
	}
	var step int
	if err := s.readDB.QueryRowContext(ctx, "SELECT current_step FROM escalation_states").Scan(&step); err != nil || step != 0 {
		t.Fatalf("current step = %d, %v", step, err)
	}
}

func TestDeletedChannelKeepsTheOneOnCall(t *testing.T) {
	s, ctx := testStore(t), t.Context()
	ch := testChannels(t, s, 3)
	rotation := &OnCallRotation{Name: "Week", ChannelIDs: ch, Period: "weekly", CurrentIndex: 2, PeriodStartedAt: time.Now()}
	if err := s.CreateOnCallRotation(ctx, rotation); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNotificationChannel(ctx, ch[0]); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetOnCallRotation(ctx, rotation.ID)
	if err != nil || got.CurrentIndex != 1 || got.CurrentOnCallChannelID() != ch[2] {
		t.Fatalf("rotation = %+v, %v", got, err)
	}
}
