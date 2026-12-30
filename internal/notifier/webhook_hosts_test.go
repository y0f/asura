package notifier

import (
	"context"
	"errors"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
)

func TestWebhookHost(t *testing.T) {
	for address, want := range map[string]string{
		"https://Hooks.example.com/a":     "hooks.example.com:https",
		"https://hooks.example.com:9999/": "hooks.example.com:9999",
		"https://[2001:db8::1]/":          "[2001:db8::1]:https",
	} {
		if got := webhookHost(address); got != want {
			t.Errorf("webhookHost(%s) = %q, want %q", address, got, want)
		}
	}
}

func TestSilentHostWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var hosts webhookHosts
		for range hostTimeouts {
			if pause := hosts.wait("silent.test"); pause != 0 {
				t.Fatalf("waits %s before it failed often enough", pause)
			}
			hosts.record("silent.test", true)
		}
		if pause := hosts.wait("silent.test"); pause != hostPause {
			t.Fatalf("waits %s, want %s", pause, hostPause)
		}
		if pause := hosts.wait("other.test"); pause != 0 {
			t.Fatalf("another host waits %s", pause)
		}
		time.Sleep(hostPause)
		if pause := hosts.wait("silent.test"); pause != 0 {
			t.Fatalf("still waits %s after the pause", pause)
		}
		if pause := hosts.wait("silent.test"); pause == 0 {
			t.Fatal("a second delivery did not wait for the first")
		}
		hosts.record("silent.test", false)
		if pause := hosts.wait("silent.test"); pause != 0 {
			t.Fatalf("waits %s after an answer", pause)
		}
	})
}

func TestSilentWebhookIsLeftAlone(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0") // Accepts connections, but never answers.
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	store := newSubscriptionStore(t)
	mon := newMonitor(t, store)
	newSubscriber(t, store, &storage.StatusPageSubscriber{Type: "webhook", WebhookURL: "http://" + silent.Addr().String(), Confirmed: true}, mon)
	openIncident(t, store, mon)
	n := NewSubscriberNotifier(store, config.SMTPConfig{}, "https://status.test", discard, true)
	delivery := claimOne(t, store, storage.OutboxSubscriberWebhooks)
	deliver := func() error {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		return n.deliver(ctx, delivery)
	}
	for i := range hostTimeouts {
		if err := deliver(); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	if err := deliver(); !errors.Is(err, errBackingOff) || retryAfter(err) == 0 {
		t.Fatalf("after %d timeouts: %v", hostTimeouts, err)
	}
	n.workers[1].process(t.Context(), delivery)
	if got := n.Stats(); got.Delivered != 0 || got.Failed != 0 {
		t.Fatalf("a waiting delivery was settled: %+v", got)
	}
}
