package monitor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/y0f/asura/v4/internal/checker"
	"github.com/y0f/asura/v4/internal/incident"
	"github.com/y0f/asura/v4/internal/storage"
)

func monitorStatus(t *testing.T, s storage.Store, mon *storage.Monitor) string {
	t.Helper()
	status, err := s.GetMonitorStatus(t.Context(), mon.ID)
	if err != nil {
		t.Fatal(err)
	}
	return status.Status
}

// A restart or an edit forgets which location saw an outage.
func TestRecoveryWaitsForEveryLocationAfterARestart(t *testing.T) {
	for _, edited := range []bool{false, true} {
		s, p := newCountingPipeline(t)
		mon := createTestMonitor(t, s, &storage.Monitor{AgentEnabled: true})
		agents := assignTestAgents(t, s, mon, 2)
		local := func(status string) {
			p.handleResult(t.Context(), WorkerResult{Monitor: mon, Result: &checker.Result{Status: status}})
		}
		remote := func(agent int, status string) {
			processTestAgentResult(t, p, t.Context(), mon, &storage.CheckResult{MonitorID: mon.ID, Status: status, AgentID: &agents[agent]})
		}
		expect := func(want string) {
			t.Helper()
			if got := monitorStatus(t, s, mon); got != want {
				t.Fatalf("edited=%v: status %q, want %q", edited, got, want)
			}
			_, err := s.GetOpenIncident(t.Context(), mon.ID)
			if open := err == nil; open != (want == "down") {
				t.Fatalf("edited=%v: status %q, incident open: %v", edited, want, open)
			}
		}
		restart := func() {
			t.Helper()
			if !edited {
				p = NewPipeline(s, checker.NewRegistry(), incident.NewManager(s, discardLogger()), 1, false, discardLogger())
				return
			}
			if err := s.UpdateMonitor(t.Context(), mon); err != nil {
				t.Fatal(err)
			}
		}
		remote(0, "down")
		expect("down")

		restart()
		local("up")
		expect("down")
		remote(0, "down")
		remote(1, "up")
		expect("down")
		remote(0, "up")
		local("up")
		expect("up")

		// A location that does not report again cannot hold the recovery forever.
		remote(0, "down")
		restart()
		local("up")
		expect("down")
		p.sourceInherited.Store(mon.ID, time.Now().Add(-sourceStaleAfter(mon)-time.Second))
		local("up")
		expect("up")
	}
}

func TestUpsideDownMonitorReportsAsuraErrors(t *testing.T) {
	s, p := newCountingPipeline(t)
	mon := createTestMonitor(t, s, &storage.Monitor{UpsideDown: true})
	p.handleResult(t.Context(), WorkerResult{Monitor: mon, Err: errors.New("proxy unavailable")})
	if got := monitorStatus(t, s, mon); got != "down" {
		t.Errorf("a check that never ran reported %q", got)
	}
	handleChecked(p, mon, &checker.Result{Status: "down", Message: "connection refused"})
	if got := monitorStatus(t, s, mon); got != "up" {
		t.Errorf("failed check of an upside-down monitor reported %q", got)
	}
}

