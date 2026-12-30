package api_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/notifier"
	"github.com/y0f/asura/v4/internal/storage"
)

// brokenQueue cannot queue a confirmation email.
type brokenQueue struct{ storage.Store }

func (brokenQueue) EnqueueSubscriberConfirmation(context.Context, int64) error {
	return errors.New("queue failed")
}

func TestSubscriptionRejectedQueueDoesNotClaimEmailSentOrBlockRetry(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) { headless(c); c.Subscriptions.Enabled = true }, false, func(s storage.Store, c *config.Config) *notifier.SubscriberNotifier {
		return notifier.NewSubscriberNotifier(brokenQueue{s}, config.SMTPConfig{Host: "smtp.example.test", From: "status@example.test"}, "", slog.New(slog.NewTextHandler(io.Discard, nil)), false)
	})
	sp := env.createStatusPage(t, `{"slug":"rejected","title":"Rejected","enabled":true,"api_enabled":true}`)
	for range 2 {
		w := env.do(http.MethodPost, fmt.Sprintf("/api/v1/status-pages/%d/subscribe", sp.ID), `{"type":"email","email":"retry@example.test"}`, nil)
		if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "try again") || strings.Contains(w.Body.String(), "sent") {
			t.Fatalf("rejected confirmation gave wrong response or blocked retry: %d %s", w.Code, w.Body.String())
		}
	}
	if err := env.store.CreateStatusPageSubscriber(context.Background(), &storage.StatusPageSubscriber{StatusPageID: sp.ID, Type: "email", Email: "retry@example.test"}); err != nil {
		t.Fatalf("queue rejection left an unusable subscriber row: %v", err)
	}
}

func TestEmailSubscriptionWithoutAMailServerIsNotToldToRetry(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) { headless(c); c.Subscriptions.Enabled = true }, false, func(s storage.Store, c *config.Config) *notifier.SubscriberNotifier {
		return notifier.NewSubscriberNotifier(s, c.Subscriptions.SMTP, "", slog.New(slog.NewTextHandler(io.Discard, nil)), false)
	})
	sp := env.createStatusPage(t, `{"slug":"webhooks-only","title":"Webhooks only","enabled":true,"api_enabled":true}`)
	existing := &storage.StatusPageSubscriber{StatusPageID: sp.ID, Type: "email", Email: "subscribed@example.test", Confirmed: true}
	if err := env.store.CreateStatusPageSubscriber(t.Context(), existing); err != nil {
		t.Fatal(err)
	}
	// The same answer for both, or it would disclose who subscribed.
	for _, address := range []string{"reader@example.test", existing.Email} {
		w := env.do(http.MethodPost, fmt.Sprintf("/api/v1/status-pages/%d/subscribe", sp.ID), fmt.Sprintf(`{"type":"email","email":%q}`, address), nil)
		if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "this status page does not send email") || strings.Contains(w.Body.String(), "try again") {
			t.Errorf("%s without a mail server: %d %s", address, w.Code, w.Body.String())
		}
	}
}
