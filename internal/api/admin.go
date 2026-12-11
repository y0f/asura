package api

import (
	"net/http"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
)

func (h *Handler) DBVacuum(w http.ResponseWriter, r *http.Request) {
	if err := h.app.Database.Vacuum(r.Context(), actor(r)); err != nil {
		h.fail(w, r, err)
		return
	}
	writeStatus(w, "ok")
}

func (h *Handler) DBSize(w http.ResponseWriter, r *http.Request) {
	size, err := h.store.DBSize()
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to get database size"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]int64{"size_bytes": size})
}
