package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

const agentOnlineWindow = 2 * time.Minute

func (h *Handler) ListAgents(w http.ResponseWriter, r *http.Request) {
	agents, err := h.store.ListAgents(r.Context())
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list agents"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, listing(agents))
}

func (h *Handler) CreateAgent(w http.ResponseWriter, r *http.Request) {
	var agent storage.Agent
	if !h.decode(w, r, &agent) {
		return
	}
	if err := h.app.Agents.Create(r.Context(), actor(r), &agent); err != nil {
		h.fail(w, r, err)
		return
	}
	writeAgentToken(w, http.StatusCreated, &agent)
}

func (h *Handler) UpdateAgent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var agent storage.Agent
	if !h.decode(w, r, &agent) {
		return
	}
	agent.ID = id
	if err := h.app.Agents.Update(r.Context(), actor(r), &agent); err != nil {
		h.fail(w, r, err)
		return
	}
	writeSaved(w, http.StatusOK, actor(r).Can("agents.read"), id, agent)
}

func (h *Handler) ReplaceAgentToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	agent, err := h.app.Agents.ReplaceToken(r.Context(), actor(r), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeAgentToken(w, http.StatusOK, agent)
}

func writeAgentToken(w http.ResponseWriter, status int, agent *storage.Agent) {
	httputil.WriteJSON(w, status, map[string]any{"id": agent.ID, "name": agent.Name, "token": agent.Token})
}

func (h *Handler) DeleteAgentAPI(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	disabled, err := h.app.Agents.Delete(r.Context(), actor(r), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{"status": "deleted", "agent_disabled_monitor_ids": nonNil(disabled)})
}

type agentStatus struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Location string `json:"location"`
	Online   bool   `json:"online"`
	LastSeen string `json:"last_seen,omitempty"`
}

func agentOnline(agent *storage.Agent, now time.Time) bool {
	return agent.LastHeartbeat != nil && now.Sub(*agent.LastHeartbeat) < agentOnlineWindow
}

func (h *Handler) AgentHealthAPI(w http.ResponseWriter, r *http.Request) {
	agents, err := h.store.ListAgents(r.Context())
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list agents"))
		return
	}
	now := time.Now().UTC()
	statuses := make([]agentStatus, 0, len(agents))
	for _, agent := range agents {
		status := agentStatus{ID: agent.ID, Name: agent.Name, Location: agent.Location, Online: agentOnline(agent, now)}
		if agent.LastHeartbeat != nil {
			status.LastSeen = fmt.Sprintf("%ds ago", int(now.Sub(*agent.LastHeartbeat).Seconds()))
		}
		statuses = append(statuses, status)
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{"agents": statuses})
}
