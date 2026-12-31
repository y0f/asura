package web

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

// formTime reads a datetime-local input, in UTC. Its seconds are optional.
func formTime(r *http.Request, name string) (time.Time, error) {
	value := r.FormValue(name)
	if len(value) == len("2006-01-02T15:04") {
		value += ":00"
	}
	return time.Parse("2006-01-02T15:04:05", value)
}

// parseForm reads the submitted form and answers 400 when it is malformed.
// Browsers submit every line break as CRLF, which nobody typed.
func (h *Handler) parseForm(w http.ResponseWriter, r *http.Request) bool {
	if err := parseForm(r); err != nil {
		h.fail(w, r, err)
		return false
	}
	return true
}

// parseForm undoes the line breaks that browsers post.
func parseForm(r *http.Request) error {
	if err := r.ParseForm(); err != nil {
		return app.InvalidInput("invalid form")
	}
	for _, values := range r.Form {
		for i, value := range values {
			values[i] = strings.ReplaceAll(value, "\r\n", "\n")
		}
	}
	return nil
}

// pathID reads the {id} in the address and answers 404 when it is not one.
func (h *Handler) pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := httputil.ParseID(r)
	if err != nil {
		h.notFound(w, r)
		return 0, false
	}
	return id, true
}

// positiveIDs parses every value as an ID.
func positiveIDs(values []string) ([]int64, error) {
	var ids []int64
	for _, value := range values {
		id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid ID %q", value)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// optionalID returns the ID in a form field or query value, or nil when it
// does not hold one.
func optionalID(value string) *int64 {
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return nil
	}
	return &id
}

// formInt treats a blank or malformed number as zero, the unset value.
func formInt(r *http.Request, name string) int {
	raw := r.FormValue(name)
	value, err := strconv.Atoi(raw)
	if err != nil {
		// A number field also accepts and submits 1e1 for 10.
		if number, err := strconv.ParseFloat(raw, 64); err == nil && number == math.Trunc(number) && math.Abs(number) <= math.MaxInt32 {
			return int(number)
		}
	}
	return value
}

// formSeconds reads a DurationField. A number too large for any duration is
// returned as it is, for validation to reject.
func formSeconds(r *http.Request, name string) int {
	amount := formInt(r, name)
	unit := formInt(r, name+"_unit")
	if unit <= 0 || amount < 0 || amount > math.MaxInt/unit {
		return amount
	}
	return amount * unit
}

func formOn(r *http.Request, name string) bool {
	return r.FormValue(name) == "on"
}

// lastPage lists a page, or the last one when the page asked for is past it.
func lastPage(page storage.Pagination, list func(storage.Pagination) (*storage.PaginatedResult, error)) (*storage.PaginatedResult, error) {
	result, err := list(page)
	if err != nil || result.TotalPages < 1 || page.Page <= result.TotalPages {
		return result, err
	}
	page.Page = result.TotalPages
	return list(page)
}
