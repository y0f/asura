package api_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/pageauth"
)

func TestPageCookieCannotSubscribeFromAnotherOrigin(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) {
		c.Subscriptions.Enabled = true
		c.Monitor.AllowPrivateTargets = true
		c.Server.ExternalURL = "https://Status.Example.com"
	}, false, nil)
	page := env.createStatusPage(t, `{"slug":"s","title":"S","enabled":true,"api_enabled":true,"password":"page-password"}`)
	stored, err := env.store.GetStatusPage(t.Context(), page.ID)
	if err != nil {
		t.Fatal(err)
	}
	cookie, err := pageauth.IssueCookie(page.ID, stored.PasswordHash, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/v1/status-pages/%d/subscribe", page.ID)
	withCookie := fmt.Sprintf("sp_auth_%d=%s", page.ID, cookie)
	for i, tc := range []struct {
		headers map[string]string
		want    int
	}{
		{map[string]string{"Cookie": withCookie, "Sec-Fetch-Site": "same-site"}, http.StatusForbidden},
		{map[string]string{"Cookie": withCookie, "Origin": "http://evil.example.com"}, http.StatusForbidden},
		{map[string]string{"Cookie": withCookie, "Sec-Fetch-Site": "same-origin"}, http.StatusCreated},
		{map[string]string{"Cookie": withCookie, "Origin": "null"}, http.StatusForbidden},
		{map[string]string{"Cookie": withCookie, "Origin": "https://status.example.com"}, http.StatusCreated},
		{map[string]string{"Cookie": withCookie}, http.StatusCreated},
		{map[string]string{"X-Status-Page-Password": "page-password", "Sec-Fetch-Site": "cross-site"}, http.StatusCreated},
	} {
		body := fmt.Sprintf(`{"type":"webhook","webhook_url":"https://hooks.example/%d"}`, i)
		if w := env.do("POST", path, body, tc.headers); w.Code != tc.want {
			t.Errorf("%v: %d %s, want %d", tc.headers, w.Code, w.Body.String(), tc.want)
		}
	}
}
