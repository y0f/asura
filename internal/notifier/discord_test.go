package notifier

import (
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestDiscordNamesTheMonitorState(t *testing.T) {
	for _, tt := range []struct{ event, severity, want string }{
		{storage.EventIncidentCreated, "critical", "**site** is down"},
		{storage.EventIncidentCreated, "warning", "**site** is degraded"},
		{storage.EventIncidentReminder, "critical", "**site** is still down"},
		{storage.EventIncidentReminder, "warning", "**site** is still degraded"},
	} {
		payload := &Payload{EventType: tt.event, Incident: &storage.Incident{MonitorName: "site", Severity: tt.severity}}
		if _, got, _ := formatDiscordEmbed(payload); !strings.HasPrefix(got, tt.want) {
			t.Errorf("%s %s: %q, want %q", tt.severity, tt.event, got, tt.want)
		}
	}
}
