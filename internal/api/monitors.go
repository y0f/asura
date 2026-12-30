package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/validate"
)

const monitorMissing = "monitor not found"

// monitorAlias avoids JSON recursion when wrapping storage.Monitor in a DTO.
type monitorAlias storage.Monitor

// monitorCreateRequest decodes a monitor plus an optional enabled flag so an
// explicit enabled=false is honored and an absent field defaults to true.
type monitorCreateRequest struct {
	monitorAlias
	Enabled *bool `json:"enabled"`
}

type monitorUpdateRequest struct {
	monitorAlias
	Enabled                      *bool    `json:"enabled"`
	ClearSecrets                 []string `json:"clear_secrets"`
	fields                       storage.MonitorRelationChanges
	agentIDsSet, agentEnabledSet bool
}

func (req *monitorUpdateRequest) UnmarshalJSON(data []byte) error {
	type plain monitorUpdateRequest
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode((*plain)(req)); err != nil {
		return err
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil {
		return err
	}
	fields := make(map[string]json.RawMessage, len(members))
	for name, value := range members {
		fields[strings.ToLower(name)] = value // the decoder ignores case too
	}
	req.fields = storage.MonitorRelationChanges{
		Group: fields["group_id"] != nil, Proxy: fields["proxy_id"] != nil,
		EscalationPolicy: fields["escalation_policy_id"] != nil,
		Notifications:    fields["notification_channel_ids"] != nil, Tags: fields["monitor_tags"] != nil,
		Agents: fields["agent_ids"] != nil || fields["agent_enabled"] != nil, Enabled: req.Enabled != nil,
	}
	req.agentIDsSet, req.agentEnabledSet = fields["agent_ids"] != nil, fields["agent_enabled"] != nil
	return nil
}

// update converts the request into the edit the service applies.
func (req *monitorUpdateRequest) update() app.MonitorUpdate {
	return app.MonitorUpdate{
		Monitor:      storage.Monitor(req.monitorAlias),
		Relations:    req.fields,
		ClearSecrets: req.ClearSecrets,
		Complete:     req.complete,
	}
}

func (req *monitorUpdateRequest) complete(candidate, current *storage.Monitor) error {
	if !req.agentIDsSet {
		candidate.AgentIDs = current.AgentIDs
	}
	if !req.agentEnabledSet {
		candidate.AgentEnabled = current.AgentEnabled && (!req.agentIDsSet || len(candidate.AgentIDs) > 0)
	}
	if req.Enabled != nil {
		candidate.Enabled = *req.Enabled
	}
	return nil
}

func (h *Handler) ListMonitors(w http.ResponseWriter, r *http.Request) {
	q := httputil.NewQuery(r)
	page := q.Pagination()
	filter, err := monitorListFilter(q, actor(r))
	if err != nil {
		httputil.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	result, err := h.store.ListMonitors(r.Context(), filter, page)
	if err == nil {
		result, err = httputil.ProjectPage(result, func(m *storage.Monitor) *storage.Monitor {
			return monitorReadResponse(r, m)
		})
	}
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list monitors"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, result)
}

func monitorListFilter(q *httputil.Query, caller app.Actor) (storage.MonitorListFilter, error) {
	f := storage.MonitorListFilter{
		Access:  caller.MonitorAccess("monitors.read"),
		Type:    q.String("type"),
		Search:  strings.TrimSpace(q.String("q")),
		Status:  q.OneOf("status", "up", "down", "degraded", "paused", "pending"),
		Sort:    q.OneOf("sort", "name", "status", "last_check", "response_time"),
		GroupID: q.ID("group"),
		TagID:   q.ID("tag"),
	}
	if f.Type != "" && !validate.ValidMonitorTypes[f.Type] {
		return f, fmt.Errorf("type must be a valid monitor type")
	}
	if utf8.RuneCountInString(f.Search) > 255 {
		return f, fmt.Errorf("q must be at most 255 characters")
	}
	return f, q.Err()
}

func (h *Handler) GetMonitor(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	m, err := h.loadMonitor(r, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if m.Type != "heartbeat" {
		httputil.WriteJSON(w, http.StatusOK, monitorReadResponse(r, m))
		return
	}
	heartbeat, err := h.store.GetHeartbeatByMonitorID(r.Context(), id, actor(r).MonitorAccess("monitors.read")...)
	if err != nil {
		h.fail(w, r, app.StoreError(err, monitorMissing, "failed to load heartbeat"))
		return
	}
	// Storage returns a credential hash, never the original bearer token.
	heartbeat.Token = ""
	httputil.WriteJSON(w, http.StatusOK, map[string]any{"monitor": monitorReadResponse(r, m), "heartbeat": heartbeat})
}

// loadMonitor reads a monitor with its relationships.
func (h *Handler) loadMonitor(r *http.Request, id int64) (*storage.Monitor, error) {
	ctx, access := r.Context(), actor(r).MonitorAccess("monitors.read")
	m, err := h.store.GetMonitor(ctx, id, access...)
	if err != nil {
		return nil, app.StoreError(err, monitorMissing, "failed to get monitor")
	}
	if m.NotificationChannelIDs, err = h.store.GetMonitorNotificationChannelIDs(ctx, id, access...); err == nil {
		if m.MonitorTags, err = h.store.GetMonitorTags(ctx, id, access...); err == nil {
			m.AgentIDs, err = h.store.GetMonitorAgentIDs(ctx, id, access...)
		}
	}
	if err != nil {
		return nil, app.StoreError(err, monitorMissing, "failed to load monitor assignments")
	}
	return m, nil
}

func (h *Handler) CreateMonitor(w http.ResponseWriter, r *http.Request) {
	var req monitorCreateRequest
	if !h.decode(w, r, &req) {
		return
	}
	m := storage.Monitor(req.monitorAlias)
	m.Enabled = req.Enabled == nil || *req.Enabled
	heartbeat, err := h.app.Monitors.Create(r.Context(), actor(r), &m)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeCreatedMonitor(w, r, &m, heartbeat)
}

func (h *Handler) CloneMonitor(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	clone, heartbeat, err := h.app.Monitors.Clone(r.Context(), actor(r), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeCreatedMonitor(w, r, clone, heartbeat)
}

func (h *Handler) UpdateMonitor(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req monitorUpdateRequest
	if !h.decode(w, r, &req) {
		return
	}
	m, err := h.app.Monitors.Update(r.Context(), actor(r), id, req.update())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httputil.WriteJSON(w, http.StatusOK, monitorResponse(r, m))
}

func (h *Handler) DeleteMonitor(w http.ResponseWriter, r *http.Request) {
	h.monitorAction(w, r, "deleted", h.app.Monitors.Delete)
}

func (h *Handler) PauseMonitor(w http.ResponseWriter, r *http.Request) {
	h.monitorAction(w, r, "paused", h.app.Monitors.Pause)
}

func (h *Handler) ResumeMonitor(w http.ResponseWriter, r *http.Request) {
	h.monitorAction(w, r, "resumed", h.app.Monitors.Resume)
}

func (h *Handler) monitorAction(w http.ResponseWriter, r *http.Request, status string, action func(context.Context, app.Actor, int64) error) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := action(r.Context(), actor(r), id); err != nil {
		h.fail(w, r, err)
		return
	}
	writeStatus(w, status)
}

func (h *Handler) ReplaceHeartbeatToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	token, err := h.app.Monitors.ReplaceHeartbeatToken(r.Context(), actor(r), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{"monitor_id": id, "token": token})
}

func (h *Handler) SetManualStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	if !h.decode(w, r, &req) {
		return
	}
	if err := h.app.Monitors.SetStatus(r.Context(), actor(r), id, req.Status, req.Message); err != nil {
		h.fail(w, r, err)
		return
	}
	writeStatus(w, req.Status)
}

func (h *Handler) BulkMonitors(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action  string  `json:"action"`
		IDs     []int64 `json:"ids"`
		GroupID *int64  `json:"group_id,omitempty"`
	}
	if !h.decode(w, r, &req) {
		return
	}
	affected, err := h.app.Monitors.Bulk(r.Context(), actor(r), app.MonitorBulk{Action: req.Action, IDs: req.IDs, GroupID: req.GroupID})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{"status": req.Action, "affected": affected})
}

