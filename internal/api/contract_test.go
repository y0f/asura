package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
)

func assertError(t *testing.T, w *httptest.ResponseRecorder, status int, code, message string) {
	t.Helper()
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body) != 2 {
		t.Fatalf("not an error body: %s", w.Body)
	}
	if w.Code != status || body["code"] != code || !strings.Contains(body["error"], message) {
		t.Errorf("%d %s, want %d %s %q", w.Code, w.Body, status, code, message)
	}
}

func TestInvalidQueryParametersAreRejectedByName(t *testing.T) {
	env := newTestEnv(t, headless, false, nil)
	for path, parameters := range map[string][]string{
		"/monitors":              {"page=0", "page=x", "per_page=0", "per_page=101", "status=wat", "type=wat", "sort=wat", "group=0", "tag=x"},
		"/incidents":             {"page=-1", "per_page=1000", "status=wat", "monitor_id=x"},
		"/notifications/history": {"page=x", "status=wat", "channel_id=-1"},
		"/request-logs":          {"per_page=x", "status_code=99", "monitor_id=0", "from=yesterday"},
		"/request-logs/stats":    {"to=tomorrow"},
		"/audit":                 {"page=x", "from=1"},
	} {
		for _, parameter := range parameters {
			t.Run(path+"?"+parameter, func(t *testing.T) {
				name, _, _ := strings.Cut(parameter, "=")
				w := env.do("GET", "/api/v1"+path+"?"+parameter, "", admin)
				assertError(t, w, http.StatusBadRequest, "invalid_request", name+" must be")
			})
		}
	}
}

