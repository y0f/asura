package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestHeartbeatPingUpdatesVisibleStatusAtomically(t *testing.T) {
	s, ctx, mon := createTestHeartbeat(t)
	if err := s.UpdateHeartbeatPing(ctx, mon.ID, "abc123def456", "up"); err != nil {
		t.Fatal(err)
	}
	hb, err := s.GetHeartbeatByMonitorID(ctx, mon.ID)
	if err != nil {
		t.Fatal(err)
	}
	status, err := s.GetMonitorStatus(ctx, mon.ID)
	if err != nil {
		t.Fatal(err)
	}
	if hb.Status != "up" || status.Status != "up" || status.ObservationKind != ObservationHeartbeat || hb.LastPingAt == nil || status.LastCheckAt == nil ||
		!hb.LastPingAt.Equal(*status.LastCheckAt) || status.ConsecSuccesses != mon.SuccessThreshold {
		t.Fatalf("first ping left inconsistent state: heartbeat=%+v monitor=%+v", hb, status)
	}
	checks, err := s.ListCheckResults(ctx, mon.ID, Pagination{Page: 1, PerPage: 10})
	if err != nil || checks.Total != 0 {
		t.Fatalf("heartbeat ping fabricated probe history: %+v %v", checks, err)
	}
	for _, token := range []string{"unknown", hb.Token} {
		if err := s.UpdateHeartbeatPing(ctx, mon.ID, token, "up"); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("invalid token accepted: %v", err)
		}
	}
	if err := s.UpdateHeartbeatPing(ctx, mon.ID+1, "abc123def456", "up"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("token accepted for another monitor: %v", err)
	}
}

func TestHeartbeatExpiryRechecksDeadline(t *testing.T) {
	s, ctx, mon := createTestHeartbeat(t)
	if _, err := s.writeDB.ExecContext(ctx, `UPDATE heartbeats SET status='up', last_ping_at=? WHERE monitor_id=?`,
		formatTime(time.Now().Add(-time.Hour)), mon.ID); err != nil {
		t.Fatal(err)
	}
	candidates, err := s.ListExpiredHeartbeats(ctx)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("expected expired candidate: %v %v", candidates, err)
	}
	if err := s.UpdateHeartbeatPing(ctx, mon.ID, "abc123def456", "up"); err != nil {
		t.Fatal(err)
	}
	if won, err := s.ExpireHeartbeat(ctx, mon.ID); err != nil || won {
		t.Fatalf("expiry overwrote newer ping: won=%v err=%v", won, err)
	}
	// Repeated pings within the same timestamp second must also remain healthy.
	if err := s.UpdateHeartbeatPing(ctx, mon.ID, "abc123def456", "up"); err != nil {
		t.Fatal(err)
	}
	if won, err := s.ExpireHeartbeat(ctx, mon.ID); err != nil || won {
		t.Fatalf("same-second ping was expired: won=%v err=%v", won, err)
	}
	for _, backdate := range []string{"UPDATE heartbeats SET last_ping_at=? WHERE monitor_id=?", "UPDATE monitor_status SET last_check_at=? WHERE monitor_id=?"} {
		if _, err := s.writeDB.ExecContext(ctx, backdate, formatTime(time.Now().Add(-time.Hour)), mon.ID); err != nil {
			t.Fatal(err)
		}
	}
	if won, err := s.ExpireHeartbeat(ctx, mon.ID); err != nil || !won {
		t.Fatalf("missed real expiry: won=%v err=%v", won, err)
	}
	status, err := s.GetMonitorStatus(ctx, mon.ID)
	if err != nil || status.Status != "down" || status.ObservationKind != ObservationHeartbeat || status.ConsecFails != mon.FailureThreshold {
		t.Fatalf("expiry did not update visible state: %+v %v", status, err)
	}
	if won, err := s.ExpireHeartbeat(ctx, mon.ID); err != nil || won {
		t.Fatalf("repeated expiry won twice: won=%v err=%v", won, err)
	}
}

