package notifier

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
)

const (
	// subscriberMaxAge is shorter than for channels: hours-old news on a
	// public page misleads its readers more than it informs them.
	subscriberMaxAge         = 6 * time.Hour
	subscriberEmailWorkers   = 5
	subscriberWebhookWorkers = 30
)

var errMailNotConfigured = errors.New("subscription SMTP not configured")

// SubscriberNotifier delivers status page updates to public subscribers.
type SubscriberNotifier struct {
	store        storage.Store
	smtp         config.SMTPConfig
	extURL       string
	logger       *slog.Logger
	allowPrivate bool
	counters     deliveryCounters
	workers      []*outboxWorker
	hosts        webhookHosts
}

func NewSubscriberNotifier(store storage.Store, smtpCfg config.SMTPConfig, extURL string, logger *slog.Logger, allowPrivate bool) *SubscriberNotifier {
	n := &SubscriberNotifier{
		store:        store,
		smtp:         smtpCfg,
		extURL:       strings.TrimRight(extURL, "/"),
		logger:       logger,
		allowPrivate: allowPrivate,
	}
	n.workers = []*outboxWorker{
		n.worker(storage.OutboxSubscriberEmails, subscriberEmailWorkers, emailTimeout),
		n.worker(storage.OutboxSubscriberWebhooks, subscriberWebhookWorkers, attemptTimeout),
	}
	return n
}

func (n *SubscriberNotifier) worker(queue string, concurrency int, timeout time.Duration) *outboxWorker {
	return &outboxWorker{
		store: n.store, queue: queue, concurrency: concurrency, send: n.deliver,
		maxAge: subscriberMaxAge, timeout: timeout,
		poll: outboxPoll, grace: outboxGrace, backoff: baseBackoff,
		counters: &n.counters, logger: n.logger,
	}
}

// Run delivers queued messages until ctx ends and every attempt has settled.
func (n *SubscriberNotifier) Run(ctx context.Context) {
	var running sync.WaitGroup
	for _, w := range n.workers {
		running.Go(func() { w.run(ctx) })
	}
	running.Wait()
}

func (n *SubscriberNotifier) Stats() DeliveryStats { return n.counters.stats() }

type SubscriberEvent struct {
	Event      string `json:"event"`
	StatusPage struct {
		ID    int64  `json:"id"`
		Title string `json:"title"`
		Slug  string `json:"slug"`
	} `json:"status_page"`
	Monitor  *subscriberMonitor  `json:"monitor,omitempty"`
	Incident *subscriberIncident `json:"incident,omitempty"`
	Time     string              `json:"timestamp"`
	// DeliveryID repeats when the same message is delivered more than once.
	DeliveryID string `json:"delivery_id"`
	Note       string `json:"note,omitempty"`
}

type subscriberMonitor struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type subscriberIncident struct {
	ID        int64  `json:"id"`
	Status    string `json:"status"`
	Cause     string `json:"cause"`
	StartedAt string `json:"started_at"`
}

// MailConfigured reports whether there is a mail server to send email with.
func (n *SubscriberNotifier) MailConfigured() bool { return n.smtp.Host != "" && n.smtp.From != "" }

// QueueConfirmationEmail durably queues the message a new subscriber confirms
// their address with.
func (n *SubscriberNotifier) QueueConfirmationEmail(ctx context.Context, sub *storage.StatusPageSubscriber) error {
	if !n.MailConfigured() {
		return errMailNotConfigured
	}
	return n.store.EnqueueSubscriberConfirmation(ctx, sub.ID)
}

func (n *SubscriberNotifier) deliver(ctx context.Context, d *storage.OutboxDelivery) error {
	sub, err := n.store.GetSubscriber(ctx, d.SubscriberID)
	if errors.Is(err, sql.ErrNoRows) {
		return errSkip
	}
	if err != nil {
		return fmt.Errorf("load subscriber: %w", err)
	}
	page, err := n.store.GetStatusPage(ctx, sub.StatusPageID)
	if errors.Is(err, sql.ErrNoRows) {
		return errSkip
	}
	if err != nil {
		return fmt.Errorf("load status page: %w", err)
	}
	if d.EventType == storage.EventSubscriberConfirm {
		if sub.Confirmed {
			return errSkip
		}
		return n.sendConfirmationEmail(ctx, sub, page, d.DeliveryID)
	}
	if !page.Enabled || !page.ShowIncidents {
		return errSkip
	}
	note, err := delayNote(ctx, n.store, d)
	if err != nil {
		return err
	}
	if sub.Type == "webhook" {
		return n.sendSubscriberWebhook(ctx, sub, page, d, note)
	}
	return n.sendSubscriberEmail(ctx, sub, page, d, note)
}

func subscriberSubject(eventType, monitorName string) string {
	switch eventType {
	case storage.EventIncidentCreated:
		return "Incident opened: " + monitorName
	case storage.EventIncidentResolved:
		return "Incident resolved: " + monitorName
	default:
		return "Status update: " + monitorName
	}
}

