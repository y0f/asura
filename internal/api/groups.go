package api

import (
	"net/http"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

func (h *Handler) ListGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := h.store.ListMonitorGroups(r.Context())
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list groups"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, listing(groups))
}

func (h *Handler) CreateGroup(w http.ResponseWriter, r *http.Request) {
	var group storage.MonitorGroup
	if !h.decode(w, r, &group) {
		return
	}
	if err := h.app.Groups.Create(r.Context(), actor(r), &group); err != nil {
		h.fail(w, r, err)
		return
	}
	writeSaved(w, http.StatusCreated, actor(r).Can("groups.read"), group.ID, group)
}

func (h *Handler) UpdateGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var group storage.MonitorGroup
	if !h.decode(w, r, &group) {
		return
	}
	group.ID = id
	if err := h.app.Groups.Update(r.Context(), actor(r), &group); err != nil {
		h.fail(w, r, err)
		return
	}
	writeSaved(w, http.StatusOK, actor(r).Can("groups.read"), group.ID, group)
}

func (h *Handler) DeleteGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.app.Groups.Delete(r.Context(), actor(r), id); err != nil {
		h.fail(w, r, err)
		return
	}
	writeStatus(w, "deleted")
}
