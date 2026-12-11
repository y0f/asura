package web

import (
	"net/http"

	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/web/views"
)

var errorHeadings = map[int]string{
	http.StatusForbidden:          "Access denied",
	http.StatusNotFound:           "Page not found",
	http.StatusMethodNotAllowed:   "Page not found",
	http.StatusServiceUnavailable: "Try again in a moment",
}

// errorPage answers with a page that says what went wrong and leads back.
func (h *Handler) errorPage(w http.ResponseWriter, r *http.Request, status int, message string) {
	heading := errorHeadings[status]
	switch {
	case heading != "":
	case status >= http.StatusInternalServerError:
		heading = "Something went wrong"
	default:
		heading = "That did not work"
	}
	params := views.ErrorParams{LayoutParams: views.LayoutParams{Title: heading, BasePath: h.cfg.Server.BasePath}, Message: message}
	if httputil.GetAPIKey(r.Context()) != nil {
		params.LayoutParams, params.SignedIn = h.newLayoutParams(w, r, heading, ""), true
	}
	w.Header().Set("Cache-Control", "no-store")
	setPageHeaders(w, componentCSP+h.cspFrameDirective)
	w.WriteHeader(status)
	if err := views.ErrorPage(params).Render(r.Context(), w); err != nil {
		h.logger.Error("templ render", "error", err)
	}
}

func (h *Handler) notFound(w http.ResponseWriter, r *http.Request) {
	h.errorPage(w, r, http.StatusNotFound, "It may have been moved or deleted, or the address is wrong.")
}

func (h *Handler) forbidden(w http.ResponseWriter, r *http.Request) {
	h.errorPage(w, r, http.StatusForbidden, "Your API key does not allow this.")
}

// Unmatched answers a request for which no route exists, inside the app for a
// visitor who is signed in.
func (h *Handler) Unmatched(w http.ResponseWriter, r *http.Request, status int) {
	page := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status == http.StatusNotFound {
			h.notFound(w, r)
			return
		}
		h.errorPage(w, r, status, "This address cannot be opened directly.")
	})
	h.withSession(page, page).ServeHTTP(w, r)
}

// PublicError answers a failed request on a public page.
func (h *Handler) PublicError(w http.ResponseWriter, r *http.Request, status int, message string) {
	if status == http.StatusNotFound {
		h.notFound(w, r)
		return
	}
	h.errorPage(w, r, status, sentence(message))
}
