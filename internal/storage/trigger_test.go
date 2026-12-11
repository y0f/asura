package storage

import "testing"

// rejectWrites makes matching row operations on table fail until the returned
// function runs, to prove that a transaction rolls back. The timing is trigger
// syntax such as "BEFORE INSERT"; condition may be empty.
func rejectWrites(t *testing.T, s *SQLStore, timing, table, condition string) func() {
	t.Helper()
	if condition != "" {
		condition = " WHEN (" + condition + ")"
	}
	query := "CREATE TRIGGER reject_writes " + timing + " ON " + table + condition +
		" BEGIN SELECT RAISE(ABORT, 'injected failure'); END"
	drop := "DROP TRIGGER reject_writes"
	if s.writeDB.dialect == postgresDialect {
		query = `CREATE FUNCTION reject_writes() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN RAISE EXCEPTION 'injected failure'; END $$;
			CREATE TRIGGER reject_writes ` + timing + " ON " + table + " FOR EACH ROW" + condition + " EXECUTE FUNCTION reject_writes()"
		drop += " ON " + table + "; DROP FUNCTION reject_writes()"
	}
	if _, err := s.writeDB.Exec(query); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if _, err := s.writeDB.Exec(drop); err != nil {
			t.Fatal(err)
		}
	}
}

// startMaintenance suppresses the alerts of every monitor.
func startMaintenance(t *testing.T, s *SQLStore) *MaintenanceWindow {
	t.Helper()
	mw := &MaintenanceWindow{Name: "maintenance", Recurring: "manual", Active: true}
	if err := s.CreateMaintenanceWindow(t.Context(), mw); err != nil {
		t.Fatal(err)
	}
	return mw
}
