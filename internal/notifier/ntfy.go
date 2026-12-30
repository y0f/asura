package notifier

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/y0f/asura/v4/internal/storage"
)

type NtfySettings struct {
	ServerURL string `json:"server_url"`
	Topic     string `json:"topic"`
	Priority  int    `json:"priority,omitempty"`
	Tags      string `json:"tags,omitempty"`
	ClickURL  string `json:"click_url,omitempty"`
}

type NtfySender struct {
	AllowPrivate bool
}

func (s *NtfySender) Type() string { return "ntfy" }

func (s *NtfySender) Send(ctx context.Context, channel *storage.NotificationChannel, payload *Payload) error {
	var settings NtfySettings
	if err := json.Unmarshal(channel.Settings, &settings); err != nil {
		return permanent(fmt.Errorf("invalid ntfy settings: %w", err))
	}

	if settings.Topic == "" {
		return permanent(fmt.Errorf("ntfy topic is required"))
	}

	serverURL := settings.ServerURL
	if serverURL == "" {
		serverURL = "https://ntfy.sh"
	}
	serverURL = strings.TrimRight(serverURL, "/")

	message := FormatMessage(payload)
	url := fmt.Sprintf("%s/%s", serverURL, settings.Topic)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(message))
	if err != nil {
		return permanent(err)
	}

	req.Header.Set("Title", fmt.Sprintf("Asura — %s", payload.EventType))
	if settings.Priority > 0 && settings.Priority <= 5 {
		req.Header.Set("Priority", fmt.Sprintf("%d", settings.Priority))
	}
	if settings.Tags != "" {
		req.Header.Set("Tags", settings.Tags)
	}
	if click := cmp.Or(settings.ClickURL, payload.URL); click != "" {
		req.Header.Set("Click", click)
	}

	return post(newHTTPClient(s.AllowPrivate), req, "ntfy")
}
