package web

import (
	"context"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/notifier"
	"github.com/y0f/asura/v4/internal/storage"
)

func TestWebSubscriptionRejectedQueueAllowsRetry(t *testing.T) {
	h, s := storeHandler(t)
	h.cfg.Subscriptions.Enabled = true
	h.loginRL = httputil.NewRateLimiter(100, 100)
	t.Cleanup(h.loginRL.Stop)
	sp, _ := createProtectedStatusPage(t, s, false)
	subscribers := notifier.NewSubscriberNotifier(s, config.SMTPConfig{}, "", h.logger, false)
	h.useServices(app.Deps{Store: s, SubscriberNotifier: subscribers})
	for range 2 {
		form := url.Values{"type": {"email"}, "email": {"retry@example.test"}}
		r := httptest.NewRequest("POST", "/internal/subscribe", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.StatusPageSubscribe(w, r, sp.ID)
		for _, want := range []string{"Confirmation email unavailable.", `value="retry@example.test"`, "data-rejected"} {
			if !strings.Contains(w.Body.String(), want) {
				t.Fatalf("the rejected subscription does not hold %q", want)
			}
		}
	}
	if err := s.CreateStatusPageSubscriber(context.Background(), &storage.StatusPageSubscriber{StatusPageID: sp.ID, Type: "email", Email: "retry@example.test"}); err != nil {
		t.Fatal(err)
	}
}
