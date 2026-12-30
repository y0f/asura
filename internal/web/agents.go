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

// agentReveal holds an agent's new token between the POST and the redirected
// GET, so the token is shown exactly once and refreshing the page does not
// create a second agent or replace the token again.
type agentReveal struct {
	name      string
	token     string
	replaced  bool
	owner     string
	createdAt time.Time
}

const agentRevealTTL = 10 * time.Minute

func (h *Handler) storeAgentReveal(r *http.Request, a *storage.Agent, replaced bool) string {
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
	h.agentReveals[id] = agentReveal{name: a.Name, token: a.Token, replaced: replaced, owner: httputil.GetAPIKeyName(r.Context()), createdAt: time.Now()}
	return id
}

// takeAgentReveal returns and forgets a pending reveal. It only matches the
// API key that asked for the token, and only within agentRevealTTL.
func (h *Handler) takeAgentReveal(r *http.Request, id string) (agent *storage.Agent, replaced bool) {
	if id == "" {
		return nil, false
	}
	h.revealMu.Lock()
	defer h.revealMu.Unlock()
	v, ok := h.agentReveals[id]
	if !ok {
		return nil, false
	}
	delete(h.agentReveals, id)
	if time.Since(v.createdAt) > agentRevealTTL || v.owner != httputil.GetAPIKeyName(r.Context()) {
		return nil, false
	}
	return &storage.Agent{Name: v.name, Token: v.token}, v.replaced
}

func (h *Handler) Agents(w http.ResponseWriter, r *http.Request) {
	h.renderAgents(w, r, views.AgentListParams{})
}

// renderAgents lists the agents. params may hold an agent whose new token
// is shown once, or a rejected submission, shown again in its form.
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

	// Only now, so that a list that fails to load does not use up the token.
	if params.Revealed == nil {
		params.Revealed, params.Replaced = h.takeAgentReveal(r, r.URL.Query().Get("created"))
	}
	params.LayoutParams = h.newLayoutParams(w, r, "Agents", "agents")
	params.Agents, params.ServerURL = agents, h.cfg.ResolvedExternalURL()
	if params.Revealed != nil {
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
	h.revealAgent(w, r, agent, false)
}

func (h *Handler) AgentUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	agent := &storage.Agent{ID: id, Name: r.FormValue("name"), Location: r.FormValue("location")}
	if err := h.app.Agents.Update(r.Context(), actor(r), agent); err != nil {
		h.rejectAgent(w, r, agent, err)
		return
	}
	h.done(w, r, "Agent updated", "/agents")
}

func (h *Handler) AgentReplaceToken(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	agent, err := h.app.Agents.ReplaceToken(r.Context(), actor(r), id)
	if err != nil {
		h.failOn(w, r, "/agents", err)
		return
	}
	h.revealAgent(w, r, agent, true)
}

// revealAgent shows the new token of agent once.
func (h *Handler) revealAgent(w http.ResponseWriter, r *http.Request, agent *storage.Agent, replaced bool) {
	if !actor(r).Can("agents.read") {
		h.renderAgents(w, r, views.AgentListParams{Revealed: agent, Replaced: replaced})
		return
	}
	if id := h.storeAgentReveal(r, agent, replaced); id != "" {
		h.redirect(w, r, "/agents?created="+id)
		return
	}
	h.setError(w, "The token could not be shown. Replace it to get another one.")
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
