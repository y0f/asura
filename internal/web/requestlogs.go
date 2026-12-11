package web

import (
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

func (h *Handler) RequestLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p := httputil.ParsePagination(r, 20)

	f := storage.RequestLogFilter{
		Access:     actor(r).MonitorAccess("request_logs.read"),
		RouteGroup: q.Get("group"),
		Method:     q.Get("method"),
		ClientIP:   q.Get("ip"),
	}

	if sc := q.Get("status_code"); sc != "" {
		if code, err := strconv.Atoi(sc); err == nil {
			f.StatusCode = code
		}
	}

	now := time.Now().UTC()
	switch q.Get("range") {
	case "1h":
		f.From = now.Add(-1 * time.Hour)
	case "12h":
		f.From = now.Add(-12 * time.Hour)
	case "7d":
		f.From = now.AddDate(0, 0, -7)
	default:
		f.From = now.Add(-24 * time.Hour)
	}
	f.To = now

	result, err := lastPage(p, func(page storage.Pagination) (*storage.PaginatedResult, error) {
		return h.store.ListRequestLogs(r.Context(), f, page)
	})
	if err != nil {
		h.failRead(w, r, err, "failed to load request logs")
		return
	}

	stats, err := h.store.GetRequestLogStats(r.Context(), f.From, f.To, f.Access...)
	if err != nil {
		h.failRead(w, r, err, "failed to load request logs")
		return
	}

	topIPs, err := h.store.ListTopClientIPs(r.Context(), f.From, f.To, 50, f.Access...)
	if err != nil {
		h.failRead(w, r, err, "failed to load request logs")
		return
	}
	if f.ClientIP != "" {
		if !slices.Contains(topIPs, f.ClientIP) {
			topIPs = append([]string{f.ClientIP}, topIPs...)
		}
	}

	timeRange := q.Get("range")
	if timeRange == "" {
		timeRange = "24h"
	}

	lp := h.newLayoutParams(w, r, "Request logs", "logs")
	h.renderComponent(w, r, views.RequestLogListPage(views.RequestLogParams{
		LayoutParams: lp,
		Result:       result,
		Stats:        stats,
		Filter:       f.RouteGroup,
		ClientIP:     f.ClientIP,
		TimeRange:    timeRange,
		TopIPs:       topIPs,
	}))
}
