package monitor

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/y0f/asura/v4/internal/assertion"
	"github.com/y0f/asura/v4/internal/checker"
	"github.com/y0f/asura/v4/internal/storage"
)

// A monitor can be checked from several locations: the local worker and any
// number of remote agents. Each location keeps its own consecutive
// fail/success streak, so one location cannot reset another's streak and make
// the monitor flap. The persisted monitor_status holds the aggregate:
//
//   - the monitor is not up while any fresh location reports a failure; its
//     status is the worst one reported and ConsecFails the longest failing
//     streak, so a regional outage still reaches the failure threshold;
//   - it is up once every fresh location reports up, with ConsecSuccesses the
//     shortest success streak, so recovery waits for all locations.
//
// Locations that stopped reporting are dropped after sourceStaleAfter.

const localSource = "local"

type sourceState struct {
	status    string
	message   string
	fails     int
	successes int
	at        time.Time // when the result was processed
}

type monitorSources map[string]*sourceState

func agentSource(id int64) string { return "agent:" + strconv.FormatInt(id, 10) }

// sourceStaleAfter includes the timeout, as a location is not silent while its
// check still runs.
func sourceStaleAfter(mon *storage.Monitor) time.Duration {
	d := 3 * time.Duration(mon.Interval) * time.Second
	return max(d, 2*time.Minute) + time.Duration(mon.Timeout)*time.Second
}

func statusSeverity(status string) int {
	switch status {
	case "up":
		return 0
	case "degraded":
		return 1
	default:
		return 2
	}
}

// lastSourceResult returns when source checked the newest result applied from
// it, or the zero time. A result not checked after that must not drive the
// monitor's status. Only results of the same location are compared: others say
// nothing about the order of this one's observations, and a result that took
// long to arrive (an agent posting at the end of a long cycle) is still news.
// The caller must hold the monitor's status lock.
func (p *Pipeline) lastSourceResult(mon *storage.Monitor, source string) time.Time {
	if revision, ok := p.sourceRevision.Load(mon.ID); !ok || revision.(int64) != mon.ConfigRevision {
		return time.Time{}
	}
	checkedAt, _ := p.sourceCheckedAt.Load(mon.ID)
	times, _ := checkedAt.(map[string]time.Time)
	return times[source]
}

type preparedSourceResult struct {
	sources   monitorSources
	checkedAt map[string]time.Time
	inherited time.Time // when an outage seen by forgotten locations was taken over
	message   string
}

// prepareSourceResult computes the next aggregate without publishing cache
// changes. The caller holds the monitor lock and commits this preparation only
// after its database transaction succeeds. A new revision discards observations
// and ordering from old configurations, including revoked agent assignments.
func (p *Pipeline) prepareSourceResult(mon *storage.Monitor, status *storage.MonitorStatus, source, result, message string, checkedAt, now time.Time) preparedSourceResult {
	prepared := preparedSourceResult{sources: monitorSources{}, checkedAt: map[string]time.Time{}, message: message}
	if status.Status == "down" || status.Status == "degraded" {
		prepared.inherited = now
	}
	if revision, ok := p.sourceRevision.Load(mon.ID); ok && revision.(int64) == mon.ConfigRevision {
		if v, ok := p.sources.Load(mon.ID); ok {
			prepared.sources = maps.Clone(v.(monitorSources))
		}
		if v, ok := p.sourceCheckedAt.Load(mon.ID); ok {
			prepared.checkedAt = maps.Clone(v.(map[string]time.Time))
		}
		if v, ok := p.sourceInherited.Load(mon.ID); ok {
			prepared.inherited = v.(time.Time)
		}
	}
	if checkedAt.After(prepared.checkedAt[source]) {
		prepared.checkedAt[source] = checkedAt
	}
	srcs := prepared.sources

	stale := sourceStaleAfter(mon)
	for k, s := range srcs {
		if k != source && now.Sub(s.at) > stale {
			delete(srcs, k)
		}
	}

	st := srcs[source]
	if st == nil {
		st = &sourceState{}
		if len(srcs) == 0 {
			// First location seen since startup (or all others went stale):
			// continue from the persisted streak.
			st.fails, st.successes = status.ConsecFails, status.ConsecSuccesses
		}
	} else {
		copy := *st
		st = &copy
	}
	srcs[source] = st
	st.status, st.message, st.at = result, message, now
	if result == "up" {
		st.successes++
		st.fails = 0
	} else {
		st.fails++
		st.successes = 0
	}

	var worst *sourceState
	minSuccesses := st.successes
	for _, s := range srcs {
		if s.status == "up" {
			minSuccesses = min(minSuccesses, s.successes)
			continue
		}
		if worst == nil || statusSeverity(s.status) > statusSeverity(worst.status) ||
			(s.status == worst.status && s.fails > worst.fails) {
			worst = s
		}
	}

	if worst == nil {
		status.Status = "up"
		status.ConsecSuccesses = minSuccesses
		status.ConsecFails = 0
		return prepared
	}
	maxFails := 0
	for _, s := range srcs {
		if s.status != "up" {
			maxFails = max(maxFails, s.fails)
		}
	}
	status.Status = worst.status
	status.ConsecFails = maxFails
	status.ConsecSuccesses = 0
	prepared.message = worst.message
	return prepared
}

