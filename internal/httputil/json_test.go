package httputil

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/app"
)

func TestErrorCodes(t *testing.T) {
	for status, code := range map[int]string{
		400: "invalid_request", 401: "unauthorized", 403: "forbidden", 404: "not_found", 405: "method_not_allowed",
		409: "conflict", 413: "payload_too_large", 418: "invalid_request", 422: "invalid_request", 429: "rate_limited",
		500: "internal", 502: "upstream_failed", 503: "unavailable", 504: "internal",
	} {
		w := httptest.NewRecorder()
		WriteError(w, status, "message")
		want := `{"error":"message","code":"` + code + `"}`
		if got := strings.TrimSpace(w.Body.String()); w.Code != status || got != want || w.Header().Get("Content-Type") != "application/json" {
			t.Errorf("status %d: %d %s, want %s", status, w.Code, got, want)
		}
	}
}

func TestEveryKindOfServiceErrorHasAStatus(t *testing.T) {
	for kind := app.Internal; kind <= app.Upstream; kind++ {
		if _, ok := kindStatus[kind]; !ok {
			t.Errorf("kind %d has no status", kind)
		}
	}
	if status := StatusOf(&app.Error{Kind: app.Kind(99)}); status != http.StatusInternalServerError {
		t.Errorf("unknown kind: %d", status)
	}
}

func TestRateLimitedResponseSaysWhenToRetry(t *testing.T) {
	for _, tc := range []struct {
		rate float64
		want string
	}{{2, "1"}, {0.1, "10"}} {
		rl := NewRateLimiter(tc.rate, 1)
		t.Cleanup(rl.Stop)
		handler := rl.Middleware(nil)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
		rl.GetLimiter("192.0.2.1").Allow()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != tc.want || !strings.Contains(w.Body.String(), `"code":"rate_limited"`) {
			t.Errorf("rate %v: %d Retry-After %q %s", tc.rate, w.Code, w.Header().Get("Retry-After"), w.Body)
		}
	}
}
