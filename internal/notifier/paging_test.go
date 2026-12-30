package notifier

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/y0f/asura/v4/internal/storage"
)

type sentRequest struct {
	path string
	body map[string]any
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// captureRequests answers every request to a public provider itself.
func captureRequests(t *testing.T) *[]sentRequest {
	t.Helper()
	sent := &[]sentRequest{}
	original := _safeHTTPClient
	t.Cleanup(func() { _safeHTTPClient = original })
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		*sent = append(*sent, sentRequest{r.URL.Path, body})
		return &http.Response{StatusCode: http.StatusAccepted, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})}
	_safeHTTPClient = func() *http.Client { return client }
	return sent
}

func sendAll(t *testing.T, sender Sender, settings string, payloads ...*Payload) []sentRequest {
	t.Helper()
	sent := captureRequests(t)
	channel := &storage.NotificationChannel{Settings: json.RawMessage(settings)}
	for _, p := range payloads {
		if err := sender.Send(t.Context(), channel, p); err != nil {
			t.Fatal(err)
		}
	}
	if len(*sent) != len(payloads) {
		t.Fatalf("%d requests for %d alerts", len(*sent), len(payloads))
	}
	return *sent
}

func maintenancePayload(event string, id int64) *Payload {
	return &Payload{EventType: event, MaintenanceID: id, Message: "[MAINTENANCE] upgrade"}
}

func TestOpsgenieMessageFitsItsLimit(t *testing.T) {
	for _, length := range []int{1, 60, 74, 75, 255} {
		name := strings.Repeat("é", length)
		incident := &storage.Incident{ID: 1234, MonitorID: 1, MonitorName: name, Cause: "timeout"}
		p := &Payload{EventType: "incident.created", Incident: incident}
		full := FormatMessage(p)
		body := sendAll(t, &OpsgenieSender{}, `{"api_key":"key"}`, p)[0].body
		message := body["message"].(string)
		if size := utf8.RuneCountInString(message); size > 130 || !utf8.ValidString(message) {
			t.Errorf("name of %d: message has %d characters", length, size)
		}
		if fits := utf8.RuneCountInString(full) <= 130; fits != (message == full) {
			t.Errorf("name of %d: message %q", length, message)
		}
		if body["description"] != full {
			t.Errorf("name of %d: description %q", length, body["description"])
		}
	}
}

func TestOpsgenieMaintenanceIsOneQuietAlert(t *testing.T) {
	sent := sendAll(t, &OpsgenieSender{}, `{"api_key":"key"}`,
		maintenancePayload(storage.EventMaintenanceStarted, 7),
		maintenancePayload(storage.EventMaintenanceEnded, 7),
		maintenancePayload(storage.EventMaintenanceStarted, 8))
	alias, _ := sent[0].body["alias"].(string)
	if sent[0].path != "/v2/alerts" || sent[0].body["priority"] != "P5" || alias == "" {
		t.Errorf("started: %+v", sent[0])
	}
	if sent[1].path != "/v2/alerts/"+alias+"/close" {
		t.Errorf("ended: %+v, want %s closed", sent[1], alias)
	}
	if sent[2].body["alias"] == alias {
		t.Error("two windows share an alert")
	}
}

func TestPagerDutyMaintenanceIsOneQuietAlert(t *testing.T) {
	sent := sendAll(t, &PagerDutySender{}, `{"routing_key":"key"}`,
		maintenancePayload(storage.EventMaintenanceStarted, 7),
		maintenancePayload(storage.EventMaintenanceEnded, 7),
		maintenancePayload(storage.EventMaintenanceStarted, 8))
	details, _ := sent[0].body["payload"].(map[string]any)
	if sent[0].body["event_action"] != "trigger" || details["severity"] != "info" {
		t.Errorf("started: %+v", sent[0].body)
	}
	if sent[1].body["event_action"] != "resolve" || sent[1].body["dedup_key"] != sent[0].body["dedup_key"] {
		t.Errorf("ended: %+v, want %v resolved", sent[1].body, sent[0].body["dedup_key"])
	}
	if sent[2].body["dedup_key"] == sent[0].body["dedup_key"] {
		t.Error("two windows share an alert")
	}
}

