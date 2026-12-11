package web

import (
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/a-h/templ"
	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

type Handler struct {
	cfg               *config.Config
	store             storage.Store
	app               *app.App
	logger            *slog.Logger
	version           string
	startTime         time.Time
	cspFrameDirective string
	loginRL           *httputil.RateLimiter
	totpKeyRL         *httputil.RateLimiter
	totpMu            sync.Mutex
	totpChallenges    map[string]*totpChallenge
	revealMu          sync.Mutex
	agentReveals      map[string]agentReveal
	stopped           chan struct{}
}

func (h *Handler) Stop() {
	close(h.stopped)
	if h.totpKeyRL != nil {
		h.totpKeyRL.Stop()
	}
}

// TOTP failures are also limited per API key, so guesses for one key cannot be
// spread across many client addresses: 10 failures, then one per 90 seconds.
const (
	totpKeyFailuresPerSec = 1.0 / 90
	totpKeyFailureBurst   = 10
)

// New returns the web UI handler. loginRL throttles login and password form
// attempts per client IP; it is shared with the API, and the caller owns and
// stops it.
func New(cfg *config.Config, store storage.Store, services *app.App, logger *slog.Logger,
	version, cspDirective string, loginRL *httputil.RateLimiter) *Handler {
	h := &Handler{
		cfg:               cfg,
		store:             store,
		app:               services,
		logger:            logger,
		version:           version,
		startTime:         time.Now(),
		cspFrameDirective: cspDirective,
		loginRL:           loginRL,
		totpKeyRL:         httputil.NewRateLimiter(totpKeyFailuresPerSec, totpKeyFailureBurst),
		totpChallenges:    make(map[string]*totpChallenge),
		stopped:           make(chan struct{}),
	}
	go h.cleanupTOTPChallenges()
	return h
}

// newLayoutParams describes the page being rendered and shows a pending toast.
func (h *Handler) newLayoutParams(w http.ResponseWriter, r *http.Request, title, active string) views.LayoutParams {
	lp := h.navigation(r)
	lp.Title, lp.Active = title, active
	lp.ToastKind, lp.ToastMsg = h.takeToast(w, r)
	return lp
}

// navigation describes what the signed-in key may visit.
func (h *Handler) navigation(r *http.Request) views.LayoutParams {
	key := httputil.GetAPIKey(r.Context())
	return views.LayoutParams{
		Username:   actor(r).Name(),
		Perms:      key.PermissionMap(),
		Access:     key,
		SuperAdmin: actor(r).SuperAdmin(),
		Version:    h.version,
		BasePath:   h.cfg.Server.BasePath,
	}
}

func (h *Handler) renderComponent(w http.ResponseWriter, r *http.Request, c templ.Component) {
	h.renderComponentWithCSP(w, r, c, componentCSP+h.cspFrameDirective)
}

const componentCSP = "default-src 'self'; script-src 'self' 'unsafe-inline' 'unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; "

func (h *Handler) renderComponentWithCSP(w http.ResponseWriter, r *http.Request, c templ.Component, policy string) {
	setPageHeaders(w, policy)
	if err := c.Render(r.Context(), w); err != nil {
		h.logger.Error("templ render", "error", err)
	}
}

func setPageHeaders(w http.ResponseWriter, policy string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", policy)
}

func (h *Handler) redirect(w http.ResponseWriter, r *http.Request, path string) {
	http.Redirect(w, r, h.cfg.Server.BasePath+path, http.StatusSeeOther)
}

// RedirectTo leads to path, or to a page the key may read.
func (h *Handler) RedirectTo(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { h.redirectToReadable(w, r, path) }
}

// redirectToReadable redirects to path, or to the first page the key may read
// when it may not read that one.
func (h *Handler) redirectToReadable(w http.ResponseWriter, r *http.Request, path string) {
	h.redirect(w, r, h.readablePath(r, path))
}

func (h *Handler) readablePath(r *http.Request, path string) string {
	nav := h.navigation(r)
	if nav.CanVisit(path) {
		return path
	}
	nav.BasePath = ""
	return nav.HomePath()
}
