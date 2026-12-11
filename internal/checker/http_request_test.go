package checker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket"

	"github.com/y0f/asura/v4/internal/model"
)

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func statusServer(t *testing.T, code int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }))
	t.Cleanup(srv.Close)
	return srv
}

func statusAssertion(value string) json.RawMessage {
	return json.RawMessage(`{"operator":"and","groups":[{"operator":"and","conditions":[{"type":"status_code","operator":"eq","value":"` + value + `"}]}]}`)
}

func TestStatusAssertionReplacesDefaultStatusRange(t *testing.T) {
	notFound := statusServer(t, http.StatusNotFound)
	bodyOnly := json.RawMessage(`{"groups":[{"conditions":[{"type":"body_contains","value":"x"}]}]}`)
	for _, tc := range []struct {
		name       string
		assertions json.RawMessage
		expected   int
		want       string
	}{
		{"no assertions", nil, 0, "down"},
		{"status assertion", statusAssertion("404"), 0, "up"},
		{"unrelated assertion", bodyOnly, 0, "down"},
		{"explicit expectation still applies", statusAssertion("404"), 200, "down"},
		{"malformed assertions", json.RawMessage(`{"groups":7}`), 0, "down"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			single := &model.Monitor{Target: notFound.URL, Timeout: 5, Assertions: tc.assertions,
				Settings: mustJSON(t, model.HTTPSettings{ExpectedStatus: tc.expected})}
			multi := &model.Monitor{Timeout: 5, Assertions: tc.assertions,
				Settings: mustJSON(t, model.MultiStepHTTPSettings{Steps: []model.HTTPStep{{URL: notFound.URL, ExpectedStatus: tc.expected}}})}
			for c, mon := range map[Checker]*model.Monitor{
				&HTTPChecker{AllowPrivate: true}:      single,
				&HTTPMultiChecker{AllowPrivate: true}: multi,
			} {
				got, err := c.Check(context.Background(), mon)
				if err != nil || got.Status != tc.want || got.StatusCode != http.StatusNotFound {
					t.Errorf("%s: result=%+v err=%v, want %s", c.Type(), got, err, tc.want)
				}
			}
		})
	}
}

func TestHTTPMultiStepStatus(t *testing.T) {
	ok, failing := statusServer(t, http.StatusNoContent), statusServer(t, http.StatusInternalServerError)
	check := func(assertions json.RawMessage, urls ...string) *Result {
		var settings model.MultiStepHTTPSettings
		for _, u := range urls {
			settings.Steps = append(settings.Steps, model.HTTPStep{URL: u})
		}
		got, err := (&HTTPMultiChecker{AllowPrivate: true}).Check(context.Background(),
			&model.Monitor{Timeout: 5, Assertions: assertions, Settings: mustJSON(t, settings)})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := check(nil, failing.URL, ok.URL); got.Status != "down" || !strings.Contains(got.Message, "Step 1: expected a 2xx or 3xx status, got 500") {
		t.Errorf("failing first step: %+v", got)
	}
	// The assertion sees the last step only, so it cannot excuse the first.
	if got := check(statusAssertion("204"), failing.URL, ok.URL); got.Status != "down" {
		t.Errorf("status assertion excused an intermediate step: %+v", got)
	}
	if got := check(nil, ok.URL, ok.URL); got.Status != "up" || got.StatusCode != http.StatusNoContent {
		t.Errorf("passing steps: %+v", got)
	}
}

func TestCustomHostHeader(t *testing.T) {
	var host atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host.Store(r.Host)
		if r.Header.Get("Upgrade") != "" {
			if conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}); err == nil {
				conn.CloseNow()
			}
		}
	}))
	defer srv.Close()
	headers := map[string]string{"host": "virtual.example"}
	for c, mon := range map[Checker]*model.Monitor{
		&HTTPChecker{AllowPrivate: true}: {Target: srv.URL, Settings: mustJSON(t, model.HTTPSettings{Headers: headers})},
		&HTTPMultiChecker{AllowPrivate: true}: {Settings: mustJSON(t, model.MultiStepHTTPSettings{
			Steps: []model.HTTPStep{{URL: srv.URL, Headers: headers}}})},
		&WebSocketChecker{AllowPrivate: true}: {Target: "ws" + strings.TrimPrefix(srv.URL, "http"), Settings: mustJSON(t, model.WebSocketSettings{Headers: headers})},
	} {
		mon.Timeout = 5
		host.Store("")
		got, err := c.Check(context.Background(), mon)
		if err != nil || got.Status != "up" || host.Load() != "virtual.example" {
			t.Errorf("%s: host=%q result=%+v err=%v", c.Type(), host.Load(), got, err)
		}
	}
}

