package server

import (
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/y0f/asura/v4/internal/api"
	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/monitor"
	"github.com/y0f/asura/v4/internal/notifier"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web"
)

var _ http.Handler = (*Server)(nil)

type Server struct {
	cfg             *config.Config
	store           storage.Store
	pipeline        *monitor.Pipeline
	notifier        *notifier.Dispatcher
	logger          *slog.Logger
	api             *api.Handler
	web             *web.Handler
	handler         http.Handler
	rateLimiter     *httputil.RateLimiter
	loginRL         *httputil.RateLimiter
	reqLogWriter    *RequestLogWriter
	events          *EventBroker
	statusRefreshMu sync.Mutex
	statusSlugsMu   sync.RWMutex
	statusSlugs     map[string]int64
	version         string
}

func NewServer(cfg *config.Config, store storage.Store, pipeline *monitor.Pipeline, dispatcher *notifier.Dispatcher, subNotifier *notifier.SubscriberNotifier, logger *slog.Logger, version string) *Server {
	s := &Server{
		cfg:          cfg,
		store:        store,
		pipeline:     pipeline,
		notifier:     dispatcher,
		logger:       logger,
		version:      version,
		reqLogWriter: NewRequestLogWriter(store, logger),
		events:       NewEventBroker(logger),
		statusSlugs:  make(map[string]int64),
	}

	s.events.authorize = s.authorizeEvent

	cspDirective := buildFrameAncestorsDirective(cfg.Server.FrameAncestors)

	// One login limiter for the API and the web UI, so status page password
	// guesses through the API header and the web form share one budget.
	s.loginRL = httputil.NewRateLimiter(cfg.Auth.Login.RateLimitPerSec, cfg.Auth.Login.RateLimitBurst)
	services := app.New(app.Deps{
		Config:             cfg,
		Store:              store,
		Pipeline:           pipeline,
		Notifier:           dispatcher,
		SubscriberNotifier: subNotifier,
		Logger:             logger,
		OnStatusPageChange: s.refreshStatusSlugs,
	})
	s.api = api.New(cfg, store, services, pipeline, logger, s.loginRL)
	if cfg.IsWebUIEnabled() {
		s.web = web.New(cfg, store, services, logger, version, cspDirective, s.loginRL)
	}

	s.refreshStatusSlugs()

	mux := http.NewServeMux()
	s.registerRoutes(mux)

	handler := s.routeErrors(mux)
	if cfg.IsWebUIEnabled() {
		handler = s.statusPageRouter(handler)
	}
	// Transfer handlers apply their own authenticated, bounded JSON/multipart
	// limits before parsing. A normal small request cap cannot round-trip files.
	handler = bodyLimit(cfg.Server.MaxBodySize, s.p("/api/v1/agent/results"), s.p("/api/v1/import"), s.p("/settings/import"))(handler)
	s.rateLimiter = httputil.NewRateLimiter(cfg.Server.RateLimitPerSec, cfg.Server.RateLimitBurst)
	handler = s.rateLimiter.Middleware(cfg.TrustedNets())(handler)
	handler = cors(cfg.Server.CORSOrigins)(handler)
	handler = secureHeaders(cfg.Server.FrameAncestors, cfg.TrustedNets())(handler)
	handler = requestLogMiddleware(s.reqLogWriter, cfg.Server.BasePath, cfg.TrustedNets())(handler)
	handler = logging(logger)(handler)
	handler = requestID()(handler)
	handler = recovery(logger)(handler)

	s.handler = handler
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

// Close stops the background goroutines of the server's rate limiters and
// handlers. Call it once, after the HTTP server has shut down.
func (s *Server) Close() {
	s.rateLimiter.Stop()
	s.loginRL.Stop()
	if s.web != nil {
		s.web.Stop()
	}
}

func (s *Server) RequestLogWriter() *RequestLogWriter {
	return s.reqLogWriter
}

func (s *Server) EventBroker() *EventBroker {
	return s.events
}

func (s *Server) p(path string) string {
	return s.cfg.Server.BasePath + path
}

// routeErrors replaces the mux's plain-text 404 and 405 replies with the API's
// JSON errors and, when there is a web UI, its error page.
func (s *Server) routeErrors(mux *http.ServeMux) http.Handler {
	apiPrefix := s.p("/api/")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, pattern := mux.Handler(r)
		if pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		// No route matched: h is the mux's 404 or 405 handler. Run it
		// against a discarding writer to learn which, and keep Allow.
		rec := &statusRecorder{header: http.Header{}, code: http.StatusNotFound}
		h.ServeHTTP(rec, r)
		if allow := rec.header.Get("Allow"); allow != "" {
			w.Header().Set("Allow", allow)
		}
		if s.web == nil || strings.HasPrefix(r.URL.Path, apiPrefix) {
			httputil.WriteError(w, rec.code, strings.ToLower(http.StatusText(rec.code)))
			return
		}
		s.web.Unmatched(w, r, rec.code)
	})
}

type statusRecorder struct {
	header http.Header
	code   int
}

func (s *statusRecorder) Header() http.Header         { return s.header }
func (s *statusRecorder) Write(p []byte) (int, error) { return len(p), nil }
func (s *statusRecorder) WriteHeader(code int)        { s.code = code }
