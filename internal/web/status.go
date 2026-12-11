package web

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/pageauth"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

func statusPageCookie(pageID int64) string {
	return fmt.Sprintf("sp_auth_%d", pageID)
}

func (h *Handler) checkStatusPageAuth(r *http.Request, pageID int64, passwordHash string) bool {
	c, err := r.Cookie(statusPageCookie(pageID))
	if err != nil {
		return false
	}
	return pageauth.VerifyCookie(c.Value, pageID, passwordHash, time.Now())
}

// requireStatusPageAuth redirects to the status page's password form and
// returns false when sp is password-protected and the request is not
// authenticated for it.
func (h *Handler) requireStatusPageAuth(w http.ResponseWriter, r *http.Request, sp *storage.StatusPage) bool {
	if sp.PasswordHash == "" || h.checkStatusPageAuth(r, sp.ID, sp.PasswordHash) {
		return true
	}
	http.Redirect(w, r, h.cfg.Server.BasePath+"/"+sp.Slug+"/auth", http.StatusFound)
	return false
}

// publicStatusPage loads a page visitors may see, or answers for one they
// may not.
func (h *Handler) publicStatusPage(w http.ResponseWriter, r *http.Request, pageID int64) (*storage.StatusPage, bool) {
	page, err := h.store.GetStatusPage(r.Context(), pageID)
	if err != nil {
		h.failRead(w, r, err, "failed to load status page")
		return nil, false
	}
	if !page.Enabled {
		h.notFound(w, r)
		return nil, false
	}
	return page, true
}

// publicSnapshot loads the current state of a public page that the visitor is
// authenticated for, or answers the request itself.
func (h *Handler) publicSnapshot(w http.ResponseWriter, r *http.Request, pageID int64, now time.Time, withUptime bool) (*storage.PublicStatusPageSnapshot, bool) {
	page, ok := h.publicStatusPage(w, r, pageID)
	if !ok || !h.requireStatusPageAuth(w, r, page) {
		return nil, false
	}
	snapshot, err := h.store.GetPublicStatusPageSnapshot(r.Context(), page.ID, storage.PublicStatusPageAccess{
		ExpectedPasswordHash: page.PasswordHash, Audience: storage.PublicStatusPageWeb,
	}, now, withUptime)
	if err != nil {
		h.failRead(w, r, err, "failed to load status page")
		return nil, false
	}
	return snapshot, true
}

func (h *Handler) StatusPageByID(w http.ResponseWriter, r *http.Request, pageID int64) {
	h.renderStatusPage(w, r, pageID, nil)
}

// renderStatusPage shows a public page. A draft is a rejected subscription.
func (h *Handler) renderStatusPage(w http.ResponseWriter, r *http.Request, pageID int64, draft *views.SubscriptionDraft) {
	now := time.Now().UTC()
	snapshot, ok := h.publicSnapshot(w, r, pageID, now, true)
	if !ok {
		return
	}
	page := snapshot.Page
	monitors := publicMonitors(snapshot, now)
	groups := groupPublicMonitors(monitors)

	branding, policy := h.publicStatusBranding(page)
	w.Header().Set("Referrer-Policy", "no-referrer")
	if page.PasswordHash != "" || draft != nil {
		w.Header().Set("Cache-Control", "no-store")
	}
	h.renderComponentWithCSP(w, r, views.PublicStatusPage(views.PublicStatusPageParams{
		Title:                page.Title,
		BasePath:             h.cfg.Server.BasePath,
		Config:               branding,
		Monitors:             monitors,
		Groups:               groups,
		HasGroups:            len(groups) > 1 || (len(groups) == 1 && groups[0].Name != ""),
		Overall:              httputil.OverallStatus(snapshot.Monitors),
		Incidents:            snapshot.Incidents,
		HasIncidents:         len(snapshot.Incidents) > 0,
		SubscriptionsEnabled: h.cfg.Subscriptions.Enabled,
		Message:              subscriptionNotices[r.URL.Query().Get("msg")],
		Subscription:         draft,
	}), policy)
}

func publicMonitors(snapshot *storage.PublicStatusPageSnapshot, now time.Time) []views.MonitorWithUptime {
	groupNames := make(map[int64]string, len(snapshot.Members))
	for _, member := range snapshot.Members {
		groupNames[member.MonitorID] = member.GroupName
	}
	monitors := make([]views.MonitorWithUptime, len(snapshot.Monitors))
	for i, m := range snapshot.Monitors {
		daily := snapshot.DailyUptime[m.ID]
		uptime, total := storage.SummarizeUptime(daily)
		label := "\u2014"
		if total > 0 {
			label = views.UptimeFmt(uptime)
		}
		monitors[i] = views.MonitorWithUptime{
			Monitor:     m,
			DailyBars:   buildDailyBars(daily, now),
			Uptime90d:   uptime,
			UptimeLabel: label,
			GroupName:   groupNames[m.ID],
		}
	}
	return monitors
}

