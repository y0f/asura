package app

import (
	"context"

	"github.com/y0f/asura/v4/internal/storage"
)

const (
	statusPageEntity  = "status_page"
	statusPageMissing = "status page not found"
)

type StatusPages struct{ *core }

func (s *StatusPages) Create(ctx context.Context, actor Actor, in StatusPageInput) (*storage.StatusPage, error) {
	return s.save(ctx, actor, 0, "create", in)
}

func (s *StatusPages) Update(ctx context.Context, actor Actor, id int64, in StatusPageInput) (*storage.StatusPage, error) {
	return s.save(ctx, actor, id, "update", in)
}

func (s *StatusPages) save(ctx context.Context, actor Actor, id int64, action string, in StatusPageInput) (*storage.StatusPage, error) {
	if err := in.preparePassword(); err != nil {
		return nil, inputError(err)
	}
	page, err := s.Store.SaveStatusPage(ctx, id, func(current *storage.StatusPage) (*storage.StatusPage, *[]storage.StatusPageMonitor, error) {
		next, members, err := in.apply(current, actor.SuperAdmin())
		return next, members, inputError(err)
	}, storage.StatusPageAccess{Monitors: actor.MonitorAccess("monitors.read"), Incidents: actor.MonitorAccess("incidents.read")})
	if err != nil {
		return nil, StoreError(err, statusPageMissing, "failed to save status page")
	}
	s.statusPagesChanged()
	s.audit.record(ctx, actor, action, statusPageEntity, page.ID, "")
	return page, nil
}

func (s *StatusPages) Delete(ctx context.Context, actor Actor, id int64) error {
	if err := s.Store.DeleteStatusPage(ctx, id); err != nil {
		return StoreError(err, statusPageMissing, "failed to delete status page")
	}
	s.statusPagesChanged()
	s.audit.record(ctx, actor, "delete", statusPageEntity, id, "")
	return nil
}
