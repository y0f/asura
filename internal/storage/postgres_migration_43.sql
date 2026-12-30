ALTER TABLE incidents ADD COLUMN alerted_severity TEXT COLLATE "C" NOT NULL DEFAULT '';
ALTER TABLE incidents ADD COLUMN severity_pending BIGINT NOT NULL DEFAULT 0;
UPDATE incidents SET alerted_severity=severity
WHERE status='acknowledged' OR (status='open' AND announcement_pending=0);
DROP INDEX idx_incidents_pending;
CREATE INDEX idx_incidents_pending ON incidents(id)
WHERE status IN ('open','acknowledged') AND (announcement_pending=1 OR escalation_pending=1 OR severity_pending=1);
ALTER TABLE notification_channels ADD COLUMN min_severity TEXT COLLATE "C" NOT NULL DEFAULT 'warning';
