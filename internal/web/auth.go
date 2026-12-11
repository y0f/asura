package web

import (
	"cmp"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

const loginInternalError = "Internal error"

func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	h.loginError(w, r, "")
}

func (h *Handler) Home(w http.ResponseWriter, r *http.Request) {
	key := httputil.GetAPIKey(r.Context())
	if key == nil {
		h.forbidden(w, r)
		return
	}
	landing := views.LandingPath(key.CapabilityMap())
	switch landing {
	case "":
		h.forbidden(w, r)
	case "/":
		h.Dashboard(w, r)
	default:
		http.Redirect(w, r, h.cfg.Server.BasePath+landing, http.StatusSeeOther)
	}
}

func (h *Handler) LoginPost(w http.ResponseWriter, r *http.Request) {
	// A cross-site form must not sign the browser in to an attacker's key.
	if !h.requireSameOrigin(w, r) {
		return
	}
	if h.cookieRefused(r) {
		h.loginError(w, r, "Signing in needs HTTPS, because the session cookie is only sent over HTTPS. Open Asura over HTTPS, or set auth.session.cookie_secure to false.")
		return
	}
	ip := httputil.ExtractIP(r, h.cfg.TrustedNets())

	if !h.loginRL.Allow(ip) {
		h.auditLogin(r, "login_rate_limited", "", ip)
		h.loginLimited(w, r)
		return
	}

	key := r.FormValue("api_key")
	if key == "" {
		h.loginError(w, r, "API key is required")
		return
	}

	apiKey, ok := h.cfg.LookupAPIKey(key)
	if !ok {
		h.auditLogin(r, "login_failed", "", ip)
		h.loginError(w, r, "Invalid API key")
		return
	}

	if apiKey.TOTP {
		_, err := h.store.GetTOTPKey(r.Context(), apiKey.Name)
		if err != nil {
			h.loginError(w, r, "TOTP enabled but not configured. Run: asura --setup-totp "+apiKey.Name)
			return
		}
		h.askTOTP(w, r, apiKey, "")
		return
	}

	if h.cfg.Auth.TOTP.Required {
		h.loginError(w, r, "Two-factor authentication is required. Contact your administrator.")
		return
	}

	h.createSessionAndLogin(w, r, apiKey, ip)
}

func (h *Handler) loginError(w http.ResponseWriter, r *http.Request, message string) {
	h.renderComponent(w, r, views.LoginPage(views.LoginParams{BasePath: h.cfg.Server.BasePath, Error: message, Next: h.returnPath(r.FormValue("next"))}))
}

func (h *Handler) loginLimited(w http.ResponseWriter, r *http.Request) {
	h.loginError(w, r, "Too many login attempts. Try again later.")
}

func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil && cookie.Value != "" {
		tokenHash := hashSessionToken(cookie.Value)
		if err := h.store.DeleteSession(r.Context(), tokenHash); err != nil {
			h.logger.Error("web: delete session on logout", "error", err)
		}
	}

	h.clearSessionCookie(w)
	http.Redirect(w, r, h.cfg.Server.BasePath+"/login", http.StatusSeeOther)
}

func (h *Handler) auditLogin(r *http.Request, action, keyName, ip string) {
	h.app.Audit.Record(r.Context(), storage.AuditEntry{Action: action, Entity: "session", APIKeyName: keyName, Detail: ip})
}

// requireSameOrigin answers a form that was not sent from Asura.
func (h *Handler) requireSameOrigin(w http.ResponseWriter, r *http.Request) bool {
	if h.sameOrigin(r) {
		return true
	}
	origin := formOrigin(r)
	h.logger.Warn("web: form rejected because its origin is not this server",
		"origin", origin.Scheme+"://"+origin.Host, "host", r.Host, "external_url", h.cfg.Server.ExternalURL)
	message := "This request did not come from Asura. Go back, reload the page and try again."
	if lostPort(origin.Host, r.Host) {
		message = fmt.Sprintf("Your browser is at %s, but Asura received the request for %s. If a proxy sits in front of Asura, set server.external_url to the address in your browser.", origin.Host, r.Host)
	}
	h.errorPage(w, r, http.StatusForbidden, message)
	return false
}

