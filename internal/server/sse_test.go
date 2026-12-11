package server

import (
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/validate"
	webfs "github.com/y0f/asura/v4/web"
)

func TestEventBrokerSubscribeUnsubscribe(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	broker := NewEventBroker(logger)

	c1 := broker.Subscribe()
	if c1 == nil {
		t.Fatal("expected non-nil client")
	}
	if broker.clientCount() != 1 {
		t.Fatalf("expected 1 client, got %d", broker.clientCount())
	}

	c2 := broker.Subscribe()
	if broker.clientCount() != 2 {
		t.Fatalf("expected 2 clients, got %d", broker.clientCount())
	}

	broker.Unsubscribe(c1)
	if broker.clientCount() != 1 {
		t.Fatalf("expected 1 client after unsubscribe, got %d", broker.clientCount())
	}

	broker.Unsubscribe(c2)
	if broker.clientCount() != 0 {
		t.Fatalf("expected 0 clients, got %d", broker.clientCount())
	}
}

func TestEventBrokerBroadcast(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	broker := NewEventBroker(logger)

	c1 := broker.Subscribe()
	c2 := broker.Subscribe()

	event := SSEEvent{Type: "incident.created", MonitorID: 1, IncidentID: 1}
	broker.Broadcast(event)

	select {
	case got := <-c1.ch:
		if !strings.HasPrefix(string(got.data), "event: incident.created\n") {
			t.Fatalf("c1: expected incident.created frame, got %q", got.data)
		}
	case <-time.After(time.Second):
		t.Fatal("c1: timeout waiting for event")
	}

	select {
	case got := <-c2.ch:
		if !strings.HasPrefix(string(got.data), "event: incident.created\n") {
			t.Fatalf("c2: expected incident.created frame, got %q", got.data)
		}
	case <-time.After(time.Second):
		t.Fatal("c2: timeout waiting for event")
	}

	broker.Unsubscribe(c1)
	broker.Unsubscribe(c2)
}

func TestEventBrokerMaxClients(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	broker := NewEventBroker(logger)

	clients := make([]*sseClient, 0, maxSSEClients)
	for i := 0; i < maxSSEClients; i++ {
		c := broker.Subscribe()
		if c == nil {
			t.Fatalf("subscribe failed at client %d", i)
		}
		clients = append(clients, c)
	}

	if broker.clientCount() != maxSSEClients {
		t.Fatalf("expected %d clients, got %d", maxSSEClients, broker.clientCount())
	}

	extra := broker.Subscribe()
	if extra != nil {
		t.Fatal("expected nil when max clients reached")
	}

	broker.Unsubscribe(clients[0])
	c := broker.Subscribe()
	if c == nil {
		t.Fatal("expected subscribe to succeed after unsubscribe")
	}

	for _, cl := range clients[1:] {
		broker.Unsubscribe(cl)
	}
	broker.Unsubscribe(c)
}

func TestEventBrokerDropsSlowClient(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	broker := NewEventBroker(logger)

	c := broker.Subscribe()

	for i := 0; i < clientBufferSize+5; i++ {
		broker.Broadcast(SSEEvent{Type: "content.changed", MonitorID: int64(i + 1)})
	}

	count := 0
	for {
		select {
		case <-c.ch:
			count++
		default:
			goto done
		}
	}
done:
	if count != clientBufferSize {
		t.Fatalf("expected %d buffered events, got %d", clientBufferSize, count)
	}

	broker.Unsubscribe(c)
}

func (b *EventBroker) clientCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.clients)
}

// The page must listen for every event that the stream sends.
func TestPagesListenForEveryEvent(t *testing.T) {
	script, err := fs.ReadFile(webfs.FS, "static/sse-refresh.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range validate.NotificationEventTypes() {
		sent, heard := SSEEvent{Type: event}.permission() != "", strings.Contains(string(script), "'"+event+"'")
		if sent != heard {
			t.Errorf("%s: sent %v, listened for %v", event, sent, heard)
		}
	}
}
