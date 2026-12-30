package notifier

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestChannelsShowTheLink(t *testing.T) {
	const link = "https://example.com/asura/incidents/7"
	incident := &storage.Incident{ID: 7, MonitorID: 1, MonitorName: "api"}
	for _, tc := range []struct {
		sender            Sender
		settings          string
		linked, withoutIt string
	}{
		{&WebhookSender{AllowPrivate: true}, `{"url":%q}`, `"url":"` + link + `"`, `"url"`},
		{&SlackSender{AllowPrivate: true}, `{"webhook_url":%q}`, `\n` + link + `"`, `\n`},
		{&DiscordSender{AllowPrivate: true}, `{"webhook_url":%q}`, `\n` + link + `"`, `\n`},
		{&GoogleChatSender{AllowPrivate: true}, `{"webhook_url":%q}`, `\n` + link + `"`, `\n`},
		{&GotifySender{AllowPrivate: true}, `{"server_url":%q,"app_token":"t"}`, `\n` + link + `"`, `\n`},
		{&MatrixSender{AllowPrivate: true}, `{"homeserver":%q,"access_token":"t","room_id":"r"}`, `\n` + link + `"`, `\n`},
		{&TeamsSender{AllowPrivate: true}, `{"webhook_url":%q}`, `"url":"` + link + `"`, `"actions"`},
	} {
		receiver := newRecorder(t, http.StatusOK)
		channel := &storage.NotificationChannel{Settings: fmt.Appendf(nil, tc.settings, receiver.URL)}
		for _, url := range []string{link, ""} {
			if err := tc.sender.Send(t.Context(), channel, &Payload{EventType: storage.EventIncidentCreated, Incident: incident, URL: url}); err != nil {
				t.Fatal(err)
			}
		}
		_, bodies := receiver.requests()
		if !strings.Contains(bodies[0], tc.linked) {
			t.Errorf("%s has no link: %s", tc.sender.Type(), bodies[0])
		}
		if strings.Contains(bodies[1], tc.withoutIt) {
			t.Errorf("%s without a link: %s", tc.sender.Type(), bodies[1])
		}
	}

	p := &Payload{EventType: storage.EventIncidentCreated, Incident: incident, URL: link}
	telegram := sendAll(t, &TelegramSender{}, `{"bot_token":"t","chat_id":"1"}`, p)[0].body
	if text, _ := telegram["text"].(string); !strings.HasSuffix(text, "\n"+link) {
		t.Errorf("telegram: %v", telegram)
	}
	if pagerduty := sendAll(t, &PagerDutySender{}, `{"routing_key":"key"}`, p)[0].body; pagerduty["client_url"] != link {
		t.Errorf("pagerduty: %v", pagerduty)
	}
	opsgenie := sendAll(t, &OpsgenieSender{}, `{"api_key":"key"}`, p)[0].body
	if details, _ := opsgenie["details"].(map[string]any); details["url"] != link {
		t.Errorf("opsgenie: %v", opsgenie)
	}
	if form := pushoverForm(&PushoverSettings{}, p); form.Get("url") != link {
		t.Errorf("pushover: %v", form)
	}
	assertEmailAction(t, buildHTMLBody(FormatMessage(p), p), link)
}

func TestNtfyOpensTheLinkUnlessTheChannelHasItsOwn(t *testing.T) {
	const link, own = "https://example.com/incidents/7", "https://status.example.com"
	var click string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { click = r.Header.Get("Click") }))
	defer srv.Close()
	for clickURL, want := range map[string]string{"": link, own: own} {
		settings, _ := json.Marshal(NtfySettings{ServerURL: srv.URL, Topic: "alerts", ClickURL: clickURL})
		if err := (&NtfySender{AllowPrivate: true}).Send(t.Context(), &storage.NotificationChannel{Settings: settings}, &Payload{EventType: "test", URL: link}); err != nil {
			t.Fatal(err)
		}
		if click != want {
			t.Errorf("click_url %q: opens %q, want %q", clickURL, click, want)
		}
	}
}

func TestResolutionSaysHowLongTheIncidentLasted(t *testing.T) {
	started := time.Date(2026, 1, 15, 14, 0, 0, 0, time.UTC)
	resolved := started.Add(4*time.Minute + 23*time.Second)
	p := &Payload{EventType: storage.EventIncidentResolved, Incident: &storage.Incident{ID: 7, MonitorName: "api",
		StartedAt: started, ResolvedAt: &resolved, ResolvedBy: "system"}}
	text := FormatMessage(p)
	if want := "[RESOLVED] Incident #7 for api resolved by system after 4m 23s"; text != want {
		t.Errorf("text %q, want %q", text, want)
	}
	if _, got, _ := formatDiscordEmbed(p); got != "**api** is back up after 4m 23s" {
		t.Errorf("Discord says %q", got)
	}
	if body := buildHTMLBody(text, p); !strings.Contains(body, "after 4m 23s") {
		t.Errorf("email: %s", body)
	}
}
