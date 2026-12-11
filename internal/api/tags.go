package api

import (
	"net/http"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

func (h *Handler) ListTags(w http.ResponseWriter, r *http.Request) {
	tags, err := h.store.ListTags(r.Context())
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list tags"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, listing(tags))
}

func (h *Handler) CreateTag(w http.ResponseWriter, r *http.Request) {
	var tag storage.Tag
	if !h.decode(w, r, &tag) {
		return
	}
	if err := h.app.Tags.Create(r.Context(), actor(r), &tag); err != nil {
		h.fail(w, r, err)
		return
	}
	writeSaved(w, http.StatusCreated, actor(r).Can("tags.read"), tag.ID, tag)
}

func (h *Handler) UpdateTag(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var tag storage.Tag
	if !h.decode(w, r, &tag) {
		return
	}
	tag.ID = id
	if err := h.app.Tags.Update(r.Context(), actor(r), &tag); err != nil {
		h.fail(w, r, err)
		return
	}
	writeSaved(w, http.StatusOK, actor(r).Can("tags.read"), tag.ID, tag)
}

func (h *Handler) DeleteTag(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.app.Tags.Delete(r.Context(), actor(r), id); err != nil {
		h.fail(w, r, err)
		return
	}
	writeStatus(w, "deleted")
}
