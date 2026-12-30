package notifier

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

func newStore(t *testing.T) *storage.SQLStore {
	t.Helper()
	store, err := storage.NewSQLiteStore(filepath.Join(t.TempDir(), "asura.db"), 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func newMonitor(t *testing.T, store storage.Store) *storage.Monitor {
	t.Helper()
	mon := &storage.Monitor{Name: "public name", Type: "http", Target: "https://example.test", Interval: 60, Timeout: 10,
		Enabled: true, FailureThreshold: 1, SuccessThreshold: 1, Settings: []byte(`{"bearer_token":"private-token"}`)}
	if err := store.CreateMonitorWithRelations(t.Context(), mon, storage.MonitorCreateOptions{}); err != nil {
		t.Fatal(err)
	}
	return mon
}

func newChannel(t *testing.T, store storage.Store, kind, settings string) *storage.NotificationChannel {
	t.Helper()
	ch := &storage.NotificationChannel{Name: kind, Type: kind, Enabled: true, Settings: []byte(settings)}
	if err := store.CreateNotificationChannel(t.Context(), ch); err != nil {
		t.Fatal(err)
	}
	return ch
}

func webhookChannel(t *testing.T, store storage.Store, url string) *storage.NotificationChannel {
	t.Helper()
	return newChannel(t, store, "webhook", fmt.Sprintf(`{"url":%q}`, url))
}

func openIncident(t *testing.T, store storage.Store, mon *storage.Monitor) *storage.Incident {
	t.Helper()
	inc, created, err := store.RecordIncidentFailure(t.Context(), mon.ID, "critical", "private-cause")
	if err != nil || !created {
		t.Fatalf("open incident: %v %v", created, err)
	}
	return inc
}

func enqueue(t *testing.T, store storage.Store, event storage.OutboxEvent) {
	t.Helper()
	if err := store.EnqueueNotification(t.Context(), event); err != nil {
		t.Fatal(err)
	}
}

func claimOne(t *testing.T, store storage.Store, queue string) *storage.OutboxDelivery {
	t.Helper()
	got, err := store.ClaimDeliveries(t.Context(), queue, 1, time.Minute)
	if err != nil || len(got) != 1 {
		t.Fatalf("claimed %d deliveries: %v", len(got), err)
	}
	return got[0]
}

func history(t *testing.T, store storage.Store, channelID int64) []*storage.NotificationHistory {
	t.Helper()
	page, err := store.ListNotificationHistory(t.Context(), storage.NotifHistoryFilter{ChannelID: channelID}, storage.Pagination{Page: 1, PerPage: 100})
	if err != nil {
		t.Fatal(err)
	}
	return page.Data.([]*storage.NotificationHistory)
}

func newTestDispatcher(t *testing.T, store storage.Store) *Dispatcher {
	t.Helper()
	d := NewDispatcher(store, discard, true)
	d.outbox.poll = 5 * time.Millisecond
	d.outbox.backoff = time.Millisecond
	d.outbox.grace = time.Second
	return d
}

// start runs a worker until the returned function stops and joins it.
func start(t *testing.T, run func(context.Context)) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		run(ctx)
	}()
	stop = func() {
		cancel()
		<-done
	}
	t.Cleanup(stop)
	return stop
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type typedSender struct {
	kind string
	senderFunc
}

func (s typedSender) Type() string { return s.kind }

type senderFunc func(context.Context, *storage.NotificationChannel, *Payload) error

func (senderFunc) Type() string { return "fixture" }
func (f senderFunc) Send(ctx context.Context, ch *storage.NotificationChannel, p *Payload) error {
	return f(ctx, ch, p)
}

// recorder answers each request with the next status, repeating the last one.
type recorder struct {
	*httptest.Server
	mu       sync.Mutex
	statuses []int
	ids      []string
	bodies   []string
}

func newRecorder(t *testing.T, statuses ...int) *recorder {
	t.Helper()
	r := &recorder{statuses: statuses}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.ids, r.bodies = append(r.ids, req.Header.Get("X-Asura-Delivery")), append(r.bodies, string(body))
		w.WriteHeader(r.statuses[min(len(r.ids), len(r.statuses))-1])
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *recorder) requests() (ids, bodies []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.ids...), append([]string(nil), r.bodies...)
}

