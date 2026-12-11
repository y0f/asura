package app

import (
	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
)

// Actor is the authenticated identity performing an operation. The zero Actor
// has no name and no permissions.
type Actor struct {
	Key *config.APIKeyConfig
}

func (a Actor) Name() string {
	if a.Key == nil {
		return ""
	}
	return a.Key.Name
}

func (a Actor) SuperAdmin() bool {
	return a.Key != nil && a.Key.SuperAdmin
}

func (a Actor) Can(permission string) bool {
	return a.Key.HasPermission(permission)
}

// MonitorAccess translates one validated action at a time into a storage-owned
// filter. Missing identities, unknown actions and an empty action list always
// produce an explicit deny filter, never the trusted internal unfiltered mode.
func (a Actor) MonitorAccess(actions ...string) []storage.MonitorAccess {
	if len(actions) == 0 {
		return []storage.MonitorAccess{{}}
	}
	filters := make([]storage.MonitorAccess, len(actions))
	for i, action := range actions {
		access := a.Key.AccessFor(action)
		filters[i] = storage.MonitorAccess{All: access.All, MonitorIDs: access.MonitorIDs, GroupIDs: access.GroupIDs}
	}
	return filters
}
