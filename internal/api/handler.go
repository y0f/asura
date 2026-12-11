package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/monitor"
	"github.com/y0f/asura/v4/internal/storage"
)

type Handler struct {
	cfg       *config.Config
	store     storage.Store
	app       *app.App
	pipeline  *monitor.Pipeline
	logger    *slog.Logger
	startTime time.Time
	// loginRL throttles status page password attempts per client IP. It is
	// the web UI's login limiter, so the API and the web password forms share
	// one budget of attempts.
	loginRL *httputil.RateLimiter
}

// New returns the API handler. loginRL is the limiter shared with the web
// UI's login and status page password forms; the caller owns and stops it.
func New(cfg *config.Config, store storage.Store, services *app.App, pipeline *monitor.Pipeline, logger *slog.Logger, loginRL *httputil.RateLimiter) *Handler {
	return &Handler{
		cfg:       cfg,
		store:     store,
		app:       services,
		pipeline:  pipeline,
		logger:    logger,
		startTime: time.Now(),
		loginRL:   loginRL,
	}
}

func actor(r *http.Request) app.Actor {
	return httputil.Actor(r.Context())
}

// fail answers with the error of a service or a store read. Unexpected causes
// are logged here and never shown to the caller.
func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	appErr := app.AsError(err)
	status := httputil.StatusOf(appErr)
	if status >= http.StatusInternalServerError && appErr.Err != nil {
		h.logger.Error("api: "+appErr.Message, "method", r.Method, "route", r.Pattern, "error", appErr.Err)
	}
	httputil.WriteError(w, status, appErr.Message)
}

// pathID reads the {id} of the route and answers 400 when it is not valid.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := httputil.ParseID(r)
	if err != nil {
		httputil.WriteError(w, http.StatusBadRequest, err.Error())
		return 0, false
	}
	return id, true
}

// decode reads the JSON body into v and answers the error when it cannot.
func (h *Handler) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := h.readJSON(r, v); err != nil {
		h.fail(w, r, err)
		return false
	}
	return true
}

// readJSON accepts exactly one JSON document.
func (h *Handler) readJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return app.InvalidInput("request body is empty")
		}
		return h.rejectedJSON(r, err, "invalid request body"+invalidField(err))
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return h.rejectedJSON(r, err, "request body must contain exactly one JSON document")
	}
	return nil
}

// invalidField names the field that a decoder rejected. The rest of its error
// may quote what was submitted.
func invalidField(err error) string {
	var wrongType *json.UnmarshalTypeError
	if errors.As(err, &wrongType) && wrongType.Field != "" {
		return fmt.Sprintf(": field %q has the wrong type", wrongType.Field)
	}
	if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok && len(name) <= 100 {
		return ": unknown field " + name
	}
	return ""
}

func (h *Handler) rejectedJSON(r *http.Request, err error, message string) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return errBodyTooLarge
	}
	h.logger.Warn("invalid JSON request body", "method", r.Method, "route", r.Pattern)
	return app.InvalidInput(message)
}

var errBodyTooLarge = &app.Error{Kind: app.TooLarge, Message: "request body too large"}

// listing is the body of a collection that is not paginated.
func listing[T any](rows []T) map[string]any {
	return map[string]any{"data": nonNil(rows)}
}

func nonNil[T any](rows []T) []T {
	if rows == nil {
		return []T{}
	}
	return rows
}

// pageListing makes the rows of an empty page an empty array.
func pageListing[T any](result *storage.PaginatedResult) (*storage.PaginatedResult, error) {
	rows, err := httputil.PageRows[T](result)
	if err != nil {
		return nil, err
	}
	page := *result
	page.Data = nonNil(rows)
	return &page, nil
}

func writeStatus(w http.ResponseWriter, status string) {
	httputil.WriteJSON(w, http.StatusOK, map[string]string{"status": status})
}

// writeSaved answers a mutation with the saved object, or only its id when
// the caller may not read that kind of object.
func writeSaved(w http.ResponseWriter, status int, readable bool, id int64, saved any) {
	if !readable {
		saved = map[string]int64{"id": id}
	}
	httputil.WriteJSON(w, status, saved)
}
