package httputil

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestQueryDefaultsAndValues(t *testing.T) {
	q := NewQuery(httptest.NewRequest("GET", "/?page=3&per_page=100&id=7&at=2026-01-02T03:04:05Z&sort=name", nil))
	page := q.Pagination()
	at := q.Time("at", time.Time{})
	if id := q.ID("id"); id == nil || *id != 7 {
		t.Fatalf("id = %v", id)
	}
	if page.Page != 3 || page.PerPage != 100 || at.Year() != 2026 || q.OneOf("sort", "name") != "name" || q.Err() != nil {
		t.Fatalf("page %+v, at %v, error %v", page, at, q.Err())
	}

	q = NewQuery(httptest.NewRequest("GET", "/", nil))
	if page := q.Pagination(); page.Page != 1 || page.PerPage != 20 || q.ID("id") != nil || q.Int("n", 1, 5, 4) != 4 || q.OneOf("sort", "name") != "" || q.Err() != nil {
		t.Fatalf("defaults: %+v, error %v", page, q.Err())
	}
}

func TestQueryErrorNamesTheParameter(t *testing.T) {
	for query, name := range map[string]string{
		"page=0": "page", "page=-1": "page", "page=x": "page", "page=99999999999": "page",
		"per_page=0": "per_page", "per_page=101": "per_page", "per_page=1.5": "per_page",
		"id=0": "id", "id=-3": "id", "id=x": "id",
		"at=yesterday": "at", "sort=random": "sort",
	} {
		q := NewQuery(httptest.NewRequest("GET", "/?"+query, nil))
		q.Pagination()
		q.ID("id")
		q.Time("at", time.Time{})
		q.OneOf("sort", "name")
		if err := q.Err(); err == nil || !strings.HasPrefix(err.Error(), name+" must be ") {
			t.Errorf("?%s: error %v, want one naming %s", query, err, name)
		}
	}
}