func TestListsAreNeverNull(t *testing.T) {
	env := newTestEnv(t, headless, false, nil)
	for _, path := range []string{
		"/monitors", "/incidents", "/notifications", "/notifications/history", "/maintenance", "/groups", "/tags", "/proxies",
		"/escalation-policies", "/status-pages", "/on-call", "/on-call/current", "/agents", "/agents/status", "/audit",
		"/request-logs", "/request-logs/stats", "/reports/sla",
	} {
		w := env.do("GET", "/api/v1"+path, "", admin)
		if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "null") {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
}

func TestObjectListFieldsAreNeverNull(t *testing.T) {
	env := newTestEnv(t, headless, false, nil)
	for _, tc := range []struct{ path, body, field string }{
		{"/monitors", `{"name":"a","type":"tcp","target":"example.com:80"}`, "tags"},
		{"/notifications", `{"name":"a","type":"webhook","settings":{"url":"https://example.com"}}`, "events"},
		{"/maintenance", `{"name":"a","recurring":"manual","start_time":"2026-01-01T00:00:00Z","end_time":"2026-01-01T01:00:00Z"}`, "monitor_ids"},
	} {
		w := env.do("POST", "/api/v1"+tc.path, tc.body, admin)
		if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"`+tc.field+`":[]`) {
			t.Errorf("POST %s: %d %s", tc.path, w.Code, w.Body)
		}
	}
}

func TestMissingObjectsAndInvalidIDs(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) {
		headless(c)
		c.Server.RateLimitBurst = 1000
	}, false, nil)
	for _, route := range []struct{ method, path, body string }{
		{"GET", "/monitors/ID", ""}, {"PUT", "/monitors/ID", `{"name":"a"}`}, {"DELETE", "/monitors/ID", ""},
		{"GET", "/monitors/ID/checks", ""}, {"GET", "/monitors/ID/changes", ""}, {"GET", "/monitors/ID/metrics", ""},
		{"GET", "/incidents/ID", ""}, {"DELETE", "/incidents/ID", ""},
		{"DELETE", "/groups/ID", ""}, {"DELETE", "/tags/ID", ""}, {"DELETE", "/proxies/ID", ""},
		{"DELETE", "/notifications/ID", ""}, {"DELETE", "/maintenance/ID", ""}, {"DELETE", "/escalation-policies/ID", ""},
		{"DELETE", "/on-call/ID", ""}, {"DELETE", "/agents/ID", ""}, {"DELETE", "/status-pages/ID", ""},
		{"GET", "/status-pages/ID/subscribers", ""},
		{"PUT", "/groups/ID", `{"name":"a"}`}, {"PUT", "/tags/ID", `{"name":"a"}`}, {"PUT", "/status-pages/ID", `{"title":"a"}`},
		{"POST", "/incidents/ID/ack", ""}, {"POST", "/monitors/ID/pause", ""},
	} {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			at := func(id string) *httptest.ResponseRecorder {
				return env.do(route.method, "/api/v1"+strings.Replace(route.path, "ID", id, 1), route.body, admin)
			}
			assertError(t, at("999"), http.StatusNotFound, "not_found", "not found")
			for _, id := range []string{"0", "-1", "abc"} {
				assertError(t, at(id), http.StatusBadRequest, "invalid_request", "invalid")
			}
		})
	}
}

func TestErrorsCarryTheirCode(t *testing.T) {
	const reader = "contract-reader-key"
	env := newTestEnv(t, func(c *config.Config) {
		headless(c)
		c.Server.MaxBodySize = 1024
		c.Auth.APIKeys = append(c.Auth.APIKeys, config.APIKeyConfig{Name: "reader", Hash: config.HashAPIKey(reader), Permissions: []string{"monitors.read"}})
	}, false, nil)
	assertError(t, env.do("GET", "/api/v1/monitors", "", nil), http.StatusUnauthorized, "unauthorized", "missing API key")
	assertError(t, env.do("GET", "/api/v1/monitors", "", map[string]string{"X-API-Key": "wrong"}), http.StatusUnauthorized, "unauthorized", "invalid API key")
	assertError(t, env.do("DELETE", "/api/v1/monitors/1", "", map[string]string{"X-API-Key": reader}), http.StatusForbidden, "forbidden", "forbidden")
	assertError(t, env.do("GET", "/api/v1/agent/jobs", "", nil), http.StatusUnauthorized, "unauthorized", "missing agent token")
	assertError(t, env.do("POST", "/api/v1/groups", `{"name":"`+strings.Repeat("a", 2048)+`"}`, admin), http.StatusRequestEntityTooLarge, "payload_too_large", "request body too large")
	assertError(t, env.do("POST", "/api/v1/groups", `{`, admin), http.StatusBadRequest, "invalid_request", "invalid request body")

	if w := env.do("POST", "/api/v1/tags", `{"name":"twice"}`, admin); w.Code != http.StatusCreated {
		t.Fatalf("create tag: %d %s", w.Code, w.Body)
	}
	assertError(t, env.do("POST", "/api/v1/tags", `{"name":"twice"}`, admin), http.StatusConflict, "conflict", "")
}

func TestRateLimitsSayWhenToRetry(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) {
		headless(c)
		c.Server.RateLimitPerSec, c.Server.RateLimitBurst = 0.01, 1
	}, false, nil)
	env.do("GET", "/api/v1/health", "", nil)
	w := env.do("GET", "/api/v1/health", "", nil)
	assertError(t, w, http.StatusTooManyRequests, "rate_limited", "rate limit exceeded")
	if w.Header().Get("Retry-After") != "100" {
		t.Errorf("Retry-After %q", w.Header().Get("Retry-After"))
	}
}

func TestPasswordAttemptLimitSaysWhenToRetry(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) {
		c.Auth.Login.RateLimitPerSec, c.Auth.Login.RateLimitBurst = 0.01, 1
	}, false, nil)
	env.createStatusPage(t, `{"title":"Locked","slug":"locked","enabled":true,"password":"s3cret"}`)
	wrong := map[string]string{"X-Status-Page-Password": "wrong"}
	env.do("GET", "/api/v1/status-pages/1/public", "", wrong)
	w := env.do("GET", "/api/v1/status-pages/1/public", "", wrong)
	assertError(t, w, http.StatusTooManyRequests, "rate_limited", "too many password attempts")
	if w.Header().Get("Retry-After") == "" {
		t.Error("no Retry-After header")
	}
}

func TestInvalidStatusPageSlugIsRejected(t *testing.T) {
	env := newTestEnv(t, headless, false, nil)
	for _, slug := range []string{"has spaces", "login", strings.Repeat("a", 51)} {
		w := env.do("POST", "/api/v1/status-pages", `{"title":"Page","slug":"`+slug+`"}`, admin)
		assertError(t, w, http.StatusBadRequest, "invalid_request", "slug")
	}
	var pages struct{ Data []storage.StatusPage }
	w := env.do("GET", "/api/v1/status-pages", "", admin)
	if err := json.Unmarshal(w.Body.Bytes(), &pages); err != nil || len(pages.Data) != 0 {
		t.Fatalf("rejected pages were saved: %s", w.Body)
	}
}