// An HTTP proxy connects to whatever host a plain request names, so a custom
// Host must not replace the validated target.
func TestCustomHostHeaderCannotRedirectHTTPProxy(t *testing.T) {
	var requests atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer proxy.Close()
	headers := map[string]string{"Host": "169.254.169.254"}
	for c, mon := range map[Checker]*model.Monitor{
		&HTTPChecker{AllowPrivate: true}:      {Target: "http://public.example", Settings: mustJSON(t, model.HTTPSettings{Headers: headers})},
		&WebSocketChecker{AllowPrivate: true}: {Target: "ws://public.example", Settings: mustJSON(t, model.WebSocketSettings{Headers: headers})},
	} {
		mon.Timeout, mon.ProxyURL = 5, proxy.URL
		got, err := c.Check(context.Background(), mon)
		if err != nil || got.Status != "down" || !strings.Contains(got.Message, "Host header") || requests.Load() != 0 {
			t.Errorf("%s: result=%+v err=%v proxied=%d", c.Type(), got, err, requests.Load())
		}
	}
}

func TestOAuthTokenRejectedByTargetIsRefreshed(t *testing.T) {
	var issued atomic.Int64
	tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"access_token":"token-%d","expires_in":3600}`, issued.Add(1))
	}))
	defer tokens.Close()
	var revoked atomic.Value
	revoked.Store("")
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == revoked.Load() {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer target.Close()
	mon := &model.Monitor{ID: 7003, Target: target.URL, Timeout: 5,
		Settings: mustJSON(t, model.HTTPSettings{AuthMethod: "oauth2", OAuth2TokenURL: tokens.URL})}
	defer ClearOAuth2TokenCache(mon.ID)

	var statuses []string
	for i := range 4 {
		if i == 2 {
			revoked.Store("Bearer token-1")
		}
		got, err := (&HTTPChecker{AllowPrivate: true}).Check(context.Background(), mon)
		if err != nil {
			t.Fatal(err)
		}
		statuses = append(statuses, got.Status)
	}
	if got := strings.Join(statuses, " "); got != "up up down up" || issued.Load() != 2 {
		t.Fatalf("statuses = %s with %d tokens", got, issued.Load())
	}
}

func TestHTTPErrorsDoNotQuoteURLs(t *testing.T) {
	const secret = "extracted-s3cret"
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"token":"`+secret+`","malformed":"%zz`+secret+`"}`)
	}))
	defer source.Close()
	closed := httptest.NewServer(nil)
	closed.Close()

	multi := func(variable, url string) *model.Monitor {
		return &model.Monitor{Timeout: 5, Settings: mustJSON(t, model.MultiStepHTTPSettings{Steps: []model.HTTPStep{
			{URL: source.URL, ExtractVar: "v", ExtractJSON: variable}, {URL: url},
		}})}
	}
	for _, tc := range []struct {
		name    string
		checker Checker
		monitor *model.Monitor
	}{
		{"refused multi-step", &HTTPMultiChecker{AllowPrivate: true}, multi("token", closed.URL+"/?key={{v}}")},
		{"malformed multi-step", &HTTPMultiChecker{AllowPrivate: true}, multi("malformed", closed.URL+"/{{v}}")},
		{"refused", &HTTPChecker{AllowPrivate: true}, &model.Monitor{Target: closed.URL + "/?key=" + secret, Timeout: 5}},
		{"websocket", &WebSocketChecker{AllowPrivate: true}, &model.Monitor{Target: "ws" + strings.TrimPrefix(closed.URL, "http") + "/?key=" + secret, Timeout: 5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.checker.Check(context.Background(), tc.monitor)
			if err != nil || got.Status != "down" || got.Message == "" || strings.Contains(got.Message, secret) {
				t.Fatalf("result=%+v err=%v", got, err)
			}
		})
	}
}

func TestCacheBustURLKeepsItsParameterOutOfTheFragment(t *testing.T) {
	for target, prefix := range map[string]string{
		"https://example.test/a":       "https://example.test/a?_=",
		"https://example.test/a#b":     "https://example.test/a?_=",
		"https://example.test/a#b?c":   "https://example.test/a?_=",
		"https://example.test/a?b=1#c": "https://example.test/a?b=1&_=",
	} {
		if got := cacheBustURL(target); !strings.HasPrefix(got, prefix) {
			t.Errorf("cacheBustURL(%q) = %q, want %q...", target, got, prefix)
		}
	}
}
