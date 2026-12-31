package web

import (
	"net/http"
	"slices"
	"strings"

	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

const monitorsPerPage = 15

func (h *Handler) Monitors(w http.ResponseWriter, r *http.Request) {
	filter := monitorListFilter(r)
	result, err := lastPage(httputil.ParsePagination(r, monitorsPerPage), func(page storage.Pagination) (*storage.PaginatedResult, error) {
		return h.store.ListMonitors(r.Context(), filter, page)
	})
	if err == nil {
		result, err = summarizeMonitors(result)
	}
	if err != nil {
		h.failRead(w, r, err, "failed to load monitors")
		return
	}
	params := views.MonitorListParams{
		Result:       result,
		Search:       filter.Search,
		Type:         filter.Type,
		TagFilter:    filter.TagID,
		GroupFilter:  filter.GroupID,
		StatusFilter: filter.Status,
		SortParam:    filter.Sort,
	}
	if err := h.loadMonitorListLabels(r, &params); err != nil {
		h.failRead(w, r, err, "failed to load monitors")
		return
	}
	params.LayoutParams = h.newLayoutParams(w, r, "Monitors", "monitors")
	h.renderComponent(w, r, views.MonitorListPage(params))
}

// monitorListFilter ignores values it does not know.
func monitorListFilter(r *http.Request) storage.MonitorListFilter {
	query := r.URL.Query()
	known := func(name string, values ...string) string {
		if value := query.Get(name); slices.Contains(values, value) {
			return value
		}
		return ""
	}
	sort := known("sort", "name", "last_check", "response_time")
	if sort == "" {
		sort = "status" // what is down comes first
	}
	return storage.MonitorListFilter{
		Type:    monitorTypeFilter(r),
		Search:  strings.TrimSpace(query.Get("q")),
		TagID:   optionalID(query.Get("tag")),
		GroupID: optionalID(query.Get("group")),
		Status:  known("status", "up", "down", "degraded", "paused"),
		Sort:    sort,
		Access:  actor(r).MonitorAccess("monitors.read"),
	}
}

// loadMonitorListLabels loads the groups and tags the key may read.
func (h *Handler) loadMonitorListLabels(r *http.Request, params *views.MonitorListParams) error {
	ctx := r.Context()
	var err error
	if actor(r).Can("groups.read") {
		if params.Groups, err = h.store.ListMonitorGroups(ctx); err != nil {
			return err
		}
	}
	if !actor(r).Can("tags.read") {
		return nil
	}
	if params.AllTags, err = h.store.ListTags(ctx); err != nil {
		return err
	}
	rows, err := httputil.PageRows[*storage.Monitor](params.Result)
	if err != nil || len(rows) == 0 {
		return err
	}
	params.TagMap, err = h.store.GetMonitorTagsBatch(ctx, monitorIDs(rows), actor(r).MonitorAccess("monitors.read")...)
	return err
}
