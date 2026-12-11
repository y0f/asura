package httputil

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

const (
	defaultPerPage = 20
	maxPerPage     = 100
)

// Query reads typed query parameters of an API request. An absent parameter
// yields its default; the first malformed one is kept as Err, which names it.
type Query struct {
	values url.Values
	err    error
}

func NewQuery(r *http.Request) *Query {
	return &Query{values: r.URL.Query()}
}

func (q *Query) Err() error { return q.err }

func (q *Query) reject(name, requirement string) {
	if q.err == nil {
		q.err = fmt.Errorf("%s must be %s", name, requirement)
	}
}

func (q *Query) String(name string) string {
	return q.values.Get(name)
}

// Int returns an integer between low and high inclusive.
func (q *Query) Int(name string, low, high, fallback int) int {
	raw := q.values.Get(name)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < low || value > high {
		q.reject(name, fmt.Sprintf("an integer between %d and %d", low, high))
		return fallback
	}
	return value
}

// PositiveInt bounds the value to 32 bits, so that offsets derived from it
// cannot overflow.
func (q *Query) PositiveInt(name string, fallback int) int {
	raw := q.values.Get(name)
	if raw == "" {
		return fallback
	}
	value, err := strconv.ParseInt(raw, 10, 32)
	if err != nil || value < 1 {
		q.reject(name, "a positive integer")
		return fallback
	}
	return int(value)
}

// ID returns a positive ID, or nil when the parameter is absent.
func (q *Query) ID(name string) *int64 {
	raw := q.values.Get(name)
	if raw == "" {
		return nil
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		q.reject(name, "a positive ID")
		return nil
	}
	return &id
}

func (q *Query) Time(name string, fallback time.Time) time.Time {
	raw := q.values.Get(name)
	if raw == "" {
		return fallback
	}
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		q.reject(name, "an RFC3339 timestamp")
		return fallback
	}
	return at
}

// OneOf returns one of the allowed values, or "" when the parameter is absent.
func (q *Query) OneOf(name string, allowed ...string) string {
	value := q.values.Get(name)
	if value != "" && !slices.Contains(allowed, value) {
		q.reject(name, "one of: "+strings.Join(allowed, ", "))
		return ""
	}
	return value
}

// Bool accepts only "true" and "false". An absent parameter is false.
func (q *Query) Bool(name string) bool {
	return q.OneOf(name, "true", "false") == "true"
}

func (q *Query) Pagination() storage.Pagination {
	return storage.Pagination{
		Page:    q.PositiveInt("page", 1),
		PerPage: q.Int("per_page", 1, maxPerPage, defaultPerPage),
	}
}
