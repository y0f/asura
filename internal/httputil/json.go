package httputil

import (
	"encoding/json"
	"net/http"

	"github.com/y0f/asura/v4/internal/app"
)

// ErrorBody is the JSON form of every API error. Error is for people; Code is
// a stable identifier for programs.
type ErrorBody struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

var errorCodes = map[int]string{
	http.StatusBadRequest:            "invalid_request",
	http.StatusUnauthorized:          "unauthorized",
	http.StatusForbidden:             "forbidden",
	http.StatusNotFound:              "not_found",
	http.StatusMethodNotAllowed:      "method_not_allowed",
	http.StatusConflict:              "conflict",
	http.StatusRequestEntityTooLarge: "payload_too_large",
	http.StatusUnprocessableEntity:   "invalid_request",
	http.StatusTooManyRequests:       "rate_limited",
	http.StatusInternalServerError:   "internal",
	http.StatusBadGateway:            "upstream_failed",
	http.StatusServiceUnavailable:    "unavailable",
}

// ErrorCode returns the stable error code of an HTTP status.
func ErrorCode(status int) string {
	if code, ok := errorCodes[status]; ok {
		return code
	}
	if status >= http.StatusInternalServerError {
		return "internal"
	}
	return "invalid_request"
}

func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func WriteError(w http.ResponseWriter, status int, message string) {
	WriteJSON(w, status, ErrorBody{Error: message, Code: ErrorCode(status)})
}

var kindStatus = map[app.Kind]int{
	app.Internal:      http.StatusInternalServerError,
	app.Invalid:       http.StatusBadRequest,
	app.Unprocessable: http.StatusUnprocessableEntity,
	app.TooLarge:      http.StatusRequestEntityTooLarge,
	app.Forbidden:     http.StatusForbidden,
	app.NotFound:      http.StatusNotFound,
	app.Conflict:      http.StatusConflict,
	app.Unavailable:   http.StatusServiceUnavailable,
	app.Upstream:      http.StatusBadGateway,
}

// StatusOf returns the HTTP status of a service error.
func StatusOf(err *app.Error) int {
	if status, ok := kindStatus[err.Kind]; ok {
		return status
	}
	return http.StatusInternalServerError
}
