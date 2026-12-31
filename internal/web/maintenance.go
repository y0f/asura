package web

import (
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

// maxMonitorChoices bounds the monitors offered in a form's selector.
const maxMonitorChoices = 10000

func (h *Handler) Maintenance(w http.ResponseWriter, r *http.Request) {
	h.renderMaintenance(w, r, nil, views.Rejection{})
}

// renderMaintenance lists the windows. A draft is a rejected submission, shown
// again in the form with the reason.
func (h *Handler) renderMaintenance(w http.ResponseWriter, r *http.Request, draft *views.MaintenanceDraft, rejected views.Rejection) {
	windows, err := h.store.ListMaintenanceWindows(r.Context(), actor(r).MonitorAccess("maintenance.read")...)
	if err != nil {
		h.failRead(w, r, err, "failed to load maintenance")
		return
	}
	actions, err := h.maintenanceActions(r)
	if err != nil {
		h.failRead(w, r, err, "failed to load maintenance")
		return
	}
	choices, err := h.maintenanceMonitorChoices(r)
	if err != nil {
		h.failRead(w, r, err, "failed to load maintenance")
		return
	}
	h.renderComponent(w, r, views.MaintenanceListPage(views.MaintenanceListParams{
		LayoutParams:   h.newLayoutParams(w, r, "Maintenance", "maintenance"),
		Windows:        windows,
		AllowedActions: actions,
		MonitorChoices: choices,
		Draft:          draft,
		Rejection:      rejected,
	}))
}

// maintenanceActions lists, per window, what a scoped key may do with it.
// Actions the key holds globally are not listed.
func (h *Handler) maintenanceActions(r *http.Request) (map[int64]map[string]bool, error) {
	key := actor(r).Key
	actions := make(map[int64]map[string]bool)
	for _, action := range []string{"maintenance.update", "maintenance.delete", "maintenance.toggle"} {
		if key.HasPermission(action) || !key.HasCapability(action) {
			continue
		}
		allowed, err := h.store.ListMaintenanceWindows(r.Context(), actor(r).MonitorAccess(action)...)
		if err != nil {
			return nil, err
		}
		for _, window := range allowed {
			if actions[window.ID] == nil {
				actions[window.ID] = make(map[string]bool)
			}
			actions[window.ID][action] = true
		}
	}
	return actions, nil
}

func (h *Handler) maintenanceMonitorChoices(r *http.Request) ([]views.MaintenanceMonitorChoice, error) {
	key := actor(r).Key
	seen := make(map[int64]bool)
	choices := []views.MaintenanceMonitorChoice{}
	for _, action := range []string{"maintenance.create", "maintenance.update"} {
		if !key.HasCapability(action) {
			continue
		}
		monitors, err := h.listMonitorChoices(r, action)
		if err != nil {
			return nil, err
		}
		for _, monitor := range monitors {
			if seen[monitor.ID] {
				continue
			}
			seen[monitor.ID] = true
			choice := views.MaintenanceMonitorChoice{ID: monitor.ID, Name: fmt.Sprintf("Monitor #%d", monitor.ID)}
			if key.AllowsMonitor("monitors.read", monitor.ID, monitor.GroupID) {
				choice.Name, choice.Type = monitor.Name, views.TypeLabel(monitor.Type)
			}
			choices = append(choices, choice)
		}
	}
	return choices, nil
}

// listMonitorChoices returns every monitor on which the key may perform action.
func (h *Handler) listMonitorChoices(r *http.Request, action string) ([]*storage.Monitor, error) {
	filter := storage.MonitorListFilter{Access: actor(r).MonitorAccess(action)}
	result, err := h.store.ListMonitors(r.Context(), filter, storage.Pagination{Page: 1, PerPage: maxMonitorChoices})
	if err != nil {
		return nil, err
	}
	return httputil.PageRows[*storage.Monitor](result)
}

func (h *Handler) MaintenanceCreate(w http.ResponseWriter, r *http.Request) {
	window, err := h.parseMaintenanceForm(r)
	if err == nil {
		err = h.app.Maintenance.Create(r.Context(), actor(r), window)
	}
	if err != nil {
		h.rejectMaintenance(w, r, 0, window, err)
		return
	}
	h.done(w, r, "Maintenance window created", "/maintenance")
}

func (h *Handler) MaintenanceUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	window, err := h.parseMaintenanceForm(r)
	if err != nil {
		h.rejectMaintenance(w, r, id, window, err)
		return
	}
	update := app.MaintenanceUpdate{Window: *window, ShowOnStatusPages: &window.ShowOnStatusPages, TimeZone: &window.TimeZone}
	if r.Form.Has("active") {
		update.Active = &window.Active
	}
	if r.Form.Has("monitor_ids") || r.Form.Has("all_monitors") {
		update.MonitorIDs = &window.MonitorIDs
	}
	if _, err := h.app.Maintenance.Update(r.Context(), actor(r), id, update); err != nil {
		h.rejectMaintenance(w, r, id, window, err)
		return
	}
	h.done(w, r, "Maintenance window updated", "/maintenance")
}

