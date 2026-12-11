package api

import (
	"net/http"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
)

func (h *Handler) Export(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	query := httputil.NewQuery(r)
	redacted := query.Bool("redact_secrets")
	if err := query.Err(); err != nil {
		httputil.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	body, err := h.app.Configuration.Export(r.Context(), actor(r), redacted)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="asura-export.json"`)
	w.Write(body)
}

func (h *Handler) Import(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	defer r.Body.Close()
	query := r.URL.Query()
	stats, err := h.app.Configuration.Import(r.Context(), actor(r), app.ImportRequest{
		Body:         r.Body,
		Mode:         query.Get("mode"),
		AgentMapping: query.Get("agent_mapping"),
	})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httputil.WriteJSON(w, http.StatusOK, stats)
}
