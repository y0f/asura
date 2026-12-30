package notifier

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/y0f/asura/v4/internal/storage"
)

type TeamsSettings struct {
	WebhookURL string `json:"webhook_url"`
}

type TeamsSender struct {
	AllowPrivate bool
}

func (s *TeamsSender) Type() string { return "teams" }

func (s *TeamsSender) Send(ctx context.Context, channel *storage.NotificationChannel, payload *Payload) error {
	var settings TeamsSettings
	if err := json.Unmarshal(channel.Settings, &settings); err != nil {
		return permanent(fmt.Errorf("invalid teams settings: %w", err))
	}
	if settings.WebhookURL == "" {
		return permanent(fmt.Errorf("teams webhook_url is required"))
	}

	message := FormatMessage(payload)
	color := "Good"
	switch payload.EventType {
	case "incident.created", "incident.reminder", "incident.escalated", "sla.breach":
		color = "Attention"
	case "incident.acknowledged":
		color = "Warning"
	}

	content := map[string]any{
		"$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
		"type":    "AdaptiveCard",
		"version": "1.4",
		"body": []map[string]any{
			{
				"type":   "TextBlock",
				"text":   message,
				"weight": "Bolder",
				"size":   "Medium",
				"color":  color,
			},
			{
				"type":      "TextBlock",
				"text":      fmt.Sprintf("Event: %s", payload.EventType),
				"isSubtle":  true,
				"spacing":   "Small",
				"separator": true,
			},
		},
	}
	if payload.URL != "" {
		content["actions"] = []map[string]any{{"type": "Action.OpenUrl", "title": openLabel, "url": payload.URL}}
	}
	card := map[string]any{
		"type": "message",
		"attachments": []map[string]any{
			{"contentType": "application/vnd.microsoft.card.adaptive", "content": content},
		},
	}

	return postJSON(ctx, "teams", settings.WebhookURL, s.AllowPrivate, card)
}
