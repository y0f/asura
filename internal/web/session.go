package web

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

// The proxy examples in deploy/nginx.conf and docs/deployment.md also use this name.
const sessionCookie = "asura_session"

func hashSessionToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func generateSessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (h *Handler) createSessionAndLogin(w http.ResponseWriter, r *http.Request, apiKey *config.APIKeyConfig, ip string) {
	landing := views.LandingPath(apiKey.CapabilityMap())
	if landing == "" {
		h.loginError(w, r, "This API key does not have access to any application pages. Ask an administrator for a read permission.")
		return
	}

	token, err := generateSessionToken()
	if err != nil {
		h.logger.Error("generate session token", "error", err)
		h.loginError(w, r, loginInternalError)
		return
	}

	sess := &storage.Session{
		TokenHash:  hashSessionToken(token),
		APIKeyName: apiKey.Name,
		KeyHash:    apiKey.Hash,
		IPAddress:  ip,
		ExpiresAt:  time.Now().Add(h.cfg.Auth.Session.Lifetime),
	}
	if err := h.store.CreateSession(r.Context(), sess); err != nil {
		h.logger.Error("create session", "error", err)
		h.loginError(w, r, loginInternalError)
		return
	}

	h.writeSessionCookie(w, token, int(h.cfg.Auth.Session.Lifetime.Seconds()))

	h.auditLogin(r, "login_success", apiKey.Name, ip)
	http.Redirect(w, r, cmp.Or(h.returnPath(r.FormValue("next")), h.cfg.Server.BasePath+landing), http.StatusSeeOther)
}

func (h *Handler) writeSessionCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     h.cfg.Server.BasePath + "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   h.cfg.Auth.Session.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) clearSessionCookie(w http.ResponseWriter) {
	h.writeSessionCookie(w, "", -1)
}

func (h *Handler) RequireAuth(next http.Handler) http.Handler {
	return h.withSession(next, http.HandlerFunc(h.signIn))
}

// withSession continues as signedIn with the session's API key in the request
// context, or as signedOut without a valid session.
func (h *Handler) withSession(signedIn, signedOut http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookie)
		if err != nil || cookie.Value == "" {
			signedOut.ServeHTTP(w, r)
			return
		}

		tokenHash := hashSessionToken(cookie.Value)
		sess, err := h.store.GetSessionByTokenHash(r.Context(), tokenHash)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				h.clearSessionCookie(w)
				signedOut.ServeHTTP(w, r)
				return
			}
			// A transient DB error says nothing about the session's validity:
			// keep the cookie so the user stays signed in once it clears.
			h.logger.Error("session lookup", "error", err)
			w.Header().Set("Retry-After", "1")
			h.errorPage(w, r, http.StatusServiceUnavailable, "Your session could not be checked. Reload the page.")
			return
		}

		now := time.Now()
		apiKey := h.cfg.LookupAPIKeyByName(sess.APIKeyName)
		rotated := apiKey != nil && sess.KeyHash != "" && sess.KeyHash != apiKey.Hash
		if rotated || apiKey == nil || now.After(sess.ExpiresAt) {
			if err := h.store.DeleteSession(r.Context(), tokenHash); err != nil {
				h.logger.Error("web: delete ended session", "error", err)
			}
			if rotated {
				h.auditLogin(r, "session_key_rotated", sess.APIKeyName, httputil.ExtractIP(r, h.cfg.TrustedNets()))
			}
			h.clearSessionCookie(w)
			signedOut.ServeHTTP(w, r)
			return
		}

		lifetime := h.cfg.Auth.Session.Lifetime
		if now.After(sess.ExpiresAt.Add(-lifetime / 2)) {
			newExpiry := now.Add(lifetime)
			if err := h.store.ExtendSession(r.Context(), tokenHash, newExpiry); err != nil {
				h.logger.Error("web: extend session", "error", err)
			}
			h.writeSessionCookie(w, cookie.Value, int(lifetime.Seconds()))
		}

		ctx := context.WithValue(r.Context(), httputil.CtxKeyAPIKey, apiKey)
		ctx = context.WithValue(ctx, httputil.CtxKeySessionTokenHash, tokenHash)
		signedIn.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequirePermissions admits every coarse capability and checks form origins.
// Handlers must separately authorize each object and current affected targets.
// With no scopes, the handler must authorize its operation itself.
func (h *Handler) RequirePermissions(next http.Handler, scopes ...string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k := httputil.GetAPIKey(r.Context())
		if !k.HasAllCapabilities(scopes...) {
			h.forbidden(w, r)
			return
		}
		if r.Method == http.MethodPost && !h.requireSameOrigin(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}