func TestDispatcherRetriesUnderTheSameDeliveryID(t *testing.T) {
	store := newStore(t)
	receiver := newRecorder(t, 503, 429, 200)
	ch := webhookChannel(t, store, receiver.URL)
	mon := newMonitor(t, store)
	openIncident(t, store, mon)
	d := newTestDispatcher(t, store)
	stop := start(t, d.Run)
	waitFor(t, func() bool { return d.Stats().Delivered == 1 })
	stop()

	ids, bodies := receiver.requests()
	if len(ids) != 3 || ids[0] == "" || ids[0] != ids[1] || ids[1] != ids[2] {
		t.Fatalf("delivery ids: %q", ids)
	}
	if !strings.Contains(bodies[2], mon.Name) || strings.Contains(bodies[2], "private-") {
		t.Fatalf("payload: %s", bodies[2])
	}
	rows := history(t, store, ch.ID)
	if len(rows) != 1 || rows[0].Status != "sent" || rows[0].EventType != storage.EventIncidentCreated || rows[0].IncidentID == nil {
		t.Fatalf("history: %+v", rows)
	}
}

func TestDispatcherGivesUpOnRejection(t *testing.T) {
	store := newStore(t)
	receiver := newRecorder(t, 400)
	ch := webhookChannel(t, store, receiver.URL)
	enqueue(t, store, storage.OutboxEvent{Key: "k", Type: "test"})
	d := newTestDispatcher(t, store)
	stop := start(t, d.Run)
	waitFor(t, func() bool { return d.Stats().Failed == 1 })
	stop()
	rows := history(t, store, ch.ID)
	if ids, _ := receiver.requests(); len(ids) != 1 || len(rows) != 1 || rows[0].Status != "failed" || !strings.Contains(rows[0].Error, "400") {
		t.Fatalf("requests %q, history %+v", ids, rows)
	}
}

func TestDispatcherReportsExpiredAlerts(t *testing.T) {
	store := newStore(t)
	receiver := newRecorder(t, 200)
	ch := webhookChannel(t, store, receiver.URL)
	enqueue(t, store, storage.OutboxEvent{Key: "k", Type: "test"})
	d := newTestDispatcher(t, store)
	delivery := claimOne(t, store, storage.OutboxChannels)
	delivery.OccurredAt = time.Now().Add(-channelMaxAge - time.Minute)
	d.outbox.process(t.Context(), delivery)
	rows := history(t, store, ch.ID)
	if ids, _ := receiver.requests(); len(ids) != 0 || len(rows) != 1 || rows[0].Status != "failed" || !strings.Contains(rows[0].Error, "expired") {
		t.Fatalf("requests %q, history %+v", ids, rows)
	}
}

func TestDispatcherFailsRatherThanRetryPastExpiry(t *testing.T) {
	store := newStore(t)
	ch := webhookChannel(t, store, newRecorder(t, 503).URL)
	enqueue(t, store, storage.OutboxEvent{Key: "k", Type: "test"})
	d := newTestDispatcher(t, store)
	d.outbox.backoff = time.Minute
	delivery := claimOne(t, store, storage.OutboxChannels)
	delivery.OccurredAt = time.Now().Add(-channelMaxAge + 10*time.Second)
	d.outbox.process(t.Context(), delivery)
	if rows := history(t, store, ch.ID); len(rows) != 1 || rows[0].Status != "failed" {
		t.Fatalf("history: %+v", rows)
	}
}

func TestReminderRechecksSeverityBeforeSending(t *testing.T) {
	store := newStore(t)
	ctx := t.Context()
	inc := openIncident(t, store, newMonitor(t, store))
	receiver := newRecorder(t, 200)
	ch := webhookChannel(t, store, receiver.URL)
	if _, err := store.UpdateNotificationChannelWith(ctx, ch.ID, func(ch *storage.NotificationChannel) (*storage.NotificationChannel, error) {
		ch.MinSeverity = "critical"
		return ch, nil
	}); err != nil {
		t.Fatal(err)
	}
	enqueue(t, store, storage.ReminderEvent(inc, time.Minute, time.Now()))
	if _, err := store.TransitionIncident(ctx, inc.ID, storage.IncidentTransition{Action: "severity", Severity: "warning"}); err != nil {
		t.Fatal(err)
	}
	d := newTestDispatcher(t, store)
	d.outbox.process(ctx, claimOne(t, store, storage.OutboxChannels))
	if ids, _ := receiver.requests(); len(ids) != 0 {
		t.Fatal("sent a warning reminder to a critical channel")
	}
}

