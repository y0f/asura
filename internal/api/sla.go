package api

import (
	"errors"
	"net/http"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/sla"
)

var errNoSLATarget = app.InvalidInput("monitor has no SLA target configured")

func (h *Handler) MonitorSLA(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	m, ok := h.requireMonitor(w, r, id, "sla.read")
	if !ok {
		return
	}
	if !m.HasSampledMetrics() {
		h.fail(w, r, app.InvalidInput("sample-based SLA is unavailable for manual and heartbeat monitors"))
		return
	}
	if m.SLATarget <= 0 {
		h.fail(w, r, errNoSLATarget)
		return
	}
	status, err := sla.Compute(r.Context(), h.store, m.ID, actor(r).MonitorAccess("sla.read")...)
	if errors.Is(err, sla.ErrUnavailable) {
		h.fail(w, r, app.InvalidInput(err.Error()))
		return
	}
	if err != nil {
		h.fail(w, r, app.StoreError(err, monitorMissing, "failed to compute SLA"))
		return
	}
	if status.Target <= 0 {
		h.fail(w, r, errNoSLATarget)
		return
	}
	name := m.Name
	if !actor(r).Key.AllowsMonitor("monitors.read", m.ID, m.GroupID) {
		name = ""
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"monitor_id":   m.ID,
		"monitor_name": name,
		"sla":          status,
	})
}

func (h *Handler) SLAReport(w http.ResponseWriter, r *http.Request) {
	month, entries, err := httputil.SLAReport(r, h.store)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	breached := 0
	for _, entry := range entries {
		if entry.Breached {
			breached++
		}
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"period":   month.Format("2006-01"),
		"monitors": len(entries),
		"breached": breached,
		"entries":  entries,
	})
}

func (h *Handler) SLAReportExport(w http.ResponseWriter, r *http.Request) {
	month, entries, err := httputil.SLAReport(r, h.store)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httputil.WriteSLAReport(w, month, entries)
}
