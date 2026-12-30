package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

func TestStatusPageFormListsSubscribersByPermission(t *testing.T) {
	h, store := storeHandler(t)
	page, _ := createProtectedStatusPage(t, store, false)
	form := func(permissions ...string) string {
		key := &config.APIKeyConfig{Name: "editor", Permissions: append(permissions, "status_pages.read", "status_pages.update")}
		r := httptest.NewRequest("GET", "/status-pages/"+strconvI(page.ID)+"/edit", nil)
		r.SetPathValue("id", strconvI(page.ID))
		w := httptest.NewRecorder()
		h.StatusPageForm(w, r.WithContext(context.WithValue(r.Context(), httputil.CtxKeyAPIKey, key)))
		if w.Code != http.StatusOK {
			t.Fatalf("edit page: %d", w.Code)
		}
		return w.Body.String()
	}

	if strings.Contains(form("subscribers.read"), "subscribers-title") {
		t.Error("the section shows while subscriptions are off and nobody is subscribed")
	}
	h.cfg.Subscriptions.Enabled = true
	if !strings.Contains(form("subscribers.read"), "No confirmed subscribers yet.") {
		t.Error("the page does not say that nobody is subscribed")
	}
	if _, err := h.app.StatusPages.Update(context.Background(), app.Actor{Key: &config.APIKeyConfig{Name: "admin", SuperAdmin: true}}, page.ID, app.StatusPageInput{ShowIncidents: new(bool)}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(form("subscribers.read"), "subscribers-title") {
		t.Error("the section shows while the page lists no incidents and nobody is subscribed")
	}

	for _, s := range []storage.StatusPageSubscriber{
		{Type: "email", Email: "reader@example.test", Confirmed: true},
		{Type: "email", Email: "pending@example.test"},
		{Type: "webhook", WebhookURL: "https://hooks.example.test/secret-token", Confirmed: true},
	} {
		s.StatusPageID = page.ID
		if err := store.CreateStatusPageSubscriber(context.Background(), &s); err != nil {
			t.Fatal(err)
		}
	}
	const remove = "/subscribers/${subscriber.id}/delete"
	for name, tc := range map[string]struct {
		permissions []string
		want, not   []string
	}{
		"neither":     {nil, nil, []string{"subscribers-title", "reader@example.test", remove}},
		"delete only": {[]string{"subscribers.delete"}, nil, []string{"subscribers-title", "reader@example.test", remove}},
		"read only":   {[]string{"subscribers.read"}, []string{"2 confirmed subscribers", "reader@example.test", "Webhook 3"}, []string{remove}},
		"both":        {[]string{"subscribers.read", "subscribers.delete"}, []string{"reader@example.test", remove}, nil},
	} {
		body := form(tc.permissions...)
		for _, want := range tc.want {
			if !strings.Contains(body, want) {
				t.Errorf("%s: no %q", name, want)
			}
		}
		for _, not := range append(tc.not, "pending@example.test", "secret-token") {
			if strings.Contains(body, not) {
				t.Errorf("%s: shows %q", name, not)
			}
		}
	}
}

func TestSubscriberDeleteRemovesOnlyFromItsPage(t *testing.T) {
	h, store := storeHandler(t)
	ctx := context.Background()
	page, _ := createProtectedStatusPage(t, store, false)
	other := &storage.StatusPage{Slug: "other", Title: "Other"}
	if err := store.CreateStatusPage(ctx, other); err != nil {
		t.Fatal(err)
	}
	s := &storage.StatusPageSubscriber{StatusPageID: page.ID, Type: "email", Email: "reader@example.test", Confirmed: true}
	if err := store.CreateStatusPageSubscriber(ctx, s); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		pageID     int64
		code, left int
	}{{other.ID, http.StatusNotFound, 1}, {page.ID, http.StatusSeeOther, 0}, {page.ID, http.StatusNotFound, 0}} {
		r := adminRequest("POST", "/", url.Values{})
		r.SetPathValue("id", strconvI(tc.pageID))
		r.SetPathValue("subId", strconvI(s.ID))
		w := httptest.NewRecorder()
		h.SubscriberDelete(w, r)
		left, err := store.ListConfirmedSubscribers(ctx, page.ID)
		if err != nil {
			t.Fatal(err)
		}
		if w.Code != tc.code || len(left) != tc.left {
			t.Errorf("page %d: status %d with %d left, want %d with %d", tc.pageID, w.Code, len(left), tc.code, tc.left)
		}
	}
}
