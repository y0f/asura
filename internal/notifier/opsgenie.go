package notifier

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/y0f/asura/v4/internal/storage"
)

type OpsgenieSettings struct {
	APIKey string `json:"api_key"`
	Region string `json:"region,omitempty"`
}

type OpsgenieSender struct{}

func (s *OpsgenieSender) Type() string { return "opsgenie" }

func (s *OpsgenieSender) Send(ctx context.Context, channel *storage.NotificationChannel, payload *Payload) error {
	var settings OpsgenieSettings
	if err := json.Unmarshal(channel.Settings, &settings); err != nil {
		return permanent(fmt.Errorf("invalid opsgenie settings: %w", err))
	}
	if settings.APIKey == "" {
		return permanent(fmt.Errorf("opsgenie api_key is required"))
	}

	baseURL := "https://api.opsgenie.com"
	if settings.Region == "eu" {
		baseURL = "https://api.eu.opsgenie.com"
	}

	alias := payload.dedupKey()

	switch payload.EventType {
	case "incident.resolved":
		return opsgenieClose(ctx, baseURL, settings.APIKey, alias)
	case "incident.acknowledged":
		return opsgenieAck(ctx, baseURL, settings.APIKey, alias)
	default:
		return opsgenieCreate(ctx, baseURL, settings.APIKey, alias, payload)
	}
}

func opsgenieCreate(ctx context.Context, baseURL, apiKey, alias string, payload *Payload) error {
	priority := "P1"
	if payload.EventType == "incident.reminder" || payload.EventType == "content.changed" {
		priority = "P3"
	}

	alert := map[string]any{
		"message":     FormatMessage(payload),
		"alias":       alias,
		"description": FormatMessage(payload),
		"priority":    priority,
		"source":      "asura",
	}

	return opsgeniePost(ctx, baseURL+"/v2/alerts", apiKey, alert)
}

func opsgenieAck(ctx context.Context, baseURL, apiKey, alias string) error {
	url := fmt.Sprintf("%s/v2/alerts/%s/acknowledge?identifierType=alias", baseURL, alias)
	return opsgeniePost(ctx, url, apiKey, map[string]any{"source": "asura"})
}

func opsgenieClose(ctx context.Context, baseURL, apiKey, alias string) error {
	url := fmt.Sprintf("%s/v2/alerts/%s/close?identifierType=alias", baseURL, alias)
	return opsgeniePost(ctx, url, apiKey, map[string]any{"source": "asura"})
}

func opsgeniePost(ctx context.Context, url, apiKey string, data map[string]any) error {
	return postJSON(ctx, "opsgenie", url, false, data, "Authorization", "GenieKey "+apiKey)
}
