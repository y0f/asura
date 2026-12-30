package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/pageauth"
	"github.com/y0f/asura/v4/internal/storage"
)

type publicMonitor struct {
	ID          int64                  `json:"id"`
	Name        string                 `json:"name"`
	Type        string                 `json:"type"`
	Status      string                 `json:"status"`
	Uptime90d   *float64               `json:"uptime_90d"`
	TotalChecks int64                  `json:"total_checks"`
	DailyUptime []*storage.DailyUptime `json:"daily_uptime"`
}

func publicMonitors(snapshot *storage.PublicStatusPageSnapshot) []publicMonitor {
	result := make([]publicMonitor, 0, len(snapshot.Monitors))
	for _, m := range snapshot.Monitors {
		daily := snapshot.DailyUptime[m.ID]
		uptime, total := storage.SummarizeUptime(daily)
		var measured *float64
		if total > 0 {
			measured = &uptime
		}
		result = append(result, publicMonitor{
			ID:          m.ID,
			Name:        m.Name,
			Type:        m.Type,
			Status:      m.Status,
			Uptime90d:   measured,
			TotalChecks: total,
			DailyUptime: nonNil(daily),
		})
	}
	return result
}

func (h *Handler) PublicStatusPage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	sp, err := h.store.GetStatusPage(ctx, id)
	if err != nil {
		h.fail(w, r, app.StoreError(err, statusPageMissing, "failed to get status page"))
		return
	}

	// The JSON is served for every public (enabled) page; api_enabled
	// ("Public JSON API") additionally serves it while the page is not
	// public. SubscribeAPI requires both.
	if !sp.Enabled && !sp.APIEnabled {
		httputil.WriteError(w, http.StatusNotFound, "status page is not enabled")
		return
	}
	if !h.requireStatusPageAuth(w, r, sp) {
		return
	}

	now := time.Now().UTC()
	snapshot, err := h.store.GetPublicStatusPageSnapshot(ctx, sp.ID, storage.PublicStatusPageAccess{
		ExpectedPasswordHash: sp.PasswordHash, Audience: storage.PublicStatusPageJSON,
	}, now, true)
	if err != nil {
		h.fail(w, r, app.StoreError(err, statusPageMissing, "failed to load status page"))
		return
	}
	sp = snapshot.Page
	overall := httputil.OverallStatus(snapshot.Monitors)

	w.Header().Set("Cache-Control", "no-store")
	if sp.PasswordHash == "" {
		w.Header().Set("Cache-Control", "public, max-age=30")
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"page": map[string]string{
			"title":       sp.Title,
			"description": sp.Description,
		},
		"overall_status": overall,
		"maintenance":    snapshot.Maintenance,
		"monitors":       publicMonitors(snapshot),
		"incidents":      nonNil(snapshot.Incidents),
	})
}

func (h *Handler) requireStatusPageAuth(w http.ResponseWriter, r *http.Request, sp *storage.StatusPage) bool {
	if sp.PasswordHash == "" {
		return true
	}
	ip := httputil.ExtractIP(r, h.cfg.TrustedNets())
	valid, limited := false, false
	if r.Header.Get(statusPagePasswordHeader) != "" {
		// Failed header passwords share the web login attempt budget.
		valid, limited = h.loginRL.LimitFailures(ip, func() bool {
			return statusPageAuthValid(r, sp.ID, sp.PasswordHash)
		})
		if valid {
			sp.PasswordHash = httputil.UpgradeStatusPagePassword(r.Context(), h.store, h.logger, sp.ID, sp.PasswordHash, r.Header.Get(statusPagePasswordHeader))
		}
	} else {
		valid = statusPageAuthValid(r, sp.ID, sp.PasswordHash)
	}
	if limited {
		h.loginRL.RetryAfter(w, ip)
		httputil.WriteError(w, http.StatusTooManyRequests, "too many password attempts")
		return false
	}
	if !valid {
		httputil.WriteError(w, http.StatusUnauthorized, "status page is password protected")
		return false
	}
	return true
}

// statusPagePasswordHeader lets API clients without the web UI's auth cookie
// read a password-protected status page.
const statusPagePasswordHeader = "X-Status-Page-Password"

// statusPageAuthValid reports whether the request carries a valid status-page
// auth cookie (as set by the web auth handler) or the page password in the
// X-Status-Page-Password header.
func statusPageAuthValid(r *http.Request, pageID int64, passwordHash string) bool {
	if pw := r.Header.Get(statusPagePasswordHeader); pw != "" {
		return pageauth.Verify(passwordHash, pw)
	}
	c, err := r.Cookie(fmt.Sprintf("sp_auth_%d", pageID))
	if err != nil {
		return false
	}
	return pageauth.VerifyCookie(c.Value, pageID, passwordHash, time.Now())
}
