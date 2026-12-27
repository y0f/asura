package notifier

import (
	"fmt"

	"github.com/y0f/asura/v4/internal/redact"
)

// redactPayload returns a copy safe to hand to any receiver: without monitor
// credentials, proxies, response bodies or incident diagnostics.
func redactPayload(p *Payload) *Payload {
	safe := *p
	if p.Incident != nil {
		inc := *p.Incident
		inc.Cause = redact.IncidentCause()
		safe.Incident = &inc
	}
	if safe.Monitor = redact.Monitor(p.Monitor); safe.Monitor != nil {
		safe.Monitor.ProxyURL = ""
	}
	safe.Change = redact.ContentChange(p.Change, false)
	return &safe
}

// dedupKey groups the alerts of one incident at incident managers.
func (p *Payload) dedupKey() string {
	if p.Incident != nil {
		return fmt.Sprintf("asura-monitor-%d-incident-%d", p.Incident.MonitorID, p.Incident.ID)
	}
	if p.Monitor != nil {
		return fmt.Sprintf("asura-monitor-%d", p.Monitor.ID)
	}
	if p.MaintenanceID != 0 {
		return fmt.Sprintf("asura-maintenance-%d", p.MaintenanceID)
	}
	return "asura-" + p.EventType
}
