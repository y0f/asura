package api

import (
	"net/http"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

// escalationResponse always carries steps, which the stored form omits when
// there are none.
type escalationResponse struct {
	*storage.EscalationPolicy
	Steps []*storage.EscalationPolicyStep `json:"steps"`
}

func newEscalationResponse(policy *storage.EscalationPolicy) escalationResponse {
	return escalationResponse{policy, nonNil(policy.Steps)}
}

func escalationResponses(policies []*storage.EscalationPolicy) []escalationResponse {
	responses := make([]escalationResponse, len(policies))
	for i, policy := range policies {
		responses[i] = newEscalationResponse(policy)
	}
	return responses
}

func (h *Handler) ListEscalationPolicies(w http.ResponseWriter, r *http.Request) {
	policies, err := h.store.ListEscalationPolicies(r.Context())
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to list escalation policies"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, listing(escalationResponses(policies)))
}

func (h *Handler) GetEscalationPolicy(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	policy, err := h.store.GetEscalationPolicy(r.Context(), id)
	if err != nil {
		h.fail(w, r, app.StoreError(err, "escalation policy not found", "failed to get escalation policy"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, newEscalationResponse(policy))
}

func (h *Handler) CreateEscalationPolicy(w http.ResponseWriter, r *http.Request) {
	var input app.EscalationPolicyInput
	if !h.decode(w, r, &input) {
		return
	}
	policy, err := h.app.Escalations.Create(r.Context(), actor(r), input)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeSaved(w, http.StatusCreated, actor(r).Can("escalation_policies.read"), policy.ID, newEscalationResponse(policy))
}

func (h *Handler) UpdateEscalationPolicy(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var input app.EscalationPolicyInput
	if !h.decode(w, r, &input) {
		return
	}
	policy, err := h.app.Escalations.Update(r.Context(), actor(r), id, input)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeSaved(w, http.StatusOK, actor(r).Can("escalation_policies.read"), policy.ID, newEscalationResponse(policy))
}

func (h *Handler) DeleteEscalationPolicy(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.app.Escalations.Delete(r.Context(), actor(r), id); err != nil {
		h.fail(w, r, err)
		return
	}
	writeStatus(w, "deleted")
}