func TestContentChangeSkipsFailedChecks(t *testing.T) {
	s, p := newCountingPipeline(t)
	mon := createTestMonitor(t, s, &storage.Monitor{TrackChanges: true})
	for _, result := range []checker.Result{
		{Status: "up", Body: "version one", BodyHash: "1"},
		{Status: "down", Message: "timeout"},
		{Status: "up", Body: "version two", BodyHash: "2"},
	} {
		p.handleResult(t.Context(), WorkerResult{Monitor: mon, Result: &result})
	}
	changes, err := s.ListContentChanges(t.Context(), mon.ID, storage.Pagination{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	list := changes.Data.([]*storage.ContentChange)
	if len(list) != 1 || !strings.HasPrefix(list[0].Diff, "-version one") {
		t.Fatalf("changes: %+v", *list[0])
	}
}

func TestUnchangedBodyIsStoredOnce(t *testing.T) {
	s, p := newCountingPipeline(t)
	mon := createTestMonitor(t, s, &storage.Monitor{TrackChanges: true, AgentEnabled: true})
	agent := assignTestAgents(t, s, mon, 1)[0]
	check := func(body, hash string) {
		p.handleResult(t.Context(), WorkerResult{Monitor: mon, Result: &checker.Result{Status: "up", Body: body, BodyHash: hash}})
	}
	check("version one", "1")
	check("version one", "1")
	check("", "") // Failed before a response.
	if err := p.ProcessAgentResult(t.Context(), mon, &storage.CheckResult{MonitorID: mon.ID, Status: "up", BodyHash: "agent", AgentID: &agent}); err != nil {
		t.Fatal(err)
	}
	check("version one", "1")
	check("version two", "2")
	check("version one", "1")

	var bodies []string
	for _, result := range s.inserted {
		bodies = append(bodies, result.Body)
	}
	if want := []string{"version one", "", "", "", "", "version two", "version one"}; !slices.Equal(bodies, want) {
		t.Errorf("stored bodies %q, want %q", bodies, want)
	}
	changes, err := s.ListContentChanges(t.Context(), mon.ID, storage.Pagination{Page: 1, PerPage: 10})
	if err != nil {
		t.Fatal(err)
	}
	list := changes.Data.([]*storage.ContentChange)
	if len(list) != 2 || !strings.HasPrefix(list[1].Diff, "-version one") || !strings.HasPrefix(list[0].Diff, "-version two") {
		t.Errorf("changes: %+v", list)
	}
}

// Commands and domain lookups return a body without a hash.
func TestBodyWithoutHashIsAlwaysStored(t *testing.T) {
	s, p := newCountingPipeline(t)
	mon := createTestMonitor(t, s, &storage.Monitor{TrackChanges: true})
	for _, body := range []string{"output one", "output two"} {
		p.handleResult(t.Context(), WorkerResult{Monitor: mon, Result: &checker.Result{Status: "up", Body: body}})
		if got := s.inserted[len(s.inserted)-1].Body; got != body {
			t.Errorf("stored body %q, want %q", got, body)
		}
	}
}

func TestBodyIsStoredAgainAfterAFailedDeletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := newCountingPipeline(t)
		mon := createTestMonitor(t, s, &storage.Monitor{TrackChanges: true})
		check := func() {
			p.handleResult(t.Context(), WorkerResult{Monitor: mon, Result: &checker.Result{Status: "up", Body: "version one", BodyHash: "1"}})
		}
		check()
		// What a deletion leaves when it fails after the history.
		time.Sleep(2 * time.Hour)
		if _, err := s.PurgeOldData(t.Context(), time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GetCheckBody(t.Context(), mon.ID, "1"); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("the history is still there: %v", err)
		}
		p.ReloadMonitors()
		check()
		if body, err := s.GetCheckBody(t.Context(), mon.ID, "1"); err != nil || body != "version one" {
			t.Fatalf("stored body %q, %v", body, err)
		}
	})
}

func TestUnchangedBodyOutlivesRetention(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := newCountingPipeline(t)
		mon := createTestMonitor(t, s, &storage.Monitor{TrackChanges: true})
		for range 72 {
			p.handleResult(t.Context(), WorkerResult{Monitor: mon, Result: &checker.Result{Status: "up", Body: "version one", BodyHash: "1"}})
			time.Sleep(time.Hour)
			if _, err := s.PurgeOldData(t.Context(), time.Now().Add(-24*time.Hour)); err != nil {
				t.Fatal(err)
			}
		}
		p.handleResult(t.Context(), WorkerResult{Monitor: mon, Result: &checker.Result{Status: "up", Body: "version two", BodyHash: "2"}})
		changes, err := s.ListContentChanges(t.Context(), mon.ID, storage.Pagination{Page: 1, PerPage: 10})
		if err != nil {
			t.Fatal(err)
		}
		if list := changes.Data.([]*storage.ContentChange); len(list) != 1 || !strings.HasPrefix(list[0].Diff, "-version one") {
			t.Errorf("changes: %+v", list)
		}
		checks, err := s.ListCheckResults(t.Context(), mon.ID, storage.Pagination{Page: 1, PerPage: 100})
		if err != nil {
			t.Fatal(err)
		}
		if checks.Total > 25 {
			t.Errorf("%d checks survived the retention", checks.Total)
		}
	})
}

func TestRepeatedAgentResultCountsOnce(t *testing.T) {
	s, p := newCountingPipeline(t)
	mon := createTestMonitor(t, s, &storage.Monitor{AgentEnabled: true, FailureThreshold: 2})
	agent := assignTestAgents(t, s, mon, 1)[0]
	checkedAt := time.Now().Add(-time.Minute)
	send := func() error {
		return p.ProcessAgentResult(t.Context(), mon, &storage.CheckResult{MonitorID: mon.ID, Status: "down", AgentID: &agent, CreatedAt: checkedAt})
	}
	if err := send(); err != nil {
		t.Fatal(err)
	}
	if err := send(); !errors.Is(err, storage.ErrStaleMonitorCheck) {
		t.Errorf("repeated result: %v", err)
	}
	if status, err := s.GetMonitorStatus(t.Context(), mon.ID); err != nil || status.ConsecFails != 1 {
		t.Errorf("status: %+v %v", status, err)
	}
}

