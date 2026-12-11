package web

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

// agentReveal holds a newly created agent's token between the create POST and
// the redirected GET, so the token is shown exactly once and refreshing the
// page does not resubmit the form and create a second agent.
type agentReveal struct {
	name      string
	token     string
	owner     string
	createdAt time.Time
}

const agentRevealTTL = 10 * time.Minute

func (h *Handler) storeAgentReveal(r *http.Request, a *storage.Agent) string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	id := hex.EncodeToString(b)
	h.revealMu.Lock()
	defer h.revealMu.Unlock()
	if h.agentReveals == nil {
		h.agentReveals = make(map[string]agentReveal)
	}
	for k, v := range h.agentReveals {
		if time.Since(v.createdAt) > agentRevealTTL {
			delete(h.agentReveals, k)
		}
	}
	h.agentReveals[id] = agentReveal{name: a.Name, token: a.Token, owner: httputil.GetAPIKeyName(r.Context()), createdAt: time.Now()}
	return id
}

// takeAgentReveal returns and forgets a pending reveal. It only matches the
// API key that created the agent, and only within agentRevealTTL.
func (h *Handler) takeAgentReveal(r *http.Request, id string) *storage.Agent {
	if id == "" {
		return nil
	}
	h.revealMu.Lock()
	defer h.revealMu.Unlock()
	v, ok := h.agentReveals[id]
	if !ok {
		return nil
	}
	delete(h.agentReveals, id)
	if time.Since(v.createdAt) > agentRevealTTL || v.owner != httputil.GetAPIKeyName(r.Context()) {
		return nil
	}
	return &storage.Agent{Name: v.name, Token: v.token}
}

func (h *Handler) Agents(w http.ResponseWriter, r *http.Request) {
	h.renderAgents(w, r, views.AgentListParams{Created: h.takeAgentReveal(r, r.URL.Query().Get("created"))})
}

// renderAgents lists the agents. params may hold a new agent, whose token is
// shown once, or a rejected submission, shown again in its form.
func (h *Handler) renderAgents(w http.ResponseWriter, r *http.Request, params views.AgentListParams) {
	var agents []*storage.Agent
	if actor(r).Can("agents.read") {
		var err error
		agents, err = h.store.ListAgents(r.Context())
		if err != nil {
			h.failRead(w, r, err, "failed to load agents")
			return
		}
	}

	params.LayoutParams = h.newLayoutParams(w, r, "Agents", "agents")
	params.Agents, params.ServerURL = agents, h.cfg.ResolvedExternalURL()
	if params.Created != nil {
		w.Header().Set("Cache-Control", "no-store")
	}
	h.renderComponent(w, r, views.AgentListPage(params))
}

func (h *Handler) AgentCreate(w http.ResponseWriter, r *http.Request) {
	agent := &storage.Agent{Name: r.FormValue("name"), Location: r.FormValue("location")}
	if err := h.app.Agents.Create(r.Context(), actor(r), agent); err != nil {
		h.rejectAgent(w, r, agent, err)
		return
	}
	if !actor(r).Can("agents.read") {
		h.renderAgents(w, r, views.AgentListParams{Created: agent})
		return
	}
	if id := h.storeAgentReveal(r, agent); id != "" {
		h.redirect(w, r, "/agents?created="+id)
		return
	}
	h.setError(w, "Agent created, but its token could not be shown. Delete it and create it again.")
	h.redirect(w, r, "/agents")
}

// rejectAgent shows an invalid submission again, so that it can be corrected.
func (h *Handler) rejectAgent(w http.ResponseWriter, r *http.Request, agent *storage.Agent, err error) {
	if !h.correctable(r, "/agents", err) {
		h.failOn(w, r, "/agents", err)
		return
	}
	h.renderAgents(w, r, views.AgentListParams{Draft: agent, Rejection: rejection(err)})
}

func (h *Handler) AgentDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	disabled, err := h.app.Agents.Delete(r.Context(), actor(r), id)
	if err != nil {
		h.failOn(w, r, "/agents", err)
		return
	}
	message := "Agent deleted"
	if len(disabled) > 0 {
		message = fmt.Sprintf("Agent deleted. %s assigned only to it, so no agent checks them now.", views.Count(int64(len(disabled)), "monitor was", "monitors were"))
	}
	h.done(w, r, message, "/agents")
}
