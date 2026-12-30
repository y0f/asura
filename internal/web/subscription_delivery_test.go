package web

import (
	"context"
	"errors"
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

var testRelay = config.SMTPConfig{Host: "smtp.example.test", From: "status@example.test"}

// brokenQueue cannot queue a confirmation email.
type brokenQueue struct{ storage.Store }

func (brokenQueue) EnqueueSubscriberConfirmation(context.Context, int64) error {
	return errors.New("queue failed")
}

func subscribeByEmail(h *Handler, pageID int64, address string) string {
	form := url.Values{"type": {"email"}, "email": {address}}
	r := httptest.NewRequest("POST", "/internal/subscribe", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.StatusPageSubscribe(w, r, pageID)
	return w.Body.String()
}

func TestWebSubscriptionRejectedQueueAllowsRetry(t *testing.T) {
	h, s := storeHandler(t)
	h.cfg.Subscriptions.Enabled = true
	h.loginRL = httputil.NewRateLimiter(100, 100)
	t.Cleanup(h.loginRL.Stop)
	sp, _ := createProtectedStatusPage(t, s, false)
	subscribers := notifier.NewSubscriberNotifier(brokenQueue{s}, testRelay, "", h.logger, false)
	h.useServices(app.Deps{Store: s, SubscriberNotifier: subscribers})
	for range 2 {
		body := subscribeByEmail(h, sp.ID, "retry@example.test")
		for _, want := range []string{"Confirmation email unavailable.", `value="retry@example.test"`, "data-rejected"} {
			if !strings.Contains(body, want) {
				t.Fatalf("the rejected subscription does not hold %q", want)
			}
		}
	}
	if err := s.CreateStatusPageSubscriber(context.Background(), &storage.StatusPageSubscriber{StatusPageID: sp.ID, Type: "email", Email: "retry@example.test"}); err != nil {
		t.Fatal(err)
	}
}

func TestStatusPageOffersEmailOnlyWithAMailServer(t *testing.T) {
	for name, tc := range map[string]struct {
		smtp  config.SMTPConfig
		email bool
	}{
		"mail server":    {testRelay, true},
		"no mail server": {config.SMTPConfig{}, false},
		"no sender":      {config.SMTPConfig{Host: "smtp.example.test"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := storeHandler(t)
			h.cfg.Subscriptions.Enabled = true
			sp, _ := createProtectedStatusPage(t, s, false)
			h.useServices(app.Deps{Store: s, SubscriberNotifier: notifier.NewSubscriberNotifier(s, tc.smtp, "", h.logger, false)})
			w := httptest.NewRecorder()
			h.StatusPageByID(w, httptest.NewRequest("GET", "/internal", nil), sp.ID)
			for part, want := range map[string]bool{
				`data-type="email"`: tc.email, `name="email"`: tc.email, `aria-label="Delivery method"`: tc.email,
				`data-type="webhook"`: !tc.email, `name="webhook_url"`: true,
			} {
				if got := strings.Contains(w.Body.String(), part); got != want {
					t.Errorf("page contains %s: %v, want %v", part, got, want)
				}
			}
		})
	}
}

// A page that was opened before the mail server was removed can still send this.
func TestEmailSubscriptionWithoutAMailServerIsNotToldToRetry(t *testing.T) {
	h, s := storeHandler(t)
	h.cfg.Subscriptions.Enabled = true
	h.loginRL = httputil.NewRateLimiter(100, 100)
	t.Cleanup(h.loginRL.Stop)
	sp, _ := createProtectedStatusPage(t, s, false)
	h.useServices(app.Deps{Store: s, SubscriberNotifier: notifier.NewSubscriberNotifier(s, config.SMTPConfig{}, "", h.logger, false)})
	for _, address := range []string{"reader@example.test", "not an address"} {
		body := subscribeByEmail(h, sp.ID, address)
		if strings.Contains(body, "Try again later") || !strings.Contains(body, "This status page does not send email. Use a webhook instead.") {
			t.Errorf("%s: the refusal does not say that the page sends no email", address)
		}
		if !strings.Contains(body, `data-type="webhook" data-rejected`) {
			t.Errorf("%s: the form does not open on the webhook", address)
		}
	}
}
