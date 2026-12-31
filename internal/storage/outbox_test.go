package storage

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

type outboxRow struct {
	Lane, Type, Status string
}

func outboxRows(t *testing.T, s *SQLStore) []outboxRow {
	t.Helper()
	rows, err := s.writeDB.Query("SELECT lane, event_type, status FROM notification_outbox ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []outboxRow
	for rows.Next() {
		var row outboxRow
		if err := rows.Scan(&row.Lane, &row.Type, &row.Status); err != nil {
			t.Fatal(err)
		}
		got = append(got, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

func wantOutboxEvents(t *testing.T, s *SQLStore, want ...string) {
	t.Helper()
	var got []string
	for _, row := range outboxRows(t, s) {
		got = append(got, row.Type)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("queued alerts = %v, want %v", got, want)
	}
}

func newTestChannel(t *testing.T, s *SQLStore, name string, events ...string) *NotificationChannel {
	t.Helper()
	ch := &NotificationChannel{Name: name, Type: "webhook", Enabled: true,
		Settings: []byte(`{"url":"https://hooks.example/channel-secret"}`), Events: events}
	if err := s.CreateNotificationChannel(t.Context(), ch); err != nil {
		t.Fatal(err)
	}
	return ch
}

func channelLane(ch *NotificationChannel) string { return fmt.Sprintf("channel:%d", ch.ID) }

func claim(t *testing.T, s *SQLStore, limit int) []*OutboxDelivery {
	t.Helper()
	got, err := s.ClaimDeliveries(t.Context(), OutboxChannels, limit, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func finish(t *testing.T, s *SQLStore, d *OutboxDelivery) {
	t.Helper()
	if err := s.FinishDelivery(t.Context(), d, DeliverySent, ""); err != nil {
		t.Fatal(err)
	}
}

// makeDue ends every backoff and lease, as if time had passed.
func makeDue(t *testing.T, s *SQLStore) {
	t.Helper()
	if _, err := s.writeDB.Exec("UPDATE notification_outbox SET available_at=created_at WHERE status='pending'"); err != nil {
		t.Fatal(err)
	}
}

func newStatusPage(t *testing.T, s *SQLStore, slug string, enabled bool, monitorID int64) *StatusPage {
	t.Helper()
	page := &StatusPage{Slug: slug, Title: slug, Enabled: enabled, ShowIncidents: true}
	if err := s.CreateStatusPage(t.Context(), page); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStatusPageMonitors(t.Context(), page.ID, []StatusPageMonitor{{MonitorID: monitorID}}); err != nil {
		t.Fatal(err)
	}
	return page
}

// newSubscribers adds a confirmed email, a confirmed webhook and an
// unconfirmed email, and returns the queue lanes of the confirmed two.
func newSubscribers(t *testing.T, s *SQLStore, page *StatusPage) (email, webhook string) {
	t.Helper()
	subscribers := []*StatusPageSubscriber{
		{Type: "email", Email: "confirmed@example.test", Confirmed: true},
		{Type: "webhook", WebhookURL: "https://hooks.example/subscriber", Confirmed: true},
		{Type: "email", Email: "unconfirmed@example.test"},
	}
	for _, sub := range subscribers {
		sub.StatusPageID = page.ID
		if err := s.CreateStatusPageSubscriber(t.Context(), sub); err != nil {
			t.Fatal(err)
		}
	}
	return fmt.Sprintf("subscriber:%d", subscribers[0].ID), fmt.Sprintf("subscriber:%d", subscribers[1].ID)
}

func mustFail(t *testing.T, s *SQLStore, mon *Monitor) *Incident {
	t.Helper()
	inc, _, err := s.RecordIncidentFailure(t.Context(), mon.ID, "critical", "down")
	if err != nil {
		t.Fatal(err)
	}
	return inc
}

func mustRecover(t *testing.T, s *SQLStore, mon *Monitor) {
	t.Helper()
	if _, resolved, err := s.RecordIncidentRecovery(t.Context(), mon.ID); err != nil || !resolved {
		t.Fatalf("recovery: %v %v", resolved, err)
	}
}

func TestOutboxSelectsRecipients(t *testing.T) {
	s := testStore(t)
	s.notifySubscribers = true
	ctx := t.Context()
	mon := newTestMonitor(t, s, "routed")
	every := newTestChannel(t, s, "every event")
	resolvedOnly := newTestChannel(t, s, "resolved only", EventIncidentResolved)
	disabled := newTestChannel(t, s, "disabled")
	if _, err := s.writeDB.Exec("UPDATE notification_channels SET enabled=0 WHERE id=?", disabled.ID); err != nil {
		t.Fatal(err)
	}
	email, webhook := newSubscribers(t, s, newStatusPage(t, s, "public", true, mon.ID))
	newSubscribers(t, s, newStatusPage(t, s, "disabled", false, mon.ID))
	newSubscribers(t, s, newStatusPage(t, s, "unrelated", true, newTestMonitor(t, s, "other").ID))

	mustFail(t, s, mon)
	want := []outboxRow{
		{channelLane(every), EventIncidentCreated, "pending"},
		{email, EventIncidentCreated, "pending"},
		{webhook, EventIncidentCreated, "pending"},
	}
	if got := outboxRows(t, s); !slices.Equal(got, want) {
		t.Fatalf("created: %v, want %v", got, want)
	}

	setMonitorChannels(t, s, mon.ID, resolvedOnly.ID, disabled.ID)
	mustRecover(t, s, mon)
	want = append(want,
		outboxRow{channelLane(resolvedOnly), EventIncidentResolved, "pending"},
		outboxRow{email, EventIncidentResolved, "pending"},
		outboxRow{webhook, EventIncidentResolved, "pending"})
	if got := outboxRows(t, s); !slices.Equal(got, want) {
		t.Fatalf("resolved: %v, want %v", got, want)
	}
	for queue, count := range map[string]int{OutboxChannels: 2, OutboxSubscriberEmails: 1, OutboxSubscriberWebhooks: 1} {
		got, err := s.ClaimDeliveries(ctx, queue, 10, time.Minute)
		if err != nil || len(got) != count {
			t.Fatalf("%s queue: %d deliveries, %v; want %d", queue, len(got), err, count)
		}
	}
}

func TestOutboxIgnoresSubscribersWhenSubscriptionsAreOff(t *testing.T) {
	s := testStore(t)
	mon := newTestMonitor(t, s, "private")
	newSubscribers(t, s, newStatusPage(t, s, "public", true, mon.ID))
	mustFail(t, s, mon)
	wantOutboxEvents(t, s)
}

func TestOutboxCommitsWithItsCause(t *testing.T) {
	for name, change := range map[string]func(context.Context, *SQLStore, *Monitor, *Incident) error{
		"acknowledge": func(ctx context.Context, s *SQLStore, _ *Monitor, inc *Incident) error {
			_, err := s.TransitionIncident(ctx, inc.ID, IncidentTransition{Action: "acknowledge", Actor: "op"})
			return err
		},
		"resolve": func(ctx context.Context, s *SQLStore, _ *Monitor, inc *Incident) error {
			_, err := s.TransitionIncident(ctx, inc.ID, IncidentTransition{Action: "resolve", Actor: "op"})
			return err
		},
		"recover": func(ctx context.Context, s *SQLStore, mon *Monitor, _ *Incident) error {
			_, _, err := s.RecordIncidentRecovery(ctx, mon.ID)
			return err
		},
		"check": func(ctx context.Context, s *SQLStore, mon *Monitor, _ *Incident) error {
			return s.RecordMonitorCheck(ctx, mon, &CheckResult{MonitorID: mon.ID, Status: "up"}, nil,
				&CheckEffects{ContentChange: &ContentChange{OldHash: "a", NewHash: "b"}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := testStore(t)
			ctx := t.Context()
			mon := newTestMonitor(t, s, "atomic")
			newTestChannel(t, s, "webhook")
			inc := mustFail(t, s, mon)
			allow := rejectWrites(t, s, "BEFORE INSERT", "notification_outbox", "")
			if err := change(ctx, s, mon, inc); err == nil {
				t.Fatal("change reported success without its alert")
			}
			if current, err := s.GetIncident(ctx, inc.ID); err != nil || current.Status != "open" {
				t.Fatalf("change committed without its alert: %+v %v", current, err)
			}
			if checks, err := s.ListCheckResults(ctx, mon.ID, Pagination{Page: 1, PerPage: 1}); err != nil || checks.Total != 0 {
				t.Fatalf("check committed without its alert: %+v %v", checks, err)
			}
			wantOutboxEvents(t, s, EventIncidentCreated)
			allow()
			if err := change(ctx, s, mon, inc); err != nil {
				t.Fatal(err)
			}
			if got := outboxRows(t, s); len(got) != 2 {
				t.Fatalf("retried change queued %v", got)
			}
		})
	}
	t.Run("create", func(t *testing.T) {
		s := testStore(t)
		mon := newTestMonitor(t, s, "atomic")
		newTestChannel(t, s, "webhook")
		allow := rejectWrites(t, s, "BEFORE INSERT", "notification_outbox", "")
		if _, _, err := s.RecordIncidentFailure(t.Context(), mon.ID, "critical", "down"); err == nil {
			t.Fatal("incident opened without its alert")
		}
		allow()
		mustFail(t, s, mon)
		wantOutboxEvents(t, s, EventIncidentCreated)
	})
}

func TestMaintenanceDefersAnnouncement(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	mon := newTestMonitor(t, s, "maintained")
	newTestChannel(t, s, "webhook", EventIncidentCreated, EventIncidentResolved)
	window := startMaintenance(t, s)
	toggle := func() {
		t.Helper()
		if _, err := s.FlipMaintenanceWindow(ctx, window.ID, []MonitorAccess{{All: true}}); err != nil {
			t.Fatal(err)
		}
	}
	inc := mustFail(t, s, mon)
	if announced, err := s.AnnounceIncident(ctx, inc.ID); err != nil || announced || !inc.AnnouncementPending {
		t.Fatalf("announced during maintenance: %v %v %+v", announced, err, inc)
	}
	wantOutboxEvents(t, s)
	toggle()
	for attempt, want := range []bool{true, false} {
		if announced, err := s.AnnounceIncident(ctx, inc.ID); err != nil || announced != want {
			t.Fatalf("announcement %d: %v %v", attempt, announced, err)
		}
	}
	mustRecover(t, s, mon)
	wantOutboxEvents(t, s, EventIncidentCreated, EventIncidentResolved)

	toggle()
	mustFail(t, s, mon)
	toggle()
	mustRecover(t, s, mon)
	wantOutboxEvents(t, s, EventIncidentCreated, EventIncidentResolved)
}

func TestMaintenanceKeepsIncidentNewsConsistent(t *testing.T) {
	acknowledge := func(t *testing.T, s *SQLStore, inc *Incident) {
		t.Helper()
		if _, err := s.TransitionIncident(t.Context(), inc.ID, IncidentTransition{Action: "acknowledge", Actor: "admin"}); err != nil {
			t.Fatal(err)
		}
	}
	announce := func(t *testing.T, s *SQLStore, inc *Incident) {
		t.Helper()
		if _, err := s.AnnounceIncident(t.Context(), inc.ID); err != nil {
			t.Fatal(err)
		}
	}
	toggle := func(t *testing.T, s *SQLStore, window *MaintenanceWindow) {
		t.Helper()
		if _, err := s.FlipMaintenanceWindow(t.Context(), window.ID, []MonitorAccess{{All: true}}); err != nil {
			t.Fatal(err)
		}
	}
	channel := func(t *testing.T, s *SQLStore) {
		newTestChannel(t, s, "webhook", EventIncidentCreated, EventIncidentAcknowledged, EventIncidentResolved)
	}
	t.Run("announced before, recovered during", func(t *testing.T) {
		s := testStore(t)
		channel(t, s)
		mon := newTestMonitor(t, s, "maintained")
		mustFail(t, s, mon)
		startMaintenance(t, s)
		mustRecover(t, s, mon)
		wantOutboxEvents(t, s, EventIncidentCreated, EventIncidentResolved)
	})
	t.Run("announced before, acknowledged during", func(t *testing.T) {
		s := testStore(t)
		channel(t, s)
		mon := newTestMonitor(t, s, "maintained")
		inc := mustFail(t, s, mon)
		startMaintenance(t, s)
		acknowledge(t, s, inc)
		wantOutboxEvents(t, s, EventIncidentCreated)
		mustRecover(t, s, mon)
		wantOutboxEvents(t, s, EventIncidentCreated, EventIncidentResolved)
	})
	t.Run("acknowledged before its announcement", func(t *testing.T) {
		s := testStore(t)
		channel(t, s)
		mon := newTestMonitor(t, s, "maintained")
		window := startMaintenance(t, s)
		inc := mustFail(t, s, mon)
		acknowledge(t, s, inc)
		toggle(t, s, window)
		announce(t, s, inc)
		if ids, err := s.ListPendingIncidentIDs(t.Context(), 0, 10); err != nil || len(ids) != 0 {
			t.Fatalf("an acknowledged incident waits for its announcement: %v %v", ids, err)
		}
		mustRecover(t, s, mon)
		wantOutboxEvents(t, s)
	})
	t.Run("acknowledged between the window and its announcement", func(t *testing.T) {
		s := testStore(t)
		channel(t, s)
		mon := newTestMonitor(t, s, "maintained")
		window := startMaintenance(t, s)
		inc := mustFail(t, s, mon)
		toggle(t, s, window)
		acknowledge(t, s, inc)
		announce(t, s, inc)
		wantOutboxEvents(t, s)
	})
}

func TestCreatingMaintenanceThatIsOnQueuesItsAlert(t *testing.T) {
	s := testStore(t)
	newTestChannel(t, s, "webhook")
	now := time.Now()
	for _, mw := range []*MaintenanceWindow{
		{Name: "off", Recurring: "manual"},
		{Name: "once", Active: true, StartTime: now, EndTime: now.Add(time.Hour)},
		{Name: "daily", Recurring: "daily", Active: true, StartTime: now, EndTime: now.Add(time.Hour)},
	} {
		if err := s.CreateMaintenanceWindow(t.Context(), mw); err != nil {
			t.Fatal(err)
		}
	}
	wantOutboxEvents(t, s)
	window := startMaintenance(t, s)
	wantOutboxEvents(t, s, EventMaintenanceStarted)
	got := claim(t, s, 1)
	if len(got) != 1 || got[0].Payload.MaintenanceID != window.ID || got[0].Payload.Message != "[MAINTENANCE] maintenance started" {
		t.Fatalf("claimed %+v", got)
	}
}

func TestMaintenanceToggleQueuesItsAlert(t *testing.T) {
	s := testStore(t)
	window := startMaintenance(t, s)
	newTestChannel(t, s, "webhook")
	for range 2 {
		if _, err := s.FlipMaintenanceWindow(t.Context(), window.ID, []MonitorAccess{{All: true}}); err != nil {
			t.Fatal(err)
		}
	}
	wantOutboxEvents(t, s, EventMaintenanceEnded, EventMaintenanceStarted)
	if got := claim(t, s, 1); len(got) != 1 || got[0].Payload.Message != "[MAINTENANCE] maintenance ended" {
		t.Fatalf("claimed %+v", got)
	}
}

func TestOutboxDeduplicates(t *testing.T) {
	s := testStore(t)
	mon := newTestMonitor(t, s, "repeated")
	newTestChannel(t, s, "webhook", EventIncidentReminder, EventSLABreach)
	inc := mustFail(t, s, mon)
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	for _, now := range []time.Time{at, at.Add(time.Minute), at.Add(time.Hour)} {
		for _, event := range []OutboxEvent{ReminderEvent(inc, time.Hour, now), SLABreachEvent(mon, "2026-01", 1)} {
			if err := s.EnqueueNotification(t.Context(), event); err != nil {
				t.Fatal(err)
			}
		}
	}
	wantOutboxEvents(t, s, EventIncidentReminder, EventSLABreach, EventIncidentReminder)
}

func TestOutboxNeverStoresSecretsOrDiagnostics(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	mon := newTestMonitor(t, s, "private")
	newTestChannel(t, s, "webhook")
	inc, _, err := s.RecordIncidentFailure(ctx, mon.ID, "critical", "GET https://user:cause-secret@example.test failed")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordMonitorCheck(ctx, mon, &CheckResult{MonitorID: mon.ID, Status: "up"}, nil,
		&CheckEffects{ContentChange: &ContentChange{Diff: "body-secret"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.EnqueueNotification(ctx, ReminderEvent(inc, time.Hour, time.Now())); err != nil {
		t.Fatal(err)
	}
	rows, err := s.readDB.Query("SELECT payload FROM notification_outbox")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(payload, "secret") {
			t.Fatalf("outbox stores private data: %s", payload)
		}
		count++
	}
	if rows.Err() != nil || count != 3 {
		t.Fatalf("payloads: %d %v", count, rows.Err())
	}
}

// One recipient gets one delivery at a time, and an incident's news arrives in
// order, while other incidents and recipients proceed.
func TestClaimDeliveriesOrdersAndIsolatesRecipients(t *testing.T) {
	s := testStore(t)
	first, second := newTestMonitor(t, s, "first"), newTestMonitor(t, s, "second")
	a, b := newTestChannel(t, s, "a"), newTestChannel(t, s, "b")
	mustFail(t, s, first)
	mustRecover(t, s, first)
	mustFail(t, s, second)
	alert := func(ch *NotificationChannel, mon *Monitor, event string) string {
		return ch.Name + " " + mon.Name + " " + event
	}
	names := map[int64]string{a.ID: a.Name, b.ID: b.Name}
	monitors := map[int64]string{first.ID: first.Name, second.ID: second.Name}
	expect := func(want ...string) []*OutboxDelivery {
		t.Helper()
		got := claim(t, s, 10)
		var described []string
		for _, d := range got {
			described = append(described, names[d.ChannelID]+" "+monitors[d.MonitorID]+" "+d.EventType)
		}
		if !slices.Equal(described, want) {
			t.Fatalf("claimed %q, want %q", described, want)
		}
		return got
	}

	got := expect(alert(a, first, EventIncidentCreated), alert(b, first, EventIncidentCreated))
	expect()

	// b moves on alone while a backs off.
	if err := s.RetryDelivery(t.Context(), got[0], time.Now().Add(time.Hour), "down"); err != nil {
		t.Fatal(err)
	}
	finish(t, s, got[1])
	finish(t, s, expect(alert(b, first, EventIncidentResolved))[0])
	finish(t, s, expect(alert(b, second, EventIncidentCreated))[0])
	expect()

	// After the backoff the untried alert of another incident goes first, and
	// the resolution still waits for the opening it belongs to.
	makeDue(t, s)
	got = expect(alert(a, second, EventIncidentCreated))
	finish(t, s, got[0])
	finish(t, s, expect(alert(a, first, EventIncidentCreated))[0])
	finish(t, s, expect(alert(a, first, EventIncidentResolved))[0])
	expect()
}

// Claiming runs every second, so it must not read the whole backlog.
func TestClaimDeliveriesUsesIndexes(t *testing.T) {
	s := testStore(t)
	now := formatTime(time.Now())
	tx, err := s.writeDB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := range 5000 {
		if _, err := tx.ExecContext(t.Context(), `INSERT INTO notification_outbox
			(event_key, queue, lane, delivery_id, event_type, incident_id, available_at, created_at) VALUES (?, ?, ?, '', 'test', ?, ?, ?)`,
			fmt.Sprint(i), OutboxChannels, fmt.Sprint("lane", i%4), i/8+1, now, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.writeDB.ExecContext(t.Context(), "ANALYZE"); err != nil {
		t.Fatal(err)
	}
	explain, scan := "EXPLAIN QUERY PLAN ", regexp.MustCompile(`SCAN (o|earlier|busy|notification_outbox)\b`)
	if s.readDB.dialect == postgresDialect {
		explain, scan = "EXPLAIN ", regexp.MustCompile(`Seq Scan on notification_outbox`)
	}
	rows, err := s.readDB.QueryContext(t.Context(), explain+claimableDeliveries,
		OutboxChannels, OutboxChannels, OutboxChannels, OutboxChannels, now, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var plan []string
	for rows.Next() {
		cells := make([]any, len(columns))
		for i := range cells {
			cells[i] = new(any)
		}
		if err := rows.Scan(cells...); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, fmt.Sprint(*cells[len(cells)-1].(*any)))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if text := strings.Join(plan, "\n"); len(plan) == 0 || scan.MatchString(text) {
		t.Fatalf("plan reads the whole outbox:\n%s", text)
	}
}

func TestClaimDeliveriesServesEveryRecipientDespiteABacklog(t *testing.T) {
	s := testStore(t)
	enqueue := func(key string) {
		t.Helper()
		if err := s.EnqueueNotification(t.Context(), OutboxEvent{Key: key, Type: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	newTestChannel(t, s, "busy")
	for i := range 100 {
		enqueue(fmt.Sprint("backlog", i))
	}
	newTestChannel(t, s, "quiet")
	enqueue("last")
	if got := claim(t, s, 2); len(got) != 2 || got[0].ChannelID == got[1].ChannelID {
		t.Fatalf("claimed %+v", got)
	}
}

func TestDeliveryLeaseSurvivesCrashAndFencesStaleResults(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	ch := newTestChannel(t, s, "webhook")
	if err := s.EnqueueNotification(ctx, OutboxEvent{Key: "once", Type: "test"}); err != nil {
		t.Fatal(err)
	}
	abandoned := claim(t, s, 10)
	if len(abandoned) != 1 || len(claim(t, s, 10)) != 0 {
		t.Fatal("leased delivery was claimed twice")
	}
	makeDue(t, s)
	again := claim(t, s, 10)
	if len(again) != 1 || again[0].DeliveryID != abandoned[0].DeliveryID || again[0].Attempts != 2 {
		t.Fatalf("expired lease was not redelivered under the same id: %+v", again)
	}
	for _, err := range []error{
		s.FinishDelivery(ctx, abandoned[0], DeliveryFailed, "stale"),
		s.RetryDelivery(ctx, abandoned[0], time.Now(), "stale"),
		s.ReleaseDelivery(ctx, abandoned[0]),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if rows := outboxRows(t, s); rows[0].Status != "pending" || len(claim(t, s, 10)) != 0 {
		t.Fatalf("stale attempt changed the delivery: %v", rows)
	}
	if err := s.ReleaseDelivery(ctx, again[0]); err != nil {
		t.Fatal(err)
	}
	final := claim(t, s, 10)
	if len(final) != 1 || final[0].Attempts != 2 {
		t.Fatalf("released delivery: %+v", final)
	}
	for range 2 {
		if err := s.FinishDelivery(ctx, final[0], DeliveryFailed, "gone"); err != nil {
			t.Fatal(err)
		}
	}
	history, err := s.ListNotificationHistory(ctx, NotifHistoryFilter{ChannelID: ch.ID}, Pagination{Page: 1, PerPage: 10})
	if err != nil || history.Total != 1 {
		t.Fatalf("history: %+v %v", history, err)
	}
	if got := history.Data.([]*NotificationHistory)[0]; got.Status != "failed" || got.Error != "gone" {
		t.Fatalf("history row: %+v", got)
	}
}

func TestDeletedChannelDropsItsDeliveries(t *testing.T) {
	s := testStore(t)
	ch := newTestChannel(t, s, "deleted")
	if err := s.EnqueueNotification(t.Context(), OutboxEvent{Key: "orphan", Type: "test"}); err != nil {
		t.Fatal(err)
	}
	inFlight := claim(t, s, 1)
	if err := s.DeleteNotificationChannel(t.Context(), ch.ID); err != nil {
		t.Fatal(err)
	}
	finish(t, s, inFlight[0])
	wantOutboxEvents(t, s)
}

func TestPurgeOutboxKeepsUnsentAlerts(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	newTestChannel(t, s, "webhook")
	for _, key := range []string{"settled", "unsent"} {
		if err := s.EnqueueNotification(ctx, OutboxEvent{Key: key, Type: key}); err != nil {
			t.Fatal(err)
		}
	}
	finish(t, s, claim(t, s, 1)[0])
	if n, err := s.PurgeOutbox(ctx, time.Now().Add(-time.Hour)); err != nil || n != 0 {
		t.Fatalf("purged recent deliveries: %d %v", n, err)
	}
	if n, err := s.PurgeOutbox(ctx, time.Now().Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("purged %d, %v", n, err)
	}
	wantOutboxEvents(t, s, "unsent")
}

// A fired step never fires again, even when one of its channels is gone.
func TestAdvanceEscalationFiresAStepOnce(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	mon := newTestMonitor(t, s, "escalated")
	ch := newTestChannel(t, s, "pager", EventIncidentEscalated)
	inc := mustFail(t, s, mon)
	policy := &EscalationPolicy{Name: "policy", Enabled: true}
	policy = saveEscalationPolicy(t, s, policy)
	startEscalation(t, s, inc.ID, policy.ID, time.Now())
	state, err := escalationState(ctx, s, inc.ID)
	if err != nil {
		t.Fatal(err)
	}
	next := *state
	next.CurrentStep, next.NextFireAt = 1, time.Now().Add(time.Hour)
	alert := EscalationStepAlert{Number: 1, Total: 2, ChannelIDs: []int64{ch.ID + 100, ch.ID}}
	allow := rejectWrites(t, s, "BEFORE INSERT", "notification_outbox", "")
	if fired, err := s.AdvanceEscalation(ctx, state, &next, alert); err == nil || fired {
		t.Fatalf("step advanced without its alerts: %v %v", fired, err)
	}
	allow()
	for _, enabled := range []bool{false, true} {
		if err := s.SetMonitorEnabled(ctx, mon.ID, enabled); err != nil {
			t.Fatal(err)
		}
		if enabled {
			break
		}
		if fired, err := s.AdvanceEscalation(ctx, state, &next, alert); err != nil || fired {
			t.Fatalf("escalated a paused monitor: %v %v", fired, err)
		}
	}
	for attempt, want := range []bool{true, false} {
		if fired, err := s.AdvanceEscalation(ctx, state, &next, alert); err != nil || fired != want {
			t.Fatalf("attempt %d: %v %v", attempt, fired, err)
		}
	}
	wantOutboxEvents(t, s, EventIncidentEscalated)
	if state, err = escalationState(ctx, s, inc.ID); err != nil || state.CurrentStep != 1 {
		t.Fatalf("state: %+v %v", state, err)
	}
	if _, err := s.TransitionIncident(ctx, inc.ID, IncidentTransition{Action: "acknowledge", Actor: "op"}); err != nil {
		t.Fatal(err)
	}
	if fired, err := s.AdvanceEscalation(ctx, state, nil, alert); err != nil || fired {
		t.Fatalf("escalated an acknowledged incident: %v %v", fired, err)
	}
}

func newAssignedAgent(t *testing.T, s *SQLStore, monitorIDs ...int64) *Agent {
	t.Helper()
	agent := &Agent{Name: "probe", Enabled: true}
	if err := s.CreateAgent(t.Context(), agent); err != nil {
		t.Fatal(err)
	}
	for _, id := range monitorIDs {
		if _, err := s.writeDB.Exec("UPDATE monitors SET agent_enabled=1 WHERE id=?", id); err != nil {
			t.Fatal(err)
		}
		if err := s.SetMonitorAgentIDs(t.Context(), id, []int64{agent.ID}); err != nil {
			t.Fatal(err)
		}
	}
	return agent
}

func TestCertificateChangesAreTrackedPerLocation(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	newTestChannel(t, s, "webhook")
	mon := newTestMonitor(t, s, "certificate")
	agent := newAssignedAgent(t, s, mon.ID)
	mon, err := s.GetMonitor(ctx, mon.ID)
	if err != nil {
		t.Fatal(err)
	}
	changed := func(agentID *int64, fingerprint string) bool {
		t.Helper()
		var effects CheckEffects
		result := &CheckResult{MonitorID: mon.ID, Status: "up", CertFingerprint: fingerprint, AgentID: agentID}
		if err := s.RecordMonitorCheck(ctx, mon, result, &MonitorStatus{MonitorID: mon.ID, Status: "up"}, &effects); err != nil {
			t.Fatal(err)
		}
		return effects.CertChanged
	}
	for range 3 {
		if changed(nil, "local") || changed(&agent.ID, "remote") {
			t.Fatal("locations with different certificates flap")
		}
	}
	if changed(nil, "") {
		t.Fatal("missing certificate counted as a change")
	}
	if !changed(&agent.ID, "renewed") || changed(&agent.ID, "renewed") {
		t.Fatal("certificate change at one location must alert once")
	}
	wantOutboxEvents(t, s, EventCertChanged)
}

func TestCertificateHistoryEndsWithItsMonitorType(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	mon := newTestMonitor(t, s, "certificate")
	changed := func(fingerprint string) bool {
		t.Helper()
		var effects CheckEffects
		result := &CheckResult{MonitorID: mon.ID, Status: "up", CertFingerprint: fingerprint}
		if err := s.RecordMonitorCheck(ctx, mon, result, &MonitorStatus{MonitorID: mon.ID, Status: "up"}, &effects); err != nil {
			t.Fatal(err)
		}
		return effects.CertChanged
	}
	changed("before")
	for _, tt := range []struct {
		kinds []string
		want  bool
	}{{[]string{"http"}, true}, {[]string{"manual", "http"}, false}} {
		for _, kind := range tt.kinds {
			mon.Name, mon.Type = mon.Name+" edited", kind
			if err := s.UpdateMonitor(ctx, mon); err != nil {
				t.Fatal(err)
			}
		}
		if got := changed(strings.Join(tt.kinds, "+")); got != tt.want {
			t.Errorf("saved as %v: certificate changed = %v, want %v", tt.kinds, got, tt.want)
		}
	}
}

func TestFailedChecksDoNotGrowTheTimelineWithoutBound(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	mon := newTestMonitor(t, s, "long outage")
	failuresAfter := func(causes ...string) int {
		t.Helper()
		var id int64
		for _, cause := range causes {
			inc, _, err := s.RecordIncidentFailure(ctx, mon.ID, "critical", cause)
			if err != nil {
				t.Fatal(err)
			}
			id = inc.ID
		}
		events, err := s.ListIncidentEvents(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return len(slices.DeleteFunc(events, func(e *IncidentEvent) bool { return e.Type != "check_failed" }))
	}
	if got := failuresAfter("timeout", "timeout", "timeout"); got != 0 {
		t.Fatalf("unchanged failure added %d events", got)
	}
	if got := failuresAfter("refused", "refused", "timeout"); got != 2 {
		t.Fatalf("changed causes added %d events, want 2", got)
	}
	var causes []string
	for i := range 2 * maxFailedCheckEvents {
		causes = append(causes, fmt.Sprint("cause ", i))
	}
	if got := failuresAfter(causes...); got != maxFailedCheckEvents {
		t.Fatalf("timeline holds %d failures, want %d", got, maxFailedCheckEvents)
	}
}

func TestStorageAcceptsMalformedText(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	mon := newTestMonitor(t, s, "malformed")
	const raw, clean = "bad\xff\x00text", "bad�text"
	if err := s.RecordMonitorCheck(ctx, mon, &CheckResult{MonitorID: mon.ID, Status: "down", Message: raw, Headers: raw, Body: raw, DNSRecords: raw},
		&MonitorStatus{MonitorID: mon.ID, Status: "down"}, &CheckEffects{ContentChange: &ContentChange{Diff: raw}}); err != nil {
		t.Fatalf("malformed response lost the check: %v", err)
	}
	stored, err := s.GetLatestCheckResult(ctx, mon.ID)
	if err != nil || stored.Message != clean {
		t.Fatalf("stored check: %+v %v", stored, err)
	}
	inc, created, err := s.RecordIncidentFailure(ctx, mon.ID, "critical", raw)
	if err != nil || !created {
		t.Fatal(created, err)
	}
	if inc, err = s.GetIncident(ctx, inc.ID); err != nil || inc.Cause != clean {
		t.Fatalf("incident: %+v %v", inc, err)
	}
	if err := s.InsertRequestLogBatch(ctx, []*RequestLog{{Method: "GET", Path: "/" + raw, UserAgent: raw, Referer: raw, RouteGroup: "web", CreatedAt: time.Now()}}); err != nil {
		t.Fatalf("malformed request lost its log: %v", err)
	}
}

func TestPaginationBreaksTimestampTies(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	at := time.Now()
	var logs []*RequestLog
	for i := range 20 {
		logs = append(logs, &RequestLog{Method: "GET", Path: fmt.Sprint("/", i), RouteGroup: "web", CreatedAt: at})
		if err := s.InsertAudit(ctx, &AuditEntry{Action: "test", Entity: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.InsertRequestLogBatch(ctx, logs); err != nil {
		t.Fatal(err)
	}
	if _, err := s.writeDB.Exec("UPDATE audit_log SET created_at=?", formatTime(at)); err != nil {
		t.Fatal(err)
	}
	for page := 1; page <= 4; page++ {
		audit, err := s.ListAuditLog(ctx, AuditLogFilter{}, Pagination{Page: page, PerPage: 5})
		if err != nil {
			t.Fatal(err)
		}
		requests, err := s.ListRequestLogs(ctx, RequestLogFilter{}, Pagination{Page: page, PerPage: 5})
		if err != nil {
			t.Fatal(err)
		}
		for i := range 5 {
			want := int64(20 - (page-1)*5 - i)
			if got := audit.Data.([]*AuditEntry)[i].ID; got != want {
				t.Fatalf("audit page %d row %d = %d, want %d", page, i, got, want)
			}
			if got := requests.Data.([]*RequestLog)[i].ID; got != want {
				t.Fatalf("request page %d row %d = %d, want %d", page, i, got, want)
			}
		}
	}
}

func TestAgentJobsCarryOnlyStatusAssertions(t *testing.T) {
	s := testStore(t)
	want := map[int64]string{}
	var ids []int64
	for _, tc := range []struct{ assertions, want string }{
		{"[]", ""},
		{`{"operator":"and","groups":[{"operator":"and","conditions":[{"type":"body_contains","value":"private"}]}]}`, ""},
		{`{"operator":"or","groups":[{"operator":"or","conditions":[{"type":"header","target":"X-Key","value":"private"},{"type":"status_code","operator":"eq","target":"private","value":"404"}]},{"operator":"and","conditions":[{"type":"body_contains","value":"private"}]}]}`,
			`{"operator":"or","groups":[{"operator":"or","conditions":[{"type":"status_code","operator":"eq","target":"","value":"404","degraded":false}]}]}`},
	} {
		mon := &Monitor{Name: "job", Type: "http", Target: "https://example.test", Interval: 60, Timeout: 10,
			Enabled: true, FailureThreshold: 1, SuccessThreshold: 1, Assertions: []byte(tc.assertions)}
		if err := s.CreateMonitor(t.Context(), mon); err != nil {
			t.Fatal(err)
		}
		ids, want[mon.ID] = append(ids, mon.ID), tc.want
	}
	jobs, err := s.ListAgentJobs(t.Context(), newAssignedAgent(t, s, ids...).ID)
	if err != nil || len(jobs) != len(ids) {
		t.Fatalf("jobs: %+v %v", jobs, err)
	}
	for _, job := range jobs {
		if got := string(job.Assertions); got != want[job.ID] {
			t.Errorf("job %d assertions = %s, want %s", job.ID, got, want[job.ID])
		}
	}
}

func TestUpgradeFromV300KeepsOpenIncidents(t *testing.T) {
	var mon *Monitor
	s := reopenAtVersion(t, 41, func(s *SQLStore) {
		mon = newTestMonitor(t, s, "upgraded")
		if err := s.CreateIncident(t.Context(), &Incident{MonitorID: mon.ID, Status: "open", Severity: "critical", Cause: "down"}); err != nil {
			t.Fatal(err)
		}
	})
	newTestChannel(t, s, "webhook")
	if _, created, err := s.RecordIncidentFailure(t.Context(), mon.ID, "critical", "down"); err != nil || created {
		t.Fatalf("upgrade lost the open incident: %v", err)
	}
	mustRecover(t, s, mon)
	wantOutboxEvents(t, s, EventIncidentResolved)
}

// Only the latest reminder and the latest firing of each escalation step wait
// for a recipient that is down.
func TestRepeatedAlertsSupersedeEarlierOnes(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	mon, other := newTestMonitor(t, s, "down"), newTestMonitor(t, s, "other")
	ch := newTestChannel(t, s, "pager")
	inc := mustFail(t, s, mon)
	otherInc := mustFail(t, s, other)
	now := time.Now()
	for i := range 120 {
		for _, reminded := range []*Incident{inc, otherInc} {
			if err := s.EnqueueNotification(ctx, ReminderEvent(reminded, time.Minute, now.Add(time.Duration(i)*time.Minute))); err != nil {
				t.Fatal(err)
			}
		}
	}
	policy := &EscalationPolicy{Name: "policy", Enabled: true, Repeat: true}
	policy = saveEscalationPolicy(t, s, policy)
	startEscalation(t, s, inc.ID, policy.ID, now)
	for i := range 4 {
		state, err := escalationState(ctx, s, inc.ID)
		if err != nil {
			t.Fatal(err)
		}
		next := &EscalationState{CurrentStep: (i + 1) % 2, NextFireAt: now.Add(time.Duration(i+1) * time.Hour)}
		step := EscalationStepAlert{Number: i%2 + 1, Total: 2, ChannelIDs: []int64{ch.ID}}
		if fired, err := s.AdvanceEscalation(ctx, state, next, step); err != nil || !fired {
			t.Fatalf("step %d: %v %v", i, fired, err)
		}
	}
	mustRecover(t, s, mon)
	pending := map[string]int{}
	for _, row := range outboxRows(t, s) {
		if row.Status == "pending" {
			pending[row.Type]++
		}
	}
	want := map[string]int{EventIncidentCreated: 2, EventIncidentReminder: 2, EventIncidentEscalated: 2, EventIncidentResolved: 1}
	if !maps.Equal(pending, want) {
		t.Fatalf("pending = %v, want %v", pending, want)
	}
}

// A superseding alert must neither cut a backoff short nor run beside an
// attempt in progress, whose outcome still counts.
func TestSupersededAlertKeepsItsLaneBusy(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	ch := newTestChannel(t, s, "pager")
	inc := mustFail(t, s, newTestMonitor(t, s, "down"))
	finish(t, s, claim(t, s, 1)[0])
	remind := func(minute int) {
		t.Helper()
		if err := s.EnqueueNotification(ctx, ReminderEvent(inc, time.Minute, time.Now().Add(time.Duration(minute)*time.Minute))); err != nil {
			t.Fatal(err)
		}
	}
	remind(0)
	sending := claim(t, s, 1)
	remind(1)
	if got := claim(t, s, 1); len(got) != 0 {
		t.Fatalf("claimed %+v during an attempt", got)
	}
	finish(t, s, sending[0])
	history, err := s.ListNotificationHistory(ctx, NotifHistoryFilter{ChannelID: ch.ID}, Pagination{Page: 1, PerPage: 10})
	if err != nil || history.Total != 2 {
		t.Fatalf("history: %+v %v", history, err)
	}
	makeDue(t, s)
	if err := s.RetryDelivery(ctx, claim(t, s, 1)[0], time.Now().Add(time.Hour), "down"); err != nil {
		t.Fatal(err)
	}
	remind(2)
	if got := claim(t, s, 1); len(got) != 0 {
		t.Fatalf("claimed %+v during a backoff", got)
	}
	makeDue(t, s)
	if got := claim(t, s, 10); len(got) != 1 {
		t.Fatalf("claimed %+v after the backoff", got)
	}
}

func TestSLAAlertIsNotRepeatedAfterThePurge(t *testing.T) {
	s := testStore(t)
	mon := newTestMonitor(t, s, "web")
	mon.SLATarget = 99.999
	newTestChannel(t, s, "webhook")
	alert := func(wantNew bool) {
		t.Helper()
		if err := s.EnqueueNotification(t.Context(), SLABreachEvent(mon, "2026-01", SLABudgetSpent)); err != nil {
			t.Fatal(err)
		}
		claimed := claim(t, s, 1)
		if (len(claimed) == 1) != wantNew {
			t.Fatalf("claimed %+v", claimed)
		}
		for _, d := range claimed {
			if want := "[SLA] Error budget spent for web (target: 99.999%)"; d.Payload.Message != want {
				t.Errorf("message %q", d.Payload.Message)
			}
			finish(t, s, d)
		}
	}
	purge := func(age time.Duration) {
		t.Helper()
		if _, err := s.writeDB.Exec("UPDATE notification_outbox SET created_at=?", formatTime(time.Now().Add(-age))); err != nil {
			t.Fatal(err)
		}
		if _, err := s.PurgeOutbox(t.Context(), time.Now().Add(-OutboxRetention)); err != nil {
			t.Fatal(err)
		}
	}
	alert(true)
	purge(8 * 24 * time.Hour)
	alert(false)
	purge(31 * 24 * time.Hour)
	alert(false)
	purge(33 * 24 * time.Hour)
	alert(true)
	if low := SLABreachEvent(mon, "2026-01", SLABudgetLow).Payload.Message; !strings.Contains(low, "running low") {
		t.Errorf("message %q", low)
	}
}

func TestEditingWhatIsCheckedForgetsTheLastResponse(t *testing.T) {
	for name, tc := range map[string]struct {
		edit   func(*Monitor)
		forget bool
	}{
		"target":        {func(m *Monitor) { m.Target = "https://other.test" }, true},
		"type":          {func(m *Monitor) { m.Type = "tls" }, true},
		"settings":      {func(m *Monitor) { m.Settings = []byte(`{"method":"POST","body":"x"}`) }, true},
		"proxy":         {func(m *Monitor) { m.ProxyID = new(int64(1)) }, true},
		"same settings": {func(m *Monitor) { m.Settings = []byte(`{ "body": "x", "method": "GET" }`) }, false},
		"name":          {func(m *Monitor) { m.Name, m.Interval = "renamed", 120 }, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := testStore(t)
			ctx := t.Context()
			gcm, err := newGCM([]byte("0123456789abcdef0123456789abcdef"))
			if err != nil {
				t.Fatal(err)
			}
			s.SetEncryptor(&Encryptor{gcm: gcm, legacyGCM: gcm})
			if err := s.CreateProxy(ctx, &Proxy{Name: "p", Protocol: "http", Host: "proxy.test", Port: 8080, Enabled: true}); err != nil {
				t.Fatal(err)
			}
			mon := newTestMonitor(t, s, "web")
			mon.Settings = []byte(`{"method":"GET","body":"x"}`)
			if err := s.UpdateMonitor(ctx, mon); err != nil {
				t.Fatal(err)
			}
			check := func(fingerprint string) bool {
				t.Helper()
				var effects CheckEffects
				if err := s.RecordMonitorCheck(ctx, mon, &CheckResult{MonitorID: mon.ID, Status: "up", CertFingerprint: fingerprint},
					&MonitorStatus{MonitorID: mon.ID, Status: "up", LastBodyHash: "hash"}, &effects); err != nil {
					t.Fatal(err)
				}
				return effects.CertChanged
			}
			check("one")
			tc.edit(mon)
			if err := s.UpdateMonitor(ctx, mon); err != nil {
				t.Fatal(err)
			}
			status, err := s.GetMonitorStatus(ctx, mon.ID)
			if err != nil || (status.LastBodyHash == "") != tc.forget {
				t.Errorf("body hash %q, %v", status.LastBodyHash, err)
			}
			if changed := check("two"); changed == tc.forget {
				t.Errorf("certificate change reported: %v", changed)
			}
			if !check("three") {
				t.Error("later certificate change missed")
			}
		})
	}
}

func TestUnreadableMonitorDoesNotStopTheOthers(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	gcm, err := newGCM([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	s.SetEncryptor(&Encryptor{gcm: gcm, legacyGCM: gcm})
	var logs strings.Builder
	s.logger = slog.New(slog.NewTextHandler(&logs, nil))
	agent := &Agent{Name: "agent", Enabled: true}
	if err := s.CreateAgent(ctx, agent); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bad", "good"} {
		mon := newTestMonitor(t, s, name)
		mon.AgentEnabled = true
		if err := s.UpdateMonitor(ctx, mon); err != nil {
			t.Fatal(err)
		}
		if err := s.SetMonitorAgentIDs(ctx, mon.ID, []int64{agent.ID}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.writeDB.Exec("UPDATE monitors SET settings='enc:secret' WHERE name='bad'"); err != nil {
		t.Fatal(err)
	}
	monitors, err := s.GetAllEnabledMonitors(ctx)
	if err != nil || len(monitors) != 1 || monitors[0].Name != "good" {
		t.Errorf("monitors %+v, %v", monitors, err)
	}
	jobs, err := s.ListAgentJobs(ctx, agent.ID)
	if err != nil || len(jobs) != 1 || jobs[0].Name != "good" {
		t.Errorf("jobs %+v, %v", jobs, err)
	}
	if got := logs.String(); strings.Count(got, "monitor_id=1") != 2 || strings.Contains(got, "secret") {
		t.Errorf("logged %s", got)
	}
}

// What superseded an attempt in progress is due when that attempt ends, not
// when its lease would have.
func TestLaneIsFreeOnceASupersededAttemptEnds(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(context.Context, *SQLStore, *OutboxDelivery) error
		want []string
	}{
		{"sent", func(ctx context.Context, s *SQLStore, d *OutboxDelivery) error {
			return s.FinishDelivery(ctx, d, DeliverySent, "")
		}, []string{EventIncidentReminder, EventIncidentCreated}},
		{"interrupted", func(ctx context.Context, s *SQLStore, d *OutboxDelivery) error {
			return s.ReleaseDelivery(ctx, d)
		}, []string{EventIncidentReminder, EventIncidentCreated}},
		{"backing off", func(ctx context.Context, s *SQLStore, d *OutboxDelivery) error {
			return s.RetryDelivery(ctx, d, time.Now().Add(30*time.Second), "down")
		}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			newTestChannel(t, s, "pager")
			inc := mustFail(t, s, newTestMonitor(t, s, "down"))
			finish(t, s, claim(t, s, 1)[0])
			remind := func(minute int) {
				t.Helper()
				event := ReminderEvent(inc, time.Minute, time.Now().Add(time.Duration(minute)*time.Minute))
				if err := s.EnqueueNotification(t.Context(), event); err != nil {
					t.Fatal(err)
				}
			}
			remind(0)
			sending := claim(t, s, 1)[0]
			remind(1)
			remind(2)
			mustFail(t, s, newTestMonitor(t, s, "new outage"))
			if got := claim(t, s, 1); len(got) != 0 {
				t.Fatalf("claimed %+v during an attempt", got)
			}
			if err := tc.end(t.Context(), s, sending); err != nil {
				t.Fatal(err)
			}
			var got []string
			for deliveries := claim(t, s, 1); len(deliveries) == 1; deliveries = claim(t, s, 1) {
				if deliveries[0].ID == sending.ID {
					t.Fatal("the superseded alert was sent again")
				}
				got = append(got, deliveries[0].EventType)
				finish(t, s, deliveries[0])
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("due after the attempt: %v, want %v", got, tc.want)
			}
			var due string
			if err := s.readDB.QueryRow("SELECT COALESCE(MAX(available_at), '') FROM notification_outbox WHERE status='pending'").Scan(&due); err != nil {
				t.Fatal(err)
			}
			if due >= formatTime(sending.LeasedUntil) {
				t.Fatalf("still blocked until %s by a lease that ended", due)
			}
		})
	}
}

func TestSubscribersDoNotHearOfHiddenIncidents(t *testing.T) {
	s := testStore(t)
	s.notifySubscribers = true
	mon := newTestMonitor(t, s, "hidden")
	page := &StatusPage{Slug: "hidden", Title: "hidden", Enabled: true}
	if err := s.CreateStatusPage(t.Context(), page); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStatusPageMonitors(t.Context(), page.ID, []StatusPageMonitor{{MonitorID: mon.ID}}); err != nil {
		t.Fatal(err)
	}
	newSubscribers(t, s, page)
	mustFail(t, s, mon)
	wantOutboxEvents(t, s)
}

func TestEscalationUsesCurrentIncidentSeverity(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	mon := newTestMonitor(t, s, "site")
	ch := newMinSeverityChannel(t, s, "critical")
	inc := degrade(t, s, mon)
	policy := saveEscalationPolicy(t, s, escalationCandidate(ch.ID))
	startEscalation(t, s, inc.ID, policy.ID, time.Now())
	state, err := escalationState(ctx, s, inc.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The runner saw a warning. A manual raise committed before it could advance.
	setSeverity(t, s, inc, "major")
	step := EscalationStepAlert{Number: 1, Total: 1, ChannelIDs: []int64{ch.ID}, MinSeverity: "major"}
	if sent, err := s.AdvanceEscalation(ctx, state, nil, step); err != nil || !sent {
		t.Fatalf("step did not fire at major: %v %v", sent, err)
	}
	wantLane(t, s, ch, EventIncidentEscalated)
	if got := claim(t, s, 1); len(got) != 1 || got[0].Payload.EscalationMinSeverity != "major" {
		t.Fatal("delivery did not retain the step threshold")
	}
}