func TestDelayedEscalationUsesTheStepThreshold(t *testing.T) {
	store := newStore(t)
	ctx := t.Context()
	inc := openIncident(t, store, newMonitor(t, store))
	receiver := newRecorder(t, 200)
	ch := webhookChannel(t, store, receiver.URL)
	if _, err := store.TransitionIncident(ctx, inc.ID, storage.IncidentTransition{Action: "severity", Severity: "minor"}); err != nil {
		t.Fatal(err)
	}
	d := newTestDispatcher(t, store)
	delivery := &storage.OutboxDelivery{EventType: storage.EventIncidentEscalated, ChannelID: ch.ID,
		IncidentID: inc.ID, MonitorID: inc.MonitorID, OccurredAt: time.Now()}
	delivery.Payload.EscalationMinSeverity = "critical"
	if err := d.deliver(ctx, delivery); !errors.Is(err, errSkip) {
		t.Fatalf("downgraded escalation: %v", err)
	}
	delivery.Payload.EscalationMinSeverity = "minor"
	if err := d.deliver(ctx, delivery); err != nil {
		t.Fatal(err)
	}
	if ids, _ := receiver.requests(); len(ids) != 1 {
		t.Fatalf("sent %d alerts, want 1", len(ids))
	}
}

func TestDispatcherSkipsDisabledChannel(t *testing.T) {
	store := newStore(t)
	receiver := newRecorder(t, 200)
	ch := webhookChannel(t, store, receiver.URL)
	enqueue(t, store, storage.OutboxEvent{Key: "k", Type: "test"})
	if _, err := store.UpdateNotificationChannelWith(t.Context(), ch.ID, func(current *storage.NotificationChannel) (*storage.NotificationChannel, error) {
		current.Enabled = false
		return current, nil
	}); err != nil {
		t.Fatal(err)
	}
	d := newTestDispatcher(t, store)
	d.outbox.process(t.Context(), claimOne(t, store, storage.OutboxChannels))
	if ids, _ := receiver.requests(); len(ids) != 0 || len(history(t, store, ch.ID)) != 0 || d.Stats() != (DeliveryStats{}) {
		t.Fatalf("disabled channel: requests %q, stats %+v", ids, d.Stats())
	}
	if left, err := store.ClaimDeliveries(t.Context(), storage.OutboxChannels, 1, 0); err != nil || len(left) != 0 {
		t.Fatalf("skipped delivery is still pending: %v %v", left, err)
	}
}

// Channel settings are read when sending, so fixing a channel's address also
// fixes the alerts that already wait for it.
func TestDispatcherUsesCurrentChannelSettings(t *testing.T) {
	store := newStore(t)
	receiver := newRecorder(t, 200)
	ch := webhookChannel(t, store, "http://127.0.0.1:1")
	enqueue(t, store, storage.OutboxEvent{Key: "k", Type: "test"})
	if _, err := store.UpdateNotificationChannelWith(t.Context(), ch.ID, func(current *storage.NotificationChannel) (*storage.NotificationChannel, error) {
		current.Settings = []byte(fmt.Sprintf(`{"url":%q}`, receiver.URL))
		return current, nil
	}); err != nil {
		t.Fatal(err)
	}
	newTestDispatcher(t, store).outbox.process(t.Context(), claimOne(t, store, storage.OutboxChannels))
	if ids, _ := receiver.requests(); len(ids) != 1 {
		t.Fatalf("requests: %q", ids)
	}
}

func TestHangingChannelDoesNotStarveOthers(t *testing.T) {
	store := newStore(t)
	stuck := newChannel(t, store, "fixture", `{}`)
	receiver := newRecorder(t, 200)
	webhookChannel(t, store, receiver.URL)
	const alerts = 3 * maxConcurrentSends
	for i := range alerts {
		enqueue(t, store, storage.OutboxEvent{Key: fmt.Sprint(i), Type: "test"})
	}
	d := newTestDispatcher(t, store)
	var mu sync.Mutex
	inFlight := 0
	d.RegisterSender(senderFunc(func(ctx context.Context, _ *storage.NotificationChannel, _ *Payload) error {
		mu.Lock()
		inFlight++
		mu.Unlock()
		<-ctx.Done()
		return ctx.Err()
	}))
	d.outbox.grace = 0
	stop := start(t, d.Run)
	waitFor(t, func() bool { ids, _ := receiver.requests(); return len(ids) == alerts })
	stop()
	if inFlight != 1 {
		t.Fatalf("stuck channel %d held %d sends at once", stuck.ID, inFlight)
	}
}

