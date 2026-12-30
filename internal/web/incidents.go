package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/validate"
	"github.com/y0f/asura/v4/internal/web/views"
)

func (h *Handler) Incidents(w http.ResponseWriter, r *http.Request) {
	p := httputil.ParsePagination(r, 20)
	status := r.URL.Query().Get("status")
	if !validate.ValidIncidentStatuses[status] {
		status = ""
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	monitor, err := h.incidentMonitor(r)
	if err != nil {
		h.failRead(w, r, err, "failed to load incidents")
		return
	}
	filter := storage.IncidentListFilter{
		Status: status, Search: q,
		Access:                actor(r).MonitorAccess("incidents.read"),
		MonitorReadAccess:     actor(r).MonitorAccess("monitors.read"),
		DiagnosticsReadAccess: actor(r).MonitorAccess("diagnostics.read"),
	}
	if monitor != nil {
		filter.MonitorID = monitor.ID
	}
	result, err := lastPage(p, func(page storage.Pagination) (*storage.PaginatedResult, error) {
		return h.store.ListIncidentsFiltered(r.Context(), filter, page)
	})
	if err == nil {
		result, err = httputil.IncidentListResponse(r.Context(), result)
	}
	if err != nil {
		h.failRead(w, r, err, "failed to load incidents")
		return
	}
	h.renderComponent(w, r, views.IncidentListPage(views.IncidentListParams{
		LayoutParams: h.newLayoutParams(w, r, "Incidents", "incidents"),
		Result:       result, Monitor: monitor, Filter: status, Search: q,
	}))
}

// incidentMonitor is the monitor the list is limited to. It ignores one that
// does not exist or that the key may not read, like the other list filters.
func (h *Handler) incidentMonitor(r *http.Request) (*storage.Monitor, error) {
	id := optionalID(r.URL.Query().Get("monitor"))
	if id == nil {
		return nil, nil
	}
	monitor, err := h.store.GetMonitor(r.Context(), *id, actor(r).MonitorAccess("monitors.read")...)
	return monitor, ignoreMissing(err)
}

func (h *Handler) IncidentDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	inc, err := h.store.GetIncident(r.Context(), id, actor(r).MonitorAccess("incidents.read")...)
	if err != nil {
		h.failRead(w, r, err, "failed to load incident")
		return
	}
	access, diagnostics := httputil.DiagnosticReadAccess(r.Context(), "incidents.read", inc.MonitorID, inc.MonitorGroupID)
	events, err := h.store.ListIncidentEvents(r.Context(), id, access...)
	if err != nil {
		h.failRead(w, r, err, "failed to load incident")
		return
	}
	h.renderComponent(w, r, views.IncidentDetailPage(views.IncidentDetailParams{
		LayoutParams: h.newLayoutParams(w, r, fmt.Sprintf("Incident #%d", id), "incidents"),
		Incident:     httputil.IncidentReadResponse(r.Context(), inc),
		Events:       httputil.IncidentEventsResponse(events, diagnostics),
	}))
}

func (h *Handler) IncidentAck(w http.ResponseWriter, r *http.Request) {
	h.changeIncident(w, r, "Incident acknowledged", h.app.Incidents.Acknowledge)
}

func (h *Handler) IncidentResolve(w http.ResponseWriter, r *http.Request) {
	h.changeIncident(w, r, "Incident resolved", h.app.Incidents.Resolve)
}

func (h *Handler) IncidentSeverity(w http.ResponseWriter, r *http.Request) {
	severity := r.FormValue("severity")
	h.changeIncident(w, r, "Severity set to "+severity, func(ctx context.Context, actor app.Actor, id int64) (*storage.Incident, error) {
		return h.app.Incidents.SetSeverity(ctx, actor, id, severity)
	})
}

func (h *Handler) changeIncident(w http.ResponseWriter, r *http.Request, message string, change func(context.Context, app.Actor, int64) (*storage.Incident, error)) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	inc, err := change(r.Context(), actor(r), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.setFlash(w, message)
	path := "/"
	if actor(r).Key.AllowsMonitor("incidents.read", inc.MonitorID, inc.MonitorGroupID) {
		path = fmt.Sprintf("/incidents/%d", id)
	}
	h.redirect(w, r, path)
}

func (h *Handler) IncidentDelete(w http.ResponseWriter, r *http.Request) {
	h.remove(w, r, h.app.Incidents.Delete, "Incident deleted", "/incidents")
}
