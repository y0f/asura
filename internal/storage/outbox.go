package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"
)

// Outbox queues separate delivery workers, so a slow mail relay cannot hold
// back notification channels.
const (
	OutboxChannels           = "channel"
	OutboxSubscriberEmails   = "subscriber_email"
	OutboxSubscriberWebhooks = "subscriber_webhook"
)

// Terminal outbox states. A pending delivery has not reached one yet.
const (
	DeliverySent    = "sent"
	DeliveryFailed  = "failed"
	DeliverySkipped = "skipped"
)

const (
	EventIncidentCreated      = "incident.created"
	EventIncidentAcknowledged = "incident.acknowledged"
	EventIncidentResolved     = "incident.resolved"
	EventIncidentReminder     = "incident.reminder"
	EventIncidentEscalated    = "incident.escalated"
	EventContentChanged       = "content.changed"
	EventCertChanged          = "cert.changed"
	EventSLABreach            = "sla.breach"
	EventMaintenanceStarted   = "maintenance.started"
	EventMaintenanceEnded     = "maintenance.ended"
	EventSubscriberConfirm    = "subscriber.confirm"
)

// OutboxRetention bounds the outbox. Every delivery expires well before it, so
// retention never removes an alert that could still be sent. SLA alerts stay
// longer: they are what keeps the same alert from being sent twice in a month.
const (
	OutboxRetention   = 7 * 24 * time.Hour
	slaAlertRetention = 32 * 24 * time.Hour
)

// OutboxEvent is one alert to fan out to its recipients. Key identifies the
// occurrence: enqueueing the same key again adds no delivery to a recipient
// that already has one.
type OutboxEvent struct {
	Key        string
	Type       string
	MonitorID  int64
	IncidentID int64
	Payload    OutboxPayload
	// ChannelIDs names explicit recipients, bypassing event filters and
	// monitor routing. Nil selects channels by those rules instead.
	ChannelIDs []int64
	// A severity increase repeats an opening alert only for channels.
	channelsOnly bool
	// supersedes is the key prefix of the earlier events this one repeats.
	supersedes string
}

// OutboxPayload is what a delivery must remember from when its event happened.
// It never holds credentials or check diagnostics: channel settings and
// monitor details are read when the delivery is sent.
type OutboxPayload struct {
	Incident              *Incident `json:"incident,omitempty"`
	MonitorName           string    `json:"monitor_name,omitempty"`
	ChangeID              int64     `json:"change_id,omitempty"`
	EscalationStep        int       `json:"escalation_step,omitempty"`
	EscalationTotal       int       `json:"escalation_total,omitempty"`
	EscalationMinSeverity string    `json:"escalation_min_severity,omitempty"`
	Message               string    `json:"message,omitempty"`
	MaintenanceID         int64     `json:"maintenance_id,omitempty"`
	SLABudget             string    `json:"sla_budget,omitempty"`
}

// OutboxDelivery is one claimed delivery. Attempts counts this claim and
// fences it: once the lease expires and the delivery is claimed again, results
// of the older attempt are discarded.
type OutboxDelivery struct {
	ID           int64
	DeliveryID   string
	ChannelID    int64
	SubscriberID int64
	EventType    string
	MonitorID    int64
	IncidentID   int64
	Payload      OutboxPayload
	Attempts     int
	OccurredAt   time.Time
	LeasedUntil  time.Time
}

// EnqueueNotification queues an alert that no other stored change causes.
// Alerts caused by a state transition are queued by that transition instead.
func (s *SQLStore) EnqueueNotification(ctx context.Context, event OutboxEvent) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("enqueue %s: %w", event.Type, err)
	}
	defer tx.Rollback()
	if err := s.enqueueEvent(ctx, tx, event); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("enqueue %s: %w", event.Type, err)
	}
	return nil
}

// EnqueueSubscriberConfirmation queues the opt-in message of a new email
// subscriber.
func (s *SQLStore) EnqueueSubscriberConfirmation(ctx context.Context, subscriberID int64) error {
	id := strconv.FormatInt(subscriberID, 10)
	now := formatTime(time.Now())
	_, err := s.writeDB.ExecContext(ctx, `INSERT INTO notification_outbox
		(event_key, queue, lane, delivery_id, subscriber_id, event_type, available_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (event_key, lane) DO NOTHING`,
		"subscriber:"+id+":confirm", OutboxSubscriberEmails, "subscriber:"+id, newDeliveryID(),
		subscriberID, EventSubscriberConfirm, now, now)
	if err != nil {
		return fmt.Errorf("enqueue subscriber confirmation: %w", err)
	}
	return nil
}

