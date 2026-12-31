package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/assertion"
	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

func (h *Handler) requireMonitor(w http.ResponseWriter, r *http.Request, id int64, actions ...string) (*storage.Monitor, bool) {
	m, err := h.store.GetMonitor(r.Context(), id, actor(r).MonitorAccess(actions...)...)
	if err != nil {
		h.failRead(w, r, err, "failed to load monitor")
		return nil, false
	}
	return m, true
}

func (h *Handler) MonitorCreate(w http.ResponseWriter, r *http.Request) {
	if !h.parseForm(w, r) {
		return
	}
	submitted := parseMonitorForm(r)
	created := *submitted
	fillTarget(&created, nil)
	err := validateMonitorForm(r)
	var heartbeat *storage.Heartbeat
	if err == nil {
		heartbeat, err = h.app.Monitors.Create(r.Context(), actor(r), &created)
	}
	if err != nil {
		h.rejectMonitor(w, r, "New monitor", submitted, nil, err)
		return
	}
	if heartbeat != nil {
		h.renderPingURL(w, r, "Heartbeat monitor created", &created, heartbeat.Token)
		return
	}
	h.done(w, r, "Monitor created", "/monitors")
}

func (h *Handler) MonitorUpdate(w http.ResponseWriter, r *http.Request) {
	if !h.parseForm(w, r) {
		return
	}
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	submitted := parseMonitorForm(r)
	submitted.ID = id
	var storedSecrets map[string]bool
	_, err := h.app.Monitors.Update(r.Context(), actor(r), id, app.MonitorUpdate{
		Monitor:      *submitted,
		Relations:    monitorRelationFields(r),
		ClearSecrets: r.Form["clear_secrets"],
		Complete: func(candidate, current *storage.Monitor) error {
			if !r.Form.Has("sla_target") {
				candidate.SLATarget = current.SLATarget
			}
			storedSecrets = keepStoredMonitorFields(r, candidate, current)
			fillTarget(candidate, current)
			return validateMonitorForm(r)
		},
		SecretKeys: func(candidate, current *storage.Monitor) []string {
			return activeMonitorSecretKeys(candidate.Type, candidate.Settings, current.Settings)
		},
	})
	if err != nil {
		h.rejectMonitor(w, r, "Edit monitor", submitted, storedSecrets, err)
		return
	}
	h.setFlash(w, "Monitor updated")
	h.redirect(w, r, monitorPath(id))
}

// rejectMonitor shows the submission again, unless the monitor or a permission
// is missing.
func (h *Handler) rejectMonitor(w http.ResponseWriter, r *http.Request, title string, submitted *storage.Monitor, storedSecrets map[string]bool, err error) {
	failure := app.AsError(err)
	if failure.Kind == app.NotFound || failure.Kind == app.Forbidden {
		h.fail(w, r, failure)
		return
	}
	h.logFailure(r, failure)
	rejected := rejection(failure)
	switch {
	case submitted.Type == "heartbeat" && rejected.Field == "interval":
		rejected = views.Rejection{Message: "Enter between 5 seconds and 24 hours.", Field: "heartbeat_interval"}
	case rejected.Field == "heartbeat_grace":
		rejected.Message = "The grace period can be at most a year."
	case rejected.Field == "target" && targetInSettings(submitted.Type):
		rejected.Field = "settings_command"
	case rejected.Field == "settings_container_name" && r.FormValue("settings_mode") != "json" && r.FormValue("settings_container_name") == "":
		rejected.Field = "target"
	}
	if r.FormValue("settings_mode") == "json" && strings.HasPrefix(rejected.Field, "settings_") {
		rejected.Field = "settings_json"
	}
	conditionsAsJSON := r.FormValue("assertions_mode") == "json"
	if invalid, ok := errors.AsType[*assertion.ConditionError](err); ok {
		rejected = conditionRejection(invalid, conditionsAsJSON)
	} else if rejected.Field == "assertions_json" && !conditionsAsJSON {
		rejected.Field = "" // that editor is hidden
	}
	if errors.Is(err, storage.ErrInvalidMonitorRelation) {
		rejected = views.Rejection{Message: "A selected related resource no longer exists. Review the selections and try again."}
	}
	h.renderRejectedMonitor(w, r, title, submitted, storedSecrets, rejected)
}

// keepStoredMonitorFields carries over what the edit form does not submit.
// The form has no enabled/paused field, so the existing enabled state (and
// created_at) is kept instead of letting parseMonitorForm's default flip a
// paused monitor back on; enable/disable goes through Pause/Resume. It returns
// the stored secrets and settings when the type is unchanged.
func keepStoredMonitorFields(r *http.Request, mon, existing *storage.Monitor) map[string]bool {
	mon.Enabled = existing.Enabled
	mon.CreatedAt = existing.CreatedAt
	mon.Tags = existing.Tags
	if len(mon.AgentIDs) == 0 && !existing.AgentEnabled {
		mon.AgentIDs = existing.AgentIDs // the form shows unused agents unselected
	}
	for _, field := range []struct {
		name   string
		value  *int
		stored int
	}{
		{"interval", &mon.Interval, existing.Interval},
		{"timeout", &mon.Timeout, existing.Timeout},
		{"failure_threshold", &mon.FailureThreshold, existing.FailureThreshold},
		{"success_threshold", &mon.SuccessThreshold, existing.SuccessThreshold},
	} {
		if *field.value == 0 && !r.Form.Has(field.name) {
			*field.value = field.stored
		}
	}
	if existing.Type == mon.Type {
		return redact.MonitorStoredSecrets(existing)
	}
	return nil
}

