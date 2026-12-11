package api

import (
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

func (h *Handler) ListAuditLog(w http.ResponseWriter, r *http.Request) {
	q := httputil.NewQuery(r)
	filter := storage.AuditLogFilter{
		Action:     q.String("action"),
		Entity:     q.String("entity"),
		APIKeyName: q.String("api_key"),
		From:       q.Time("from", time.Time{}),
		To:         q.Time("to", time.Time{}),
	}
	page := q.Pagination()
	if err := q.Err(); err != nil {
		httputil.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	result, err := h.store.ListAuditLog(r.Context(), filter, page)
	if err == nil {
		result, err = pageListing[*storage.AuditEntry](result)
	}
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list audit log"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, result)
}
