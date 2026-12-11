package monitor

import (
	"context"
	"testing"

	"github.com/y0f/asura/v4/internal/checker"
	"github.com/y0f/asura/v4/internal/incident"
	"github.com/y0f/asura/v4/internal/storage"
)

// disconnectingStore ends the request as soon as anything follows the status.
type disconnectingStore struct {
	*storage.SQLStore
	disconnect func()
}

func (s disconnectingStore) RecordIncidentFailure(ctx context.Context, id int64, severity, cause string) (*storage.Incident, bool, error) {
	s.disconnect()
	return s.SQLStore.RecordIncidentFailure(ctx, id, severity, cause)
}

func (s disconnectingStore) RecordIncidentRecovery(ctx context.Context, id int64) (*storage.Incident, bool, error) {
	s.disconnect()
	return s.SQLStore.RecordIncidentRecovery(ctx, id)
}

func TestManualStatusNeverLacksItsIncident(t *testing.T) {
	counting, _ := newCountingPipeline(t)
	db := counting.SQLStore
	mon := createTestMonitor(t, db, &storage.Monitor{Type: "manual"})
	for _, status := range []string{"down", "up"} {
		ctx, cancel := context.WithCancel(t.Context())
		store := disconnectingStore{db, cancel}
		p := NewPipeline(store, checker.NewRegistry(), incident.NewManager(store, discardLogger()), 1, false, discardLogger())
		if err := p.ProcessManualStatus(ctx, mon, status, "operator"); err != nil {
			t.Error(err)
		}
		cancel()
		if _, err := db.GetOpenIncident(t.Context(), mon.ID); (err == nil) != (status == "down") {
			t.Errorf("%s: open incident: %v", status, err)
		}
	}
}
