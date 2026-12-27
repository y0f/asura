package storage

import (
	"database/sql"
	"errors"
	"testing"
)

// The trigger moves the monitor out of reach once deleting its history began.
func TestHistoryDeletionStopsWhenAccessIsLost(t *testing.T) {
	if contractStoreFactory != nil {
		t.Skip("the trigger is SQLite's")
	}
	s, groups, monitors := accessFixture(t)
	mon := monitors[0]
	for range 2 {
		if err := s.InsertCheckResult(t.Context(), &CheckResult{MonitorID: mon.ID, Status: "up"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, statement := range []string{
		"INSERT INTO content_changes (monitor_id, new_hash) SELECT MIN(id), 'b' FROM monitors",
		"CREATE TRIGGER move AFTER DELETE ON check_results BEGIN UPDATE monitors SET group_id=(SELECT MAX(id) FROM monitor_groups) WHERE id=OLD.monitor_id; END",
	} {
		if _, err := s.writeDB.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	err := s.DeleteMonitor(t.Context(), mon.ID, MonitorAccess{GroupIDs: []int64{groups[0].ID}})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("delete: %v", err)
	}
	var left int
	if err := s.readDB.QueryRow("SELECT COUNT(*) FROM content_changes WHERE monitor_id=?", mon.ID).Scan(&left); err != nil || left != 1 {
		t.Fatalf("%d content changes left, %v; want 1", left, err)
	}
}
