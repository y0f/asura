package api

import (
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

func (h *Handler) ListRequestLogs(w http.ResponseWriter, r *http.Request) {
	q := httputil.NewQuery(r)
	filter := storage.RequestLogFilter{
		Access:     actor(r).MonitorAccess("request_logs.read"),
		RouteGroup: q.String("group"),
		Method:     q.String("method"),
		StatusCode: q.Int("status_code", 100, 599, 0),
		MonitorID:  q.ID("monitor_id"),
		From:       q.Time("from", time.Time{}),
		To:         q.Time("to", time.Time{}),
	}
	page := q.Pagination()
	if err := q.Err(); err != nil {
		httputil.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	result, err := h.store.ListRequestLogs(r.Context(), filter, page)
	if err == nil {
		result, err = pageListing[*storage.RequestLog](result)
	}
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list request logs"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, result)
}

func (h *Handler) RequestLogStats(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	q := httputil.NewQuery(r)
	from, to := q.Time("from", now.Add(-24*time.Hour)), q.Time("to", now)
	if err := q.Err(); err != nil {
		httputil.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	stats, err := h.store.GetRequestLogStats(r.Context(), from, to, actor(r).MonitorAccess("request_logs.read")...)
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to get request log stats"))
		return
	}
	stats.TopPaths, stats.TopReferers = nonNil(stats.TopPaths), nonNil(stats.TopReferers)
	httputil.WriteJSON(w, http.StatusOK, stats)
}
