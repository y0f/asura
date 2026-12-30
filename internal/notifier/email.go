package notifier

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/y0f/asura/v4/internal/safenet"
	"github.com/y0f/asura/v4/internal/storage"
)

type EmailSettings struct {
	Host     string   `json:"host"`
	Port     int      `json:"port"`
	Username string   `json:"username"`
	Password string   `json:"password"`
	From     string   `json:"from"`
	To       []string `json:"to"`
	CC       []string `json:"cc,omitempty"`
	BCC      []string `json:"bcc,omitempty"`
	TLSMode  string   `json:"tls_mode,omitempty"` // none, starttls (default, opportunistic), starttls_required, smtps
}

// EmailSender delivers notification-channel email. Channel hosts come from
// API users, so private and reserved addresses are refused unless AllowPrivate
// is set or the host is one of the operator's PrivateHosts.
type EmailSender struct {
	AllowPrivate bool
	PrivateHosts []string
	Logger       *slog.Logger
}

func (s *EmailSender) hostTrusted(host string) bool {
	if s.AllowPrivate {
		return true
	}
	for _, trusted := range s.PrivateHosts {
		if strings.EqualFold(strings.TrimSuffix(trusted, "."), strings.TrimSuffix(host, ".")) {
			return true
		}
	}
	return false
}

func (s *EmailSender) Type() string { return "email" }

func (s *EmailSender) Send(ctx context.Context, channel *storage.NotificationChannel, payload *Payload) error {
	var settings EmailSettings
	if err := json.Unmarshal(channel.Settings, &settings); err != nil {
		return permanent(fmt.Errorf("invalid email settings: %w", err))
	}
	if settings.Host == "" || len(settings.To) == 0 {
		return permanent(fmt.Errorf("email host and recipients are required"))
	}
	relay := mailer{Host: settings.Host, Port: settings.Port, Username: settings.Username,
		Password: settings.Password, TLSMode: settings.TLSMode, Logger: s.Logger}
	if !s.hostTrusted(settings.Host) {
		relay.Control = safenet.DialControl
	}
	subject := FormatMessage(payload)
	return relay.send(ctx, mailMessage{
		ID: payload.DeliveryID, From: settings.From, To: settings.To, Cc: settings.CC, Bcc: settings.BCC,
		Subject: subject, HTML: buildHTMLBody(subject, payload),
	})
}

func buildHTMLBody(subject string, payload *Payload) string {
	statusColor := "#6b7280"
	eventLabel := payload.EventType
	detail := subject

	if payload.Incident != nil {
		switch payload.EventType {
		case "incident.created":
			statusColor = "#f87171"
			eventLabel = "Alert"
		case "incident.resolved":
			statusColor = "#34d399"
			eventLabel = "Resolved"
		case "incident.acknowledged":
			statusColor = "#fbbf24"
			eventLabel = "Acknowledged"
		case "incident.reminder":
			statusColor = "#f87171"
			eventLabel = "Reminder"
		case "incident.escalated":
			statusColor = "#f87171"
			eventLabel = fmt.Sprintf("Escalation step %d/%d", payload.EscalationStep, payload.EscalationTotal)
		}
		if payload.Message == "" && payload.EventType != storage.EventIncidentResolved {
			detail = payload.Incident.MonitorName + ": " + payload.Incident.Cause + payload.noteSuffix()
		}
	} else if payload.EventType == "cert.changed" && payload.Monitor != nil {
		statusColor = "#fbbf24"
		eventLabel = "Certificate Changed"
		detail = "Certificate fingerprint changed for " + payload.Monitor.Name + payload.noteSuffix()
	} else if payload.EventType == "content.changed" {
		statusColor = "#60a5fa"
		eventLabel = "Content Changed"
	} else if payload.EventType == "sla.breach" {
		statusColor = "#f87171"
		eventLabel = "SLA"
	} else if payload.EventType == "test" {
		statusColor = "#818cf8"
		eventLabel = "Test"
		detail = "This is a test notification from Asura"
	}

	body := emailText(detail)
	if payload.URL != "" {
		body += emailButton(payload.URL, openLabel)
	}
	return emailPage{Accent: statusColor, Label: eventLabel, Title: "Asura Alert",
		Body: body, Footer: "Sent by Asura"}.html()
}
