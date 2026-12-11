package main

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/y0f/asura/v4/internal/notifier"
)

// requestTracker joins handlers even after http.Server.Close cancels their
// sockets. Stopping admission under the same mutex as Add makes Wait safe when
// the final request races with shutdown and the counter was previously zero.
type requestTracker struct {
	handler http.Handler
	mu      sync.Mutex
	closing bool
	active  sync.WaitGroup
}

func (t *requestTracker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	t.mu.Lock()
	if t.closing {
		t.mu.Unlock()
		http.Error(w, "Server is shutting down", http.StatusServiceUnavailable)
		return
	}
	t.active.Add(1)
	t.mu.Unlock()
	defer t.active.Done()
	allowChannelTest(w, r)
	t.handler.ServeHTTP(w, r)
}

// allowChannelTest lets a test message outlast the server's timeouts, which
// suit ordinary requests: a mail server can take a minute to accept it.
func allowChannelTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/test") {
		return
	}
	deadline := time.Now().Add(notifier.MaxTestDuration + 10*time.Second)
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(deadline)
}

func (t *requestTracker) Stop() {
	t.mu.Lock()
	t.closing = true
	t.mu.Unlock()
}

func (t *requestTracker) Wait() {
	t.Stop()
	t.active.Wait()
}
