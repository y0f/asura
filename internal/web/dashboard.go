package web

import (
	"context"
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/assertion"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/incident"
	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/validate"
	"github.com/y0f/asura/v4/internal/web/views"
)

const (
	dashboardMonitors  = 25
	dashboardIncidents = 10
)

func (h *Handler) Dashboard(w http.ResponseWriter, r *http.Request) {
	params, err := h.dashboard(r)
	if err != nil {
		h.failRead(w, r, err, "failed to load dashboard")
		return
	}
	params.LayoutParams = h.newLayoutParams(w, r, "Dashboard", "dashboard")
	h.renderComponent(w, r, views.DashboardPage(params))
}

func (h *Handler) dashboard(r *http.Request) (views.DashboardParams, error) {
	ctx, access := r.Context(), actor(r).MonitorAccess("monitors.read")
	params := views.DashboardParams{Filter: monitorTypeFilter(r)}

	up, down, degraded, paused, pending, err := h.store.CountMonitorsByStatus(ctx, access...)
	if err != nil {
		return params, err
	}
	params.Up, params.Down, params.Degraded, params.Paused, params.Pending = int(up), int(down), int(degraded), int(paused), int(pending)
	params.Total = params.Up + params.Down + params.Degraded + params.Paused + params.Pending

	page := storage.Pagination{Page: httputil.PageNumber(r, "page"), PerPage: dashboardMonitors}
	filter := storage.MonitorListFilter{Type: params.Filter, Sort: "status", Access: access}
	monitors, err := lastPage(page, func(page storage.Pagination) (*storage.PaginatedResult, error) {
		return h.store.ListMonitors(ctx, filter, page)
	})
	if err != nil {
		return params, err
	}
	rows, err := httputil.PageRows[*storage.Monitor](monitors)
	if err != nil {
		return params, err
	}
	params.Monitors = redact.MonitorSummaries(rows)
	params.Page, params.TotalPages = monitors.Page, max(monitors.TotalPages, 1)

	if params.Incidents, params.OpenIncidents, err = h.openIncidents(ctx, actor(r)); err != nil {
		return params, err
	}
	if params.ResponseTimes, err = h.store.GetLatestResponseTimes(ctx, access...); err != nil {
		return params, err
	}
	params.ResponseLimits = make(map[int64]int64)
	for _, m := range rows {
		if _, diagnostics := httputil.DiagnosticReadAccess(ctx, "monitors.read", m.ID, m.GroupID); diagnostics {
			params.ResponseLimits[m.ID] = responseLimit(m)
		}
	}
	now := time.Now().UTC()
	params.Hours, err = h.store.GetMonitorHours(ctx, monitorIDs(rows), now.Add(-24*time.Hour), now, access...)
	return params, err
}

// responseLimit is the response time above which a check of m is not up, or 0.
func responseLimit(m *storage.Monitor) int64 {
	conditions, err := assertion.Parse(m.Assertions)
	if err != nil || m.UpsideDown {
		return 0
	}
	return conditions.ResponseLimit()
}

// openIncidents returns the latest open incidents and how many there are.
func (h *Handler) openIncidents(ctx context.Context, actor app.Actor) ([]*storage.Incident, int, error) {
	if !actor.Key.HasCapability("incidents.read") {
		return nil, 0, nil
	}
	result, err := h.store.ListIncidentsFiltered(ctx, storage.IncidentListFilter{
		Status:                incident.StatusOpen,
		Access:                actor.MonitorAccess("incidents.read"),
		MonitorReadAccess:     actor.MonitorAccess("monitors.read"),
		DiagnosticsReadAccess: actor.MonitorAccess("diagnostics.read"),
	}, storage.Pagination{Page: 1, PerPage: dashboardIncidents})
	if err != nil {
		return nil, 0, err
	}
	if result, err = httputil.IncidentListResponse(ctx, result); err != nil {
		return nil, 0, err
	}
	rows, err := httputil.PageRows[*storage.Incident](result)
	if err != nil {
		return nil, 0, err
	}
	return rows, int(result.Total), nil
}

func monitorIDs(monitors []*storage.Monitor) []int64 {
	ids := make([]int64, len(monitors))
	for i, m := range monitors {
		ids[i] = m.ID
	}
	return ids
}

// monitorTypeFilter ignores an unknown type, like the other list filters.
func monitorTypeFilter(r *http.Request) string {
	if monitorType := r.URL.Query().Get("type"); validate.ValidMonitorTypes[monitorType] {
		return monitorType
	}
	return ""
}
