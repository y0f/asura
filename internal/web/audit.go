package web

import (
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

func (h *Handler) AuditLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p := httputil.ParsePagination(r, 20)

	f := storage.AuditLogFilter{
		Action:     q.Get("action"),
		Entity:     q.Get("entity"),
		APIKeyName: q.Get("api_key"),
	}

	now := time.Now().UTC()
	timeRange := q.Get("range")
	switch timeRange {
	case "24h":
		f.From = now.Add(-24 * time.Hour)
	case "30d":
		f.From = now.AddDate(0, 0, -30)
	default:
		timeRange = "7d"
		f.From = now.AddDate(0, 0, -7)
	}
	f.To = now

	result, err := lastPage(p, func(page storage.Pagination) (*storage.PaginatedResult, error) {
		return h.store.ListAuditLog(r.Context(), f, page)
	})
	if err != nil {
		h.failRead(w, r, err, "failed to load audit log")
		return
	}

	lp := h.newLayoutParams(w, r, "Audit log", "audit")
	h.renderComponent(w, r, views.AuditLogPage(views.AuditLogParams{
		LayoutParams: lp,
		Result:       result,
		Filter:       f,
		TimeRange:    timeRange,
	}))
}