func (h *Handler) MaintenanceDelete(w http.ResponseWriter, r *http.Request) {
	h.remove(w, r, h.app.Maintenance.Delete, "Maintenance window deleted", "/maintenance")
}

func (h *Handler) MaintenanceToggle(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	window, err := h.app.Maintenance.Toggle(r.Context(), actor(r), id)
	if err != nil {
		h.failOn(w, r, "/maintenance", err)
		return
	}
	message := "Maintenance stopped"
	if window.Active {
		message = "Maintenance started"
	}
	h.done(w, r, message, "/maintenance")
}

// rejectMaintenance shows an invalid submission again, so that it can be
// corrected.
func (h *Handler) rejectMaintenance(w http.ResponseWriter, r *http.Request, id int64, window *storage.MaintenanceWindow, err error) {
	if app.AsError(err).Kind == app.NotFound && r.Form.Has("monitors_present") && h.canEditMaintenance(r, id) {
		err = app.InvalidInput("choose only monitors that your API key may manage")
	}
	if window == nil || !h.correctable(r, "/maintenance", err) {
		h.failOn(w, r, "/maintenance", err)
		return
	}
	window.ID = id
	if window.Recurring == "manual" {
		window.StartTime, _ = formTime(r, "start_time")
		window.EndTime, _ = formTime(r, "end_time")
	}
	draft := &views.MaintenanceDraft{MaintenanceWindow: window, AllMonitors: allMonitors(r)}
	h.renderMaintenance(w, r, draft, rejection(err))
}

// canEditMaintenance tells a window the key may not edit from monitors it may
// not choose, for both of which the service reports a missing object. A new
// window has ID 0.
func (h *Handler) canEditMaintenance(r *http.Request, id int64) bool {
	if id == 0 {
		return true
	}
	windows, err := h.store.ListMaintenanceWindows(r.Context(), actor(r).MonitorAccess("maintenance.update")...)
	return err == nil && slices.ContainsFunc(windows, func(window *storage.MaintenanceWindow) bool { return window.ID == id })
}

func allMonitors(r *http.Request) bool {
	return r.FormValue("all_monitors") != ""
}

// parseMaintenanceForm also returns the window it rejects.
func (h *Handler) parseMaintenanceForm(r *http.Request) (*storage.MaintenanceWindow, error) {
	if err := parseForm(r); err != nil {
		return nil, err
	}
	window := &storage.MaintenanceWindow{
		Name:              r.FormValue("name"),
		Recurring:         r.FormValue("recurring"),
		CronExpr:          strings.TrimSpace(r.FormValue("cron_expr")),
		TimeZone:          strings.TrimSpace(r.FormValue("time_zone")),
		Active:            formOn(r, "active"),
		ShowOnStatusPages: formOn(r, "show_on_status_pages"),
	}
	window.StartTime, _ = formTime(r, "start_time")
	window.EndTime, _ = formTime(r, "end_time")
	// A manual window has no use for its times, but they are required.
	if window.Recurring == "manual" && (window.StartTime.IsZero() || !window.EndTime.After(window.StartTime)) {
		window.StartTime = time.Now().UTC()
		window.EndTime = window.StartTime.Add(time.Hour)
	}
	var err error
	// For a cron expression, only the time between them counts.
	if window.Recurring == "cron" && r.Form.Has("lasts") {
		if window.StartTime.IsZero() {
			window.StartTime = time.Now().UTC().Truncate(time.Second)
		}
		seconds := formSeconds(r, "lasts")
		if seconds < 1 || int64(seconds) > int64(math.MaxInt64/time.Second) {
			seconds, err = 0, app.InvalidInput("lasts must be between 1 second and 292 years")
		}
		window.EndTime = window.StartTime.Add(time.Duration(seconds) * time.Second)
	}
	var idsErr error
	if window.MonitorIDs, idsErr = maintenanceMonitorIDs(r); err == nil {
		err = idsErr
	}
	if err != nil {
		return window, err
	}
	all := allMonitors(r)
	switch {
	case all && len(window.MonitorIDs) > 0:
		return window, app.InvalidInput("choose either all monitors or selected monitor IDs")
	case !all && len(window.MonitorIDs) == 0 && r.Form.Has("monitors_present"):
		return window, app.InvalidInput("choose at least one monitor, or all monitors")
	}
	return window, nil
}

// maintenanceMonitorIDs accepts repeated and comma-separated values.
func maintenanceMonitorIDs(r *http.Request) ([]int64, error) {
	var values []string
	for _, field := range r.Form["monitor_ids"] {
		if strings.TrimSpace(field) != "" {
			values = append(values, strings.Split(field, ",")...)
		}
	}
	ids, err := positiveIDs(values)
	if err != nil {
		return nil, app.InvalidInput("monitor_ids must contain positive monitor IDs")
	}
	return ids, nil
}
