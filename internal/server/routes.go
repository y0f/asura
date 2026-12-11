package server

import (
	"io/fs"
	"net/http"

	"github.com/y0f/asura/v4/internal/apidocs"
	webfs "github.com/y0f/asura/v4/web"
)

func (s *Server) registerRoutes(mux *http.ServeMux) {
	if s.web != nil {
		s.registerWeb(mux)
	} else {
		// With the web interface, statusPageRouter serves these links.
		for _, method := range []string{"GET ", "POST "} {
			mux.HandleFunc(method+s.p("/{slug}/confirm"), s.subscriberLink(s.api.ConfirmSubscription))
			mux.HandleFunc(method+s.p("/{slug}/unsubscribe"), s.subscriberLink(s.api.Unsubscribe))
		}
	}
	s.registerAPI(mux)
	mux.HandleFunc("GET "+s.p("/api/docs"), apidocs.Page(buildFrameAncestorsDirective(s.cfg.Server.FrameAncestors)))
	mux.Handle("GET "+s.p("/api/docs/{$}"), http.RedirectHandler(s.p("/api/docs"), http.StatusMovedPermanently))
	mux.Handle("GET "+s.p("/api/docs/"), http.StripPrefix(s.p("/api/docs/"), apidocs.Assets()))
}

// staticFiles serves the web interface's files, but not the directories.
func staticFiles() http.Handler {
	dir, _ := fs.Sub(webfs.FS, "static")
	server := http.FileServerFS(dir)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if info, err := fs.Stat(dir, r.URL.Path); err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=604800")
		server.ServeHTTP(w, r)
	})
}
