package api

import (
	"encoding/json"
	"net/http"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
)

const statusPageMissing = "status page not found"

func (h *Handler) ListStatusPages(w http.ResponseWriter, r *http.Request) {
	pages, err := h.store.ListStatusPages(r.Context())
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list status pages"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, listing(pages))
}

func (h *Handler) GetStatusPage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	page, err := h.store.GetStatusPage(r.Context(), id)
	if err != nil {
		h.fail(w, r, app.StoreError(err, statusPageMissing, "failed to get status page"))
		return
	}
	monitors, err := h.store.ListStatusPageMonitors(r.Context(), id, actor(r).MonitorAccess("monitors.read")...)
	if err != nil {
		h.fail(w, r, app.StoreError(err, statusPageMissing, "failed to get status page monitors"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{"status_page": page, "monitors": nonNil(monitors)})
}

// statusPageFields is a page to save. A client may send back what it read, so
// the values that cannot be set are accepted and ignored.
type statusPageFields struct {
	app.StatusPageInput

	ID              json.RawMessage `json:"id"`
	PasswordEnabled json.RawMessage `json:"password_enabled"`
	MonitorCount    json.RawMessage `json:"monitor_count"`
	CreatedAt       json.RawMessage `json:"created_at"`
	UpdatedAt       json.RawMessage `json:"updated_at"`
}

// decodeStatusPage reads a page as its own fields, or as GetStatusPage wrote it.
func (h *Handler) decodeStatusPage(w http.ResponseWriter, r *http.Request) (app.StatusPageInput, bool) {
	var body struct {
		statusPageFields

		StatusPage *statusPageFields `json:"status_page"`
	}
	if !h.decode(w, r, &body) {
		return app.StatusPageInput{}, false
	}
	input := body.StatusPageInput
	if body.StatusPage == nil {
		return input, true
	}
	monitors := input.Monitors
	input.Monitors = nil
	if input != (app.StatusPageInput{}) || body.StatusPage.Monitors != nil {
		h.fail(w, r, app.InvalidInput("status_page may only be sent with monitors"))
		return app.StatusPageInput{}, false
	}
	input = body.StatusPage.StatusPageInput
	input.Monitors = monitors
	return input, true
}

func (h *Handler) CreateStatusPage(w http.ResponseWriter, r *http.Request) {
	input, ok := h.decodeStatusPage(w, r)
	if !ok {
		return
	}
	page, err := h.app.StatusPages.Create(r.Context(), actor(r), input)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeSaved(w, http.StatusCreated, actor(r).Can("status_pages.read"), page.ID, page)
}

func (h *Handler) UpdateStatusPage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	input, ok := h.decodeStatusPage(w, r)
	if !ok {
		return
	}
	page, err := h.app.StatusPages.Update(r.Context(), actor(r), id, input)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeSaved(w, http.StatusOK, actor(r).Can("status_pages.read"), page.ID, page)
}

func (h *Handler) DeleteStatusPage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.app.StatusPages.Delete(r.Context(), actor(r), id); err != nil {
		h.fail(w, r, err)
		return
	}
	writeStatus(w, "deleted")
}
