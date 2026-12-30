package web

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

func (h *Handler) StatusPages(w http.ResponseWriter, r *http.Request) {
	pages, err := h.store.ListStatusPages(r.Context())
	if err != nil {
		h.failRead(w, r, err, "failed to load status pages")
		return
	}

	lp := h.newLayoutParams(w, r, "Status pages", "status-pages")
	h.renderComponent(w, r, views.StatusPageListPage(views.StatusPageListParams{
		LayoutParams: lp,
		Pages:        pages,
	}))
}

func (h *Handler) StatusPageForm(w http.ResponseWriter, r *http.Request) {
	var id int64
	if r.PathValue("id") != "" {
		var ok bool
		if id, ok = h.pathID(w, r); !ok {
			return
		}
	}
	h.renderStatusPageForm(w, r, id, nil, views.Rejection{})
}

// renderStatusPageForm shows the form for a page, or for a new one when id is
// 0. A draft is a rejected submission, shown again with the reason.
func (h *Handler) renderStatusPageForm(w http.ResponseWriter, r *http.Request, id int64, draft *app.StatusPageInput, rejected views.Rejection) {
	var page *storage.StatusPage
	var members []storage.StatusPageMonitor
	var subscribers []*storage.StatusPageSubscriber
	if id > 0 {
		var err error
		if page, err = h.store.GetStatusPage(r.Context(), id); err != nil {
			h.failRead(w, r, err, "failed to load status page")
			return
		}
		if members, err = h.store.ListStatusPageMonitors(r.Context(), id); err != nil {
			h.failRead(w, r, err, "failed to load status page monitors")
			return
		}
		if actor(r).Key.HasPermission("subscribers.read") {
			if subscribers, err = h.store.ListConfirmedSubscribers(r.Context(), id); err != nil {
				h.failRead(w, r, err, "failed to load subscribers")
				return
			}
		}
	}
	monitors, err := h.listMonitorChoices(r, "monitors.read")
	if err != nil {
		h.failRead(w, r, err, "failed to load monitor choices")
		return
	}
	canManage := canManageMembers(actor(r), page, members, monitors)
	if !canManage {
		monitors, members = nil, nil
	}
	hasAnalytics := page != nil && page.AnalyticsScript != ""
	takesSubscribers := h.cfg.Subscriptions.Enabled && page != nil && page.ShowIncidents
	if draft != nil {
		page = draftStatusPage(page, draft)
		if canManage && draft.Monitors != nil {
			members = *draft.Monitors
		}
	}
	assigned := make(map[int64]bool, len(members))
	assignedData := make(map[int64]storage.StatusPageMonitor, len(members))
	for _, member := range members {
		assigned[member.MonitorID] = true
		assignedData[member.MonitorID] = member
	}
	title := "New status page"
	if id > 0 {
		title = "Edit status page"
	}
	lp := h.newLayoutParams(w, r, title, "status-pages")
	h.renderComponent(w, r, views.StatusPageFormPage(views.StatusPageFormParams{
		LayoutParams:      lp,
		StatusPage:        page,
		Monitors:          monitors,
		Assigned:          assigned,
		AssignedData:      assignedData,
		CanManageMonitors: canManage,
		Rejection:         rejected,
		HasAnalytics:      hasAnalytics,
		Subscribers:       subscribers,
		TakesSubscribers:  takesSubscribers,
	}))
}

// draftStatusPage lays a submission over the saved page, or over a blank one.
// It leaves the password out.
func draftStatusPage(saved *storage.StatusPage, in *app.StatusPageInput) *storage.StatusPage {
	var page storage.StatusPage
	if saved != nil {
		page = *saved
	}
	page.Title, page.Slug, page.Description = *in.Title, *in.Slug, *in.Description
	page.Enabled, page.APIEnabled, page.ShowIncidents = *in.Enabled, *in.APIEnabled, *in.ShowIncidents
	page.CustomCSS, page.CustomHeaderHTML = *in.CustomCSS, *in.CustomHeaderHTML
	page.LogoURL, page.FaviconURL = *in.LogoURL, *in.FaviconURL
	if in.SortOrder != nil {
		page.SortOrder = *in.SortOrder
	}
	if in.AnalyticsScript != nil {
		page.AnalyticsScript = *in.AnalyticsScript
	}
	return &page
}

// rejectStatusPage shows an invalid submission again, so that it can be
// corrected.
func (h *Handler) rejectStatusPage(w http.ResponseWriter, r *http.Request, id int64, in app.StatusPageInput, err error) {
	if in.Title == nil || !h.correctable(r, "/status-pages", err) {
		h.fail(w, r, err)
		return
	}
	var blanked []string
	if in.Password != nil && *in.Password != "" {
		blanked = []string{"password"}
	}
	rejected := rejection(err).Reenter(blanked)
	rejected.Removals = r.Form["clear_secrets"]
	h.renderStatusPageForm(w, r, id, &in, rejected)
}

