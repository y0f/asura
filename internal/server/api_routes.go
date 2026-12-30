package server

import (
	"net/http"
	"strings"

	"github.com/y0f/asura/v4/internal/apidocs"
)

// access is the credential a route demands before its handler runs.
type access struct {
	kind        accessKind
	permissions []string
}

type accessKind int

const (
	accessPublic accessKind = iota
	accessKey
	accessAgent
)

type apiRoute struct {
	pattern string
	access  access
	handler http.HandlerFunc
}

func public() access                      { return access{kind: accessPublic} }
func agentToken() access                  { return access{kind: accessAgent} }
func apiKey(permissions ...string) access { return access{accessKey, permissions} }

// apiRoutes is the whole HTTP API. Routes whose permission depends on the
// request list none here; their handlers authorize it.
func (s *Server) apiRoutes() []apiRoute {
	h := s.api
	return []apiRoute{
		{"GET /api/v1/health", public(), h.Health},
		{"GET /api/v1/openapi.json", public(), apidocs.Document},
		{"GET /api/v1/events", apiKey(), s.serveEvents},
		{"GET /api/v1/overview", apiKey("monitors.read"), h.Overview},
		{"GET /metrics", apiKey("metrics.read"), h.Metrics},

		{"GET /api/v1/monitors", apiKey("monitors.read"), h.ListMonitors},
		{"GET /api/v1/monitors/{id}", apiKey("monitors.read"), h.GetMonitor},
		{"GET /api/v1/monitors/{id}/checks", apiKey("monitors.read"), h.ListChecks},
		{"GET /api/v1/monitors/{id}/metrics", apiKey("monitors.read"), h.MonitorMetrics},
		{"GET /api/v1/monitors/{id}/changes", apiKey("monitors.read"), h.ListChanges},
		{"GET /api/v1/monitors/{id}/chart", apiKey("monitors.read"), h.MonitorChart},
		{"GET /api/v1/monitors/{id}/sla", apiKey("sla.read"), h.MonitorSLA},
		{"POST /api/v1/monitors", apiKey("monitors.create"), h.CreateMonitor},
		{"PUT /api/v1/monitors/{id}", apiKey("monitors.update"), h.UpdateMonitor},
		{"DELETE /api/v1/monitors/{id}", apiKey("monitors.delete"), h.DeleteMonitor},
		{"POST /api/v1/monitors/{id}/pause", apiKey("monitors.pause"), h.PauseMonitor},
		{"POST /api/v1/monitors/{id}/resume", apiKey("monitors.resume"), h.ResumeMonitor},
		{"POST /api/v1/monitors/{id}/clone", apiKey("monitors.read", "monitors.clone"), h.CloneMonitor},
		{"POST /api/v1/monitors/{id}/status", apiKey("monitors.status"), h.SetManualStatus},
		{"POST /api/v1/monitors/{id}/token", apiKey("monitors.update"), h.ReplaceHeartbeatToken},
		{"POST /api/v1/monitors/bulk", apiKey(), h.BulkMonitors},

		{"GET /api/v1/reports/sla", apiKey("sla.read"), h.SLAReport},
		{"GET /api/v1/reports/sla/export", apiKey("sla.read"), h.SLAReportExport},

		{"GET /api/v1/incidents", apiKey("incidents.read"), h.ListIncidents},
		{"GET /api/v1/incidents/{id}", apiKey("incidents.read"), h.GetIncident},
		{"POST /api/v1/incidents/{id}/ack", apiKey("incidents.acknowledge"), h.AckIncident},
		{"POST /api/v1/incidents/{id}/resolve", apiKey("incidents.resolve"), h.ResolveIncident},
		{"POST /api/v1/incidents/{id}/severity", apiKey("incidents.severity"), h.SetIncidentSeverity},
		{"DELETE /api/v1/incidents/{id}", apiKey("incidents.delete"), h.DeleteIncident},

		{"GET /api/v1/notifications", apiKey("notifications.read"), h.ListNotifications},
		{"GET /api/v1/notifications/history", apiKey("notification_history.read"), h.ListNotificationHistory},
		{"POST /api/v1/notifications", apiKey("notifications.create"), h.CreateNotification},
		{"PUT /api/v1/notifications/{id}", apiKey("notifications.update"), h.UpdateNotification},
		{"DELETE /api/v1/notifications/{id}", apiKey("notifications.delete"), h.DeleteNotification},
		{"POST /api/v1/notifications/{id}/test", apiKey("notifications.test"), h.TestNotification},

		{"GET /api/v1/escalation-policies", apiKey("escalation_policies.read"), h.ListEscalationPolicies},
		{"GET /api/v1/escalation-policies/{id}", apiKey("escalation_policies.read"), h.GetEscalationPolicy},
		{"POST /api/v1/escalation-policies", apiKey("escalation_policies.create", "notifications.read"), h.CreateEscalationPolicy},
		{"PUT /api/v1/escalation-policies/{id}", apiKey("escalation_policies.update"), h.UpdateEscalationPolicy},
		{"DELETE /api/v1/escalation-policies/{id}", apiKey("escalation_policies.delete"), h.DeleteEscalationPolicy},

		{"GET /api/v1/on-call", apiKey("on_call.read"), h.ListOnCallRotations},
		{"GET /api/v1/on-call/current", apiKey("on_call.read"), h.GetCurrentOnCall},
		{"POST /api/v1/on-call", apiKey("on_call.create"), h.CreateOnCallRotation},
		{"PUT /api/v1/on-call/{id}", apiKey("on_call.update"), h.UpdateOnCallRotation},
		{"POST /api/v1/on-call/{id}/override", apiKey("on_call.override"), h.OnCallOverride},
		{"DELETE /api/v1/on-call/{id}", apiKey("on_call.delete"), h.DeleteOnCallRotation},

		{"GET /api/v1/maintenance", apiKey("maintenance.read"), h.ListMaintenance},
		{"POST /api/v1/maintenance", apiKey("maintenance.create"), h.CreateMaintenance},
		{"PUT /api/v1/maintenance/{id}", apiKey("maintenance.update"), h.UpdateMaintenance},
		{"POST /api/v1/maintenance/{id}/toggle", apiKey("maintenance.toggle"), h.ToggleMaintenance},
		{"DELETE /api/v1/maintenance/{id}", apiKey("maintenance.delete"), h.DeleteMaintenance},

		{"GET /api/v1/groups", apiKey("groups.read"), h.ListGroups},
		{"POST /api/v1/groups", apiKey("groups.create"), h.CreateGroup},
		{"PUT /api/v1/groups/{id}", apiKey("groups.update"), h.UpdateGroup},
		{"DELETE /api/v1/groups/{id}", apiKey("groups.delete"), h.DeleteGroup},

		{"GET /api/v1/tags", apiKey("tags.read"), h.ListTags},
		{"POST /api/v1/tags", apiKey("tags.create"), h.CreateTag},
		{"PUT /api/v1/tags/{id}", apiKey("tags.update"), h.UpdateTag},
		{"DELETE /api/v1/tags/{id}", apiKey("tags.delete"), h.DeleteTag},

		{"GET /api/v1/proxies", apiKey("proxies.read"), h.ListProxies},
		{"GET /api/v1/proxies/{id}", apiKey("proxies.read"), h.GetProxy},
		{"POST /api/v1/proxies", apiKey("proxies.create"), h.CreateProxy},
		{"PUT /api/v1/proxies/{id}", apiKey("proxies.update"), h.UpdateProxy},
		{"DELETE /api/v1/proxies/{id}", apiKey("proxies.delete"), h.DeleteProxy},

		{"GET /api/v1/status-pages", apiKey("status_pages.read"), h.ListStatusPages},
		{"GET /api/v1/status-pages/{id}", apiKey("status_pages.read"), h.GetStatusPage},
		{"POST /api/v1/status-pages", apiKey("status_pages.create"), h.CreateStatusPage},
		{"PUT /api/v1/status-pages/{id}", apiKey("status_pages.update"), h.UpdateStatusPage},
		{"DELETE /api/v1/status-pages/{id}", apiKey("status_pages.delete"), h.DeleteStatusPage},
		{"GET /api/v1/status-pages/{id}/public", public(), h.PublicStatusPage},
		{"POST /api/v1/status-pages/{id}/subscribe", public(), h.SubscribeAPI},
		{"GET /api/v1/status-pages/{id}/subscribers", apiKey("subscribers.read"), h.ListSubscribers},
		{"DELETE /api/v1/status-pages/{id}/subscribers/{subId}", apiKey("subscribers.delete"), h.DeleteSubscriber},

		{"GET /api/v1/agents", apiKey("agents.read"), h.ListAgents},
		{"POST /api/v1/agents", apiKey("agents.create"), h.CreateAgent},
		{"PUT /api/v1/agents/{id}", apiKey("agents.update"), h.UpdateAgent},
		{"POST /api/v1/agents/{id}/token", apiKey("agents.update"), h.ReplaceAgentToken},
		{"DELETE /api/v1/agents/{id}", apiKey("agents.delete"), h.DeleteAgentAPI},
		{"GET /api/v1/agents/status", apiKey("agents.read"), h.AgentHealthAPI},

		{"GET /api/v1/agent/jobs", agentToken(), h.AgentGetJobs},
		{"POST /api/v1/agent/results", agentToken(), h.AgentPostResults},

		{"POST /api/v1/heartbeat/{token}", public(), h.HeartbeatPing},
		{"GET /api/v1/heartbeat/{token}", public(), h.HeartbeatPing},
		{"POST /api/v1/heartbeat/{token}/fail", public(), h.HeartbeatFail},
		{"GET /api/v1/heartbeat/{token}/fail", public(), h.HeartbeatFail},

		{"GET /api/v1/badge/{id}/status", public(), h.BadgeStatus},
		{"GET /api/v1/badge/{id}/uptime", public(), h.BadgeUptime},
		{"GET /api/v1/badge/{id}/response", public(), h.BadgeResponseTime},
		{"GET /api/v1/badge/{id}/cert", public(), h.BadgeCert},

		{"GET /api/v1/request-logs", apiKey("request_logs.read"), h.ListRequestLogs},
		{"GET /api/v1/request-logs/stats", apiKey("request_logs.read"), h.RequestLogStats},

		{"GET /api/v1/audit", apiKey("audit.read"), h.ListAuditLog},

		{"GET /api/v1/export", apiKey(), h.Export},

		{"POST /api/v1/import", apiKey(), h.Import},

		{"GET /api/v1/db/size", apiKey("database.read"), h.DBSize},
		{"POST /api/v1/db/vacuum", apiKey("database.maintain"), h.DBVacuum},
	}
}

func (s *Server) registerAPI(mux *http.ServeMux) {
	for _, route := range s.apiRoutes() {
		method, path, _ := strings.Cut(route.pattern, " ")
		var handler http.Handler = route.handler
		switch route.access.kind {
		case accessKey:
			handler = s.api.Auth(route.access.permissions...)(handler)
		case accessAgent:
			handler = s.api.AgentAuth(handler)
		}
		mux.Handle(method+" "+s.p(path), handler)
	}
}