func (h *Handler) ListChecks(w http.ResponseWriter, r *http.Request) {
	h.listMonitorHistory(w, r, "failed to list checks", func(ctx context.Context, id int64, page storage.Pagination, access []storage.MonitorAccess, diagnostics bool) (*storage.PaginatedResult, error) {
		read := h.store.ListCheckSummaries
		if diagnostics {
			read = h.store.ListCheckResults
		}
		result, err := read(ctx, id, page, access...)
		if err != nil {
			return nil, err
		}
		return httputil.CheckResultsResponse(ctx, result, diagnostics)
	})
}

func (h *Handler) ListChanges(w http.ResponseWriter, r *http.Request) {
	h.listMonitorHistory(w, r, "failed to list changes", func(ctx context.Context, id int64, page storage.Pagination, access []storage.MonitorAccess, diagnostics bool) (*storage.PaginatedResult, error) {
		read := h.store.ListContentChangeSummaries
		if diagnostics {
			read = h.store.ListContentChanges
		}
		result, err := read(ctx, id, page, access...)
		if err != nil {
			return nil, err
		}
		return httputil.ContentChangesResponse(result, diagnostics)
	})
}

type monitorHistoryReader func(ctx context.Context, id int64, page storage.Pagination, access []storage.MonitorAccess, diagnostics bool) (*storage.PaginatedResult, error)

