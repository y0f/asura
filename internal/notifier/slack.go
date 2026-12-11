package notifier

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/y0f/asura/v4/internal/storage"
)

type SlackSettings struct {
	WebhookURL string `json:"webhook_url"`
	Channel    string `json:"channel,omitempty"`
}

type SlackSender struct {
	AllowPrivate bool
}

func (s *SlackSender) Type() string { return "slack" }

func (s *SlackSender) Send(ctx context.Context, channel *storage.NotificationChannel, payload *Payload) error {
	var settings SlackSettings
	if err := json.Unmarshal(channel.Settings, &settings); err != nil {
		return permanent(fmt.Errorf("invalid slack settings: %w", err))
	}

	if settings.WebhookURL == "" {
		return permanent(fmt.Errorf("slack webhook_url is required"))
	}

	text := escapeSlackMrkdwn(FormatMessage(payload))

	msg := map[string]any{
		"text": text,
		"blocks": []map[string]any{
			{
				"type": "section",
				"text": map[string]string{
					"type": "mrkdwn",
					"text": text,
				},
			},
		},
	}
	if settings.Channel != "" {
		msg["channel"] = settings.Channel
	}

	return postJSON(ctx, "slack", settings.WebhookURL, s.AllowPrivate, msg)
}

// escapeSlackMrkdwn escapes Slack mrkdwn special characters and link patterns
// to prevent @everyone/@channel pings and formatting exploits.
func escapeSlackMrkdwn(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}
