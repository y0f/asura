package notifier

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/y0f/asura/v4/internal/sla"
	"github.com/y0f/asura/v4/internal/storage"
)

// Sender implementations must honor context cancellation.
type Sender interface {
	Type() string
	Send(context.Context, *storage.NotificationChannel, *Payload) error
}

type Payload struct {
	EventType       string                 `json:"event_type"`
	Incident        *storage.Incident      `json:"incident,omitempty"`
	Monitor         *storage.Monitor       `json:"monitor,omitempty"`
	Change          *storage.ContentChange `json:"change,omitempty"`
	EscalationStep  int                    `json:"escalation_step,omitempty"`
	EscalationTotal int                    `json:"escalation_total,omitempty"`
	// DeliveryID repeats when the same alert is delivered more than once.
	DeliveryID string     `json:"delivery_id,omitempty"`
	OccurredAt *time.Time `json:"occurred_at,omitempty"`
	// Message is the whole text of an event that has one of its own.
	Message string `json:"message,omitempty"`
	// MaintenanceID ties the start of a maintenance window to its end.
	MaintenanceID int64 `json:"-"`
	// SLABudget tells the levels and months of a monitor's error budget apart.
	SLABudget string `json:"-"`
	// Note says when an alert is late and may no longer describe the present.
	Note string `json:"note,omitempty"`
	// URL is the page of the incident or monitor, if Asura knows its public address.
	URL string `json:"url,omitempty"`
}

func (p *Payload) noteSuffix() string {
	if p.Note == "" {
		return ""
	}
	return " (" + p.Note + ")"
}

// severity is empty when the outbox could not read what it remembered.
func (p *Payload) severity() string {
	if p.Incident == nil {
		return ""
	}
	return p.Incident.Severity
}

func (p *Payload) occurredAt() time.Time {
	if p.OccurredAt != nil {
		return p.OccurredAt.UTC()
	}
	return time.Now().UTC()
}

const (
	maxConcurrentSends = 10
	channelMaxAge      = 24 * time.Hour
	historyTimeout     = 2 * time.Second
	// MaxTestDuration is how long SendTest can take.
	MaxTestDuration = emailTimeout + historyTimeout
	// lateAfter is when an alert starts to say that it is delayed.
	lateAfter = 5 * time.Minute
	// openLabel names the link to Asura where a service shows a title for it.
	openLabel = "Open in Asura"
)

// Dispatcher delivers alerts to notification channels.
type Dispatcher struct {
	// ExternalURL is where alerts link to. Set it before deliveries start;
	// without it, alerts have no link.
	ExternalURL string

	store    storage.Store
	senders  map[string]Sender
	logger   *slog.Logger
	tests    chan struct{}
	counters deliveryCounters
	outbox   *outboxWorker
}

// NewDispatcher lets email channels use privateSMTPHosts even when private
// targets are otherwise refused.
func NewDispatcher(store storage.Store, logger *slog.Logger, allowPrivateTargets bool, privateSMTPHosts ...string) *Dispatcher {
	d := &Dispatcher{store: store, senders: make(map[string]Sender), logger: logger,
		tests: make(chan struct{}, maxConcurrentSends)}
	d.outbox = &outboxWorker{
		store: store, queue: storage.OutboxChannels, concurrency: maxConcurrentSends, send: d.deliver,
		maxAge: channelMaxAge, timeout: emailTimeout,
		poll: outboxPoll, pause: channelPause, grace: outboxGrace, backoff: baseBackoff,
		counters: &d.counters, logger: logger,
	}
	d.RegisterSender(&WebhookSender{AllowPrivate: allowPrivateTargets})
	d.RegisterSender(&EmailSender{AllowPrivate: allowPrivateTargets, PrivateHosts: privateSMTPHosts, Logger: logger})
	d.RegisterSender(&TelegramSender{})
	d.RegisterSender(&DiscordSender{AllowPrivate: allowPrivateTargets})
	d.RegisterSender(&SlackSender{AllowPrivate: allowPrivateTargets})
	d.RegisterSender(&NtfySender{AllowPrivate: allowPrivateTargets})
	d.RegisterSender(&TeamsSender{AllowPrivate: allowPrivateTargets})
	d.RegisterSender(&PagerDutySender{})
	d.RegisterSender(&OpsgenieSender{})
	d.RegisterSender(&PushoverSender{})
	d.RegisterSender(&GoogleChatSender{AllowPrivate: allowPrivateTargets})
	d.RegisterSender(&MatrixSender{AllowPrivate: allowPrivateTargets})
	d.RegisterSender(&GotifySender{AllowPrivate: allowPrivateTargets})
	return d
}