func (h *Handler) listMonitorHistory(w http.ResponseWriter, r *http.Request, failure string, read monitorHistoryReader) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	q := httputil.NewQuery(r)
	page := q.Pagination()
	if err := q.Err(); err != nil {
		httputil.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	m, ok := h.requireMonitor(w, r, id, "monitors.read")
	if !ok {
		return
	}
	access, diagnostics := httputil.DiagnosticReadAccess(r.Context(), "monitors.read", m.ID, m.GroupID)
	result, err := read(r.Context(), id, page, access, diagnostics)
	if err != nil {
		h.fail(w, r, app.StoreError(err, monitorMissing, failure))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, result)
}

// requireMonitor is shared by monitor-owned read endpoints. Collection queries
// and mutations also receive their own filters so authorization is applied to
// counts and writes, not only to this preliminary lookup.
func (h *Handler) requireMonitor(w http.ResponseWriter, r *http.Request, id int64, actions ...string) (*storage.Monitor, bool) {
	m, err := h.store.GetMonitor(r.Context(), id, actor(r).MonitorAccess(actions...)...)
	if err != nil {
		h.fail(w, r, app.StoreError(err, monitorMissing, "failed to load monitor"))
		return nil, false
	}
	return m, true
}

func writeCreatedMonitor(w http.ResponseWriter, r *http.Request, m *storage.Monitor, heartbeat *storage.Heartbeat) {
	response := monitorResponse(r, m)
	if heartbeat != nil {
		response = map[string]any{"monitor": response, "heartbeat": heartbeat}
	}
	httputil.WriteJSON(w, http.StatusCreated, response)
}

// monitorResponse does not turn a write-only grant into a read grant.
func monitorResponse(r *http.Request, m *storage.Monitor) any {
	if !actor(r).Key.AllowsMonitor("monitors.read", m.ID, m.GroupID) {
		return map[string]int64{"id": m.ID}
	}
	return monitorReadResponse(r, m)
}

func monitorReadResponse(r *http.Request, m *storage.Monitor) *storage.Monitor {
	response := httputil.MonitorReadResponse(r.Context(), m)
	if response != nil && !actor(r).Can("tags.read") {
		response.MonitorTags = make([]storage.MonitorTag, len(m.MonitorTags))
		for i, tag := range m.MonitorTags {
			response.MonitorTags[i].TagID = tag.TagID
		}
	}
	return response
}