func TestChannelGetsABurstInOrder(t *testing.T) {
	store := newStore(t)
	newChannel(t, store, "fixture", `{}`)
	var want []string
	for i := range 30 {
		want = append(want, fmt.Sprint(i))
		enqueue(t, store, storage.OutboxEvent{Key: want[i], Type: "test", Payload: storage.OutboxPayload{Message: want[i]}})
	}
	d := newTestDispatcher(t, store)
	sent := make(chan string, len(want))
	d.RegisterSender(senderFunc(func(_ context.Context, _ *storage.NotificationChannel, p *Payload) error {
		sent <- p.Message
		return nil
	}))
	stop := start(t, d.Run)
	var got []string
	deadline := time.After(10 * time.Second)
	for range want {
		select {
		case message := <-sent:
			got = append(got, message)
		case <-deadline:
			t.Fatalf("only %q arrived", got)
		}
	}
	stop()
	close(sent)
	for message := range sent {
		got = append(got, message)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("sent %q", got)
	}
}

func TestShutdownReturnsInterruptedDeliveryToOutbox(t *testing.T) {
	store := newStore(t)
	ch := newChannel(t, store, "fixture", `{}`)
	enqueue(t, store, storage.OutboxEvent{Key: "k", Type: "test"})
	d := newTestDispatcher(t, store)
	d.outbox.grace = 10 * time.Millisecond
	started := make(chan struct{}, 1)
	d.RegisterSender(senderFunc(func(ctx context.Context, _ *storage.NotificationChannel, _ *Payload) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}))
	stop := start(t, d.Run)
	<-started
	stop()
	if rows := history(t, store, ch.ID); len(rows) != 0 {
		t.Fatalf("interrupted delivery was settled: %+v", rows)
	}

	restarted := newTestDispatcher(t, store)
	restarted.RegisterSender(senderFunc(func(context.Context, *storage.NotificationChannel, *Payload) error { return nil }))
	stop = start(t, restarted.Run)
	waitFor(t, func() bool { return restarted.Stats().Delivered == 1 })
	stop()
	if rows := history(t, store, ch.ID); len(rows) != 1 || rows[0].Status != "sent" {
		t.Fatalf("history after restart: %+v", rows)
	}
}