// sameOrigin reports whether a form was sent from Asura. Browsers say so in
// Sec-Fetch-Site, but not over plain HTTP. There the form's origin must be the
// address it was sent to or the configured one, which a proxy may have hidden.
func (h *Handler) sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site == "same-origin" || site == "none"
	}
	origin := formOrigin(r)
	if origin.Host == "" {
		return false
	}
	if external, err := url.Parse(h.cfg.Server.ExternalURL); err == nil && origin.Scheme == external.Scheme && strings.EqualFold(origin.Host, external.Host) {
		return true
	}
	return strings.EqualFold(origin.Host, r.Host) || strings.EqualFold(origin.Host, h.forwardedHost(r))
}

// formOrigin is the address of the page that sent a form, as its browser sees
// it. Without one it is empty.
func formOrigin(r *http.Request) *url.URL {
	origin, err := url.Parse(cmp.Or(r.Header.Get("Origin"), r.Header.Get("Referer")))
	if err != nil {
		return &url.URL{}
	}
	return origin
}

// lostPort reports whether two hosts differ only in their port, as they do
// behind a proxy that does not pass it on.
func lostPort(a, b string) bool {
	one, other := url.URL{Host: a}, url.URL{Host: b}
	return one.Hostname() != "" && strings.EqualFold(one.Hostname(), other.Hostname()) && one.Port() != other.Port()
}

// cookieRefused reports whether the browser drops the session cookie, because
// it is marked secure and the form was sent over plain HTTP. Browsers make an
// exception for the local machine, and say so by sending Sec-Fetch-Site.
func (h *Handler) cookieRefused(r *http.Request) bool {
	if !h.cfg.Auth.Session.CookieSecure || r.TLS != nil || r.Header.Get("Sec-Fetch-Site") != "" {
		return false
	}
	origin := formOrigin(r)
	local := origin.Hostname() == "localhost" || net.ParseIP(origin.Hostname()).IsLoopback()
	return origin.Scheme == "http" && !local
}

// forwardedHost is the host a trusted proxy received the request for.
func (h *Handler) forwardedHost(r *http.Request) string {
	remote, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(remote); ip != nil && h.cfg.IsTrustedProxy(ip) {
		return r.Header.Get("X-Forwarded-Host")
	}
	return ""
}

// signIn sends a visitor to the login page, which leads back.
func (h *Handler) signIn(w http.ResponseWriter, r *http.Request) {
	login := h.cfg.Server.BasePath + "/login"
	next := ""
	switch {
	case r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Boosted") != "true":
		if current, err := url.Parse(r.Header.Get("HX-Current-URL")); err == nil {
			next = h.returnPath(current.RequestURI())
		}
	case r.Method == http.MethodGet:
		next = h.returnPath(r.URL.RequestURI())
	}
	if next != "" {
		login += "?" + url.Values{"next": {next}}.Encode()
	}
	if r.Header.Get("HX-Request") == "true" {
		// htmx would follow a plain redirect and swap the login page in.
		w.Header().Set("HX-Redirect", login)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	http.Redirect(w, r, login, http.StatusSeeOther)
}

// returnPath is the page to open after signing in, or "" for the landing page
// and for anything that is not a page of this site.
func (h *Handler) returnPath(next string) string {
	home := h.cfg.Server.BasePath + "/"
	target, err := url.Parse(next)
	if err != nil || target.Scheme != "" || target.Host != "" || strings.HasPrefix(target.Path, "//") ||
		strings.ContainsRune(target.Path, '\\') || !strings.HasPrefix(target.Path, home) || target.RequestURI() == home {
		return ""
	}
	return target.RequestURI()
}
