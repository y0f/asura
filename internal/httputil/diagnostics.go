package httputil

import (
	"context"
	"fmt"

	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
)

// DiagnosticReadAccess must be passed to the actual data query after an
// authorized owner lookup. A later group move cannot keep the raw-data grant.
func DiagnosticReadAccess(ctx context.Context, action string, id int64, groupID *int64) ([]storage.MonitorAccess, bool) {
	key := GetAPIKey(ctx)
	diagnostics := key.AllowsMonitor(action, id, groupID) && key.AllowsMonitor("diagnostics.read", id, groupID)
	if diagnostics {
		return Actor(ctx).MonitorAccess(action, "diagnostics.read"), true
	}
	return Actor(ctx).MonitorAccess(action), false
}

func MonitorReadResponse(ctx context.Context, mon *storage.Monitor) *storage.Monitor {
	if mon == nil {
		return nil
	}
	key := GetAPIKey(ctx)
	response := redact.MonitorWithDiagnostics(mon, key.AllowsMonitor("monitors.read", mon.ID, mon.GroupID) && key.AllowsMonitor("diagnostics.read", mon.ID, mon.GroupID))
	if response.Tags == nil {
		response.Tags = []string{}
	}
	return response
}

func CheckResultsResponse(ctx context.Context, result *storage.PaginatedResult, diagnostics bool) (*storage.PaginatedResult, error) {
	return ProjectPage(result, func(check *storage.CheckResult) *storage.CheckResult {
		return redact.Check(check, diagnostics, GetAPIKey(ctx).HasPermission("agents.read"))
	})
}

func ContentChangesResponse(result *storage.PaginatedResult, diagnostics bool) (*storage.PaginatedResult, error) {
	return ProjectPage(result, func(change *storage.ContentChange) *storage.ContentChange {
		return redact.ContentChange(change, diagnostics)
	})
}

func IncidentListResponse(ctx context.Context, result *storage.PaginatedResult) (*storage.PaginatedResult, error) {
	return ProjectPage(result, func(incident *storage.Incident) *storage.Incident {
		return IncidentReadResponse(ctx, incident)
	})
}

func IncidentEventsResponse(events []*storage.IncidentEvent, diagnostics bool) []*storage.IncidentEvent {
	result := make([]*storage.IncidentEvent, len(events))
	for i, event := range events {
		result[i] = redact.IncidentEvent(event, diagnostics)
	}
	return result
}

// ProjectPage replaces each row of a page of results by its projection.
func ProjectPage[T any](result *storage.PaginatedResult, project func(*T) *T) (*storage.PaginatedResult, error) {
	rows, err := PageRows[*T](result)
	if err != nil {
		return nil, err
	}
	data := make([]*T, len(rows))
	for i, row := range rows {
		data[i] = project(row)
	}
	page := *result
	page.Data = data
	return &page, nil
}

// PageRows returns the typed rows of a page of results.
func PageRows[T any](result *storage.PaginatedResult) ([]T, error) {
	if result == nil {
		return nil, fmt.Errorf("missing read result")
	}
	rows, ok := result.Data.([]T)
	if !ok && result.Data != nil {
		return nil, fmt.Errorf("unexpected read result %T", result.Data)
	}
	return rows, nil
}
