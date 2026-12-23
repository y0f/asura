package views

import "github.com/y0f/asura/v4/internal/storage"

// shownIncidents is how many of the latest incidents a monitor's page lists.
// The chart marks the others too.
const shownIncidents = 10

// incidentStatus is the monitor status that opens an incident of this severity.
// Incidents do not store it.
func incidentStatus(inc *storage.Incident) string {
	switch inc.Severity {
	case "warning", "minor":
		return "degraded"
	default:
		return "down"
	}
}

type chartIncident struct {
	Start  int64  `json:"start"`
	End    int64  `json:"end,omitempty"` // missing while the incident is open
	Status string `json:"status"`
}

// chartIncidents is what monitor-chart.js needs to mark incidents, newest first.
func chartIncidents(incidents []*storage.Incident) string {
	marks := make([]chartIncident, len(incidents))
	for i, inc := range incidents {
		marks[i] = chartIncident{Start: inc.StartedAt.Unix(), Status: incidentStatus(inc)}
		if inc.ResolvedAt != nil {
			marks[i].End = inc.ResolvedAt.Unix()
		}
	}
	return ToJSON(marks)
}
