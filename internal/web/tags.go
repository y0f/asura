package web

import (
	"net/http"

	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

func (h *Handler) Tags(w http.ResponseWriter, r *http.Request) {
	h.renderTags(w, r, nil, views.Rejection{})
}

// renderTags lists the tags. A draft is a rejected submission, shown again in
// the form with the reason.
func (h *Handler) renderTags(w http.ResponseWriter, r *http.Request, draft *storage.Tag, rejected views.Rejection) {
	tags, err := h.store.ListTags(r.Context())
	if err != nil {
		h.failRead(w, r, err, "failed to load tags")
		return
	}
	h.renderComponent(w, r, views.TagListPage(views.TagListParams{
		LayoutParams: h.newLayoutParams(w, r, "Tags", "tags"),
		Tags:         tags,
		Draft:        draft,
		Rejection:    rejected,
	}))
}

func (h *Handler) TagCreate(w http.ResponseWriter, r *http.Request) {
	if !h.parseForm(w, r) {
		return
	}
	tag := tagForm(r, 0)
	if err := h.app.Tags.Create(r.Context(), actor(r), tag); err != nil {
		h.rejectTag(w, r, tag, err)
		return
	}
	h.done(w, r, "Tag created", "/tags")
}

func (h *Handler) TagUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	if !h.parseForm(w, r) {
		return
	}
	tag := tagForm(r, id)
	if err := h.app.Tags.Update(r.Context(), actor(r), tag); err != nil {
		h.rejectTag(w, r, tag, err)
		return
	}
	h.done(w, r, "Tag updated", "/tags")
}

func (h *Handler) TagDelete(w http.ResponseWriter, r *http.Request) {
	h.remove(w, r, h.app.Tags.Delete, "Tag deleted", "/tags")
}

func tagForm(r *http.Request, id int64) *storage.Tag {
	return &storage.Tag{ID: id, Name: r.FormValue("name"), Color: r.FormValue("color")}
}

// rejectTag shows an invalid submission again, so that it can be corrected.
func (h *Handler) rejectTag(w http.ResponseWriter, r *http.Request, tag *storage.Tag, err error) {
	if !h.correctable(r, "/tags", err) {
		h.failOn(w, r, "/tags", err)
		return
	}
	h.renderTags(w, r, tag, rejection(err))
}
