package views

import (
	"strconv"
	"time"
)

// HeartbeatData contains display facts only, never enrollment credentials.
type HeartbeatData struct {
	LastPingAt *time.Time
	GraceSecs  int
}

func (p MonitorDetailParams) hasConfiguration() bool {
	return p.Monitor.HasSampledMetrics() || p.Monitor.ResendInterval > 0 || len(p.Tags) > 0 || p.Monitor.Description != ""
}

func (p MonitorFormParams) slaTargetValue() string {
	return strconv.FormatFloat(p.Monitor.SLATarget, 'f', -1, 64)
}

// keepsInactiveSLA reports whether the saved SLA target may stay on a passive
// monitor. An active monitor with a target must submit an explicit zero first.
func (p MonitorFormParams) keepsInactiveSLA() bool {
	return (p.Monitor.ID != 0 && !p.Monitor.HasSampledMetrics()) || p.Monitor.SLATarget == 0
}