func TestShutdownLetsAttemptsFinish(t *testing.T) {
	store := newStore(t)
	newChannel(t, store, "fixture", `{}`)
	enqueue(t, store, storage.OutboxEvent{Key: "k", Type: "test"})
	d := newTestDispatcher(t, store)
	started := make(chan struct{}, 1)
	d.RegisterSender(senderFunc(func(ctx context.Context, _ *storage.NotificationChannel, _ *Payload) error {
		started <- struct{}{}
		select {
		case <-time.After(50 * time.Millisecond):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}))
	stop := start(t, d.Run)
	<-started
	stop()
	if d.Stats().Delivered != 1 {
		t.Fatalf("stats: %+v", d.Stats())
	}
}

func TestSenderPanicFailsDeliveryWithoutLeaking(t *testing.T) {
	store := newStore(t)
	ch := newChannel(t, store, "fixture", `{}`)
	enqueue(t, store, storage.OutboxEvent{Key: "k", Type: "test"})
	var logs bytes.Buffer
	d := newTestDispatcher(t, store)
	d.outbox.logger = slog.New(slog.NewTextHandler(&logs, nil))
	d.RegisterSender(senderFunc(func(context.Context, *storage.NotificationChannel, *Payload) error { panic("secret-token") }))
	d.outbox.process(t.Context(), claimOne(t, store, storage.OutboxChannels))
	rows := history(t, store, ch.ID)
	if len(rows) != 1 || rows[0].Status != "failed" || strings.Contains(rows[0].Error+logs.String(), "secret-token") {
		t.Fatalf("history %+v, logs %s", rows, logs.String())
	}
}

func TestLateAlertsSaySo(t *testing.T) {
	store := newStore(t)
	newChannel(t, store, "fixture", `{}`)
	mon := newMonitor(t, store)
	openIncident(t, store, mon)
	d := newTestDispatcher(t, store)
	created := claimOne(t, store, storage.OutboxChannels)
	text := func(delivery *storage.OutboxDelivery, age time.Duration) string {
		t.Helper()
		delivery.OccurredAt = time.Now().Add(-age)
		p, err := d.payload(t.Context(), delivery)
		if err != nil {
			t.Fatal(err)
		}
		return FormatMessage(p)
	}
	if got := text(created, time.Minute); strings.Contains(got, "delayed") {
		t.Fatalf("prompt alert: %q", got)
	}
	if got := text(created, 2*time.Hour); !strings.HasSuffix(got, "(delayed 2h0m)") {
		t.Fatalf("late alert: %q", got)
	}
	if _, _, err := store.RecordIncidentRecovery(t.Context(), mon.ID); err != nil {
		t.Fatal(err)
	}
	if got := text(created, 2*time.Hour); !strings.HasSuffix(got, "(delayed 2h0m, since resolved)") {
		t.Fatalf("late alert of a resolved incident: %q", got)
	}
}

func TestContentAlertNamesTheMonitor(t *testing.T) {
	store := newStore(t)
	newChannel(t, store, "fixture", `{}`)
	mon := newMonitor(t, store)
	if err := store.RecordMonitorCheck(t.Context(), mon, &storage.CheckResult{MonitorID: mon.ID, Status: "up"}, nil,
		&storage.CheckEffects{ContentChange: &storage.ContentChange{OldHash: "old", NewHash: "new"}}); err != nil {
		t.Fatal(err)
	}
	d := newTestDispatcher(t, store)
	delivery := claimOne(t, store, storage.OutboxChannels)
	check := func(when string) {
		t.Helper()
		p, err := d.payload(t.Context(), delivery)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := FormatMessage(p), "[CHANGE] Content changed for public name"; got != want {
			t.Errorf("%s: %q, want %q", when, got, want)
		}
	}
	check("existing monitor")
	if err := store.DeleteMonitor(t.Context(), mon.ID); err != nil {
		t.Fatal(err)
	}
	check("deleted monitor")
}

func TestAlertsLinkToTheirPage(t *testing.T) {
	store := newStore(t)
	mon := newMonitor(t, store)
	inc := openIncident(t, store, mon)
	d := newTestDispatcher(t, store)
	check := func(delivery storage.OutboxDelivery, want string) {
		t.Helper()
		delivery.OccurredAt = time.Now()
		p, err := d.payload(t.Context(), &delivery)
		if err != nil {
			t.Fatal(err)
		}
		if p.URL != want {
			t.Errorf("%s links to %q, want %q", delivery.EventType, p.URL, want)
		}
	}
	opened := storage.OutboxDelivery{EventType: storage.EventIncidentCreated, MonitorID: mon.ID, IncidentID: inc.ID,
		Payload: storage.OutboxPayload{Incident: inc}}
	check(opened, "")
	d.ExternalURL = "https://example.com/asura"
	check(opened, fmt.Sprintf("https://example.com/asura/incidents/%d", inc.ID))
	check(storage.OutboxDelivery{EventType: storage.EventCertChanged, MonitorID: mon.ID}, fmt.Sprintf("https://example.com/asura/monitors/%d", mon.ID))
	check(storage.OutboxDelivery{EventType: storage.EventMaintenanceStarted}, "")
	if err := store.DeleteMonitor(t.Context(), mon.ID); err != nil {
		t.Fatal(err)
	}
	check(opened, "")
}

func TestRemindersAndEscalationsStopOnceHandled(t *testing.T) {
	store := newStore(t)
	mon := newMonitor(t, store)
	inc := openIncident(t, store, mon)
	newChannel(t, store, "fixture", `{}`)
	d := newTestDispatcher(t, store)
	for _, kind := range []string{storage.EventIncidentReminder, storage.EventIncidentEscalated} {
		delivery := &storage.OutboxDelivery{EventType: kind, MonitorID: mon.ID, IncidentID: inc.ID, OccurredAt: time.Now()}
		if _, err := d.payload(t.Context(), delivery); err != nil {
			t.Fatalf("%s of an open incident: %v", kind, err)
		}
	}
	if _, err := store.TransitionIncident(t.Context(), inc.ID, storage.IncidentTransition{Action: "acknowledge", Actor: "op"}); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{storage.EventIncidentReminder, storage.EventIncidentEscalated} {
		delivery := &storage.OutboxDelivery{EventType: kind, MonitorID: mon.ID, IncidentID: inc.ID, OccurredAt: time.Now()}
		if _, err := d.payload(t.Context(), delivery); !errors.Is(err, errSkip) {
			t.Fatalf("%s of an acknowledged incident: %v", kind, err)
		}
	}
}

func TestRetryDelay(t *testing.T) {
	w := &outboxWorker{backoff: baseBackoff}
	for failures, want := range map[int]time.Duration{0: baseBackoff, 1: baseBackoff, 2: 2 * baseBackoff, 4: 8 * baseBackoff, 12: maxBackoff, 1000: maxBackoff} {
		for range 50 {
			got := w.retryDelay(failures, errors.New("x"))
			if got < want*8/10 || got > want*12/10 {
				t.Fatalf("%d failures: %v, want about %v", failures, got, want)
			}
		}
	}
	if got := w.retryDelay(1, fmt.Errorf("wrapped: %w", &deliveryError{err: errors.New("x"), retryAfter: time.Minute})); got != time.Minute {
		t.Fatalf("Retry-After ignored: %v", got)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for value, want := range map[string]time.Duration{
		"": 0, "soon": 0, "-5": 0, "30": 30 * time.Second, "99999999999": maxRetryAfter, "86400": maxRetryAfter,
		"Fri, 02 Jan 2026 03:05:05 GMT": time.Minute, "Fri, 02 Jan 2026 03:00:00 GMT": 0, "Sat, 03 Jan 2026 03:00:00 GMT": maxRetryAfter,
	} {
		if got := parseRetryAfter(value, now); got != want {
			t.Errorf("%q = %v, want %v", value, got, want)
		}
	}
}

func TestPostClassifiesFailures(t *testing.T) {
	for status, wantPermanent := range map[int]bool{302: true, 400: true, 401: true, 404: true, 408: false, 425: false, 429: false, 500: false, 503: false} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "/elsewhere")
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(status)
		}))
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		err = post(newHTTPClient(true), req, "fixture")
		server.Close()
		if err == nil || isPermanent(err) != wantPermanent {
			t.Errorf("status %d: permanent=%v, err=%v", status, isPermanent(err), err)
		}
		if status != 302 && retryAfter(err) != 7*time.Second {
			t.Errorf("status %d: Retry-After = %v", status, retryAfter(err))
		}
	}
}

