package server

import (
	"net/http"
	"slices"
	"strings"

	"github.com/y0f/asura/v4/internal/web"
)

// page is a route of the web interface. It needs a session, and a key with
// the permissions. Handlers authorize what depends on the object themselves.
type page struct {
	pattern     string
	handler     http.HandlerFunc
	permissions []string
}

func (s *Server) registerWeb(mux *http.ServeMux) {
	h := s.web
	mux.Handle("GET "+s.p("/static/"), http.StripPrefix(s.p("/static/"), staticFiles()))
	mux.HandleFunc("GET "+s.p("/login"), h.Login)
	mux.HandleFunc("POST "+s.p("/login"), h.LoginPost)
	mux.HandleFunc("GET "+s.p("/login/totp"), h.TOTPLogin)
	mux.HandleFunc("POST "+s.p("/login/totp"), h.TOTPLoginPost)
	if s.cfg.Server.BasePath != "" {
		mux.Handle("GET "+s.cfg.Server.BasePath, http.RedirectHandler(s.p("/"), http.StatusMovedPermanently))
	}

	pages := slices.Concat([]page{
		{"GET /{$}", h.Home, nil},
		{"POST /logout", h.Logout, nil},
		{"GET /events", s.serveEvents, nil},
		{"GET /monitors/{id}/chart", s.api.MonitorChart, []string{"monitors.read"}},
	}, monitorPages(h), incidentPages(h), alertPages(h), statusPages(h), organizationPages(h), systemPages(h), rejectedEdits(h))
	for _, page := range pages {
		method, path, _ := strings.Cut(page.pattern, " ")
		mux.Handle(method+" "+s.p(path), h.RequireAuth(h.RequirePermissions(page.handler, page.permissions...)))
	}
}

// rejectedEdits leads to the list from the address that a rejected edit was
// sent to and is shown at.
func rejectedEdits(h *web.Handler) []page {
	pages := []page{{"GET /on-call/{id}/override", h.RedirectTo("/on-call"), nil}}
	for _, list := range []string{"/tags", "/notifications", "/escalation-policies", "/maintenance", "/proxies", "/on-call", "/status-pages", "/agents"} {
		pages = append(pages, page{"GET " + list + "/{id}", h.RedirectTo(list), nil})
	}
	return pages
}

func monitorPages(h *web.Handler) []page {
	return []page{
		{"GET /monitors", h.Monitors, []string{"monitors.read"}},
		{"GET /monitors/new", h.MonitorForm, []string{"monitors.create"}},
		{"GET /monitors/{id}", h.MonitorDetail, []string{"monitors.read"}},
		{"GET /monitors/{id}/edit", h.MonitorForm, []string{"monitors.read", "monitors.update"}},
		{"POST /monitors", h.MonitorCreate, []string{"monitors.create"}},
		{"POST /monitors/{id}", h.MonitorUpdate, []string{"monitors.update"}},
		{"POST /monitors/{id}/delete", h.MonitorDelete, []string{"monitors.delete"}},
		{"POST /monitors/{id}/pause", h.MonitorPause, []string{"monitors.pause"}},
		{"POST /monitors/{id}/resume", h.MonitorResume, []string{"monitors.resume"}},
		{"POST /monitors/{id}/clone", h.MonitorClone, []string{"monitors.read", "monitors.clone"}},
		{"POST /monitors/{id}/status", h.MonitorSetManualStatus, []string{"monitors.status"}},
		{"POST /monitors/{id}/token", h.HeartbeatReplaceURL, []string{"monitors.read", "monitors.update"}},
		{"POST /monitors/bulk", h.MonitorBulk, nil},
	}
}

func incidentPages(h *web.Handler) []page {
	return []page{
		{"GET /incidents", h.Incidents, []string{"incidents.read"}},
		{"GET /incidents/{id}", h.IncidentDetail, []string{"incidents.read"}},
		{"POST /incidents/{id}/ack", h.IncidentAck, []string{"incidents.acknowledge"}},
		{"POST /incidents/{id}/resolve", h.IncidentResolve, []string{"incidents.resolve"}},
		{"POST /incidents/{id}/severity", h.IncidentSeverity, []string{"incidents.severity"}},
		{"POST /incidents/{id}/delete", h.IncidentDelete, []string{"incidents.delete"}},

		{"GET /sla", h.SLAReport, []string{"sla.read"}},
		{"GET /sla/export", h.SLAExport, []string{"sla.read"}},
	}
}