func TestStoredCheckDataIsBounded(t *testing.T) {
	headers := map[string][]string{"Content-Type": {"text/html"}, "X-Evil": {strings.Repeat("\x01", 1<<20)}}
	for i := range 2000 {
		headers[strings.Repeat("H", i+1)] = []string{"v"}
	}
	message := strings.Repeat("é", 1<<20)
	result := buildCheckResult(&storage.Monitor{}, &checker.Result{Headers: headers, Message: message}, "up")
	var stored map[string]string
	if err := json.Unmarshal([]byte(result.Headers), &stored); err != nil {
		t.Fatal(err)
	}
	if len(result.Headers) > 20<<10 || stored["Content-Type"] != "text/html" || stored["X-Evil"] != "" {
		t.Errorf("stored %d bytes of headers", len(result.Headers))
	}
	agent := &storage.CheckResult{Status: "down", Message: message}
	evaluateAgentResult(&storage.Monitor{}, agent, &storage.MonitorStatus{})
	for _, got := range []string{result.Message, agent.Message} {
		if len(got) > maxMessageBytes || len(got) < maxMessageBytes-4 || !strings.HasPrefix(message, got) {
			t.Errorf("message of %d bytes", len(got))
		}
	}
}

func TestHeartbeatGetsItsGraceAfterStartup(t *testing.T) {
	for grace, want := range map[int]time.Duration{0: time.Minute, 300: 5 * time.Minute} {
		s, p := newCountingPipeline(t)
		mon := createTestHeartbeat(t, s, &storage.Monitor{}, &storage.Heartbeat{Token: "grace", Status: "up", Grace: grace})
		last := time.Now().Add(-time.Hour)
		s.expired = []*storage.Heartbeat{{MonitorID: mon.ID, Status: "up", Grace: grace, LastPingAt: &last}}
		w := NewHeartbeatWatcher(s, p, time.Second, discardLogger())
		w.started = time.Now().Add(5*time.Second - want)
		w.check(t.Context())
		if events := drainEvents(p); len(events) != 0 {
			t.Fatalf("grace %d: alarmed soon after startup: %v", grace, events)
		}
		w.started = time.Now().Add(-want - time.Second)
		w.check(t.Context())
		if events := drainEvents(p); countEvents(events, storage.EventIncidentCreated) != 1 {
			t.Fatalf("grace %d: missed the expired heartbeat: %v", grace, events)
		}
	}
}

type maintenanceErrorStore struct {
	*countingStore
	err error
}

func (s *maintenanceErrorStore) IsMonitorInMaintenance(ctx context.Context, id int64, at time.Time) (bool, error) {
	if s.err != nil {
		return false, s.err
	}
	return s.countingStore.IsMonitorInMaintenance(ctx, id, at)
}

func TestNoReminderWhileMaintenanceIsUnknown(t *testing.T) {
	base, _ := newCountingPipeline(t)
	s := &maintenanceErrorStore{countingStore: base}
	p := NewPipeline(s, checker.NewRegistry(), incident.NewManager(s, discardLogger()), 1, false, discardLogger())
	mon := createTestMonitor(t, s, &storage.Monitor{ResendInterval: 1})
	p.processFailure(t.Context(), mon, "down", "failure")
	drainEvents(p)
	for _, tc := range []struct {
		err  error
		want int
	}{{errors.New("injected"), 0}, {nil, 1}} {
		s.err = tc.err
		p.lastNotified.Store(mon.ID, time.Now().Add(-time.Hour))
		p.processFailure(t.Context(), mon, "down", "failure")
		if events := drainEvents(p); countEvents(events, storage.EventIncidentReminder) != tc.want {
			t.Fatalf("error %v: %v", tc.err, events)
		}
	}
}

type unreadableProxyStore struct{ *countingStore }

func (unreadableProxyStore) GetProxy(context.Context, int64) (*storage.Proxy, error) {
	return nil, fmt.Errorf("decrypt proxy password: %w", storage.ErrUnreadableSecret)
}

func TestUnreadableProxyDoesNotStopOtherMonitors(t *testing.T) {
	base, _ := newCountingPipeline(t)
	s := NewScheduler(unreadableProxyStore{base}, make(chan Job, 1), discardLogger())
	id := int64(1)
	monitors := []*storage.Monitor{{ID: 1, ProxyID: &id}, {ID: 2}}
	if err := s.resolveProxyURLs(t.Context(), monitors); err != nil {
		t.Fatal(err)
	}
	if monitors[0].ProxyURL != "" {
		t.Fatalf("proxy URL %q", monitors[0].ProxyURL)
	}
}