func TestHeartbeatTransitionsRollbackOnStatusFailure(t *testing.T) {
	s, ctx, mon := createTestHeartbeat(t)
	if _, err := s.writeDB.ExecContext(ctx, `UPDATE heartbeats SET status='up', last_ping_at=? WHERE monitor_id=?`,
		formatTime(time.Now().Add(-time.Hour)), mon.ID); err != nil {
		t.Fatal(err)
	}
	before, err := s.GetHeartbeatByMonitorID(ctx, mon.ID)
	if err != nil {
		t.Fatal(err)
	}
	rejectWrites(t, s, "BEFORE INSERT", "monitor_status", "")
	if err := s.UpdateHeartbeatPing(ctx, mon.ID, "abc123def456", "up"); err == nil {
		t.Fatal("ping ignored status write failure")
	}
	if won, err := s.ExpireHeartbeat(ctx, mon.ID); err == nil || won {
		t.Fatalf("expiry ignored status write failure: won=%v err=%v", won, err)
	}
	after, err := s.GetHeartbeatByMonitorID(ctx, mon.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != before.Status || !after.LastPingAt.Equal(*before.LastPingAt) {
		t.Fatalf("failed transition partly committed: before=%+v after=%+v", before, after)
	}
}

func TestHeartbeatExpirySkipsPendingAndDisabled(t *testing.T) {
	s, ctx, mon := createTestHeartbeat(t)
	if won, err := s.ExpireHeartbeat(ctx, mon.ID); err != nil || won {
		t.Fatalf("heartbeat without first ping expired: won=%v err=%v", won, err)
	}
	if _, err := s.writeDB.ExecContext(ctx, `UPDATE heartbeats SET last_ping_at=? WHERE monitor_id=?`,
		formatTime(time.Now().Add(-time.Hour)), mon.ID); err != nil {
		t.Fatal(err)
	}
	mon.Enabled = false
	if err := s.UpdateMonitor(ctx, mon); err != nil {
		t.Fatal(err)
	}
	if won, err := s.ExpireHeartbeat(ctx, mon.ID); err != nil || won {
		t.Fatalf("disabled monitor expired: won=%v err=%v", won, err)
	}
}

func TestResumedHeartbeatGetsAFullDeadline(t *testing.T) {
	ways := map[string]func(*SQLStore, *Monitor, bool) error{
		"toggle": func(s *SQLStore, mon *Monitor, enabled bool) error {
			return s.SetMonitorEnabled(t.Context(), mon.ID, enabled)
		},
		"bulk": func(s *SQLStore, mon *Monitor, enabled bool) error {
			_, err := s.BulkSetMonitorsEnabled(t.Context(), []int64{mon.ID}, enabled)
			return err
		},
		"edit": func(s *SQLStore, mon *Monitor, enabled bool) error {
			mon.Enabled = enabled
			return s.UpdateMonitor(t.Context(), mon)
		},
	}
	for name, set := range ways {
		for _, status := range []string{"up", "down"} {
			t.Run(name+" "+status, func(t *testing.T) {
				s, ctx, mon := createTestHeartbeat(t)
				backdate := func(status string) {
					t.Helper()
					old := formatTime(time.Now().Add(-time.Hour))
					if _, err := s.writeDB.ExecContext(ctx, "UPDATE heartbeats SET status=?, last_ping_at=? WHERE monitor_id=?", status, old, mon.ID); err != nil {
						t.Fatal(err)
					}
					if _, err := s.writeDB.ExecContext(ctx, "UPDATE monitor_status SET status=?, last_check_at=? WHERE monitor_id=?", status, old, mon.ID); err != nil {
						t.Fatal(err)
					}
				}
				if err := s.UpdateHeartbeatPing(ctx, mon.ID, "abc123def456", "up"); err != nil {
					t.Fatal(err)
				}
				backdate(status)
				if listed, err := s.ListExpiredHeartbeats(ctx); err != nil || len(listed) != 1 {
					t.Fatalf("not overdue before the pause: %v %v", listed, err)
				}
				for _, enabled := range []bool{false, true} {
					if err := set(s, mon, enabled); err != nil {
						t.Fatal(err)
					}
				}
				if listed, err := s.ListExpiredHeartbeats(ctx); err != nil || len(listed) != 0 {
					t.Fatalf("resumed heartbeat alarmed at once: %v %v", listed, err)
				}
				if expired, err := s.ExpireHeartbeat(ctx, mon.ID); err != nil || expired {
					t.Fatalf("resumed heartbeat expired at once: %v %v", expired, err)
				}
				hb, err := s.GetHeartbeatByMonitorID(ctx, mon.ID)
				if err != nil {
					t.Fatal(err)
				}
				backdate(hb.Status)
				if expired, err := s.ExpireHeartbeat(ctx, mon.ID); err != nil || !expired {
					t.Fatalf("resumed heartbeat never expires: %v %v", expired, err)
				}
			})
		}
	}
}

func TestHeartbeatTransitionsRejectChangedMonitorType(t *testing.T) {
	for _, heartbeatStatus := range []string{"up", "down"} {
		t.Run(heartbeatStatus, func(t *testing.T) {
			s, ctx, mon := createTestHeartbeat(t)
			if err := s.UpdateHeartbeatPing(ctx, mon.ID, "abc123def456", "up"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.writeDB.ExecContext(ctx, `UPDATE heartbeats SET status=?, last_ping_at=? WHERE monitor_id=?`,
				heartbeatStatus, formatTime(time.Now().Add(-time.Hour)), mon.ID); err != nil {
				t.Fatal(err)
			}
			// Trusted storage callers and old databases can leave a heartbeat row
			// behind even though request validation disallows changing this type.
			mon.Type = "http"
			if err := s.UpdateMonitor(ctx, mon); err != nil {
				t.Fatal(err)
			}
			before, err := s.GetHeartbeatByMonitorID(ctx, mon.ID)
			if err != nil {
				t.Fatal(err)
			}
			statusBefore, err := s.GetMonitorStatus(ctx, mon.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.UpdateHeartbeatPing(ctx, mon.ID, "abc123def456", "up"); !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("ping accepted for changed monitor type: %v", err)
			}
			if won, err := s.ExpireHeartbeat(ctx, mon.ID); err != nil || won {
				t.Fatalf("changed monitor type expired: won=%v err=%v", won, err)
			}
			if candidates, err := s.ListExpiredHeartbeats(ctx); err != nil || len(candidates) != 0 {
				t.Fatalf("changed monitor type offered to watcher: %v %v", candidates, err)
			}
			after, err := s.GetHeartbeatByMonitorID(ctx, mon.ID)
			if err != nil {
				t.Fatal(err)
			}
			statusAfter, err := s.GetMonitorStatus(ctx, mon.ID)
			if err != nil {
				t.Fatal(err)
			}
			if after.Status != before.Status || !after.LastPingAt.Equal(*before.LastPingAt) ||
				statusAfter.Status != statusBefore.Status || !statusAfter.LastCheckAt.Equal(*statusBefore.LastCheckAt) {
				t.Fatalf("rejected heartbeat transition changed state: heartbeat=%+v monitor=%+v", after, statusAfter)
			}
		})
	}
}

func TestEditedGraceMovesTheDeadline(t *testing.T) {
	s, ctx, mon := createTestHeartbeat(t)
	if err := s.UpdateHeartbeatPing(ctx, mon.ID, "abc123def456", "up"); err != nil {
		t.Fatal(err)
	}
	old := formatTime(time.Now().Add(-time.Duration(mon.Interval+60) * time.Second))
	for _, statement := range []string{"UPDATE heartbeats SET last_ping_at=?", "UPDATE monitor_status SET last_check_at=?"} {
		if _, err := s.writeDB.ExecContext(ctx, statement, old); err != nil {
			t.Fatal(err)
		}
	}
	edits := map[string]func() error{
		"update": func() error { return s.UpdateMonitor(ctx, mon) },
		"relations": func() error {
			_, err := s.UpdateMonitorWithRelations(ctx, mon.ID, func(current *Monitor) (*Monitor, MonitorRelationChanges, error) {
				current.Settings = mon.Settings
				return current, MonitorRelationChanges{}, nil
			})
			return err
		},
	}
	for name, save := range edits {
		for grace, overdue := range map[int]int{30: 1, 300: 0, 0: 1} {
			mon.Settings = fmt.Appendf(nil, `{"grace":%d}`, grace)
			if err := save(); err != nil {
				t.Fatal(err)
			}
			if listed, err := s.ListExpiredHeartbeats(ctx); err != nil || len(listed) != overdue {
				t.Errorf("%s: grace %d: %d overdue, want %d (%v)", name, grace, len(listed), overdue, err)
			}
		}
	}
	mon.Settings = []byte(`{"grace":7}`)
	if err := s.UpdateMonitor(ctx, mon, MonitorAccess{}); err == nil {
		t.Fatal("edited a monitor without access")
	}
	if hb, err := s.GetHeartbeatByMonitorID(ctx, mon.ID); err != nil || hb.Grace == 7 {
		t.Fatalf("rejected edit changed the deadline: %+v %v", hb, err)
	}
}

func TestReportedFailureIsFollowedUpBeforeTheDeadline(t *testing.T) {
	s, ctx, mon := createTestHeartbeat(t)
	followedUp := func(want int) {
		t.Helper()
		if listed, err := s.ListExpiredHeartbeats(ctx); err != nil || len(listed) != want {
			t.Fatalf("%d followed up, want %d (%v)", len(listed), want, err)
		}
	}
	if err := s.UpdateHeartbeatPing(ctx, mon.ID, "abc123def456", "down"); err != nil {
		t.Fatal(err)
	}
	followedUp(1)
	if err := s.UpdateHeartbeatPing(ctx, mon.ID, "abc123def456", "up"); err != nil {
		t.Fatal(err)
	}
	followedUp(0)

	old := formatTime(time.Now().Add(-time.Hour))
	for _, statement := range []string{"UPDATE heartbeats SET last_ping_at=?", "UPDATE monitor_status SET last_check_at=?"} {
		if _, err := s.writeDB.ExecContext(ctx, statement, old); err != nil {
			t.Fatal(err)
		}
	}
	if missed, err := s.ExpireHeartbeat(ctx, mon.ID); err != nil || !missed {
		t.Fatalf("overdue heartbeat did not expire: %v %v", missed, err)
	}
	followedUp(1)
	// Nobody reported a failure, so a longer grace period ends the follow-up.
	mon.Settings = []byte(`{"grace":7200}`)
	if err := s.UpdateMonitor(ctx, mon); err != nil {
		t.Fatal(err)
	}
	followedUp(0)
}

func TestOpenRepairsDriftedGrace(t *testing.T) {
	options := Options{Path: filepath.Join(t.TempDir(), "asura.db"), MaxReadConns: 1, EncryptionKey: "key"}
	s, err := Open(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	ids := make(map[string]int64)
	for _, settings := range []string{`{"grace":100}`, `{}`, `{"grace":-5}`} {
		m := &Monitor{Name: settings, Type: "heartbeat", Interval: 60, Timeout: 10, Settings: []byte(settings)}
		if err := s.CreateMonitorWithRelations(t.Context(), m, MonitorCreateOptions{Heartbeat: &Heartbeat{Token: settings, Grace: 5, Status: "pending"}}); err != nil {
			t.Fatal(err)
		}
		ids[settings] = m.ID
	}
	s.Close()
	if s, err = Open(t.Context(), options); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for settings, want := range map[string]int{`{"grace":100}`: 100, `{}`: 5, `{"grace":-5}`: 5} {
		if hb, err := s.GetHeartbeatByMonitorID(t.Context(), ids[settings]); err != nil || hb.Grace != want {
			t.Errorf("%s: %+v %v, want grace %d", settings, hb, err, want)
		}
		m, err := s.GetMonitor(t.Context(), ids[settings])
		if err != nil {
			t.Fatal(err)
		}
		if grace, err := HeartbeatGrace(m.Settings); err == nil && grace != want {
			t.Errorf("%s: settings became %s, want grace %d", settings, m.Settings, want)
		}
	}
}

func TestImportedGraceMatchesSettings(t *testing.T) {
	for _, tc := range []struct {
		settings string
		beside   int
		want     int
		ok       bool
	}{
		{`{"grace":100}`, 5, 100, true},
		{`{}`, 86400 * 10, 86400 * 10, true},
		{`{}`, 0, 0, true},
		{`{"grace":40000000}`, 5, 0, false},
		{`{}`, MaxHeartbeatGrace + 1, 0, false},
	} {
		s := testStore(t)
		_, err := s.ApplyConfiguration(t.Context(), &ConfigurationSnapshot{
			Monitors:       []*Monitor{{ID: 9, Name: "job", Type: "heartbeat", Interval: 60, Timeout: 10, Settings: []byte(tc.settings)}},
			HeartbeatGrace: map[int64]int{9: tc.beside},
		}, ConfigurationImportOptions{Mode: "replace", Validate: func(*ConfigurationSnapshot) error { return nil }})
		if (err == nil) != tc.ok {
			t.Errorf("%+v: %v", tc, err)
		}
		if err != nil {
			continue
		}
		var id int64
		if err := s.readDB.QueryRow("SELECT id FROM monitors").Scan(&id); err != nil {
			t.Fatal(err)
		}
		m, err := s.GetMonitor(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		hb, err := s.GetHeartbeatByMonitorID(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if grace, err := HeartbeatGrace(m.Settings); err != nil || grace != tc.want || hb.Grace != tc.want {
			t.Errorf("%+v: settings %s, deadline %d, %v", tc, m.Settings, hb.Grace, err)
		}
	}
}