func alertPages(h *web.Handler) []page {
	return []page{
		{"GET /notifications", h.Notifications, []string{"notifications.read"}},
		{"GET /notifications/history", h.NotificationHistory, []string{"notification_history.read"}},
		{"POST /notifications", h.NotificationCreate, []string{"notifications.create"}},
		{"POST /notifications/{id}", h.NotificationUpdate, []string{"notifications.update"}},
		{"POST /notifications/{id}/delete", h.NotificationDelete, []string{"notifications.delete"}},
		{"POST /notifications/{id}/test", h.NotificationTest, []string{"notifications.test"}},

		{"GET /escalation-policies", h.EscalationPolicies, []string{"escalation_policies.read"}},
		{"POST /escalation-policies", h.EscalationPolicyCreate, []string{"escalation_policies.create", "notifications.read"}},
		{"POST /escalation-policies/{id}", h.EscalationPolicyUpdate, []string{"escalation_policies.update"}},
		{"POST /escalation-policies/{id}/delete", h.EscalationPolicyDelete, []string{"escalation_policies.delete"}},

		{"GET /on-call", h.OnCallRotations, []string{"on_call.read"}},
		{"POST /on-call", h.OnCallCreate, []string{"on_call.create"}},
		{"POST /on-call/{id}", h.OnCallUpdate, []string{"on_call.update"}},
		{"POST /on-call/{id}/delete", h.OnCallDelete, []string{"on_call.delete"}},
		{"POST /on-call/{id}/override", h.OnCallOverride, []string{"on_call.override"}},

		{"GET /maintenance", h.Maintenance, []string{"maintenance.read"}},
		{"POST /maintenance", h.MaintenanceCreate, []string{"maintenance.create"}},
		{"POST /maintenance/{id}", h.MaintenanceUpdate, []string{"maintenance.update"}},
		{"POST /maintenance/{id}/delete", h.MaintenanceDelete, []string{"maintenance.delete"}},
		{"POST /maintenance/{id}/toggle", h.MaintenanceToggle, []string{"maintenance.toggle"}},
	}
}

func statusPages(h *web.Handler) []page {
	return []page{
		{"GET /status-pages", h.StatusPages, []string{"status_pages.read"}},
		{"GET /status-pages/new", h.StatusPageForm, []string{"status_pages.create"}},
		{"GET /status-pages/{id}/edit", h.StatusPageForm, []string{"status_pages.read", "status_pages.update"}},
		{"POST /status-pages", h.StatusPageCreate, []string{"status_pages.create"}},
		{"POST /status-pages/{id}", h.StatusPageUpdate, []string{"status_pages.update"}},
		{"POST /status-pages/{id}/delete", h.StatusPageDelete, []string{"status_pages.delete"}},
		{"POST /status-pages/{id}/subscribers/{subId}/delete", h.SubscriberDelete, []string{"subscribers.delete"}},
	}
}

func organizationPages(h *web.Handler) []page {
	return []page{
		{"GET /groups", h.Groups, []string{"groups.read"}},
		{"GET /groups/{id}", h.GroupDetail, []string{"groups.read"}},
		{"POST /groups", h.GroupCreate, []string{"groups.create"}},
		{"POST /groups/{id}", h.GroupUpdate, []string{"groups.update"}},
		{"POST /groups/{id}/delete", h.GroupDelete, []string{"groups.delete"}},

		{"GET /tags", h.Tags, []string{"tags.read"}},
		{"POST /tags", h.TagCreate, []string{"tags.create"}},
		{"POST /tags/{id}", h.TagUpdate, []string{"tags.update"}},
		{"POST /tags/{id}/delete", h.TagDelete, []string{"tags.delete"}},
	}
}

func systemPages(h *web.Handler) []page {
	return []page{
		{"GET /agents", h.Agents, []string{"agents.read"}},
		{"POST /agents", h.AgentCreate, []string{"agents.create"}},
		{"POST /agents/{id}", h.AgentUpdate, []string{"agents.update"}},
		{"POST /agents/{id}/token", h.AgentReplaceToken, []string{"agents.update"}},
		{"POST /agents/{id}/delete", h.AgentDelete, []string{"agents.delete"}},

		{"GET /proxies", h.Proxies, []string{"proxies.read"}},
		{"GET /proxies/new", h.ProxyForm, []string{"proxies.create"}},
		{"GET /proxies/{id}/edit", h.ProxyForm, []string{"proxies.read", "proxies.update"}},
		{"POST /proxies", h.ProxyCreate, []string{"proxies.create"}},
		{"POST /proxies/{id}", h.ProxyUpdate, []string{"proxies.update"}},
		{"POST /proxies/{id}/delete", h.ProxyDelete, []string{"proxies.delete"}},

		{"GET /logs", h.RequestLogs, []string{"request_logs.read"}},

		{"GET /audit", h.AuditLog, []string{"audit.read"}},

		{"GET /settings/appearance", h.Appearance, nil},
		{"GET /settings/search", h.Search, nil},
		{"GET /settings", h.Settings, []string{"settings.read"}},
		{"GET /settings/export", h.ExportConfig, nil},
		{"POST /settings/import", h.ImportConfig, nil},
		{"POST /settings/vacuum", h.DBVacuum, []string{"database.maintain"}},
	}
}