// canManageMembers requires access to every current member, because saving the
// form replaces them all.
func canManageMembers(actor app.Actor, page *storage.StatusPage, members []storage.StatusPageMonitor, readable []*storage.Monitor) bool {
	visible := make(map[int64]bool, len(readable))
	for _, m := range readable {
		visible[m.ID] = page == nil || !page.ShowIncidents || actor.Key.AllowsMonitor("incidents.read", m.ID, m.GroupID)
	}
	for _, member := range members {
		if !visible[member.MonitorID] {
			return false
		}
	}
	return true
}

func (h *Handler) StatusPageCreate(w http.ResponseWriter, r *http.Request) {
	input, err := parseStatusPageForm(r)
	if err == nil {
		_, err = h.app.StatusPages.Create(r.Context(), actor(r), input)
	}
	if err != nil {
		h.rejectStatusPage(w, r, 0, input, err)
		return
	}
	h.done(w, r, "Status page created", "/status-pages")
}

func (h *Handler) StatusPageUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	input, err := parseStatusPageForm(r)
	if err == nil {
		_, err = h.app.StatusPages.Update(r.Context(), actor(r), id, input)
	}
	if err != nil {
		h.rejectStatusPage(w, r, id, input, err)
		return
	}
	h.done(w, r, "Status page updated", "/status-pages")
}

func (h *Handler) StatusPageDelete(w http.ResponseWriter, r *http.Request) {
	h.remove(w, r, h.app.StatusPages.Delete, "Status page deleted", "/status-pages")
}

func parseStatusPageForm(r *http.Request) (app.StatusPageInput, error) {
	if err := parseForm(r); err != nil {
		return app.StatusPageInput{}, err
	}
	text := func(name string) *string { value := strings.TrimSpace(r.FormValue(name)); return &value }
	flag := func(name string) *bool { value := formOn(r, name); return &value }
	input := app.StatusPageInput{
		Title: text("title"), Slug: text("slug"), Description: text("description"),
		Enabled: flag("enabled"), APIEnabled: flag("api_enabled"), ShowIncidents: flag("show_incidents"),
		CustomCSS: text("custom_css"), LogoURL: text("logo_url"), FaviconURL: text("favicon_url"), CustomHeaderHTML: text("custom_header_html"),
	}
	order, invalidOrder := formPosition(r, "sort_order")
	input.SortOrder = &order
	if _, present := r.Form["analytics_script"]; present {
		input.AnalyticsScript = text("analytics_script")
	}
	if password := r.FormValue("password"); password != "" {
		input.Password = &password
	} else if slices.Contains(r.Form["clear_secrets"], "password") {
		empty := ""
		input.Password = &empty
	}
	members, err := parseStatusPageMonitors(r)
	input.Monitors = members
	if invalidOrder != nil {
		err = invalidOrder
	}
	return input, err
}

func formPosition(r *http.Request, name string) (int, error) {
	value := r.FormValue(name)
	if value == "" {
		return 0, nil
	}
	position, err := strconv.Atoi(value)
	if err != nil || position < 0 {
		return position, app.InvalidInput("position must be a whole number of at least 0")
	}
	return position, nil
}

func parseStatusPageMonitors(r *http.Request) (*[]storage.StatusPageMonitor, error) {
	present := r.FormValue("monitors_present") == "1"
	result := []storage.StatusPageMonitor{}
	for key, vals := range r.Form {
		if !strings.HasPrefix(key, "monitor_") || !strings.HasSuffix(key, "_enabled") {
			continue
		}
		present = true
		if len(vals) != 1 || vals[0] != "on" {
			return nil, app.InvalidInput("invalid monitor selection")
		}
		idStr := strings.TrimSuffix(strings.TrimPrefix(key, "monitor_"), "_enabled")
		id, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil || id <= 0 {
			return nil, app.InvalidInput("invalid monitor selection")
		}
		order, err := formPosition(r, "monitor_"+idStr+"_sort")
		if err != nil {
			return nil, app.InvalidInput("monitor " + app.AsError(err).Message)
		}
		result = append(result, storage.StatusPageMonitor{MonitorID: id, SortOrder: order, GroupName: strings.TrimSpace(r.FormValue("monitor_" + idStr + "_group"))})
	}
	if !present {
		return nil, nil
	}
	slices.SortFunc(result, func(a, b storage.StatusPageMonitor) int { return cmp.Compare(a.MonitorID, b.MonitorID) })
	return &result, nil
}
