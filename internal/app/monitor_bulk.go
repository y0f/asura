package app

import (
	"context"
	"fmt"
)

const maxBulkMonitors = 500

// MonitorBulk applies one action to several monitors. GroupID is the
// destination of set_group; nil removes the monitors from their group.
type MonitorBulk struct {
	Action  string
	IDs     []int64
	GroupID *int64
}

func monitorBulkPermissions(action string) []string {
	switch action {
	case "pause", "resume", "delete":
		return []string{"monitors." + action}
	case "set_group":
		return []string{"monitors.update", "monitors.assign", "groups.read"}
	default:
		return nil
	}
}

func (in MonitorBulk) validate(actor Actor) error {
	permissions := monitorBulkPermissions(in.Action)
	if permissions == nil {
		return InvalidInput("action must be one of: pause, resume, delete, set_group")
	}
	if !actor.Key.HasAllCapabilities(permissions...) {
		return forbidden("forbidden")
	}
	if len(in.IDs) == 0 {
		return InvalidInput("ids is required")
	}
	if len(in.IDs) > maxBulkMonitors {
		return InvalidInput(fmt.Sprintf("max %d monitors per request", maxBulkMonitors))
	}
	if validRelationIDs(in.IDs) != nil {
		return InvalidInput("ids must contain unique positive monitor IDs")
	}
	if in.Action == "set_group" && in.GroupID != nil && *in.GroupID <= 0 {
		return InvalidInput("group_id must be positive or null")
	}
	return nil
}

// Bulk changes all monitors or none and returns how many it affected.
func (s *Monitors) Bulk(ctx context.Context, actor Actor, in MonitorBulk) (int64, error) {
	if err := in.validate(actor); err != nil {
		return 0, err
	}
	affected, err := s.applyBulk(ctx, actor, in)
	s.reloadMonitors() // Also after a failure, when part of the history may be gone.
	if err != nil {
		return 0, StoreError(err, monitorMissing, "bulk operation failed")
	}
	s.audit.record(ctx, actor, "bulk_"+in.Action, monitorEntity, 0, fmt.Sprintf("ids=%v", in.IDs))
	return affected, nil
}

func (s *Monitors) applyBulk(ctx context.Context, actor Actor, in MonitorBulk) (int64, error) {
	switch in.Action {
	case "pause":
		return s.Store.BulkSetMonitorsEnabled(ctx, in.IDs, false, actor.MonitorAccess("monitors.pause")...)
	case "resume":
		return s.Store.BulkSetMonitorsEnabled(ctx, in.IDs, true, actor.MonitorAccess("monitors.resume")...)
	case "delete":
		return s.Store.BulkDeleteMonitors(ctx, in.IDs, actor.MonitorAccess("monitors.delete")...)
	default:
		return s.Store.BulkSetMonitorGroup(ctx, in.IDs, in.GroupID, actor.MonitorAccess("monitors.update", "monitors.assign")...)
	}
}
