package app

import (
	"context"
	"fmt"

	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/validate"
)

const (
	maintenanceEntity  = "maintenance_window"
	maintenanceMissing = "maintenance window or target not found"
)

type Maintenance struct{ *core }

// MaintenanceUpdate replaces a window's schedule. Nil fields keep
// their current values.
type MaintenanceUpdate struct {
	Window            storage.MaintenanceWindow
	Active            *bool
	ShowOnStatusPages *bool
	TimeZone          *string
	MonitorIDs        *[]int64
}

func (s *Maintenance) Create(ctx context.Context, actor Actor, window *storage.MaintenanceWindow) error {
	if window.MonitorIDs == nil {
		window.MonitorIDs = []int64{}
	}
	if err := validate.ValidateMaintenanceWindow(window); err != nil {
		return inputError(err)
	}
	if err := s.Store.CreateMaintenanceWindow(ctx, window, actor.MonitorAccess("maintenance.create")...); err != nil {
		return StoreError(err, maintenanceMissing, "failed to create maintenance window")
	}
	s.audit.record(ctx, actor, "create", maintenanceEntity, window.ID, "")
	return nil
}

func (s *Maintenance) Update(ctx context.Context, actor Actor, id int64, in MaintenanceUpdate) (*storage.MaintenanceWindow, error) {
	window := in.Window
	window.ID = id
	if in.MonitorIDs != nil {
		window.MonitorIDs = append([]int64{}, *in.MonitorIDs...)
	}
	if in.TimeZone != nil {
		window.TimeZone = *in.TimeZone
	}
	if err := validate.ValidateMaintenanceWindow(&window); err != nil {
		return nil, inputError(err)
	}
	saved, err := s.Store.UpdateMaintenanceWindowWithActions(ctx, id, func(current *storage.MaintenanceWindow) (*storage.MaintenanceWindow, error) {
		next := window
		next.Active = current.Active
		if in.Active != nil {
			next.Active = *in.Active
		}
		next.ShowOnStatusPages = current.ShowOnStatusPages
		if in.ShowOnStatusPages != nil {
			next.ShowOnStatusPages = *in.ShowOnStatusPages
		}
		if in.TimeZone == nil {
			next.TimeZone = current.TimeZone
		}
		if in.MonitorIDs == nil {
			next.MonitorIDs = current.MonitorIDs
		}
		return &next, nil
	}, storage.MaintenanceUpdateAccess{Update: actor.MonitorAccess("maintenance.update"), Toggle: actor.MonitorAccess("maintenance.toggle")})
	if err != nil {
		return nil, StoreError(err, maintenanceMissing, "failed to update maintenance window")
	}
	s.audit.record(ctx, actor, "update", maintenanceEntity, id, "")
	return saved, nil
}

func (s *Maintenance) Toggle(ctx context.Context, actor Actor, id int64) (*storage.MaintenanceWindow, error) {
	window, err := s.Store.FlipMaintenanceWindow(ctx, id, actor.MonitorAccess("maintenance.toggle"))
	if err != nil {
		return nil, StoreError(err, maintenanceMissing, "failed to toggle maintenance window")
	}
	s.audit.record(ctx, actor, "toggle", maintenanceEntity, id, fmt.Sprintf("active=%v", window.Active))
	return window, nil
}

func (s *Maintenance) Delete(ctx context.Context, actor Actor, id int64) error {
	if err := s.Store.DeleteMaintenanceWindow(ctx, id, actor.MonitorAccess("maintenance.delete")...); err != nil {
		return StoreError(err, "maintenance window not found", "failed to delete maintenance window")
	}
	s.audit.record(ctx, actor, "delete", maintenanceEntity, id, "")
	return nil
}
