package web

import (
	"net/http"
	"strconv"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

const groupMonitorsPerPage = 50

func (h *Handler) Groups(w http.ResponseWriter, r *http.Request) {
	h.renderGroups(w, r, nil, views.Rejection{})
}

// renderGroups lists the groups. A draft is a rejected submission, shown again
// in the form with the reason.
func (h *Handler) renderGroups(w http.ResponseWriter, r *http.Request, draft *storage.MonitorGroup, rejected views.Rejection) {
	groups, err := h.store.ListMonitorGroups(r.Context())
	if err != nil {
		h.failRead(w, r, err, "failed to load groups")
		return
	}
	h.renderComponent(w, r, views.GroupListPage(views.GroupListParams{
		LayoutParams: h.newLayoutParams(w, r, "Groups", "groups"),
		Groups:       groups,
		Draft:        draft,
		Rejection:    rejected,
	}))
}

func (h *Handler) GroupDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	group, err := h.store.GetMonitorGroup(ctx, id)
	if err != nil {
		h.failRead(w, r, err, "failed to load group")
		return
	}
	filter := storage.MonitorListFilter{GroupID: &id, Access: actor(r).MonitorAccess("monitors.read")}
	page := storage.Pagination{Page: httputil.PageNumber(r, "page"), PerPage: groupMonitorsPerPage}
	monitors, err := lastPage(page, func(page storage.Pagination) (*storage.PaginatedResult, error) {
		return h.store.ListMonitors(ctx, filter, page)
	})
	if err == nil {
		monitors, err = summarizeMonitors(monitors)
	}
	if err != nil {
		h.failRead(w, r, err, "failed to load group monitors")
		return
	}
	h.renderComponent(w, r, views.GroupDetailPage(views.GroupDetailParams{
		LayoutParams: h.newLayoutParams(w, r, group.Name, "groups"),
		Group:        group,
		Monitors:     monitors,
	}))
}

// summarizeMonitors redacts the rows of a page of monitors.
func summarizeMonitors(page *storage.PaginatedResult) (*storage.PaginatedResult, error) {
	rows, err := httputil.PageRows[*storage.Monitor](page)
	if err != nil {
		return nil, err
	}
	summary := *page
	summary.Data = redact.MonitorSummaries(rows)
	return &summary, nil
}

func (h *Handler) GroupCreate(w http.ResponseWriter, r *http.Request) {
	group, err := groupForm(r, 0)
	if err == nil {
		err = h.app.Groups.Create(r.Context(), actor(r), group)
	}
	if err != nil {
		h.rejectGroup(w, r, group, err)
		return
	}
	h.done(w, r, "Group created", "/groups")
}

func (h *Handler) GroupUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	group, err := groupForm(r, id)
	if err == nil {
		err = h.app.Groups.Update(r.Context(), actor(r), group)
	}
	if err != nil {
		h.rejectGroup(w, r, group, err)
		return
	}
	h.done(w, r, "Group updated", "/groups")
}

// rejectGroup shows an invalid submission again, so that it can be corrected.
func (h *Handler) rejectGroup(w http.ResponseWriter, r *http.Request, group *storage.MonitorGroup, err error) {
	if group == nil || !h.correctable(r, "/groups", err) {
		h.failOn(w, r, "/groups", err)
		return
	}
	h.renderGroups(w, r, group, rejection(err))
}

func groupForm(r *http.Request, id int64) (*storage.MonitorGroup, error) {
	if err := parseForm(r); err != nil {
		return nil, err
	}
	group := &storage.MonitorGroup{ID: id, Name: r.FormValue("name")}
	if value := r.FormValue("sort_order"); value != "" {
		order, err := strconv.Atoi(value)
		if err != nil {
			return group, app.InvalidInput("position must be a whole number")
		}
		group.SortOrder = order
	}
	return group, nil
}

func (h *Handler) GroupDelete(w http.ResponseWriter, r *http.Request) {
	h.remove(w, r, h.app.Groups.Delete, "Group deleted", "/groups")
}
