package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

func TestNotificationFormRetargetAndWriteOnlyRedirect(t *testing.T) {
	h, store := storeHandler(t)
	h.cfg.Server.BasePath = "/console"
	ch := &storage.NotificationChannel{Name: "private-channel", Type: "matrix", Enabled: true, Settings: json.RawMessage(`{"homeserver":"https://matrix.test","access_token":"saved-secret","room_id":"!room:test"}`)}
	if err := store.CreateNotificationChannel(context.Background(), ch); err != nil {
		t.Fatal(err)
	}
	key := &config.APIKeyConfig{Name: "writer", Permissions: []string{"notifications.update", "incidents.read"}}
	update := func(settings string) *httptest.ResponseRecorder {
		t.Helper()
		form := url.Values{"name": {"renamed"}, "type": {"matrix"}, "enabled": {"on"}, "event_mode": {"all"}, "notif_settings_mode": {"json"}, "settings_json": {settings}}
		r := adminRequest("POST", "/console/notifications/"+strconvI(ch.ID), form)
		r.SetPathValue("id", strconvI(ch.ID))
		r = r.WithContext(context.WithValue(r.Context(), httputil.CtxKeyAPIKey, key))
		w := httptest.NewRecorder()
		h.NotificationUpdate(w, r)
		return w
	}
	w := update(`{"homeserver":"https://other.test","access_token":"","room_id":"!room:test"}`)
	if w.Code != 303 || w.Header().Get("Location") != "/console/incidents" || strings.Contains(w.Header().Get("Set-Cookie"), "saved-secret") {
		t.Fatalf("write-only failed edit redirect: %d %v", w.Code, w.Header())
	}
	got, err := store.GetNotificationChannel(context.Background(), ch.ID)
	if err != nil || strings.Contains(string(got.Settings), "other.test") || got.Name != ch.Name {
		t.Fatal("denied credential retarget changed the channel")
	}
	w = update(`{"homeserver":"https://matrix.test","access_token":"","room_id":"!room:test"}`)
	got, err = store.GetNotificationChannel(context.Background(), ch.ID)
	if w.Code != 303 || err != nil || got.Name != "renamed" || !strings.Contains(string(got.Settings), "saved-secret") {
		t.Fatal("metadata edit lost its credential or failed")
	}
}

func TestNotificationReadAndDeleteFailuresReturnErrors(t *testing.T) {
	h, store := storeHandler(t)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	for _, handler := range []http.HandlerFunc{h.Notifications, h.NotificationDelete, h.NotificationTest} {
		r := adminRequest("GET", "/notifications", nil)
		r.SetPathValue("id", "1")
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != 500 || strings.Contains(w.Header().Get("Set-Cookie"), "deleted") {
			t.Fatalf("failed channel query reported success: %d", w.Code)
		}
	}
}

// Browsers drop a cookie of more than 4096 bytes, and the refusal with it.
func TestRefusedChannelDeleteFitsTheToastCookie(t *testing.T) {
	h, store := storeHandler(t)
	ch := &storage.NotificationChannel{Name: "c", Type: "webhook", Settings: json.RawMessage(`{"url":"https://example.test"}`)}
	if err := store.CreateNotificationChannel(t.Context(), ch); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		m := &storage.Monitor{Name: strings.Repeat("😀", 255), Type: "http", Target: "https://example.test", Interval: 60, Timeout: 10, NotificationChannelIDs: []int64{ch.ID}}
		if err := store.CreateMonitorWithRelations(t.Context(), m, storage.MonitorCreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, last := range []string{"a", "b"} {
		if _, err := store.SaveEscalationPolicy(t.Context(), 0, func(*storage.EscalationPolicy) (*storage.EscalationPolicy, error) {
			return &storage.EscalationPolicy{Name: strings.Repeat("😀", 49) + last, Steps: []*storage.EscalationPolicyStep{{NotificationChannelIDs: []int64{ch.ID}}}}, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	r := adminRequest("POST", "/notifications/"+strconvI(ch.ID)+"/delete", nil)
	r.SetPathValue("id", strconvI(ch.ID))
	w := httptest.NewRecorder()
	h.NotificationDelete(w, r)
	cookies := w.Result().Cookies()
	if w.Code != http.StatusSeeOther || len(cookies) != 1 {
		t.Fatalf("%d, cookies %v", w.Code, cookies)
	}
	if size := len(cookies[0].Name) + len(cookies[0].Value); size > 4096 {
		t.Errorf("the cookie has %d bytes", size)
	}
	r = adminRequest("GET", "/notifications", nil)
	r.AddCookie(cookies[0])
	kind, message := h.takeToast(httptest.NewRecorder(), r)
	if kind != "error" || !strings.HasPrefix(message, `This channel is the only one in escalation policy "😀`) || !strings.HasSuffix(message, "give it another channel first") {
		t.Errorf("%s toast: %s", kind, message)
	}
}