func TestSendTestHonorsRequestAndAttemptTimeout(t *testing.T) {
	for _, requestCancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "attempt", true: "request"}[requestCancel], func(t *testing.T) {
			store := newStore(t)
			ch := newChannel(t, store, "fixture", `{}`)
			d := newTestDispatcher(t, store)
			if !requestCancel {
				d.outbox.timeout = 30 * time.Millisecond
			}
			started := make(chan struct{})
			d.RegisterSender(senderFunc(func(ctx context.Context, _ *storage.NotificationChannel, _ *Payload) error {
				close(started)
				<-ctx.Done()
				return ctx.Err()
			}))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- d.SendTest(ctx, ch, nil) }()
			<-started
			if requestCancel {
				cancel()
			}
			if err := <-done; err == nil {
				t.Fatal("test send ignored cancellation or deadline")
			}
			if rows := history(t, store, ch.ID); len(rows) != 1 || rows[0].Status != "failed" {
				t.Fatalf("history: %+v", rows)
			}
		})
	}
}

func newSubscriber(t *testing.T, store *storage.SQLStore, sub *storage.StatusPageSubscriber, mon *storage.Monitor) {
	t.Helper()
	page := &storage.StatusPage{Slug: "public", Title: "Públic page", Enabled: true, ShowIncidents: true}
	if err := store.CreateStatusPage(t.Context(), page); err != nil {
		t.Fatal(err)
	}
	if err := store.SetStatusPageMonitors(t.Context(), page.ID, []storage.StatusPageMonitor{{MonitorID: mon.ID}}); err != nil {
		t.Fatal(err)
	}
	sub.StatusPageID = page.ID
	if err := store.CreateStatusPageSubscriber(t.Context(), sub); err != nil {
		t.Fatal(err)
	}
}