// groupPublicMonitors keeps the order in which the groups first appear.
func groupPublicMonitors(monitors []views.MonitorWithUptime) []views.MonitorGroup {
	var groups []views.MonitorGroup
	index := make(map[string]int)
	for _, m := range monitors {
		i, ok := index[m.GroupName]
		if !ok {
			i = len(groups)
			index[m.GroupName] = i
			groups = append(groups, views.MonitorGroup{Name: m.GroupName})
		}
		groups[i].Monitors = append(groups[i].Monitors, m)
	}
	return groups
}

// passwordErrors are the texts behind the password form's ?error= codes.
var passwordErrors = map[string]string{
	"1":       "Incorrect password. Try again.",
	"limited": "Too many attempts. Try again later.",
	"https":   "This page only remembers a password over HTTPS. Open it over HTTPS.",
}

func (h *Handler) StatusPageAuthGet(w http.ResponseWriter, r *http.Request, pageID int64) {
	w.Header().Set("Cache-Control", "no-store")
	page, ok := h.publicStatusPage(w, r, pageID)
	if !ok {
		return
	}
	if page.PasswordHash == "" || h.checkStatusPageAuth(r, pageID, page.PasswordHash) {
		http.Redirect(w, r, h.cfg.Server.BasePath+"/"+page.Slug, http.StatusFound)
		return
	}
	h.renderComponent(w, r, views.StatusPageAuthPage(views.StatusPageAuthParams{
		Title:    "Protected status page",
		BasePath: h.cfg.Server.BasePath,
		Slug:     page.Slug,
		Error:    passwordErrors[r.URL.Query().Get("error")],
	}))
}

func (h *Handler) StatusPageAuthPost(w http.ResponseWriter, r *http.Request, pageID int64, slug string) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, pageURL := r.Context(), h.cfg.Server.BasePath+"/"+slug
	page, err := h.store.GetStatusPage(ctx, pageID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		h.failRead(w, r, err, "failed to load status page")
		return
	}
	if err != nil || !page.Enabled || page.PasswordHash == "" {
		http.Redirect(w, r, pageURL, http.StatusFound)
		return
	}
	if h.cookieRefused(r) {
		http.Redirect(w, r, pageURL+"/auth?error=https", http.StatusSeeOther)
		return
	}
	if !h.loginRL.Allow(httputil.ExtractIP(r, h.cfg.TrustedNets())) {
		http.Redirect(w, r, pageURL+"/auth?error=limited", http.StatusSeeOther)
		return
	}
	password := r.FormValue("password")
	if !pageauth.Verify(page.PasswordHash, password) {
		http.Redirect(w, r, pageURL+"/auth?error=1", http.StatusSeeOther)
		return
	}
	passwordHash := httputil.UpgradeStatusPagePassword(ctx, h.store, h.logger, page.ID, page.PasswordHash, password)
	value, err := pageauth.IssueCookie(pageID, passwordHash, time.Now())
	if err != nil {
		h.failRead(w, r, err, "failed to authenticate status page")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     statusPageCookie(pageID),
		Value:    value,
		Path:     h.cfg.Server.BasePath + "/",
		MaxAge:   int(pageauth.CookieLifetime / time.Second),
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   h.cfg.Auth.Session.CookieSecure,
	})
	http.Redirect(w, r, pageURL, http.StatusSeeOther)
}

// buildDailyBars returns one bar for each of the last 90 days.
func buildDailyBars(daily []*storage.DailyUptime, now time.Time) []views.DailyBar {
	const days = 90
	byDate := make(map[string]*storage.DailyUptime, len(daily))
	for _, d := range daily {
		byDate[d.Date] = d
	}
	bars := make([]views.DailyBar, days)
	for i := range bars {
		day := now.AddDate(0, 0, i-days+1)
		bar := views.DailyBar{Date: day.Format(time.DateOnly), Label: day.Format("Jan 2, 2006")}
		if d, ok := byDate[bar.Date]; ok && d.TotalChecks > 0 {
			bar.UptimePct, bar.HasData = d.UptimePct, true
		}
		bars[i] = bar
	}
	return bars
}
