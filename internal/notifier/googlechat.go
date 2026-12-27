package notifier

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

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

	// Google Chat documents no escape for <users/all> and <url|text>, so an
	// invisible space keeps text from being read as either.
	text := strings.ReplaceAll(FormatMessage(payload), "<", "<\u200b")
	msg := map[string]any{
		"text": text,
	}

	return postJSON(ctx, "googlechat", settings.WebhookURL, s.AllowPrivate, msg)
}
