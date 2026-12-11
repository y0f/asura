package api

import (
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/httputil"
)

func (h *Handler) Health(w http.ResponseWriter, r *http.Request) {
	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"uptime": time.Since(h.startTime).String(),
	})
}
