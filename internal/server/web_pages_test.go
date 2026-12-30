package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestReloadingARejectedFormOpensItsList(t *testing.T) {
	srv, _ := regressionServer(t, nil)
	t.Cleanup(srv.Close)
	cookie := webLoginCookie(t, srv, regressionAdminKey)
	for path, list := range map[string]string{
		"/tags/1": "/tags", "/on-call/1": "/on-call", "/on-call/1/override": "/on-call", "/maintenance/1": "/maintenance",
		"/notifications/1": "/notifications", "/escalation-policies/1": "/escalation-policies", "/proxies/1": "/proxies", "/status-pages/1": "/status-pages", "/agents/1": "/agents",
	} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != list {
			t.Errorf("GET %s: %d %q, want a redirect to %s", path, w.Code, w.Header().Get("Location"), list)
		}
	}
}

func TestInvalidIDsAreNotFound(t *testing.T) {
	srv, _ := regressionServer(t, nil)
	t.Cleanup(srv.Close)
	cookie := webLoginCookie(t, srv, regressionAdminKey)
	for _, path := range []string{"/monitors/x", "/monitors/0/edit", "/incidents/x", "/groups/-1", "/proxies/x/edit", "/status-pages/x/edit"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404", path, w.Code)
		}
	}
}

func TestStaticFilesAreNotListed(t *testing.T) {
	srv, _ := regressionServer(t, nil)
	t.Cleanup(srv.Close)
	for path, want := range map[string]int{"/static/": 404, "/static/missing.js": 404, "/static/forms.js": 200} {
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want || strings.Contains(w.Body.String(), "<html") {
			t.Errorf("GET %s: %d, want a plain %d", path, w.Code, want)
		}
	}
}

func TestHeadOnAStatusPageMatchesGet(t *testing.T) {
	srv, store := regressionServer(t, nil)
	t.Cleanup(srv.Close)
	if err := store.CreateStatusPage(context.Background(), &storage.StatusPage{Title: "Services", Slug: "services", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	srv.refreshStatusSlugs()
	for _, path := range []string{"/services", "/services/rss"} {
		var answers [2]*httptest.ResponseRecorder
		for i, method := range []string{http.MethodGet, http.MethodHead} {
			answers[i] = httptest.NewRecorder()
			srv.ServeHTTP(answers[i], httptest.NewRequest(method, path, nil))
		}
		if answers[0].Code != http.StatusOK || answers[1].Code != http.StatusOK || answers[0].Header().Get("Content-Type") != answers[1].Header().Get("Content-Type") {
			t.Errorf("%s: GET %d, HEAD %d", path, answers[0].Code, answers[1].Code)
		}
	}
}
