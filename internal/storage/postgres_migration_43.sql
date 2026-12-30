CREATE TABLE incident_recipients (
	incident_id BIGINT NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
	channel_id BIGINT NOT NULL REFERENCES notification_channels(id) ON DELETE CASCADE,
	PRIMARY KEY (incident_id, channel_id)
);
CREATE INDEX idx_incident_recipients_channel ON incident_recipients(channel_id);
INSERT INTO incident_recipients (incident_id, channel_id)
SELECT h.incident_id, h.channel_id FROM notification_history h JOIN incidents i ON i.id=h.incident_id
WHERE i.status IN ('open','acknowledged') AND h.status='sent'
  AND h.event_type IN ('incident.created','incident.reminder','incident.escalated')
UNION
SELECT o.incident_id, o.channel_id FROM notification_outbox o JOIN incidents i ON i.id=o.incident_id
WHERE i.status IN ('open','acknowledged') AND o.status='sent' AND o.channel_id IS NOT NULL
  AND o.event_type IN ('incident.created','incident.reminder','incident.escalated');
ALTER TABLE incidents ADD COLUMN alerted_severity TEXT COLLATE "C" NOT NULL DEFAULT '';
ALTER TABLE incidents ADD COLUMN severity_pending BIGINT NOT NULL DEFAULT 0;
-- v42 announced the opening severity just once. After the outbox expires,
-- the first severity change still records the original level in the timeline.
UPDATE incidents SET alerted_severity=COALESCE(
	(SELECT CASE WHEN payload IS JSON THEN payload::json->'incident'->>'severity' END
	 FROM notification_outbox
	 WHERE event_key='incident:' || incidents.id || ':created' LIMIT 1),
	(SELECT CASE
		WHEN message LIKE 'Severity changed from critical to %' THEN 'critical'
		WHEN message LIKE 'Severity changed from major to %' OR message LIKE 'Severity raised from major to %' THEN 'major'
		WHEN message LIKE 'Severity changed from minor to %' OR message LIKE 'Severity raised from minor to %' THEN 'minor'
		WHEN message LIKE 'Severity changed from warning to %' OR message LIKE 'Severity raised from warning to %' THEN 'warning'
	 END FROM incident_events
	 WHERE incident_id=incidents.id AND type='severity_changed' AND incidents.announcement_pending=0
	 ORDER BY id LIMIT 1),
	severity)
WHERE status='acknowledged' OR (status='open' AND announcement_pending=0);
DROP INDEX idx_incidents_pending;
CREATE INDEX idx_incidents_pending ON incidents(id)
WHERE status IN ('open','acknowledged') AND (announcement_pending=1 OR escalation_pending=1 OR severity_pending=1);
ALTER TABLE notification_channels ADD COLUMN min_severity TEXT COLLATE "C" NOT NULL DEFAULT 'warning';