// RegisterSender must not be called once deliveries have started.
func (d *Dispatcher) RegisterSender(s Sender) {
	d.senders[s.Type()] = s
}

// Run delivers queued alerts until ctx ends and every attempt has settled.
func (d *Dispatcher) Run(ctx context.Context) { d.outbox.run(ctx) }

func (d *Dispatcher) Stats() DeliveryStats { return d.counters.stats() }

func (d *Dispatcher) deliver(ctx context.Context, del *storage.OutboxDelivery) error {
	ch, err := d.store.GetNotificationChannel(ctx, del.ChannelID)
	if errors.Is(err, sql.ErrNoRows) {
		return errSkip
	}
	if err != nil {
		return fmt.Errorf("load notification channel: %w", err)
	}
	if !ch.Enabled {
		return errSkip
	}
	sender := d.senders[ch.Type]
	if sender == nil {
		return permanent(fmt.Errorf("no sender for type: %s", ch.Type))
	}
	payload, err := d.payload(ctx, del)
	if err != nil {
		return err
	}
	// Actionable alerts use the current incident, which may have been
	// downgraded while the delivery was waiting.
	switch del.EventType {
	case storage.EventIncidentReminder:
		if !storage.SeverityAtLeast(payload.Incident.Severity, ch.MinSeverity) {
			return errSkip
		}
	case storage.EventIncidentEscalated:
		if !storage.SeverityAtLeast(payload.Incident.Severity, del.Payload.EscalationMinSeverity) {
			return errSkip
		}
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout(ch.Type))
	defer cancel()
	return sender.Send(ctx, ch, payload)
}

func sendTimeout(channelType string) time.Duration {
	if channelType == "email" {
		return emailTimeout
	}
	return attemptTimeout
}

// payload completes what the outbox remembered with what senders may show.
// Reminders and escalations call for action now, so they are dropped once
// their incident is no longer open. Other alerts report what happened and
// remain true, however late.
func (d *Dispatcher) payload(ctx context.Context, del *storage.OutboxDelivery) (*Payload, error) {
	p := &Payload{
		EventType: del.EventType, Incident: del.Payload.Incident, Message: del.Payload.Message, MaintenanceID: del.Payload.MaintenanceID, SLABudget: del.Payload.SLABudget,
		EscalationStep: del.Payload.EscalationStep, EscalationTotal: del.Payload.EscalationTotal,
		DeliveryID: del.DeliveryID, OccurredAt: &del.OccurredAt,
	}
	if del.EventType == storage.EventIncidentReminder || del.EventType == storage.EventIncidentEscalated {
		inc, err := d.store.GetIncident(ctx, del.IncidentID)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && inc.Status != "open") {
			return nil, errSkip
		}
		if err != nil {
			return nil, fmt.Errorf("load incident: %w", err)
		}
		p.Incident = inc
	}
	if del.Payload.ChangeID != 0 {
		p.Change = &storage.ContentChange{ID: del.Payload.ChangeID, MonitorID: del.MonitorID, CreatedAt: del.OccurredAt}
	}
	if del.MonitorID != 0 {
		mon, err := d.store.GetMonitor(ctx, del.MonitorID)
		if errors.Is(err, sql.ErrNoRows) {
			mon = &storage.Monitor{ID: del.MonitorID, Name: del.Payload.MonitorName}
		} else if err != nil {
			return nil, fmt.Errorf("load monitor: %w", err)
		} else if d.ExternalURL != "" {
			p.URL = fmt.Sprintf("%s/monitors/%d", d.ExternalURL, mon.ID)
			if p.Incident != nil {
				p.URL = fmt.Sprintf("%s/incidents/%d", d.ExternalURL, p.Incident.ID)
			}
		}
		p.Monitor = mon
	}
	note, err := delayNote(ctx, d.store, del)
	if err != nil {
		return nil, err
	}
	p.Note = note
	return redactPayload(p), nil
}

// delayNote keeps a late alert from reading like current news.
func delayNote(ctx context.Context, store storage.Store, d *storage.OutboxDelivery) (string, error) {
	delay := time.Since(d.OccurredAt)
	if delay < lateAfter {
		return "", nil
	}
	note := "delayed " + strings.TrimSuffix(delay.Round(time.Minute).String(), "0s")
	if d.EventType != storage.EventIncidentCreated && d.EventType != storage.EventIncidentAcknowledged {
		return note, nil
	}
	inc, err := store.GetIncident(ctx, d.IncidentID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("load incident: %w", err)
	}
	if err == nil && inc.Status == "resolved" {
		note += ", since resolved"
	}
	return note, nil
}

