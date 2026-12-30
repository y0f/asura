package notifier

import (
	"cmp"
	"errors"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	hostTimeouts    = 3 // consecutive, before a host has to wait
	hostPause       = time.Minute
	maxTrackedHosts = 10_000
)

var errBackingOff = errors.New("recipient is backing off")

// webhookHosts keeps hosts that do not answer from occupying all workers.
// Visitors choose the addresses, and can choose many at one host. Other failures
// do not count, because they are over quickly.
type webhookHosts struct {
	mu    sync.Mutex
	hosts map[string]hostState
}

type hostState struct {
	timeouts int
	readyAt  time.Time
}

// webhookHost includes the port: a closed one says nothing about the service on
// another.
func webhookHost(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), cmp.Or(u.Port(), u.Scheme))
}

// wait returns how long a delivery to host must wait. After the pause it lets
// one through, and the others wait for its outcome.
func (w *webhookHosts) wait(host string) time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	state := w.hosts[host]
	if state.timeouts < hostTimeouts {
		return 0
	}
	if pause := time.Until(state.readyAt); pause > 0 {
		return pause
	}
	state.readyAt = time.Now().Add(hostPause)
	w.hosts[host] = state
	return 0
}

// record follows up on an attempt.
func (w *webhookHosts) record(host string, timedOut bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !timedOut {
		delete(w.hosts, host)
		return
	}
	if w.hosts == nil || len(w.hosts) >= maxTrackedHosts {
		w.hosts = make(map[string]hostState)
	}
	state := w.hosts[host]
	state.timeouts++
	state.readyAt = time.Now().Add(hostPause)
	w.hosts[host] = state
}
