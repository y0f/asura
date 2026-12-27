package monitor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/y0f/asura/v4/internal/assertion"
	"github.com/y0f/asura/v4/internal/checker"
	"github.com/y0f/asura/v4/internal/model"
	"github.com/y0f/asura/v4/internal/storage"
)

func TestConditionsOnAResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header()["Set-Cookie"] = []string{"lang=en", "session=abc"}
		w.Header()["Cache-Control"] = []string{"no-store", "private"}
		w.Header()["X-Limit"] = []string{"5", "50"}
		w.Header().Set("X-Empty", "")
		_, _ = w.Write([]byte(`{"error":null,"text":"null"}`))
	}))
	defer srv.Close()
	c := &checker.HTTPChecker{AllowPrivate: true}
	result, err := c.Check(t.Context(), &model.Monitor{Type: "http", Target: srv.URL, Timeout: 5})
	if err != nil || result.Status != "up" {
		t.Fatalf("setup: %+v %v", result, err)
	}

	for _, tc := range []struct{ kind, target, operator, value, want string }{
		{"header", "Set-Cookie", "contains", "lang=", "up"},
		{"header", "Set-Cookie", "contains", "session=", "up"},
		{"header", "set-cookie", "eq", "session=abc", "up"},
		{"header", "Set-Cookie", "contains", "missing=", "down"},
		{"header", "Set-Cookie", "not_contains", "session=", "down"},
		{"header", "Set-Cookie", "not_contains", "lang=", "down"},
		{"header", "Set-Cookie", "not_contains", "missing=", "up"},
		{"header", "Set-Cookie", "neq", "session=abc", "down"},
		{"header", "Set-Cookie", "neq", "other", "up"},
		{"header", "Set-Cookie", "exists", "", "up"},
		{"header", "Cache-Control", "contains", "private", "up"},
		{"header", "X-Limit", "gt", "10", "up"},
		{"header", "X-Limit", "gt", "100", "down"},
		{"header", "X-Empty", "exists", "", "up"},
		{"header", "X-Empty", "eq", "", "up"},
		{"header", "X-Missing", "exists", "", "down"},
		{"header", "X-Missing", "not_contains", "a", "down"},

		{"json_path", "error", "eq", "null", "up"},
		{"json_path", "error", "neq", "null", "down"},
		{"json_path", "error", "contains", "null", "up"},
		{"json_path", "error", "not_contains", "null", "down"},
		{"json_path", "error", "neq", "timeout", "up"},
		{"json_path", "error", "exists", "", "up"},
		// How null had to be written before.
		{"json_path", "error", "eq", "<nil>", "up"},
		{"json_path", "error", "neq", "<nil>", "down"},
		{"json_path", "text", "eq", "null", "up"},
		{"json_path", "text", "eq", "<nil>", "down"},
	} {
		raw, _ := json.Marshal(assertion.ConditionSet{Operator: "and", Groups: []assertion.ConditionGroup{{Operator: "and",
			Conditions: []assertion.Assertion{{Type: tc.kind, Target: tc.target, Operator: tc.operator, Value: tc.value}}}}})
		checked := *result
		if got := evaluateAssertions(&storage.Monitor{Assertions: raw}, &checked); got != tc.want {
			t.Errorf("%s %s %s %q: %s, want %s (%s)", tc.kind, tc.target, tc.operator, tc.value, got, tc.want, checked.Message)
		}
	}

	var stored map[string]string
	if err := json.Unmarshal([]byte(buildCheckResult(&storage.Monitor{}, result, "up").Headers), &stored); err != nil {
		t.Fatal(err)
	}
	if stored["Set-Cookie"] != "lang=en" || stored["Cache-Control"] != "no-store" {
		t.Errorf("stored headers: %v", stored)
	}
}
