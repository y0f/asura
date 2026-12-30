package notifier

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

type DiscordSettings struct {
	WebhookURL string `json:"webhook_url"`
}

type DiscordSender struct {
	AllowPrivate bool
}

func (s *DiscordSender) Type() string { return "discord" }

func (s *DiscordSender) Send(ctx context.Context, channel *storage.NotificationChannel, payload *Payload) error {
	var settings DiscordSettings
	if err := json.Unmarshal(channel.Settings, &settings); err != nil {
		return permanent(fmt.Errorf("invalid discord settings: %w", err))
	}

	if settings.WebhookURL == "" {
		return permanent(fmt.Errorf("discord webhook_url is required"))
	}

	title, description, color := formatDiscordEmbed(payload)
	description += payload.noteSuffix() + payload.linkSuffix()

	var fields []map[string]any
	if payload.Incident != nil {
		fields = append(fields, map[string]any{"name": "Monitor", "value": payload.Incident.MonitorName, "inline": true})
		fields = append(fields, map[string]any{"name": "Severity", "value": payload.Incident.Severity, "inline": true})
		if payload.Incident.Cause != "" {
			fields = append(fields, map[string]any{"name": "Cause", "value": payload.Incident.Cause, "inline": false})
		}
	} else if payload.Monitor != nil {
		fields = append(fields, map[string]any{"name": "Monitor", "value": payload.Monitor.Name, "inline": true})
	}

	embed := map[string]any{
		"title":       title,
		"description": description,
		"color":       color,
		"timestamp":   payload.occurredAt().Format(time.RFC3339),
	}
	if len(fields) > 0 {
		embed["fields"] = fields
	}

	return postJSON(ctx, "discord", settings.WebhookURL, s.AllowPrivate, map[string]any{
		"username": "Asura",
		"embeds":   []map[string]any{embed},
	})
}

// incidentState reverses storage.SeverityForStatus.
func incidentState(inc *storage.Incident) string {
	if inc.Severity == storage.SeverityForStatus("degraded") {
		return "degraded"
	}
	return "down"
}

func formatDiscordEmbed(p *Payload) (title, description string, color int) {
	switch p.EventType {
	case "incident.created":
		color = 0xE74C3C
		if p.Message != "" {
			return "Severity Increased", p.Message, color
		}
		title = "Incident Opened"
		if p.Incident != nil {
			description = fmt.Sprintf("**%s** is %s", p.Incident.MonitorName, incidentState(p.Incident))
		}
	case "incident.resolved":
		color = 0x2ECC71
		title = "Incident Resolved"
		if p.Incident != nil {
			description = fmt.Sprintf("**%s** is back up%s", p.Incident.MonitorName, p.lasted())
		}
	case "incident.acknowledged":
		color = 0xF39C12
		title = "Incident Acknowledged"
		if p.Incident != nil {
			description = fmt.Sprintf("**%s** acknowledged by %s", p.Incident.MonitorName, p.Incident.AcknowledgedBy)
		}
	case "incident.reminder":
		color = 0xE74C3C
		title = "Incident Reminder"
		if p.Incident != nil {
			description = fmt.Sprintf("**%s** is still %s", p.Incident.MonitorName, incidentState(p.Incident))
		}
	case "incident.escalated":
		color = 0xE67E22
		title = fmt.Sprintf("Escalation Step %d/%d", p.EscalationStep, p.EscalationTotal)
		if p.Incident != nil {
			description = fmt.Sprintf("**%s**: %s", p.Incident.MonitorName, p.Incident.Cause)
		}
	case "content.changed":
		color = 0x3498DB
		title = "Content Changed"
		if p.Monitor != nil {
			description = fmt.Sprintf("Response body changed for **%s**", p.Monitor.Name)
		}
	case "cert.changed":
		color = 0xF39C12
		title = "Certificate Changed"
		if p.Monitor != nil {
			description = fmt.Sprintf("TLS certificate fingerprint changed for **%s**", p.Monitor.Name)
		}
	case "sla.breach":
		color = 0xE74C3C
		title = "SLA"
		description = p.summary()
	case "test":
		color = 0x9B59B6
		title = "Test Notification"
		description = "This is a test notification from Asura"
	default:
		color = 0x95A5A6
		title = p.EventType
		description = p.summary()
	}
	return
}
