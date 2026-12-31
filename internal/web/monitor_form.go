package web

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

func (h *Handler) MonitorForm(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("id") == "" {
		h.renderMonitorForm(w, r, "New monitor", monitorToFormData(nil))
		return
	}
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	m, ok := h.requireMonitor(w, r, id, "monitors.read", "monitors.update")
	if !ok {
		return
	}
	form, err := h.editMonitorForm(r, m)
	if err != nil {
		h.failRead(w, r, err, "failed to load monitor assignments")
		return
	}
	h.renderMonitorForm(w, r, "Edit "+m.Name, form)
}

func (h *Handler) editMonitorForm(r *http.Request, m *storage.Monitor) (*views.MonitorFormParams, error) {
	ctx, access := r.Context(), actor(r).MonitorAccess("monitors.read", "monitors.update")
	var err error
	if m.AgentIDs, err = h.store.GetMonitorAgentIDs(ctx, m.ID, access...); err != nil {
		return nil, err
	}
	if !m.AgentEnabled {
		m.AgentIDs = nil // the form selects only agents that are in use
	}
	form := storedMonitorFormData(m, actor(r).Key.AllowsMonitor("diagnostics.read", m.ID, m.GroupID))
	if form.SelectedChannelIDs, err = h.store.GetMonitorNotificationChannelIDs(ctx, m.ID, access...); err != nil {
		return nil, err
	}
	if actor(r).Can("tags.read") {
		form.SelectedTags, err = h.store.GetMonitorTags(ctx, m.ID, access...)
	}
	return form, err
}

// renderRejectedMonitor shows a rejected submission again with the reason, but
// without the credentials in it.
func (h *Handler) renderRejectedMonitor(w http.ResponseWriter, r *http.Request, title string, submitted *storage.Monitor, storedSecrets map[string]bool, rejected views.Rejection) {
	shown := *submitted
	var blanked []string
	if len(submitted.Settings) > 0 {
		shown.Settings, blanked = redact.Submitted(submitted.Settings)
	}
	if shown.Target = redact.SubmittedURL(submitted.Target); shown.Target != submitted.Target {
		blanked = append(blanked, "target")
	}
	form := monitorToFormData(&shown)
	form.SecretsStored = storedSecrets
	form.SelectedChannelIDs, form.SelectedTags = shown.NotificationChannelIDs, shown.MonitorTags
	if raw := r.FormValue("settings_json"); r.FormValue("settings_mode") == "json" {
		form.SettingsAsJSON = true
		switch {
		case !json.Valid([]byte(raw)):
			form.SettingsJSON, blanked = redact.SubmittedText(raw)
		case len(blanked) == 0:
			form.SettingsJSON = raw
		default:
			form.SettingsJSON = string(shown.Settings)
		}
	}
	if r.FormValue("assertions_mode") == "json" {
		form.ConditionsAsJSON = true
		form.AssertionsRaw = r.FormValue("assertions_json")
	}
	form.Rejection = rejected.Reenter(credentialNames(blanked))
	form.Rejection.Removals = r.Form["clear_secrets"]
	h.renderMonitorForm(w, r, title, form)
}

func (h *Handler) renderMonitorForm(w http.ResponseWriter, r *http.Request, title string, form *views.MonitorFormParams) {
	if err := h.loadMonitorFormChoices(r, form); err != nil {
		h.failRead(w, r, err, "failed to load monitor form")
		return
	}
	h.app.Monitors.ApplyDefaults(&form.Defaults)
	form.LayoutParams = h.newLayoutParams(w, r, title, "monitors")
	h.renderComponent(w, r, views.MonitorFormPage(*form))
}

func monitorRelationFields(r *http.Request) storage.MonitorRelationChanges {
	fields := r.Form["relation_fields"]
	return storage.MonitorRelationChanges{
		Group: r.Form.Has("group_id"), Proxy: r.Form.Has("proxy_id"), EscalationPolicy: r.Form.Has("escalation_policy_id"),
		Notifications: r.Form.Has("notification_channel_ids[]") || slices.Contains(fields, "notifications"),
		Tags:          r.Form.Has("tag_ids[]") || slices.Contains(fields, "tags"),
		Agents:        r.Form.Has("agent_ids[]") || slices.Contains(fields, "agents"),
	}
}

func validateMonitorRelationForm(r *http.Request) error {
	for _, name := range []string{"group_id", "proxy_id", "escalation_policy_id", "notification_channel_ids[]", "tag_ids[]", "agent_ids[]"} {
		for _, value := range r.Form[name] {
			if value == "" && (name == "group_id" || name == "proxy_id" || name == "escalation_policy_id") {
				continue
			}
			id, err := strconv.ParseInt(value, 10, 64)
			if err != nil || id <= 0 {
				return app.InvalidInput(name + " must contain positive IDs")
			}
		}
	}
	return nil
}

