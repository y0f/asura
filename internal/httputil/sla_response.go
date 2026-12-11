package httputil

import (
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/sla"
	"github.com/y0f/asura/v4/internal/storage"
)

// SLAReport returns the first day of the requested month and its report. Names of
// monitors the caller may not read are left out.
func SLAReport(r *http.Request, store storage.Store) (time.Time, []*sla.ReportEntry, error) {
	year, month, err := sla.ParsePeriod(r.URL.Query().Get("period"), time.Now().UTC())
	if err != nil {
		return time.Time{}, nil, app.InvalidInput(err.Error())
	}
	caller := Actor(r.Context())
	entries, err := sla.ComputeReport(r.Context(), store, year, month, caller.MonitorAccess("sla.read")...)
	if err != nil {
		return time.Time{}, nil, app.StoreError(err, "", "failed to compute SLA report")
	}
	for _, entry := range entries {
		if !caller.Key.AllowsMonitor("monitors.read", entry.MonitorID, entry.MonitorGroupID) {
			entry.MonitorName = ""
		}
	}
	if entries == nil {
		entries = []*sla.ReportEntry{}
	}
	return time.Date(year, month, 1, 0, 0, 0, 0, time.UTC), entries, nil
}

// WriteSLAReport answers with the report as a file.
func WriteSLAReport(w http.ResponseWriter, month time.Time, entries []*sla.ReportEntry) {
	period := month.Format("2006-01")
	w.Header().Set("Content-Disposition", "attachment; filename=sla-report-"+period+".json")
	WriteJSON(w, http.StatusOK, map[string]any{"period": period, "entries": entries})
}
