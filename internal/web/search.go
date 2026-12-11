package web

import (
	"net/http"
	"strings"

	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

const (
	searchMinQuery = 2
	searchMaxQuery = 100
	searchPerKind  = 5
)

// Search returns the command palette's matches as an HTML fragment. It needs a
// signed-in key; each kind of result has its own permission and scope.
func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p := views.SearchResultsParams{LayoutParams: h.newLayoutParams(w, r, "", "")}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if runes := []rune(q); len(runes) < searchMinQuery {
		q = ""
	} else if len(runes) > searchMaxQuery {
		q = string(runes[:searchMaxQuery])
	}
	if q != "" {
		if err := h.search(r, q, &p); err != nil {
			h.logger.Error("web: search", "error", err)
			http.Error(w, "Search failed", http.StatusInternalServerError)
			return
		}
	}
	h.renderComponent(w, r, views.SearchResults(p))
}

func (h *Handler) search(r *http.Request, q string, p *views.SearchResultsParams) error {
	ctx := r.Context()
	page := storage.Pagination{Page: 1, PerPage: searchPerKind}
	if p.HasCapability("monitors.read") {
		result, err := h.store.ListMonitors(ctx, storage.MonitorListFilter{
			Search: q,
			Access: actor(r).MonitorAccess("monitors.read"),
		}, page)
		if err != nil {
			return err
		}
		p.Monitors, _ = result.Data.([]*storage.Monitor)
	}
	if p.HasCapability("incidents.read") {
		result, err := h.store.ListIncidentsFiltered(ctx, storage.IncidentListFilter{
			Search:                q,
			Access:                actor(r).MonitorAccess("incidents.read"),
			MonitorReadAccess:     actor(r).MonitorAccess("monitors.read"),
			DiagnosticsReadAccess: actor(r).MonitorAccess("diagnostics.read"),
		}, page)
		if err == nil {
			result, err = httputil.IncidentListResponse(ctx, result)
		}
		if err != nil {
			return err
		}
		p.Incidents, _ = result.Data.([]*storage.Incident)
	}
	if p.Can("status_pages.read") {
		pages, err := h.store.ListStatusPages(ctx)
		if err != nil {
			return err
		}
		for _, sp := range pages {
			if len(p.StatusPages) < searchPerKind && strings.Contains(strings.ToLower(sp.Title+" "+sp.Slug), strings.ToLower(q)) {
				p.StatusPages = append(p.StatusPages, sp)
			}
		}
	}
	return nil
}
