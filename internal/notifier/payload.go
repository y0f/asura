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

// dedupKey groups the alerts of one incident at incident managers. Other alerts
// about a monitor are grouped by event, so that one does not hide another.
func (p *Payload) dedupKey() string {
	if p.Incident != nil {
		return fmt.Sprintf("asura-monitor-%d-incident-%d", p.Incident.MonitorID, p.Incident.ID)
	}
	if p.Monitor != nil {
		key := fmt.Sprintf("asura-monitor-%d-%s", p.Monitor.ID, p.EventType)
		if p.SLABudget != "" {
			key += "-" + p.SLABudget
		}
		return key
	}
	if p.MaintenanceID != 0 {
		return fmt.Sprintf("asura-maintenance-%d", p.MaintenanceID)
	}
	return "asura-" + p.EventType
}