func newSubscriptionStore(t *testing.T) *storage.SQLStore {
	t.Helper()
	store, err := storage.Open(t.Context(), storage.Options{Driver: "sqlite", Path: filepath.Join(t.TempDir(), "asura.db"), MaxReadConns: 2, NotifySubscribers: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func TestSubscriberWebhookOmitsPrivateIncidentCause(t *testing.T) {
	store := newSubscriptionStore(t)
	receiver := newRecorder(t, 204)
	mon := newMonitor(t, store)
	newSubscriber(t, store, &storage.StatusPageSubscriber{Type: "webhook", WebhookURL: receiver.URL, Confirmed: true}, mon)
	openIncident(t, store, mon)
	n := NewSubscriberNotifier(store, config.SMTPConfig{}, "https://status.test", discard, true)
	stop := start(t, n.Run)
	waitFor(t, func() bool { return n.Stats().Delivered == 1 })
	stop()
	ids, bodies := receiver.requests()
	if len(ids) != 1 || ids[0] == "" || strings.Contains(bodies[0], "private-") || !strings.Contains(bodies[0], mon.Name) {
		t.Fatalf("subscriber webhook: %q %q", ids, bodies)
	}
}

func TestHidingIncidentsStopsQueuedSubscriberAlerts(t *testing.T) {
	store := newSubscriptionStore(t)
	mon := newMonitor(t, store)
	newSubscriber(t, store, &storage.StatusPageSubscriber{Type: "webhook", WebhookURL: "https://hooks.example", Confirmed: true}, mon)
	openIncident(t, store, mon)
	pages, err := store.ListStatusPages(t.Context())
	if err != nil || len(pages) != 1 {
		t.Fatalf("%d pages, %v", len(pages), err)
	}
	pages[0].ShowIncidents = false
	if err := store.UpdateStatusPage(t.Context(), pages[0]); err != nil {
		t.Fatal(err)
	}
	n := NewSubscriberNotifier(store, config.SMTPConfig{}, "https://status.test", discard, true)
	if err := n.deliver(t.Context(), claimOne(t, store, storage.OutboxSubscriberWebhooks)); !errors.Is(err, errSkip) {
		t.Fatalf("delivered with incidents hidden: %v", err)
	}
}

func TestConfirmationMailIsDurableAndSentOnce(t *testing.T) {
	store := newSubscriptionStore(t)
	host, port, got := fakeSMTPNoStartTLS(t)
	sub := &storage.StatusPageSubscriber{Type: "email", Email: "reader@example.test"}
	newSubscriber(t, store, sub, newMonitor(t, store))
	n := NewSubscriberNotifier(store, config.SMTPConfig{Host: host, Port: port, From: "status@example.test", TLSMode: "none"}, "https://status.test", discard, true)
	for range 2 {
		if err := n.QueueConfirmationEmail(t.Context(), sub); err != nil {
			t.Fatal(err)
		}
	}
	stop := start(t, n.Run)
	waitFor(t, func() bool { return n.Stats().Delivered == 1 })
	stop()
	body := strings.ReplaceAll(<-got, "=\r\n", "")
	if !strings.Contains(body, "confirm?token=3D"+sub.Token) {
		t.Fatalf("confirmation: %s", body)
	}
	if left, err := store.ClaimDeliveries(t.Context(), storage.OutboxSubscriberEmails, 1, 0); err != nil || len(left) != 0 {
		t.Fatalf("confirmation is queued twice: %v %v", left, err)
	}
}

func TestConfirmationMailNeedsConfiguredRelay(t *testing.T) {
	n := NewSubscriberNotifier(nil, config.SMTPConfig{}, "", discard, true)
	if err := n.QueueConfirmationEmail(t.Context(), &storage.StatusPageSubscriber{ID: 1}); !errors.Is(err, errMailNotConfigured) {
		t.Fatalf("queued without a relay: %v", err)
	}
}

func TestRejectionsDoNotSlowAWorkingChannel(t *testing.T) {
	for name, rejection := range map[string]error{
		"rate limit": &deliveryError{err: errors.New("429"), rateLimited: true, retryAfter: time.Millisecond},
		"error":      errors.New("503"),
	} {
		t.Run(name, func(t *testing.T) {
			store := newStore(t)
			newChannel(t, store, "fixture", `{}`)
			const alerts = 30
			for i := range alerts {
				enqueue(t, store, storage.OutboxEvent{Key: fmt.Sprint(i), Type: "test"})
			}
			d := newTestDispatcher(t, store)
			attempts := 0
			d.RegisterSender(senderFunc(func(context.Context, *storage.NotificationChannel, *Payload) error {
				if attempts++; attempts%2 == 0 {
					return rejection
				}
				return nil
			}))
			stop := start(t, d.Run)
			waitFor(t, func() bool { return d.Stats().Delivered == alerts })
			stop()
		})
	}
}

func TestEmailGetsALongerAttempt(t *testing.T) {
	for kind, want := range map[string]time.Duration{"email": time.Minute, "webhook": 10 * time.Second} {
		store := newStore(t)
		newChannel(t, store, kind, `{}`)
		enqueue(t, store, storage.OutboxEvent{Key: "k", Type: "test"})
		d := NewDispatcher(store, discard, true)
		var got time.Duration
		d.RegisterSender(timedSender{kind, &got})
		d.outbox.process(t.Context(), claimOne(t, store, storage.OutboxChannels))
		if got > want || got < want-5*time.Second {
			t.Errorf("%s: attempt limited to %v, want %v", kind, got, want)
		}
	}
	if outboxLease < emailTimeout+outboxGrace+time.Second {
		t.Fatal("lease can end during an email attempt")
	}
}

type timedSender struct {
	kind  string
	limit *time.Duration
}

func (s timedSender) Type() string { return s.kind }
func (s timedSender) Send(ctx context.Context, _ *storage.NotificationChannel, _ *Payload) error {
	deadline, _ := ctx.Deadline()
	*s.limit = time.Until(deadline)
	return nil
}

// busyStore cannot record outcomes for a while.
type busyStore struct {
	storage.Store
	failures atomic.Int32
	budget   atomic.Int64
}

func (s *busyStore) FinishDelivery(ctx context.Context, d *storage.OutboxDelivery, status, reason string) error {
	deadline, _ := ctx.Deadline()
	s.budget.Store(int64(time.Until(deadline)))
	if s.failures.Add(-1) >= 0 {
		return errors.New("database is locked")
	}
	return s.Store.FinishDelivery(ctx, d, status, reason)
}

func TestOutcomeIsRecordedOnceTheDatabaseAllows(t *testing.T) {
	real := newStore(t)
	store := &busyStore{Store: real}
	store.failures.Store(2)
	d := newTestDispatcher(t, store)
	var sent atomic.Int32
	d.RegisterSender(senderFunc(func(context.Context, *storage.NotificationChannel, *Payload) error { sent.Add(1); return nil }))
	ch := newChannel(t, real, "fixture", "{}")
	enqueue(t, real, storage.OutboxEvent{Key: "k", Type: "test"})
	start(t, d.Run)
	waitFor(t, func() bool { return len(history(t, real, ch.ID)) == 1 })
	if sent.Load() != 1 {
		t.Errorf("sent %d times", sent.Load())
	}
	if budget := time.Duration(store.budget.Load()); budget < outboxLease/2 {
		t.Errorf("gives up recording the outcome after %s, with the delivery leased for %s", budget, outboxLease)
	}
}

func TestShutdownDoesNotWaitForAnOutcomeForever(t *testing.T) {
	store := &busyStore{Store: newStore(t)}
	store.failures.Store(1 << 30)
	w := newTestDispatcher(t, store).outbox
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	began := time.Now()
	w.finish(ctx, &storage.OutboxDelivery{LeasedUntil: time.Now().Add(outboxLease)}, storage.DeliverySent, "")
	if took := time.Since(began); took > 2*settleTimeout {
		t.Errorf("shutdown waited %s", took)
	}
}

func TestEscalationsAreUrgent(t *testing.T) {
	if _, severity := pagerdutyAction(&Payload{EventType: storage.EventIncidentEscalated}); severity != "critical" {
		t.Errorf("PagerDuty severity %q", severity)
	}
	if got := pushoverPriority(0, storage.EventIncidentEscalated); got != 1 {
		t.Errorf("Pushover priority %d", got)
	}
}

func TestTestMessageGetsTheTimeOfItsChannel(t *testing.T) {
	store := newStore(t)
	for kind, want := range map[string]time.Duration{"email": emailTimeout, "webhook": attemptTimeout} {
		d := NewDispatcher(store, discard, true)
		var got time.Duration
		d.RegisterSender(typedSender{kind, func(ctx context.Context, _ *storage.NotificationChannel, _ *Payload) error {
			deadline, _ := ctx.Deadline()
			got = time.Until(deadline)
			return nil
		}})
		if err := d.SendTest(t.Context(), newChannel(t, store, kind, "{}"), &storage.Incident{}); err != nil {
			t.Fatal(err)
		}
		if got > want || got < want-time.Second {
			t.Errorf("%s test may take %s, want %s", kind, got, want)
		}
	}
}
