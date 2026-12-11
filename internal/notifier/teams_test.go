package notifier

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestTeamsColors(t *testing.T) {
	for event, want := range map[string]string{
		storage.EventIncidentCreated:      "Attention",
		storage.EventIncidentReminder:     "Attention",
		storage.EventIncidentEscalated:    "Attention",
		storage.EventSLABreach:            "Attention",
		storage.EventIncidentAcknowledged: "Warning",
		storage.EventIncidentResolved:     "Good",
	} {
		var card struct {
			Attachments []struct {
				Content struct {
					Body []struct {
						Color string `json:"color"`
					} `json:"body"`
				} `json:"content"`
			} `json:"attachments"`
		}
		server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			if err := json.NewDecoder(r.Body).Decode(&card); err != nil {
				t.Error(err)
			}
		}))
		settings, err := json.Marshal(TeamsSettings{WebhookURL: server.URL})
		if err != nil {
			t.Fatal(err)
		}
		err = (&TeamsSender{AllowPrivate: true}).Send(t.Context(), &storage.NotificationChannel{Settings: settings}, &Payload{EventType: event})
		server.Close()
		if err != nil {
			t.Fatal(err)
		}
		if got := card.Attachments[0].Content.Body[0].Color; got != want {
			t.Errorf("%s: color %s, want %s", event, got, want)
		}
	}
}
