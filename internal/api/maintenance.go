package api

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

func (h *Handler) ListMaintenance(w http.ResponseWriter, r *http.Request) {
	windows, err := h.store.ListMaintenanceWindows(r.Context(), actor(r).MonitorAccess("maintenance.read")...)
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list maintenance windows"))
		return
	}
	for _, window := range windows {
		window.MonitorIDs = nonNil(window.MonitorIDs)
	}
	httputil.WriteJSON(w, http.StatusOK, listing(windows))
}

func (h *Handler) CreateMaintenance(w http.ResponseWriter, r *http.Request) {
	var window storage.MaintenanceWindow
	if !h.decode(w, r, &window) {
		return
	}
	if err := h.app.Maintenance.Create(r.Context(), actor(r), &window); err != nil {
		h.fail(w, r, err)
		return
	}
	h.writeMaintenance(w, r, http.StatusCreated, window.ID)
}

func (h *Handler) UpdateMaintenance(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var input struct {
		storage.MaintenanceWindow
		Active            *bool    `json:"active"`
		ShowOnStatusPages *bool    `json:"show_on_status_pages"`
		TimeZone          *string  `json:"time_zone"`
		MonitorIDs        *[]int64 `json:"monitor_ids"`
	}
	if !h.decode(w, r, &input) {
		return
	}
	update := app.MaintenanceUpdate{Window: input.MaintenanceWindow, Active: input.Active, ShowOnStatusPages: input.ShowOnStatusPages, TimeZone: input.TimeZone, MonitorIDs: input.MonitorIDs}
	if _, err := h.app.Maintenance.Update(r.Context(), actor(r), id, update); err != nil {
		h.fail(w, r, err)
		return
	}
	h.writeMaintenance(w, r, http.StatusOK, id)
}

func (h *Handler) ToggleMaintenance(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	window, err := h.app.Maintenance.Toggle(r.Context(), actor(r), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]bool{"active": window.Active})
}

func (h *Handler) DeleteMaintenance(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.app.Maintenance.Delete(r.Context(), actor(r), id); err != nil {
		h.fail(w, r, err)
		return
	}
	writeStatus(w, "deleted")
}

func (h *Handler) writeMaintenance(w http.ResponseWriter, r *http.Request, status int, id int64) {
	window, err := h.store.GetMaintenanceWindow(r.Context(), id, actor(r).MonitorAccess("maintenance.read")...)
	if err == nil {
		window.MonitorIDs = nonNil(window.MonitorIDs)
	} else if !errors.Is(err, sql.ErrNoRows) {
		h.logger.Error("api: read saved maintenance window", "id", id, "error", err)
	}
	writeSaved(w, status, err == nil, id, window)
}