func (p *Pipeline) commitSourceResult(mon *storage.Monitor, prepared preparedSourceResult) {
	p.sources.Store(mon.ID, prepared.sources)
	p.sourceCheckedAt.Store(mon.ID, prepared.checkedAt)
	p.sourceRevision.Store(mon.ID, mon.ConfigRevision)
	p.sourceInherited.Store(mon.ID, prepared.inherited)
}

// holdRecovery keeps status at previous when a restart or an edit made Asura
// forget which location saw the outage, until each of them has reported or had
// the time to. It reports whether it did.
func (p *Pipeline) holdRecovery(ctx context.Context, mon *storage.Monitor, previous, status *storage.MonitorStatus, prepared preparedSourceResult, now time.Time) (bool, error) {
	if previous.Status == "up" || status.Status != "up" || now.Sub(prepared.inherited) > sourceStaleAfter(mon) {
		return false, nil
	}
	waiting := prepared.sources[localSource] == nil
	if !waiting && mon.AgentEnabled {
		agents, err := p.store.GetMonitorAgentIDs(ctx, mon.ID)
		if err != nil {
			return false, err
		}
		waiting = slices.ContainsFunc(agents, func(id int64) bool { return prepared.sources[agentSource(id)] == nil })
	}
	if waiting {
		status.Status, status.ConsecFails, status.ConsecSuccesses = previous.Status, previous.ConsecFails, previous.ConsecSuccesses
	}
	return waiting, nil
}

// evaluateAgentResult applies assertions, upside_down and anomaly detection
// to a result reported by a remote agent, updating cr.Status and cr.Message.
func evaluateAgentResult(mon *storage.Monitor, cr *storage.CheckResult, status *storage.MonitorStatus) string {
	result := &checker.Result{
		Status:       cr.Status,
		ResponseTime: cr.ResponseTime,
		StatusCode:   cr.StatusCode,
		Message:      cr.Message,
	}
	hasDNSRecords := cr.DNSRecords != ""
	if hasDNSRecords {
		_ = json.Unmarshal([]byte(cr.DNSRecords), &result.DNSRecords)
	}

	finalStatus := applyUpsideDown(mon, evaluateAssertionSet(agentAssertions(mon.Assertions, hasDNSRecords), result), result)
	if finalStatus == "up" {
		if msg, ok := anomalyMessage(mon, status, result.ResponseTime); ok {
			finalStatus = "degraded"
			result.Message = msg
		}
	}

	cr.Status = finalStatus
	cr.Message = clipMessage(result.Message)
	return finalStatus
}

// agentEvaluable lists the assertion types whose inputs agents report. Agents
// send no body, headers or certificate expiry, and agents older than v1.3.1
// send no DNS records either.
var agentEvaluable = map[string]bool{
	"status_code":   true,
	"response_time": true,
	"dns_record":    true,
}

// agentAssertions reduces an assertion set to what can be evaluated from an
// agent result. Conditions an agent cannot evaluate are treated as passing,
// so a missing body never fails a check on its own. dns_record conditions are
// only evaluated when the agent reported records (hasDNSRecords).
func agentAssertions(raw json.RawMessage, hasDNSRecords bool) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var cs assertion.ConditionSet
	if err := json.Unmarshal(raw, &cs); err != nil {
		return nil
	}

	var groups []assertion.ConditionGroup
	for _, g := range cs.Groups {
		var conds []assertion.Assertion
		passes := len(g.Conditions) == 0
		for _, c := range g.Conditions {
			if agentEvaluable[c.Type] && (c.Type != "dns_record" || hasDNSRecords) {
				conds = append(conds, c)
			} else if g.Operator == "or" {
				passes = true
			}
		}
		if passes || len(conds) == 0 {
			// The group passes regardless of the evaluable conditions.
			if cs.Operator == "or" {
				return nil
			}
			continue
		}
		g.Conditions = conds
		groups = append(groups, g)
	}
	if len(groups) == 0 {
		return nil
	}
	cs.Groups = groups
	out, err := json.Marshal(cs)
	if err != nil {
		return nil
	}
	return out
}
