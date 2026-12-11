package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

var agentEligibleTypes = map[string]bool{
	"http": true, "http_multi": true, "tcp": true, "dns": true, "icmp": true,
	"tls": true, "websocket": true, "domain": true,
	"grpc": true, "mqtt": true, "smtp": true, "ssh": true,
	"redis": true, "postgresql": true, "udp": true,
}

var validCheckStatuses = map[string]bool{
	"up": true, "down": true, "degraded": true,
}

const (
	agentResultMaxBody = 10 << 20 // 10MB
	maxAgentHash       = 128
	maxAgentDNSRecords = 64 << 10
	maxStatusCode      = 999
)

func (h *Handler) AgentAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("X-Agent-Token")
		if token == "" {
			httputil.WriteError(w, http.StatusUnauthorized, "missing agent token")
			return
		}
		agent, err := h.store.GetAgentByToken(r.Context(), token)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httputil.WriteError(w, http.StatusUnauthorized, "invalid agent token")
				return
			}
			h.fail(w, r, app.StoreError(err, "", "agent auth failed"))
			return
		}
		if !agent.Enabled {
			httputil.WriteError(w, http.StatusForbidden, "agent is disabled")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), agentCtxKey{}, agent)))
	})
}

type agentCtxKey struct{}

// requestAgent returns the agent AgentAuth admitted.
func requestAgent(r *http.Request) *storage.Agent {
	return r.Context().Value(agentCtxKey{}).(*storage.Agent)
}

func (h *Handler) AgentGetJobs(w http.ResponseWriter, r *http.Request) {
	agent := requestAgent(r)

	h.agentSeen(r.Context(), agent)
	jobs, err := h.store.ListAgentJobs(r.Context(), agent.ID)
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list jobs"))
		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"agent_id": agent.ID,
		"jobs":     nonNil(jobs),
	})
}

type agentResultRequest struct {
	ConfigRevision  int64  `json:"config_revision"`
	MonitorID       int64  `json:"monitor_id"`
	Status          string `json:"status"`
	ResponseTime    int64  `json:"response_time"`
	StatusCode      int    `json:"status_code"`
	Message         string `json:"message"`
	BodyHash        string `json:"body_hash"`
	CertFingerprint string `json:"cert_fingerprint"`
	DNSRecords      string `json:"dns_records"`
	// CheckedAt is when the agent ran the check. Optional; results are
	// batched per cycle, so the receive time can be minutes later.
	CheckedAt *time.Time `json:"checked_at,omitempty"`
}

func (res agentResultRequest) valid() bool {
	return res.MonitorID > 0 && res.ConfigRevision > 0 && validCheckStatuses[res.Status] &&
		res.ResponseTime >= 0 && res.ResponseTime <= storage.MaxResponseTime && res.StatusCode >= 0 && res.StatusCode <= maxStatusCode &&
		len(res.BodyHash) <= maxAgentHash && len(res.CertFingerprint) <= maxAgentHash && len(res.DNSRecords) <= maxAgentDNSRecords
}

// agentResultMonitor rejects obsolete jobs before evaluation. The persistence
// transaction repeats revision, enabled, type, settings and authenticated-agent
// assignment checks, so edits or revocations after this lookup cannot admit data.
func (h *Handler) agentResultMonitor(ctx context.Context, res agentResultRequest) (*storage.Monitor, error) {
	mon, err := h.store.GetMonitor(ctx, res.MonitorID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, storage.ErrStaleMonitorCheck
	}
	if err != nil {
		return nil, err
	}
	if mon == nil || mon.ConfigRevision != res.ConfigRevision || !mon.Enabled || !mon.AgentEnabled || !agentEligibleTypes[mon.Type] {
		return nil, storage.ErrStaleMonitorCheck
	}
	return mon, nil
}

// agentCheckedAt returns the reported checked_at, or the zero time (meaning
// "now", the receive time) when it is missing or in the future, so a skewed
// agent clock cannot make its later results look stale. The pipeline only
// drops a result checked before the newest one applied from the same agent.
func agentCheckedAt(reported *time.Time, now time.Time) time.Time {
	if reported == nil || reported.After(now) {
		return time.Time{}
	}
	return reported.UTC()
}

func (h *Handler) AgentPostResults(w http.ResponseWriter, r *http.Request) {
	agent := requestAgent(r)
	results, err := readAgentResults(w, r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.agentSeen(r.Context(), agent)

	now := time.Now().UTC()
	accepted, stale, failed := 0, 0, []int64{}
	posted := make(map[int64]bool)
	for _, result := range results {
		if !result.valid() || posted[result.MonitorID] {
			continue
		}
		posted[result.MonitorID] = true
		err := h.recordAgentResult(r.Context(), agent, result, now)
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, storage.ErrStaleMonitorCheck):
			stale++
		default:
			failed = append(failed, result.MonitorID)
			h.logger.Error("record agent check result", "agent_id", agent.ID, "monitor_id", result.MonitorID, "error", err)
		}
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"accepted": accepted,
		"rejected": len(results) - accepted,
		"stale":    stale,
		"failed":   len(failed),
		// The agent checks these again.
		"failed_monitors": failed,
		"agent":           agent.Name,
		"time":            now.Format(time.RFC3339),
	})
}

func readAgentResults(w http.ResponseWriter, r *http.Request) ([]agentResultRequest, error) {
	r.Body = http.MaxBytesReader(w, r.Body, agentResultMaxBody)
	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return nil, errBodyTooLarge
	}
	if err != nil {
		return nil, app.InvalidInput("invalid request body")
	}
	var results []agentResultRequest
	if err := json.Unmarshal(body, &results); err != nil {
		return nil, app.InvalidInput("invalid JSON: expected array of results")
	}
	return results, nil
}

// agentSeen marks the agent online. Posting results counts too: a long check
// cycle must not make an active agent look offline.
func (h *Handler) agentSeen(ctx context.Context, agent *storage.Agent) {
	if err := h.store.UpdateAgentHeartbeat(ctx, agent.ID); err != nil {
		h.logger.Error("update agent heartbeat", "error", err)
	}
}

// recordAgentResult hands the result to the pipeline, which evaluates it
// (assertions, upside_down, anomaly) before storing it. An older observation
// of the same configuration stays in history without changing status; an
// obsolete job is rejected.
func (h *Handler) recordAgentResult(ctx context.Context, agent *storage.Agent, result agentResultRequest, now time.Time) error {
	monitor, err := h.agentResultMonitor(ctx, result)
	if err != nil {
		return err
	}
	check := &storage.CheckResult{
		MonitorID:       result.MonitorID,
		Status:          result.Status,
		ResponseTime:    result.ResponseTime,
		StatusCode:      result.StatusCode,
		Message:         result.Message,
		BodyHash:        result.BodyHash,
		CertFingerprint: result.CertFingerprint,
		DNSRecords:      result.DNSRecords,
		AgentID:         &agent.ID,
		CreatedAt:       agentCheckedAt(result.CheckedAt, now),
	}
	if h.pipeline != nil {
		return h.pipeline.ProcessAgentResult(ctx, monitor, check)
	}
	return h.store.RecordMonitorCheck(ctx, monitor, check, nil, nil)
}
