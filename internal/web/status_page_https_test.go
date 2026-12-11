package web

import (
	"net/http/httptest"
	"testing"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestPagePasswordExplainsARefusedCookie(t *testing.T) {
	h, store := storeHandler(t)
	h.cfg.Auth.Session.CookieSecure = true
	page := &storage.StatusPage{Title: "Page", Slug: "page", Enabled: true, PasswordHash: "hash"}
	if err := store.CreateStatusPage(t.Context(), page); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "http://status.test/page/auth", nil)
	r.Header.Set("Origin", "http://status.test")
	w := httptest.NewRecorder()
	h.StatusPageAuthPost(w, r, page.ID, page.Slug)
	if got := w.Header().Get("Location"); got != h.cfg.Server.BasePath+"/page/auth?error=https" {
		t.Errorf("redirected to %q", got)
	}
}