func (n *SubscriberNotifier) sendSubscriberEmail(ctx context.Context, sub *storage.StatusPageSubscriber, sp *storage.StatusPage, d *storage.OutboxDelivery, note string) error {
	subject := subscriberSubject(d.EventType, d.Payload.MonitorName)
	unsubscribe := fmt.Sprintf("%s/%s/unsubscribe?token=%s", n.extURL, sp.Slug, sub.Token)
	return n.sendMail(ctx, mailMessage{
		ID: d.DeliveryID, To: []string{sub.Email}, Subject: subject, Unsubscribe: unsubscribe,
		HTML: buildSubscriberEmailBody(sp.Title, d, note, unsubscribe),
	})
}

func (n *SubscriberNotifier) sendConfirmationEmail(ctx context.Context, sub *storage.StatusPageSubscriber, sp *storage.StatusPage, deliveryID string) error {
	confirm := fmt.Sprintf("%s/%s/confirm?token=%s", n.extURL, sp.Slug, sub.Token)
	return n.sendMail(ctx, mailMessage{
		ID: deliveryID, To: []string{sub.Email},
		Subject: "Confirm your subscription to " + sp.Title,
		HTML:    buildSubscriptionConfirmationBody(sp.Title, confirm),
	})
}

func (n *SubscriberNotifier) sendMail(ctx context.Context, message mailMessage) error {
	if !n.MailConfigured() {
		return permanent(errMailNotConfigured)
	}
	relay := mailer{Host: n.smtp.Host, Port: n.smtp.Port, Username: n.smtp.Username,
		Password: n.smtp.Password, TLSMode: n.smtp.TLSMode, Logger: n.logger}
	message.From = n.smtp.From
	return relay.send(ctx, message)
}

func (n *SubscriberNotifier) sendSubscriberWebhook(ctx context.Context, sub *storage.StatusPageSubscriber, sp *storage.StatusPage, d *storage.OutboxDelivery, note string) error {
	event := SubscriberEvent{
		Event:      d.EventType,
		DeliveryID: d.DeliveryID,
		Note:       note,
		Time:       d.OccurredAt.UTC().Format(time.RFC3339),
	}
	event.StatusPage.ID, event.StatusPage.Title, event.StatusPage.Slug = sp.ID, sp.Title, sp.Slug
	event.Monitor = &subscriberMonitor{ID: d.MonitorID, Name: d.Payload.MonitorName}
	if inc := d.Payload.Incident; inc != nil {
		event.Incident = &subscriberIncident{ID: inc.ID, Status: inc.Status,
			Cause: redact.IncidentCause(), StartedAt: inc.StartedAt.Format(time.RFC3339)}
	}
	host := webhookHost(sub.WebhookURL)
	if pause := n.hosts.wait(host); pause > 0 {
		return &deliveryError{err: errBackingOff, retryAfter: pause}
	}
	err := postJSON(ctx, "webhook", sub.WebhookURL, n.allowPrivate, event, "User-Agent", "Asura", "X-Asura-Delivery", d.DeliveryID)
	var timeout interface{ Timeout() bool }
	n.hosts.record(host, errors.As(err, &timeout) && timeout.Timeout())
	return err
}

func buildSubscriberEmailBody(pageTitle string, d *storage.OutboxDelivery, note, unsubURL string) string {
	statusColor, eventLabel := "#b0b0b0", d.EventType
	detail := subscriberSubject(d.EventType, d.Payload.MonitorName)
	switch d.EventType {
	case storage.EventIncidentCreated:
		statusColor, eventLabel = "#69b3ff", "Incident Opened"
		detail = d.Payload.MonitorName + ": " + redact.IncidentCause()
	case storage.EventIncidentResolved:
		eventLabel = "Incident Resolved"
		detail = d.Payload.MonitorName + " is back to normal"
	}
	if note != "" {
		detail += " (" + note + ")"
	}

	return emailPage{Accent: statusColor, Label: eventLabel, Title: pageTitle, Body: emailText(detail),
		Footer: `<a href="` + html.EscapeString(unsubURL) + `" style="display:inline-block;padding:6px 0;color:#b0b0b0;text-decoration:underline">Unsubscribe</a>`}.html()
}

func buildSubscriptionConfirmationBody(pageTitle, confirmURL string) string {
	return emailPage{Accent: "#005bbf", Label: "Confirm Subscription", Title: pageTitle,
		Body: emailText("Click the button below to confirm your subscription to status updates.") +
			`<a href="` + html.EscapeString(confirmURL) + `" style="display:inline-block;margin-top:16px;max-width:100%;box-sizing:border-box;padding:12px 16px;line-height:1.5;background:#005bbf;color:#fff;font-size:14px;font-weight:600;text-decoration:none;border-radius:6px">Confirm Subscription</a>`,
		Footer: "If you didn't request this, ignore this email."}.html()
}
