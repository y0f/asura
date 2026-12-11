package web

import (
	"net/http"

	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/web/views"
)

func (h *Handler) SLAReport(w http.ResponseWriter, r *http.Request) {
	month, entries, err := httputil.SLAReport(r, h.store)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	readable := make(map[int64]bool, len(entries))
	for _, entry := range entries {
		readable[entry.MonitorID] = actor(r).Key.AllowsMonitor("monitors.read", entry.MonitorID, entry.MonitorGroupID)
	}
	h.renderComponent(w, r, views.SLAReportPage(views.SLAReportParams{
		LayoutParams:     h.newLayoutParams(w, r, "SLA report", "sla"),
		ReadableMonitors: readable,
		Entries:          entries,
		Period:           month,
	}))
}

func (h *Handler) SLAExport(w http.ResponseWriter, r *http.Request) {
	month, entries, err := httputil.SLAReport(r, h.store)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httputil.WriteSLAReport(w, month, entries)
}
