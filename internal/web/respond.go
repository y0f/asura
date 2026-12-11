package web

import (
	"context"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
)

func actor(r *http.Request) app.Actor {
	return httputil.Actor(r.Context())
}

// done returns to a page with a success toast.
func (h *Handler) done(w http.ResponseWriter, r *http.Request, message, path string) {
	h.setFlash(w, message)
	h.redirectToReadable(w, r, path)
}

// remove deletes the object in the address and returns to its list at path.
func (h *Handler) remove(w http.ResponseWriter, r *http.Request, remove func(context.Context, app.Actor, int64) error, message, path string) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	if err := remove(r.Context(), actor(r), id); err != nil {
		h.failOn(w, r, path, err)
		return
	}
	h.done(w, r, message, path)
}

// fail answers a failed request with an error page.
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	failure := app.AsError(err)
	if failure.Kind == app.NotFound {
		h.notFound(w, r)
		return
	}
	h.logFailure(r, failure)
	h.errorPage(w, r, httputil.StatusOf(failure), sentence(failure.Message))
}

// failRead answers a failed page load.
func (h *Handler) failRead(w http.ResponseWriter, r *http.Request, err error, failure string) {
	h.fail(w, r, app.StoreError(err, "not found", failure))
}

// failOn returns to a page with an error toast when the visitor can do
// something about the failure there, and shows an error page otherwise.
func (h *Handler) failOn(w http.ResponseWriter, r *http.Request, path string, err error) {
	failure := app.AsError(err)
	if failure.Kind == app.NotFound || failure.Kind == app.Forbidden || failure.Kind == app.Internal {
		h.fail(w, r, failure)
		return
	}
	h.logFailure(r, failure)
	h.setError(w, sentence(failure.Message))
	h.redirectToReadable(w, r, path)
}

func (h *Handler) logFailure(r *http.Request, failure *app.Error) {
	if httputil.StatusOf(failure) >= http.StatusInternalServerError && failure.Err != nil {
		h.logger.Error("web: "+failure.Message, "method", r.Method, "route", r.Pattern, "error", failure.Err)
	}
}

// sentence capitalizes a service message for display.
func sentence(message string) string {
	first, size := utf8.DecodeRuneInString(message)
	word, _, _ := strings.Cut(message, " ")
	if word == "oauth2" {
		return "OAuth2" + message[len(word):]
	}
	if strings.ContainsAny(word, "_.:/") || word != strings.ToLower(word) {
		return message
	}
	return string(unicode.ToUpper(first)) + message[size:]
}