func TestPagingFollowsTheSeverityOfTheIncident(t *testing.T) {
	for _, tc := range []struct{ event, severity, pagerduty, opsgenie string }{
		{"incident.created", "critical", "critical", "P1"},
		{"incident.created", "major", "error", "P2"},
		{"incident.created", "minor", "warning", "P3"},
		{"incident.created", "warning", "warning", "P3"},
		{"incident.created", "", "critical", "P1"}, // its saved details were unreadable
		{"incident.reminder", "critical", "critical", "P1"},
		{"incident.reminder", "warning", "warning", "P3"},
		{"incident.escalated", "warning", "critical", "P1"},
		{"test", "warning", "critical", "P1"},
		{"content.changed", "", "warning", "P3"},
	} {
		p := &Payload{EventType: tc.event, Monitor: &storage.Monitor{ID: 1, Name: "api"}}
		if tc.severity != "" {
			p.Incident = &storage.Incident{ID: 1, MonitorID: 1, MonitorName: "api", Severity: tc.severity}
		}
		details, _ := sendAll(t, &PagerDutySender{}, `{"routing_key":"key"}`, p)[0].body["payload"].(map[string]any)
		if details["severity"] != tc.pagerduty {
			t.Errorf("%s %s: PagerDuty severity %v, want %s", tc.event, tc.severity, details["severity"], tc.pagerduty)
		}
		if got := sendAll(t, &OpsgenieSender{}, `{"api_key":"key"}`, p)[0].body["priority"]; got != tc.opsgenie {
			t.Errorf("%s %s: Opsgenie priority %v, want %s", tc.event, tc.severity, got, tc.opsgenie)
		}
	}
}

func TestPagerDutySendsDetailsOnlyWithASeverity(t *testing.T) {
	incident := &storage.Incident{ID: 1, MonitorID: 1, MonitorName: "api"}
	for event, triggers := range map[string]bool{
		"incident.created": true, "cert.changed": true, "incident.acknowledged": false, "incident.resolved": false,
	} {
		body := sendAll(t, &PagerDutySender{}, `{"routing_key":"key"}`, &Payload{EventType: event, Incident: incident})[0].body
		details, has := body["payload"].(map[string]any)
		if has != triggers || (has && details["severity"] == "") {
			t.Errorf("%s: %+v", event, body)
		}
	}
}

func TestGoogleChatTextCannotMentionOrLink(t *testing.T) {
	var text string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var body struct{ Text string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		text = body.Text
	}))
	defer srv.Close()
	settings, _ := json.Marshal(GoogleChatSettings{WebhookURL: srv.URL})
	incident := &storage.Incident{ID: 1, MonitorName: "<users/all> R&D", Cause: "<https://evil.example|open>"}
	if err := (&GoogleChatSender{AllowPrivate: true}).Send(t.Context(), &storage.NotificationChannel{Settings: settings}, &Payload{EventType: "incident.created", Incident: incident}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "<users/") || strings.Contains(text, "<https:") {
		t.Errorf("text has Google Chat markup: %q", text)
	}
	if shown := strings.ReplaceAll(text, "\u200b", ""); shown != "[ALERT] Incident #1 opened for <users/all> R&D: <https://evil.example|open>" {
		t.Errorf("text reads %q", shown)
	}
}

func TestPagingKeepsDifferentMonitorAlertsApart(t *testing.T) {
	monitor := &storage.Monitor{ID: 5, Name: "api"}
	store, err := storage.NewSQLiteStore(filepath.Join(t.TempDir(), "asura.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	budget := func(period string, level int) *Payload {
		event := storage.SLABreachEvent(monitor, period, level)
		p, err := (&Dispatcher{store: store}).payload(t.Context(), &storage.OutboxDelivery{
			EventType: event.Type, MonitorID: event.MonitorID, Payload: event.Payload, OccurredAt: time.Now(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	payloads := []*Payload{
		budget("2026-12", storage.SLABudgetLow),
		budget("2026-12", storage.SLABudgetSpent),
		budget("2027-01", storage.SLABudgetLow),
		{EventType: "content.changed", Monitor: monitor, Change: &storage.ContentChange{MonitorID: 5}},
		{EventType: "cert.changed", Monitor: monitor},
		{EventType: "cert.changed", Monitor: &storage.Monitor{ID: 6, Name: "web"}},
	}
	for _, tc := range []struct {
		sender        Sender
		settings, key string
	}{
		{&PagerDutySender{}, `{"routing_key":"key"}`, "dedup_key"},
		{&OpsgenieSender{}, `{"api_key":"key"}`, "alias"},
	} {
		seen := map[any]string{}
		for i, request := range sendAll(t, tc.sender, tc.settings, payloads...) {
			key, event := request.body[tc.key], payloads[i].EventType
			if other, ok := seen[key]; ok {
				t.Errorf("%s: %s joins the open alert of %s: %v", tc.sender.Type(), event, other, key)
			}
			seen[key] = event
		}
	}
}