// Only load metadata needed by visible relationship selectors. Scoped creators
// without groups.read receive their configured destination IDs with neutral labels.
func (h *Handler) loadMonitorFormChoices(r *http.Request, fd *views.MonitorFormParams) error {
	key := actor(r).Key
	creating := fd.Monitor == nil || fd.Monitor.ID == 0
	canAssign := key.HasCapability("monitors.assign")
	if !creating {
		canAssign = key.AllowsMonitor("monitors.assign", fd.Monitor.ID, fd.Monitor.GroupID)
	}
	var err error
	if creating || canAssign {
		if key.HasPermission("groups.read") {
			fd.Groups, err = h.store.ListMonitorGroups(r.Context())
			if err != nil {
				return err
			}
		} else if creating {
			for _, id := range key.AccessFor("monitors.create").GroupIDs {
				fd.Groups = append(fd.Groups, &storage.MonitorGroup{ID: id, Name: fmt.Sprintf("Group #%d", id)})
			}
		}
	}
	if !canAssign {
		return nil
	}
	if key.HasPermission("notifications.read") {
		fd.NotificationChannels, err = h.store.ListNotificationChannels(r.Context())
		if err != nil {
			return err
		}
	}
	if key.HasPermission("proxies.read") {
		fd.Proxies, err = h.store.ListProxies(r.Context())
		if err != nil {
			return err
		}
	}
	if key.HasPermission("tags.read") {
		fd.AllTags, err = h.store.ListTags(r.Context())
		if err != nil {
			return err
		}
	}
	if key.HasPermission("escalation_policies.read") {
		fd.EscalationPolicies, err = h.store.ListEscalationPolicies(r.Context())
		if err != nil {
			return err
		}
	}
	if key.HasPermission("agents.read") {
		fd.Agents, err = h.store.ListAgents(r.Context())
		if err != nil {
			return err
		}
	}
	return nil
}

func parseMonitorForm(r *http.Request) *storage.Monitor {
	mon := &storage.Monitor{
		Name:               r.FormValue("name"),
		Description:        r.FormValue("description"),
		Type:               r.FormValue("type"),
		Target:             r.FormValue("target"),
		Interval:           formInt(r, "interval"),
		Timeout:            formInt(r, "timeout"),
		Enabled:            true,
		TrackChanges:       formOn(r, "track_changes"),
		UpsideDown:         formOn(r, "upside_down"),
		FailureThreshold:   formInt(r, "failure_threshold"),
		SuccessThreshold:   formInt(r, "success_threshold"),
		RetryInterval:      formInt(r, "retry_interval"),
		ResendInterval:     formInt(r, "resend_interval"),
		AnomalySensitivity: r.FormValue("anomaly_sensitivity"),
		GroupID:            optionalID(r.FormValue("group_id")),
		ProxyID:            optionalID(r.FormValue("proxy_id")),
		EscalationPolicyID: optionalID(r.FormValue("escalation_policy_id")),
	}
	if mon.Type == "heartbeat" {
		mon.Interval = formSeconds(r, "heartbeat_interval")
	}
	if target, err := strconv.ParseFloat(r.FormValue("sla_target"), 64); err == nil && target >= 0 && target <= 100 {
		mon.SLATarget = target
	}

	mon.Settings = parseJSONOrForm(r, "settings", func(r *http.Request) json.RawMessage {
		return assembleSettings(r, mon.Type)
	})
	mon.Assertions = parseJSONOrForm(r, "assertions", assembleAssertions)

	tagValues := r.Form["tag_values[]"]
	for i, id := range parseIDList(r.Form["tag_ids[]"]) {
		tag := storage.MonitorTag{TagID: id}
		if i < len(tagValues) {
			tag.Value = strings.TrimSpace(tagValues[i])
		}
		mon.MonitorTags = append(mon.MonitorTags, tag)
	}
	mon.NotificationChannelIDs = parseIDList(r.Form["notification_channel_ids[]"])
	mon.AgentIDs = parseIDList(r.Form["agent_ids[]"])
	mon.AgentEnabled = len(mon.AgentIDs) > 0
	return mon
}

// validateMonitorForm rejects what parseMonitorForm cannot represent, so that
// it is not silently saved as empty.
func validateMonitorForm(r *http.Request) error {
	if err := validateMonitorRelationForm(r); err != nil {
		return err
	}
	for _, field := range []string{"settings_header", "settings_ws_header"} {
		if err := validateHeaderNames(r.Form[field+"_key[]"], r.Form[field+"_value[]"]); err != nil {
			return err
		}
	}
	if raw := r.FormValue("sla_target"); raw != "" {
		value, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 100 {
			return app.InvalidInput("SLA target must be a finite number between 0 and 100")
		}
	}
	for _, f := range []struct{ prefix, label string }{{"settings", "Settings"}, {"assertions", "Conditions"}} {
		if r.FormValue(f.prefix+"_mode") != "json" {
			continue
		}
		raw := strings.TrimSpace(r.FormValue(f.prefix + "_json"))
		if raw != "" && !json.Valid([]byte(raw)) {
			return app.InvalidInput(f.label + " JSON is not valid JSON")
		}
	}
	return nil
}

// validateHeaderNames rejects what a map of headers would drop.
func validateHeaderNames(names, values []string) error {
	seen := make(map[string]bool, len(names))
	for i, name := range names {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" && i < len(values) && values[i] != "" {
			return app.InvalidInput("every header needs a name")
		}
		if name != "" && seen[name] {
			return app.InvalidInput("the header " + strconv.Quote(name) + " is entered twice")
		}
		seen[name] = true
	}
	return nil
}

func parseJSONOrForm(r *http.Request, prefix string, formFn func(*http.Request) json.RawMessage) json.RawMessage {
	if r.FormValue(prefix+"_mode") == "json" {
		if raw := strings.TrimSpace(r.FormValue(prefix + "_json")); raw != "" && json.Valid([]byte(raw)) {
			return json.RawMessage(raw)
		}
		return nil
	}
	return formFn(r)
}

func parseIDList(values []string) []int64 {
	var ids []int64
	for _, v := range values {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}
