package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUnknownAddresses(t *testing.T) {
	c, _ := newContract(t)
	for path, html := range map[string]bool{"/nope": true, "/status/nope": true, "/api/v1/nope": false} {
		w := httptest.NewRecorder()
		c.server.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", path, w.Code)
		}
		if got := strings.HasPrefix(w.Header().Get("Content-Type"), "text/html"); got != html {
			t.Errorf("%s: content type %q", path, w.Header().Get("Content-Type"))
		}
		if html && (!strings.Contains(w.Body.String(), "Page not found") || w.Header().Get("Content-Security-Policy") == "") {
			t.Errorf("%s: no styled page with a policy", path)
		}
	}
}
