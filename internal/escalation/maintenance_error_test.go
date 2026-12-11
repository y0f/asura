package escalation

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

type maintenanceErrorStore struct {
	storage.Store
	err error
}

func (s *maintenanceErrorStore) IsMonitorInMaintenance(ctx context.Context, id int64, now time.Time) (bool, error) {
	if s.err != nil {
		return false, s.err
	}
	return s.Store.IsMonitorInMaintenance(ctx, id, now)
}

func TestEscalationMaintenanceReadFailureRetainsStepAndRecovers(t *testing.T) {
	for _, repeat := range []bool{false, true} {
		name := "single"
		if repeat {
			name = "repeat"
		}
		t.Run(name, func(t *testing.T) {
			store := testStore(t)
			ctx := context.Background()
			_, inc := escalationFixture(t, store, 0, repeat)
			before, err := escalationState(ctx, store, inc.ID)
			if err != nil {
				t.Fatal(err)
			}
			fault := &maintenanceErrorStore{Store: store, err: errors.New("maintenance lookup unavailable")}
			runner := NewRunner(fault, testLogger())

			for attempt := 0; attempt < 2; attempt++ {
				runner.Tick(ctx)
				if got := alerts(t, store); got != 0 {
					t.Errorf("unreadable maintenance queued %d alerts", got)
				}
				after, err := escalationState(ctx, store, inc.ID)
				if err != nil {
					t.Fatalf("unreadable maintenance consumed durable step: %v", err)
				}
				if after.CurrentStep != before.CurrentStep || !after.NextFireAt.Equal(before.NextFireAt) {
					t.Fatalf("unreadable maintenance advanced durable step: before=%+v after=%+v", before, after)
				}
			}

			fault.err = nil
			runner.Tick(ctx)
			runner.Tick(ctx) // Recovery must not deliver the already-consumed step twice.
			if got := alerts(t, store); got != 1 {
				t.Fatalf("recovered step was queued %d times", got)
			}
			after, err := escalationState(ctx, store, inc.ID)
			if repeat {
				if err != nil || after.CurrentStep != 0 || !after.NextFireAt.After(before.NextFireAt) {
					t.Fatalf("recovered repeat was not rescheduled: %+v %v", after, err)
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("recovered single step remains: %+v %v", after, err)
			}
		})
	}
}
