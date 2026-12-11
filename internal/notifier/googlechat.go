package notifier

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/y0f/asura/v4/internal/storage"
)

type GoogleChatSettings struct {
	WebhookURL string `json:"webhook_url"`
}

type GoogleChatSender struct {
	AllowPrivate bool
}

func (s *GoogleChatSender) Type() string { return "googlechat" }

func (s *GoogleChatSender) Send(ctx context.Context, channel *storage.NotificationChannel, payload *Payload) error {
	var settings GoogleChatSettings
	if err := json.Unmarshal(channel.Settings, &settings); err != nil {
		return permanent(fmt.Errorf("invalid googlechat settings: %w", err))
	}
	if settings.WebhookURL == "" {
		return permanent(fmt.Errorf("googlechat webhook_url is required"))
	}

	text := FormatMessage(payload)
	msg := map[string]any{
		"text": text,
	}

	return postJSON(ctx, "googlechat", settings.WebhookURL, s.AllowPrivate, msg)
}
