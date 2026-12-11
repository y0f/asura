package app

import (
	"context"

	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/validate"
)

const groupEntity = "monitor_group"

type Groups struct{ *core }

func (s *Groups) Create(ctx context.Context, actor Actor, group *storage.MonitorGroup) error {
	if err := validate.ValidateMonitorGroup(group); err != nil {
		return inputError(err)
	}
	if err := s.Store.CreateMonitorGroup(ctx, group); err != nil {
		return StoreError(err, "group not found", "failed to create group")
	}
	s.audit.record(ctx, actor, "create", groupEntity, group.ID, "")
	return nil
}

func (s *Groups) Update(ctx context.Context, actor Actor, group *storage.MonitorGroup) error {
	if err := validate.ValidateMonitorGroup(group); err != nil {
		return inputError(err)
	}
	if err := s.Store.UpdateMonitorGroup(ctx, group); err != nil {
		return StoreError(err, "group not found", "failed to update group")
	}
	s.audit.record(ctx, actor, "update", groupEntity, group.ID, "")
	return nil
}

func (s *Groups) Delete(ctx context.Context, actor Actor, id int64) error {
	if err := s.Store.DeleteEmptyMonitorGroup(ctx, id); err != nil {
		return StoreError(err, "group not found", "failed to delete group")
	}
	s.audit.record(ctx, actor, "delete", groupEntity, id, "")
	return nil
}
