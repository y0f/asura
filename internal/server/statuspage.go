package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/y0f/asura/v4/internal/httputil"
)

func (s *Server) refreshStatusSlugs() {
	// A slow refresh must not overwrite the result of one that started later.
	s.statusRefreshMu.Lock()
	defer s.statusRefreshMu.Unlock()
	pages, err := s.store.ListStatusPages(context.Background())
	if err != nil {
		s.logger.Error("refresh status slugs", "error", err)
		return
	}
	slugs := make(map[string]int64, len(pages))
	for _, p := range pages {
		if p.Enabled {
			slugs[p.Slug] = p.ID
		}
	}
	s.statusSlugsMu.Lock()
	s.statusSlugs = slugs
	s.statusSlugsMu.Unlock()
}

func (s *Server) getStatusPageIDBySlug(slug string) (int64, bool) {
	s.statusSlugsMu.RLock()
	defer s.statusSlugsMu.RUnlock()
	id, ok := s.statusSlugs[slug]
	return id, ok
}

// subscriberLink resolves token links even after publication is disabled. The
// mutation itself binds page/token and decides whether confirmation is allowed.
func (s *Server) subscriberLink(h func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.serveSubscriberLink(w, r, r.PathValue("slug"), h, jsonError)
	}
}

// errorWriter answers a failed request in the format its caller reads.
type errorWriter func(w http.ResponseWriter, r *http.Request, status int, message string)

func jsonError(w http.ResponseWriter, _ *http.Request, status int, message string) {
	httputil.WriteError(w, status, message)
}

func (s *Server) serveSubscriberLink(w http.ResponseWriter, r *http.Request, slug string, h func(http.ResponseWriter, *http.Request, int64), fail errorWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	page, err := s.store.GetStatusPageBySlug(r.Context(), slug)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, r, http.StatusNotFound, "status page not found")
		return
	}
	if err != nil {
		fail(w, r, http.StatusInternalServerError, "failed to load status page")
		return
	}
	h(w, r, page.ID)
}

// statusPageRouter serves the public status pages, whose addresses would be
// ambiguous next to the mux's own.
func (s *Server) statusPageRouter(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler, pattern := s.statusPageRoute(r)
		if handler == nil {
			next.ServeHTTP(w, r)
			return
		}
		r.Pattern = pattern
		handler(w, r)
	})
}

func (s *Server) statusPageRoute(r *http.Request) (handler http.HandlerFunc, pattern string) {
	path, ok := strings.CutPrefix(r.URL.Path, s.p("/"))
	if !ok {
		return nil, ""
	}
	slug, action, _ := strings.Cut(strings.TrimSuffix(path, "/"), "/")
	if slug == "" {
		return nil, ""
	}
	method := r.Method
	if method == http.MethodHead {
		// net/http drops the body of the reply.
		method = http.MethodGet
	}
	route := strings.TrimSuffix(method+" "+s.p("/{slug}/")+action, "/")

	// Token actions need fresh page identity even after a page is disabled
	// and disappears from the public-route cache.
	link := func(h func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			s.serveSubscriberLink(w, r, slug, h, s.web.PublicError)
		}
	}
	switch method + " " + action {
	case "GET confirm", "POST confirm":
		return link(s.web.StatusPageConfirm), route
	case "GET unsubscribe", "POST unsubscribe":
		return link(s.web.StatusPageUnsubscribe), route
	}

	id, ok := s.getStatusPageIDBySlug(slug)
	if !ok {
		return nil, ""
	}
	page := func(h func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { h(w, r, id) }
	}
	switch method + " " + action {
	case "GET ":
		return page(s.web.StatusPageByID), route
	case "GET auth":
		return page(s.web.StatusPageAuthGet), route
	case "POST auth":
		return func(w http.ResponseWriter, r *http.Request) { s.web.StatusPageAuthPost(w, r, id, slug) }, route
	case "GET rss":
		return page(s.web.StatusPageRSS), route
	case "POST subscribe":
		return page(s.web.StatusPageSubscribe), route
	}
	return nil, ""
}
