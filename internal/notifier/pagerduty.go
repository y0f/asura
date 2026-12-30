package notifier

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

type PagerDutySettings struct {
	RoutingKey string `json:"routing_key"`
}

type PagerDutySender struct{}

func (s *PagerDutySender) Type() string { return "pagerduty" }

func (s *PagerDutySender) Send(ctx context.Context, channel *storage.NotificationChannel, payload *Payload) error {
	var settings PagerDutySettings
	if err := json.Unmarshal(channel.Settings, &settings); err != nil {
		return permanent(fmt.Errorf("invalid pagerduty settings: %w", err))
	}
	if settings.RoutingKey == "" {
		return permanent(fmt.Errorf("pagerduty routing_key is required"))
	}

	action, severity := pagerdutyAction(payload)
	dedupKey := payload.dedupKey()

	event := map[string]any{
		"routing_key":  settings.RoutingKey,
		"event_action": action,
		"dedup_key":    dedupKey,
	}

	if action == "trigger" {
		event["payload"] = map[string]any{
			"summary":   FormatMessage(payload),
			"source":    "asura",
			"severity":  severity,
			"timestamp": payload.occurredAt().Format(time.RFC3339),
		}
		if payload.URL != "" {
			event["client"], event["client_url"] = "Asura", payload.URL
		}
	}

	return postJSON(ctx, "pagerduty", "https://events.pagerduty.com/v2/enqueue", false, event)
}

func pagerdutyAction(payload *Payload) (string, string) {
	switch payload.EventType {
	case "incident.created", "incident.reminder":
		return "trigger", pagerdutySeverity(payload.severity())
	case "incident.escalated", "test":
		return "trigger", "critical"
	case "incident.acknowledged":
		return "acknowledge", ""
	case "incident.resolved", storage.EventMaintenanceEnded:
		return "resolve", ""
	case storage.EventMaintenanceStarted:
		return "trigger", "info"
	default:
		return "trigger", "warning"
	}
}

func pagerdutySeverity(severity string) string {
	switch severity {
	case "major":
		return "error"
	case "minor", "warning":
		return "warning"
	default:
		return "critical"
	}
}