// enqueueEvent writes one delivery per recipient in the transaction of the
// change that caused the event, so neither can commit without the other.
func (s *SQLStore) enqueueEvent(ctx context.Context, tx *sqlTransaction, event OutboxEvent) error {
	payload, err := json.Marshal(event.Payload)
	if err != nil {
		return fmt.Errorf("encode %s: %w", event.Type, err)
	}
	channels, err := outboxChannels(ctx, tx, event)
	if err != nil {
		return fmt.Errorf("select channels for %s: %w", event.Type, err)
	}
	if event.Type == EventIncidentResolved {
		if _, err := tx.ExecContext(ctx, "DELETE FROM incident_recipients WHERE incident_id=?", event.IncidentID); err != nil {
			return fmt.Errorf("clear incident recipients: %w", err)
		}
	}
	occurrence, now := newDeliveryID(), formatTime(time.Now())
	for _, id := range channels {
		channel := strconv.FormatInt(id, 10)
		available, err := supersede(ctx, tx, event, "channel:"+channel, now)
		if err != nil {
			return fmt.Errorf("supersede %s: %w", event.Type, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO notification_outbox
			(event_key, queue, lane, delivery_id, channel_id, event_type, monitor_id, incident_id, payload, available_at, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (event_key, lane) DO NOTHING`,
			event.Key, OutboxChannels, "channel:"+channel, occurrence+"-c"+channel, id, event.Type,
			nullID(event.MonitorID), nullID(event.IncidentID), string(payload), available, now); err != nil {
			return fmt.Errorf("enqueue %s: %w", event.Type, err)
		}
	}
	if !s.notifySubscribers || event.channelsOnly || !subscriberEvent(event.Type) {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO notification_outbox
		(event_key, queue, lane, delivery_id, subscriber_id, event_type, monitor_id, incident_id, payload, available_at, created_at)
		SELECT CAST(? AS TEXT), CASE sub.type WHEN 'webhook' THEN 'subscriber_webhook' ELSE 'subscriber_email' END,
			'subscriber:' || sub.id, CAST(? AS TEXT) || '-s' || sub.id, sub.id, CAST(? AS TEXT),
			CAST(? AS BIGINT), CAST(? AS BIGINT), CAST(? AS TEXT), CAST(? AS TEXT), CAST(? AS TEXT)
		FROM status_page_subscribers sub
		JOIN status_pages page ON page.id=sub.status_page_id AND page.enabled=1 AND page.show_incidents=1
		JOIN status_page_monitors listed ON listed.page_id=page.id AND listed.monitor_id=?
		WHERE sub.confirmed=1
		ON CONFLICT (event_key, lane) DO NOTHING`,
		event.Key, occurrence, event.Type, nullID(event.MonitorID), nullID(event.IncidentID),
		string(payload), now, now, event.MonitorID); err != nil {
		return fmt.Errorf("enqueue %s for subscribers: %w", event.Type, err)
	}
	return nil
}

// supersede drops the deliveries in lane that event repeats, so a recipient
// that was down does not receive all of them at once. It returns when event is
// due: no sooner than what it replaces, which may be in flight or backing off.
func supersede(ctx context.Context, tx *sqlTransaction, event OutboxEvent, lane, now string) (string, error) {
	if event.supersedes == "" {
		return now, nil
	}
	rows, err := tx.QueryContext(ctx, `UPDATE notification_outbox SET status='skipped', last_error='superseded', finished_at=?
		WHERE queue=? AND lane=? AND status='pending' AND event_key LIKE ? AND event_key<>? RETURNING available_at`,
		now, OutboxChannels, lane, event.supersedes+"%", event.Key)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	due := now
	for rows.Next() {
		var available string
		if err := rows.Scan(&available); err != nil {
			return "", err
		}
		due = max(due, available)
	}
	return due, rows.Err()
}

// incidentEvent snapshots inc for delivery, without the cause: it can quote
// credentials or response bodies.
func incidentEvent(kind, key string, inc *Incident) OutboxEvent {
	snapshot := *inc
	snapshot.Cause = ""
	return OutboxEvent{
		Key:  fmt.Sprintf("incident:%d:%s", inc.ID, key),
		Type: kind, MonitorID: inc.MonitorID, IncidentID: inc.ID,
		Payload: OutboxPayload{Incident: &snapshot, MonitorName: inc.MonitorName},
	}
}

// ReminderEvent repeats the alert of an open incident, at most once per
// interval even across restarts.
func ReminderEvent(inc *Incident, interval time.Duration, now time.Time) OutboxEvent {
	event := incidentEvent(EventIncidentReminder, fmt.Sprintf("reminder:%d", now.UnixNano()/max(int64(interval), 1)), inc)
	event.supersedes = fmt.Sprintf("incident:%d:reminder:", inc.ID)
	return event
}

// How much of a monitor's error budget is gone.
const (
	SLABudgetLow   = 1
	SLABudgetSpent = 2
)

// SLABreachEvent warns about a monitor's error budget, once for each period,
// target and level.
func SLABreachEvent(mon *Monitor, period string, level int) OutboxEvent {
	state := "running low"
	if level == SLABudgetSpent {
		state = "spent"
	}
	return OutboxEvent{
		Key:  fmt.Sprintf("sla:%d:%s:%g:%d", mon.ID, period, mon.SLATarget, level),
		Type: EventSLABreach, MonitorID: mon.ID,
		Payload: OutboxPayload{
			MonitorName: mon.Name,
			SLABudget:   fmt.Sprintf("%s-%d", period, level),
			Message:     fmt.Sprintf("[SLA] Error budget %s for %s (target: %s%%)", state, mon.Name, strconv.FormatFloat(mon.SLATarget, 'f', -1, 64)),
		},
	}
}

func subscriberEvent(kind string) bool {
	return kind == EventIncidentCreated || kind == EventIncidentResolved
}

func outboxChannels(ctx context.Context, tx *sqlTransaction, event OutboxEvent) ([]int64, error) {
	var args []any
	previous := "FALSE"
	if event.ChannelIDs == nil && (event.Type == EventIncidentResolved || event.Type == EventIncidentAcknowledged) {
		// An opening alert can still arrive after recovery. Reminders and
		// escalations are dropped unless a worker already started sending.
		previous = `id IN (SELECT channel_id FROM incident_recipients WHERE incident_id=?
			UNION ALL SELECT channel_id FROM notification_outbox
			WHERE incident_id=? AND channel_id IS NOT NULL AND (
				(status='pending' AND event_type='incident.created')
				OR (attempts>0 AND event_type IN ('incident.reminder','incident.escalated')
					AND (status='pending' OR (status='skipped' AND last_error='superseded')))
			))`
		args = []any{event.IncidentID, event.IncidentID}
	}
	query := "SELECT id, events, min_severity, " + previous + " FROM notification_channels WHERE enabled=1"
	if event.ChannelIDs != nil {
		if len(event.ChannelIDs) == 0 {
			return nil, nil
		}
		placeholders, ids := bulkArgs(event.ChannelIDs)
		query, args = query+" AND id IN ("+placeholders+")", ids
	} else {
		query += ` AND (NOT EXISTS (SELECT 1 FROM monitor_notifications WHERE monitor_id=?)
			OR id IN (SELECT channel_id FROM monitor_notifications WHERE monitor_id=?))`
		args = append(args, event.MonitorID, event.MonitorID)
	}
	rows, err := tx.QueryContext(ctx, query+" ORDER BY id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		var filter, minimum string
		var alerted bool
		if err := rows.Scan(&id, &filter, &minimum, &alerted); err != nil {
			return nil, err
		}
		if event.ChannelIDs != nil || (channelAccepts(filter, event.Type) && (alerted || event.meetsMinimum(minimum))) {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

// Acknowledgement and resolution follow the highest announced severity, so
// a channel that received the alert still gets the all-clear after a downgrade.
func (event OutboxEvent) meetsMinimum(minimum string) bool {
	inc := event.Payload.Incident
	if inc == nil {
		return true
	}
	severity := inc.Severity
	if event.Type == EventIncidentResolved || event.Type == EventIncidentAcknowledged {
		severity = inc.AlertedSeverity
	}
	return SeverityAtLeast(severity, minimum)
}

// channelAccepts treats an unreadable filter as a match: the delivery then
// fails visibly instead of the alert disappearing.
func channelAccepts(filter, event string) bool {
	var events []string
	if err := json.Unmarshal([]byte(filter), &events); err != nil {
		return true
	}
	return len(events) == 0 || slices.Contains(events, event)
}

// claimableDeliveries steps through the recipients and finds each one's turn by
// index, so its cost does not grow with the backlog. Without its random hex
// suffix, the key of a maintenance event names its window.
const claimableDeliveries = `WITH RECURSIVE lanes(lane) AS (
		SELECT MIN(lane) FROM notification_outbox WHERE status='pending' AND queue=?
		UNION ALL
		SELECT (SELECT MIN(o.lane) FROM notification_outbox o WHERE o.status='pending' AND o.queue=? AND o.lane>lanes.lane)
		FROM lanes WHERE lane IS NOT NULL
	), turns AS MATERIALIZED (
		SELECT (SELECT o.id FROM notification_outbox o WHERE o.status='pending' AND o.queue=? AND o.lane=lanes.lane
			AND NOT EXISTS (SELECT 1 FROM notification_outbox earlier WHERE earlier.status='pending'
				AND earlier.incident_id=o.incident_id AND earlier.lane=o.lane AND earlier.id<o.id)
			AND NOT (o.event_type IN ('maintenance.started','maintenance.ended') AND EXISTS (
				SELECT 1 FROM notification_outbox earlier WHERE earlier.status='pending' AND earlier.queue=o.queue
				AND earlier.lane=o.lane AND earlier.id<o.id AND earlier.event_type IN ('maintenance.started','maintenance.ended')
				AND rtrim(earlier.event_key,'0123456789abcdef')=rtrim(o.event_key,'0123456789abcdef')))
			ORDER BY o.attempts, o.id LIMIT 1) AS id
		FROM lanes WHERE lane IS NOT NULL AND NOT EXISTS (SELECT 1 FROM notification_outbox busy
			WHERE busy.status='pending' AND busy.queue=? AND busy.lane=lanes.lane AND busy.available_at>?)
	)
	SELECT id FROM turns WHERE id IS NOT NULL
	ORDER BY (SELECT o.attempts FROM notification_outbox o WHERE o.id=turns.id), id LIMIT ?`

// ClaimDeliveries leases at most one due delivery per recipient. A recipient
// with a delivery in flight or backing off is left alone, and so is an
// incident's or maintenance's later news until its earlier news is settled. Among
// the rest the least attempted goes first, so a message its recipient keeps rejecting
// cannot hold back the others.
func (s *SQLStore) ClaimDeliveries(ctx context.Context, queue string, limit int, lease time.Duration) ([]*OutboxDelivery, error) {
	now := time.Now()
	rows, err := s.readDB.QueryContext(ctx, claimableDeliveries,
		queue, queue, queue, queue, formatTime(now), limit)
	if err != nil {
		return nil, fmt.Errorf("list due deliveries: %w", err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, fmt.Errorf("list due deliveries: %w", err)
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, fmt.Errorf("list due deliveries: %w", err)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	deliveries, err := s.leaseDeliveries(ctx, ids, now, lease)
	if err != nil {
		return nil, fmt.Errorf("lease deliveries: %w", err)
	}
	slices.SortFunc(deliveries, func(a, b *OutboxDelivery) int {
		return slices.Index(ids, a.ID) - slices.Index(ids, b.ID)
	})
	return deliveries, nil
}

func (s *SQLStore) leaseDeliveries(ctx context.Context, ids []int64, now time.Time, lease time.Duration) ([]*OutboxDelivery, error) {
	placeholders, idArgs := bulkArgs(ids)
	args := append([]any{formatTime(now.Add(lease))}, idArgs...)
	rows, err := s.writeDB.QueryContext(ctx, `UPDATE notification_outbox SET attempts=attempts+1, available_at=?
		WHERE id IN (`+placeholders+`) AND status='pending' AND available_at<=?
		RETURNING id, delivery_id, channel_id, subscriber_id, event_type, monitor_id, incident_id, payload, attempts, created_at`,
		append(args, formatTime(now))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var deliveries []*OutboxDelivery
	for rows.Next() {
		var d OutboxDelivery
		var channelID, subscriberID, monitorID, incidentID sql.NullInt64
		var payload, createdAt string
		if err := rows.Scan(&d.ID, &d.DeliveryID, &channelID, &subscriberID, &d.EventType, &monitorID,
			&incidentID, &payload, &d.Attempts, &createdAt); err != nil {
			return nil, err
		}
		// An unreadable payload must not stop the rest of the batch: the alert is
		// then sent without its details.
		_ = json.Unmarshal([]byte(payload), &d.Payload)
		d.ChannelID, d.SubscriberID = channelID.Int64, subscriberID.Int64
		d.MonitorID, d.IncidentID = monitorID.Int64, incidentID.Int64
		d.OccurredAt, d.LeasedUntil = parseTime(createdAt), now.Add(lease)
		deliveries = append(deliveries, &d)
	}
	return deliveries, rows.Err()
}

// FinishDelivery records the outcome of an attempt, even of a delivery that was
// superseded meanwhile, adding sent and failed channel deliveries to the
// notification history.
func (s *SQLStore) FinishDelivery(ctx context.Context, d *OutboxDelivery, status, reason string) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("finish delivery: %w", err)
	}
	defer tx.Rollback()
	now := formatTime(time.Now())
	result, err := tx.ExecContext(ctx, `UPDATE notification_outbox SET status=?, last_error=?, finished_at=?
		WHERE id=? AND status IN ('pending','skipped') AND attempts=?`, status, reason, now, d.ID, d.Attempts)
	if err != nil {
		return fmt.Errorf("finish delivery: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if d.ChannelID != 0 && status != DeliverySkipped {
		if _, err := tx.ExecContext(ctx, `INSERT INTO notification_history
			(channel_id, monitor_id, incident_id, event_type, status, error, sent_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			d.ChannelID, nullID(d.MonitorID), nullID(d.IncidentID), d.EventType, status, reason, now); err != nil {
			return fmt.Errorf("record delivery history: %w", err)
		}
		// An incident can stay open longer than either delivery log.
		if status == DeliverySent && (d.EventType == EventIncidentCreated || d.EventType == EventIncidentReminder || d.EventType == EventIncidentEscalated) {
			if _, err := tx.ExecContext(ctx, `INSERT INTO incident_recipients (incident_id, channel_id)
				SELECT id, ? FROM incidents WHERE id=? AND status IN ('open','acknowledged')
				ON CONFLICT (incident_id, channel_id) DO NOTHING`, d.ChannelID, d.IncidentID); err != nil {
				return fmt.Errorf("record incident recipient: %w", err)
			}
		}
	}
	if err := resumeLane(ctx, tx, d, time.Now()); err != nil {
		return fmt.Errorf("finish delivery: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("finish delivery: %w", err)
	}
	return nil
}

// resumeLane makes the alert that superseded d during its attempt due at at.
// Until then it waits for the lease of that attempt to run out.
func resumeLane(ctx context.Context, tx *sqlTransaction, d *OutboxDelivery, at time.Time) error {
	if d.ChannelID == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE notification_outbox SET available_at=?
		WHERE status='pending' AND queue=? AND lane=? AND attempts=0 AND available_at=?`,
		formatTime(at), OutboxChannels, "channel:"+strconv.FormatInt(d.ChannelID, 10), formatTime(d.LeasedUntil))
	return err
}

// endAttempt runs an update of d after an attempt that did not settle it.
func (s *SQLStore) endAttempt(ctx context.Context, d *OutboxDelivery, at time.Time, query string, args ...any) error {
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return err
	}
	if err := resumeLane(ctx, tx, d, at); err != nil {
		return err
	}
	return tx.Commit()
}

// RetryDelivery ends a failed attempt and makes the delivery due again at at.
func (s *SQLStore) RetryDelivery(ctx context.Context, d *OutboxDelivery, at time.Time, reason string) error {
	err := s.endAttempt(ctx, d, at, `UPDATE notification_outbox SET available_at=?, last_error=?
		WHERE id=? AND status='pending' AND attempts=?`, formatTime(at), reason, d.ID, d.Attempts)
	if err != nil {
		return fmt.Errorf("retry delivery: %w", err)
	}
	return nil
}

// ReleaseDelivery returns an interrupted delivery without counting the attempt.
func (s *SQLStore) ReleaseDelivery(ctx context.Context, d *OutboxDelivery) error {
	now := time.Now()
	err := s.endAttempt(ctx, d, now, `UPDATE notification_outbox SET available_at=?, attempts=attempts-1
		WHERE id=? AND status='pending' AND attempts=?`, formatTime(now), d.ID, d.Attempts)
	if err != nil {
		return fmt.Errorf("release delivery: %w", err)
	}
	return nil
}

// PurgeOutbox removes old settled deliveries. Subscriber deliveries go even if
// pending: their worker does not run while subscriptions are turned off.
func (s *SQLStore) PurgeOutbox(ctx context.Context, before time.Time) (int64, error) {
	n, err := s.deleteInBatches(ctx, "notification_outbox", "created_at<? AND (status<>'pending' OR queue<>'channel') AND (event_type<>? OR created_at<?)",
		formatTime(before), EventSLABreach, formatTime(time.Now().Add(-slaAlertRetention)))
	if err != nil {
		return n, fmt.Errorf("purge outbox: %w", err)
	}
	return n, nil
}

func newDeliveryID() string {
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}
