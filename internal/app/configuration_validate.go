package app

import (
	"fmt"
	"unicode/utf8"

	"github.com/y0f/asura/v4/internal/pageauth"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/validate"
)

// MaxConfigurationBytes bounds both JSON and multipart imports. The normal
// small request limit does not apply to these authenticated transfer routes.
const MaxConfigurationBytes int64 = 32 << 20

func validateImportedConfiguration(c *storage.ConfigurationSnapshot) error {
	if len(c.Monitors)+len(c.Groups)+len(c.Tags)+len(c.Proxies)+len(c.Channels)+len(c.EscalationPolicies)+len(c.Rotations)+len(c.Maintenance)+len(c.StatusPages)+len(c.Agents) > 100000 {
		return fmt.Errorf("configuration exceeds 100000 entities")
	}
	for _, m := range c.Monitors {
		if m == nil {
			return fmt.Errorf("monitor must not be null")
		}
		if err := validate.ValidateMonitor(m); err != nil {
			return fmt.Errorf("monitor %d: %w", m.ID, err)
		}
	}
	for _, g := range c.Groups {
		if g == nil {
			return fmt.Errorf("group must not be null")
		}
		// Earlier versions accepted a negative position.
		g.SortOrder = max(g.SortOrder, 0)
		if err := validate.ValidateMonitorGroup(g); err != nil {
			return fmt.Errorf("group %d: %w", g.ID, err)
		}
	}
	for _, tag := range c.Tags {
		if tag == nil {
			return fmt.Errorf("tag must not be null")
		}
		if err := validate.ValidateTag(tag); err != nil {
			return fmt.Errorf("tag %d: %w", tag.ID, err)
		}
	}
	for _, proxy := range c.Proxies {
		if proxy == nil {
			return fmt.Errorf("proxy must not be null")
		}
		if err := validate.ValidateProxy(proxy); err != nil {
			return fmt.Errorf("proxy %d: %w", proxy.ID, err)
		}
	}
	for _, ch := range c.Channels {
		if ch == nil {
			return fmt.Errorf("notification channel must not be null")
		}
		if err := validate.ValidateNotificationChannel(ch); err != nil {
			return fmt.Errorf("channel %d: invalid name, type, settings, events or minimum severity", ch.ID)
		}
	}
	for _, policy := range c.EscalationPolicies {
		if policy == nil {
			return fmt.Errorf("escalation policy must not be null")
		}
		if err := validate.ValidateEscalationPolicy(policy); err != nil {
			return fmt.Errorf("policy %d: %w", policy.ID, err)
		}
	}
	for _, r := range c.Rotations {
		if r == nil || validate.ValidateOnCallRotation(r) != nil || r.PeriodStartedAt.IsZero() || r.PeriodStartedAt.Year() < 1 || r.PeriodStartedAt.Year() > 9999 {
			return fmt.Errorf("rotation requires a valid name and period_started_at")
		}
	}
	for _, mw := range c.Maintenance {
		if mw == nil {
			return fmt.Errorf("maintenance window must not be null")
		}
		if err := validate.ValidateMaintenanceWindow(mw); err != nil {
			return fmt.Errorf("maintenance %d: %w", mw.ID, err)
		}
	}
	for _, p := range c.StatusPages {
		if p == nil {
			return fmt.Errorf("status page must not be null")
		}
		original := *p
		if err := validate.ValidateStatusPage(p, &original); err != nil {
			return fmt.Errorf("status page %d: %w", p.ID, err)
		}
		// Imported protection/branding must not silently change through slug
		// substitution or markup sanitization. Existing safe exports are stable.
		if p.Slug != original.Slug || p.CustomCSS != original.CustomCSS || p.CustomHeaderHTML != original.CustomHeaderHTML || p.AnalyticsScript != original.AnalyticsScript {
			return fmt.Errorf("status page %d contains an invalid slug or unsafe/noncanonical markup; save it through the status page editor first", p.ID)
		}
		if p.PasswordHash != "" && !pageauth.ValidHash(p.PasswordHash) {
			return fmt.Errorf("status page %d password_hash has an unsupported or invalid format", p.ID)
		}
	}
	for _, relation := range c.StatusPageMonitors {
		if utf8.RuneCountInString(relation.GroupName) > 255 {
			return fmt.Errorf("status page monitor group name exceeds 255 characters")
		}
	}
	for _, agent := range c.Agents {
		if err := validate.ValidateAgent(&storage.Agent{Name: agent.Name}); err != nil {
			return fmt.Errorf("agent declaration: %w", err)
		}
	}
	return nil
}