// renderPingURL shows a new ping URL, which is not readable afterwards.
func (h *Handler) renderPingURL(w http.ResponseWriter, r *http.Request, title string, m *storage.Monitor, token string) {
	w.Header().Set("Cache-Control", "no-store")
	h.renderComponent(w, r, views.PingURLPage(views.PingURLParams{
		LayoutParams: h.newLayoutParams(w, r, title, "monitors"),
		Monitor:      m,
		PingURL:      h.pingURL(token),
	}))
}

func (h *Handler) HeartbeatReplaceURL(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	m, ok := h.requireMonitor(w, r, id, "monitors.read", "monitors.update")
	if !ok {
		return
	}
	token, err := h.app.Monitors.ReplaceHeartbeatToken(r.Context(), actor(r), id)
	if err != nil {
		h.failMonitor(w, r, monitorPath(id), err)
		return
	}
	h.renderPingURL(w, r, "Ping URL replaced", m, token)
}

func (h *Handler) MonitorDelete(w http.ResponseWriter, r *http.Request) {
	h.remove(w, r, h.app.Monitors.Delete, "Monitor deleted", "/monitors")
}

func (h *Handler) MonitorPause(w http.ResponseWriter, r *http.Request) {
	h.changeMonitor(w, r, "Monitor paused", h.app.Monitors.Pause)
}

func (h *Handler) MonitorResume(w http.ResponseWriter, r *http.Request) {
	h.changeMonitor(w, r, "Monitor resumed", h.app.Monitors.Resume)
}

func (h *Handler) MonitorSetManualStatus(w http.ResponseWriter, r *http.Request) {
	status := r.FormValue("status")
	h.changeMonitor(w, r, "Status set to "+status, func(ctx context.Context, actor app.Actor, id int64) error {
		return h.app.Monitors.SetStatus(ctx, actor, id, status, r.FormValue("message"))
	})
}

// changeMonitor applies an action of the monitor's page and returns there.
func (h *Handler) changeMonitor(w http.ResponseWriter, r *http.Request, message string, change func(context.Context, app.Actor, int64) error) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	if err := change(r.Context(), actor(r), id); err != nil {
		h.failMonitor(w, r, monitorPath(id), err)
		return
	}
	h.setFlash(w, message)
	h.redirect(w, r, monitorPath(id))
}

func (h *Handler) MonitorClone(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	clone, heartbeat, err := h.app.Monitors.Clone(r.Context(), actor(r), id)
	if err != nil {
		h.failMonitor(w, r, monitorPath(id), err)
		return
	}
	if heartbeat != nil {
		h.renderPingURL(w, r, "Heartbeat monitor created", clone, heartbeat.Token)
		return
	}
	h.setFlash(w, "Monitor cloned")
	path := "/monitors"
	if actor(r).Key.AllowsMonitor("monitors.read", clone.ID, clone.GroupID) {
		path = monitorPath(clone.ID)
	}
	h.redirect(w, r, path)
}

var bulkResults = map[string]string{
	"pause":     "paused",
	"resume":    "resumed",
	"delete":    "deleted",
	"set_group": "updated",
}

func (h *Handler) MonitorBulk(w http.ResponseWriter, r *http.Request) {
	if !h.parseForm(w, r) {
		return
	}
	bulk, err := monitorBulkForm(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	affected, err := h.app.Monitors.Bulk(r.Context(), actor(r), bulk)
	if err != nil {
		h.failMonitor(w, r, "/monitors", err)
		return
	}
	h.done(w, r, views.Count(affected, "monitor", "monitors")+" "+bulkResults[bulk.Action], "/monitors")
}

func monitorBulkForm(r *http.Request) (app.MonitorBulk, error) {
	bulk := app.MonitorBulk{Action: r.FormValue("action")}
	ids, err := positiveIDs(r.Form["ids[]"])
	if err != nil {
		return bulk, app.InvalidInput("invalid monitor ID")
	}
	slices.Sort(ids)
	bulk.IDs = slices.Compact(ids)
	if value := r.FormValue("group_id"); bulk.Action == "set_group" && value != "" && value != "0" {
		if bulk.GroupID = optionalID(value); bulk.GroupID == nil {
			return bulk, app.InvalidInput("invalid group ID")
		}
	}
	return bulk, nil
}

// failMonitor returns to path with a toast for what can be corrected or
// retried there, and answers anything else with an error page.
func (h *Handler) failMonitor(w http.ResponseWriter, r *http.Request, path string, err error) {
	failure := app.AsError(err)
	if failure.Kind != app.Internal && failure.Kind != app.Invalid {
		h.fail(w, r, failure)
		return
	}
	h.logFailure(r, failure)
	h.setError(w, sentence(failure.Message))
	h.redirect(w, r, path)
}

func monitorPath(id int64) string {
	return fmt.Sprintf("/monitors/%d", id)
}

// monitorCloneAllowed previews whether the detail page can offer a useful
// clone action.
func (h *Handler) monitorCloneAllowed(r *http.Request, m *storage.Monitor) bool {
	ctx, access := r.Context(), actor(r).MonitorAccess("monitors.read", "monitors.clone")
	source := *m
	var err error
	if source.NotificationChannelIDs, err = h.store.GetMonitorNotificationChannelIDs(ctx, m.ID, access...); err != nil {
		return false
	}
	if source.MonitorTags, err = h.store.GetMonitorTags(ctx, m.ID, access...); err != nil {
		return false
	}
	if source.AgentIDs, err = h.store.GetMonitorAgentIDs(ctx, m.ID, access...); err != nil {
		return false
	}
	return h.app.Monitors.CanClone(actor(r), &source)
}
