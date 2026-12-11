package app

import "context"

type Database struct{ *core }

func (s *Database) Vacuum(ctx context.Context, actor Actor) error {
	if !actor.Can("database.maintain") {
		return forbidden("vacuum requires database.maintain")
	}
	if err := s.Store.Vacuum(ctx); err != nil {
		return StoreError(err, "", "vacuum failed")
	}
	s.audit.record(ctx, actor, "vacuum", "database", 0, "")
	return nil
}
