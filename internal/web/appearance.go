package web

import (
	"net/http"

	"github.com/y0f/asura/v4/internal/web/views"
)

// Appearance needs a signed-in key but no permission: the preferences on it
// live in the visitor's browser.
func (h *Handler) Appearance(w http.ResponseWriter, r *http.Request) {
	lp := h.newLayoutParams(w, r, "Appearance", "settings")
	h.renderComponent(w, r, views.AppearancePage(lp))
}
