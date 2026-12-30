package api

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/incident"
	"github.com/y0f/asura/v4/internal/storage"
)

func (h *Handler) ListIncidents(w http.ResponseWriter, r *http.Request) {
	q := httputil.NewQuery(r)
	filter := storage.IncidentListFilter{
		Status:                q.OneOf("status", incident.StatusOpen, incident.StatusAcknowledged, incident.StatusResolved),
		Search:                strings.TrimSpace(q.String("q")),
		Access:                actor(r).MonitorAccess("incidents.read"),
		MonitorReadAccess:     actor(r).MonitorAccess("monitors.read"),
		DiagnosticsReadAccess: actor(r).MonitorAccess("diagnostics.read"),
	}
	if id := q.ID("monitor_id"); id != nil {
		filter.MonitorID = *id
	}
	page := q.Pagination()
	if err := q.Err(); err != nil {
		httputil.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if utf8.RuneCountInString(filter.Search) > 255 {
		httputil.WriteError(w, http.StatusBadRequest, "q must be at most 255 characters")
		return
	}
	result, err := h.store.ListIncidentsFiltered(r.Context(), filter, page)
	if err == nil {
		result, err = httputil.IncidentListResponse(r.Context(), result)
	}
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list incidents"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, result)
}

func (h *Handler) GetIncident(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	inc, err := h.store.GetIncident(r.Context(), id, actor(r).MonitorAccess("incidents.read")...)
	if err != nil {
		h.fail(w, r, incidentReadError(err))
		return
	}
	access, diagnostics := httputil.DiagnosticReadAccess(r.Context(), "incidents.read", inc.MonitorID, inc.MonitorGroupID)
	events, err := h.store.ListIncidentEvents(r.Context(), id, access...)
	if err != nil {
		h.fail(w, r, incidentReadError(err))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"incident": httputil.IncidentReadResponse(r.Context(), inc),
		"timeline": httputil.IncidentEventsResponse(events, diagnostics),
	})
}

func incidentReadError(err error) error {
	return app.StoreError(err, "incident not found", "failed to process incident")
}

func (h *Handler) AckIncident(w http.ResponseWriter, r *http.Request) {
	h.changeIncident(w, r, h.app.Incidents.Acknowledge)
}

func (h *Handler) ResolveIncident(w http.ResponseWriter, r *http.Request) {
	h.changeIncident(w, r, h.app.Incidents.Resolve)
}

func (h *Handler) SetIncidentSeverity(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Severity string `json:"severity"`
	}
	if !h.decode(w, r, &req) {
		return
	}
	h.changeIncident(w, r, func(ctx context.Context, actor app.Actor, id int64) (*storage.Incident, error) {
		return h.app.Incidents.SetSeverity(ctx, actor, id, req.Severity)
	})
}

func (h *Handler) changeIncident(w http.ResponseWriter, r *http.Request, change func(context.Context, app.Actor, int64) (*storage.Incident, error)) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	inc, err := change(r.Context(), actor(r), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	readable := actor(r).Key.AllowsMonitor("incidents.read", inc.MonitorID, inc.MonitorGroupID)
	writeSaved(w, http.StatusOK, readable, inc.ID, httputil.IncidentReadResponse(r.Context(), inc))
}

func (h *Handler) DeleteIncident(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.app.Incidents.Delete(r.Context(), actor(r), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
