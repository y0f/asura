package web

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
)

func TestFormsAreOnlyAcceptedFromAsura(t *testing.T) {
	h, _ := storeHandler(t)
	h.cfg.Server.ExternalURL = "https://status.example.test:8443"
	for _, tc := range []struct {
		name, site, origin string
		want               bool
	}{
		{"same origin", "same-origin", "", true},
		{"typed address", "none", "", true},
		{"another port", "same-site", "http://asura.test:8080", false},
		{"another site", "cross-site", "http://asura.test:8080", false},
		{"old browser", "", "http://asura.test:8080", true},
		{"old browser, another port", "", "http://asura.test:9000", false},
		{"old browser, no port", "", "http://asura.test", false},
		{"old browser, public address", "", "https://status.example.test:8443", true},
		{"old browser, public address over HTTP", "", "http://status.example.test:8443", false},
		{"no headers", "", "", false},
		{"opaque origin", "", "null", false},
	} {
		r := httptest.NewRequest("POST", "http://asura.test:8080/login", nil)
		for header, value := range map[string]string{"Sec-Fetch-Site": tc.site, "Origin": tc.origin} {
			if value != "" {
				r.Header.Set(header, value)
			}
		}
		if got := h.sameOrigin(r); got != tc.want {
			t.Errorf("%s: accepted %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestLostPortIsExplained(t *testing.T) {
	h, _ := storeHandler(t)
	var logged bytes.Buffer
	h.logger = slog.New(slog.NewTextHandler(&logged, nil))
	for origin, explained := range map[string]bool{"http://asura.test:9000": true, "http://attacker.test:9000": false} {
		r := httptest.NewRequest("POST", "http://asura.test/login", nil)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.LoginPost(w, r)
		if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "set server.external_url") != explained {
			t.Errorf("%s: %d, want an explanation: %v", origin, w.Code, explained)
		}
		if !strings.Contains(logged.String(), "origin="+origin+" host=asura.test") {
			t.Errorf("%s: logged %s", origin, logged.String())
		}
	}
}

func TestSignInExplainsARefusedCookie(t *testing.T) {
	h := newLoginHandler(t, config.Defaults())
	for _, tc := range []struct {
		name, url, origin, site string
		refused                 bool
	}{
		{"plain HTTP", "http://asura.test/login", "http://asura.test", "", true},
		{"HTTPS at a proxy", "http://asura.test/login", "https://asura.test", "", false},
		{"HTTPS", "https://asura.test/login", "https://asura.test", "same-origin", false},
		{"local machine", "http://localhost/login", "http://localhost", "same-origin", false},
		{"local machine, old browser", "http://127.0.0.1:8090/login", "http://127.0.0.1:8090", "", false},
		{"local IPv6 address", "http://[::1]:8090/login", "http://[::1]:8090", "", false},
	} {
		r := httptest.NewRequest("POST", tc.url, nil)
		r.Header.Set("Origin", tc.origin)
		if tc.site != "" {
			r.Header.Set("Sec-Fetch-Site", tc.site)
		}
		w := httptest.NewRecorder()
		h.LoginPost(w, r)
		if refused := strings.Contains(w.Body.String(), "Signing in needs HTTPS"); w.Code != http.StatusOK || refused != tc.refused {
			t.Errorf("%s: %d, refused %v, want %v", tc.name, w.Code, refused, tc.refused)
		}
	}
	h.cfg.Auth.Session.CookieSecure = false
	r := httptest.NewRequest("POST", "http://asura.test/login", nil)
	r.Header.Set("Origin", "http://asura.test")
	w := httptest.NewRecorder()
	h.LoginPost(w, r)
	if strings.Contains(w.Body.String(), "needs HTTPS") {
		t.Error("a cookie that works over HTTP is called refused")
	}
}

func TestSignInReturnsToThePage(t *testing.T) {
	h, _ := storeHandler(t)
	for _, tc := range []struct {
		name, path   string
		headers      map[string]string
		code         int
		header, want string
	}{
		{"page", "/monitors?page=2", nil, http.StatusSeeOther, "Location", "/login?next=" + url.QueryEscape("/monitors?page=2")},
		{"refresh", "/monitors/7", map[string]string{"HX-Request": "true", "HX-Current-URL": "http://asura.test/monitors/7"},
			http.StatusUnauthorized, "HX-Redirect", "/login?next=" + url.QueryEscape("/monitors/7")},
		{"link", "/tags", map[string]string{"HX-Request": "true", "HX-Boosted": "true", "HX-Current-URL": "http://asura.test/monitors"},
			http.StatusUnauthorized, "HX-Redirect", "/login?next=" + url.QueryEscape("/tags")},
	} {
		r := httptest.NewRequest("GET", tc.path, nil)
		for name, value := range tc.headers {
			r.Header.Set(name, value)
		}
		w := httptest.NewRecorder()
		h.signIn(w, r)
		if w.Code != tc.code || w.Header().Get(tc.header) != tc.want {
			t.Errorf("%s: %d %q, want %d %q", tc.name, w.Code, w.Header().Get(tc.header), tc.code, tc.want)
		}
	}
	for next, want := range map[string]string{
		"/monitors?page=2": "/monitors?page=2", "/": "", "//evil.test": "", "https://evil.test/": "",
		`/\evil.test`: "", "/%2Fevil.test": "", "/%5Cevil.test": "", "javascript:alert(1)": "", "": "",
	} {
		if got := h.returnPath(next); got != want {
			t.Errorf("return to %q: %q, want %q", next, got, want)
		}
	}
}

func TestPagePastTheLastShowsTheLast(t *testing.T) {
	h, store := storeHandler(t)
	ctx := context.Background()
	for i := range monitorsPerPage + 1 {
		m := &storage.Monitor{Name: fmt.Sprintf("Service %02d", i), Type: "http", Target: "https://example.test", Enabled: true, Interval: 60, Timeout: 10}
		if err := store.CreateMonitor(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	for path, page := range map[string]http.HandlerFunc{"/monitors": h.Monitors, "/": h.Dashboard} {
		w := httptest.NewRecorder()
		page(w, adminRequest("GET", path+"?page=999", nil))
		if body := w.Body.String(); !strings.Contains(body, "Service ") || strings.Contains(body, "No monitors yet") {
			t.Errorf("%s: the last page is not shown", path)
		}
	}
}