// SendTest makes one time-limited attempt right away and reports its outcome.
func (d *Dispatcher) SendTest(ctx context.Context, ch *storage.NotificationChannel, inc *storage.Incident) error {
	sender := d.senders[ch.Type]
	if sender == nil {
		return fmt.Errorf("no sender for type: %s", ch.Type)
	}
	select {
	case d.tests <- struct{}{}:
		defer func() { <-d.tests }()
	case <-ctx.Done():
		return ctx.Err()
	}
	payload := redactPayload(&Payload{EventType: "test", Incident: inc})
	err := d.attemptTest(ctx, sender, ch, payload)
	d.recordTest(ctx, ch, payload, err)
	return err
}

func (d *Dispatcher) attemptTest(ctx context.Context, sender Sender, ch *storage.NotificationChannel, payload *Payload) (err error) {
	defer func() {
		if recover() != nil {
			err = errSenderPanicked
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, min(d.outbox.timeout, sendTimeout(ch.Type)))
	defer cancel()
	return sender.Send(ctx, ch, payload)
}

func (d *Dispatcher) recordTest(ctx context.Context, ch *storage.NotificationChannel, payload *Payload, err error) {
	h := &storage.NotificationHistory{ChannelID: ch.ID, EventType: payload.EventType, Status: storage.DeliverySent}
	if err != nil {
		h.Status, h.Error = storage.DeliveryFailed, redactErr(err)
		d.logger.Error("test notification failed", "channel_id", ch.ID, "channel_type", ch.Type, "error", h.Error)
	}
	if inc := payload.Incident; inc != nil {
		h.IncidentID = &inc.ID
		if inc.MonitorID != 0 {
			h.MonitorID = &inc.MonitorID
		}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), historyTimeout)
	defer cancel()
	if err := d.store.InsertNotificationHistory(ctx, h); err != nil {
		d.logger.Error("record notification history", "channel_id", ch.ID, "error", err)
	}
}

// FormatMessage is the one-line text of an alert.
func FormatMessage(p *Payload) string { return p.summary() + p.noteSuffix() }

// linkedMessage is FormatMessage for services that make a link of a URL in text.
func linkedMessage(p *Payload) string { return FormatMessage(p) + p.linkSuffix() }

func (p *Payload) linkSuffix() string {
	if p.URL == "" {
		return ""
	}
	return "\n" + p.URL
}

// lasted says how long a resolved incident took.
func (p *Payload) lasted() string {
	if p.Incident.ResolvedAt == nil {
		return ""
	}
	return " after " + sla.FormatDuration(int64(p.Incident.ResolvedAt.Sub(p.Incident.StartedAt).Seconds()))
}

func (p *Payload) summary() string {
	if p.Message != "" {
		return p.Message
	}
	switch p.EventType {
	case "incident.created":
		if p.Incident != nil {
			return fmt.Sprintf("[ALERT] Incident #%d opened for %s: %s",
				p.Incident.ID, p.Incident.MonitorName, p.Incident.Cause)
		}
	case "incident.reminder":
		if p.Incident != nil {
			return fmt.Sprintf("[REMINDER] Incident #%d still open for %s: %s",
				p.Incident.ID, p.Incident.MonitorName, p.Incident.Cause)
		}
	case "incident.acknowledged":
		if p.Incident != nil {
			return fmt.Sprintf("[ACK] Incident #%d for %s acknowledged by %s",
				p.Incident.ID, p.Incident.MonitorName, p.Incident.AcknowledgedBy)
		}
	case "incident.resolved":
		if p.Incident != nil {
			return fmt.Sprintf("[RESOLVED] Incident #%d for %s resolved by %s%s",
				p.Incident.ID, p.Incident.MonitorName, p.Incident.ResolvedBy, p.lasted())
		}
	case "incident.escalated":
		if p.Incident != nil {
			return fmt.Sprintf("[ESCALATION] Step %d/%d for incident #%d (%s): %s",
				p.EscalationStep, p.EscalationTotal, p.Incident.ID, p.Incident.MonitorName, p.Incident.Cause)
		}
	case "content.changed":
		if p.Monitor != nil {
			return fmt.Sprintf("[CHANGE] Content changed for %s", p.Monitor.Name)
		}
	case "cert.changed":
		if p.Monitor != nil {
			return fmt.Sprintf("[CERT] Certificate fingerprint changed for %s", p.Monitor.Name)
		}
	case "test":
		return "[TEST] This is a test notification from Asura"
	}
	return fmt.Sprintf("[%s] Notification event", p.EventType)
}
