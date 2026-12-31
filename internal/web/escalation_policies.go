package web

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

func (h *Handler) EscalationPolicies(w http.ResponseWriter, r *http.Request) {
	h.renderEscalationPolicies(w, r, nil, views.Rejection{})
}

// renderEscalationPolicies lists the policies. A draft is a rejected
// submission, shown again in the form with the reason.
func (h *Handler) renderEscalationPolicies(w http.ResponseWriter, r *http.Request, draft *storage.EscalationPolicy, rejected views.Rejection) {
	policies, err := h.store.ListEscalationPolicies(r.Context())
	if err != nil {
		h.failRead(w, r, err, "failed to load escalation policies")
		return
	}
	channels, err := h.readableChannels(r)
	if err != nil {
		h.failRead(w, r, err, "failed to load notification channels")
		return
	}
	h.renderComponent(w, r, views.EscalationPolicyListPage(views.EscalationPolicyListParams{
		LayoutParams: h.newLayoutParams(w, r, "Escalation policies", "escalation-policies"),
		Policies:     policies,
		Channels:     channels,
		Draft:        draft,
		Rejection:    rejected,
	}))
}

func (h *Handler) EscalationPolicyCreate(w http.ResponseWriter, r *http.Request) {
	input, err := parseEscalationPolicyForm(r)
	if err == nil {
		_, err = h.app.Escalations.Create(r.Context(), actor(r), input)
	}
	if err != nil {
		h.rejectPolicy(w, r, 0, input, err)
		return
	}
	h.done(w, r, "Escalation policy created", "/escalation-policies")
}

func (h *Handler) EscalationPolicyUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	input, err := parseEscalationPolicyForm(r)
	if err == nil {
		_, err = h.app.Escalations.Update(r.Context(), actor(r), id, input)
	}
	if err != nil {
		h.rejectPolicy(w, r, id, input, err)
		return
	}
	h.done(w, r, "Escalation policy updated", "/escalation-policies")
}

func (h *Handler) EscalationPolicyDelete(w http.ResponseWriter, r *http.Request) {
	h.remove(w, r, h.app.Escalations.Delete, "Escalation policy deleted", "/escalation-policies")
}

// rejectPolicy shows an invalid submission again, so that it can be corrected.
func (h *Handler) rejectPolicy(w http.ResponseWriter, r *http.Request, id int64, input app.EscalationPolicyInput, err error) {
	if input.Name == nil || !h.correctable(r, "/escalation-policies", err) {
		h.fail(w, r, err)
		return
	}
	draft := &storage.EscalationPolicy{
		ID: id, Name: *input.Name, Description: *input.Description,
		Enabled: *input.Enabled, Repeat: *input.Repeat,
	}
	if input.Steps != nil {
		draft.Steps = *input.Steps
	}
	h.renderEscalationPolicies(w, r, draft, stepRejection(err))
}

func parseEscalationPolicyForm(r *http.Request) (app.EscalationPolicyInput, error) {
	var input app.EscalationPolicyInput
	if err := parseForm(r); err != nil {
		return input, err
	}
	name, description := r.FormValue("name"), r.FormValue("description")
	enabled, repeat := r.FormValue("enabled") == "on", r.FormValue("repeat") == "on"
	input.Name, input.Description, input.Enabled, input.Repeat = &name, &description, &enabled, &repeat
	steps, err := escalationStepsForm(r)
	input.Steps = steps
	return input, err
}

// escalationStepsForm returns nil when the form has no step editor. It also
// returns the steps it rejects.
func escalationStepsForm(r *http.Request) (*[]*storage.EscalationPolicyStep, error) {
	minimums := r.Form["step_min_severity[]"]
	if len(minimums) == 0 && !r.Form.Has("steps_present") && !r.Form.Has("step_delay_minutes[]") && !r.Form.Has("step_channels[]") {
		return nil, nil
	}
	delays, channels := r.Form["step_delay_minutes[]"], r.Form["step_channels[]"]
	if len(delays) != len(channels) {
		return nil, app.InvalidInput("each escalation step must include a delay and channel selection")
	}
	if len(minimums) != 0 && len(minimums) != len(delays) {
		return nil, app.InvalidInput("each escalation step must include a minimum severity")
	}
	steps := make([]*storage.EscalationPolicyStep, len(delays))
	var rejected error
	for i, value := range delays {
		delay, err := strconv.Atoi(value)
		if err != nil {
			rejected = cmp.Or(rejected, app.InvalidInput(fmt.Sprintf("enter how many minutes step %d waits", i+1)))
		}
		ids := []int64{}
		if err := json.Unmarshal([]byte(channels[i]), &ids); err != nil {
			rejected = cmp.Or(rejected, app.InvalidInput(fmt.Sprintf("step %d has invalid channel IDs", i+1)))
		}
		minimum := "warning"
		if len(minimums) != 0 {
			minimum = minimums[i]
		}
		steps[i] = &storage.EscalationPolicyStep{DelayMinutes: delay, MinSeverity: minimum, NotificationChannelIDs: ids}
	}
	return &steps, rejected
}
