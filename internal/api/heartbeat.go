package api

import (
	"net/http"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
)

func (h *Handler) HeartbeatPing(w http.ResponseWriter, r *http.Request) {
	const missing = "heartbeat not found"
	token := r.PathValue("token")
	if token == "" {
		httputil.WriteError(w, http.StatusBadRequest, "token is required")
		return
	}
	heartbeat, err := h.store.GetHeartbeatByToken(r.Context(), token)
	if err != nil {
		h.fail(w, r, app.StoreError(err, missing, "failed to get heartbeat"))
		return
	}
	record := h.store.UpdateHeartbeatPing
	if h.pipeline != nil {
		record = h.pipeline.ProcessHeartbeatPing
	}
	if err := record(r.Context(), heartbeat.MonitorID, token); err != nil {
		h.fail(w, r, app.StoreError(err, missing, "failed to record ping"))
		return
	}
	writeStatus(w, "ok")
}
