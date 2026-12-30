package views

import (
	"cmp"
	"strings"

	"github.com/y0f/asura/v4/internal/storage"
)

type checkHistoryColumns struct {
	Response, Code, Certificate bool
}

func (p MonitorDetailParams) historyColumns() checkHistoryColumns {
	var columns checkHistoryColumns
	for _, check := range p.checks() {
		if check.ObservationKind != storage.ObservationProbe {
			continue
		}
		columns.Response = true
		columns.Code = columns.Code || check.StatusCode != 0
		columns.Certificate = columns.Certificate || check.CertExpiry != nil
	}
	return columns
}

// changedLines leaves out the unchanged lines of a diff. Bodies that differ
// only in bytes that are not text have no other lines.
func changedLines(diff string) string {
	var changed []string
	for line := range strings.Lines(diff) {
		if !strings.HasPrefix(line, " ") {
			changed = append(changed, strings.TrimSpace(line))
		}
	}
	return cmp.Or(strings.Join(changed, " "), diff)
}

// checkSource says where a check ran. An agent's name needs agents.read.
func checkSource(check *storage.CheckResult) string {
	switch check.ObservationKind {
	case storage.ObservationProbe:
		switch {
		case check.AgentName != "":
			return check.AgentName
		case check.AgentID != nil:
			return "Agent"
		default:
			return "Server"
		}
	case storage.ObservationManual:
		return "Manual state"
	case storage.ObservationHeartbeat:
		return "Heartbeat state"
	default:
		return "Legacy observation"
	}
}
