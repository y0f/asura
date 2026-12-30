package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/apidocs"
	"github.com/y0f/asura/v4/internal/checker"
	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/incident"
	"github.com/y0f/asura/v4/internal/monitor"
	"github.com/y0f/asura/v4/internal/notifier"
	"github.com/y0f/asura/v4/internal/storage"
)

func TestRoutesMatchSpecification(t *testing.T) {
	spec, err := apidocs.Load()
	if err != nil {
		t.Fatal(err)
	}
	documented := make(map[string]*apidocs.Operation)
	for _, op := range spec.Operations() {
		documented[op.Method+" "+op.Path] = op
	}
	s := &Server{}
	for _, route := range s.apiRoutes() {
		op, ok := documented[route.pattern]
		if !ok {
			t.Errorf("%s is not documented", route.pattern)
			continue
		}
		delete(documented, route.pattern)
		want := map[accessKind][]string{
			accessPublic: {"", "PagePassword"},
			accessKey:    {"ApiKey"},
			accessAgent:  {"AgentToken"},
		}[route.access.kind]
		if scheme := spec.Scheme(op); !slices.Contains(want, scheme) {
			t.Errorf("%s: documented credential %q, want one of %q", route.pattern, scheme, want)
		}
		permissions := slices.DeleteFunc(slices.Clone(op.Permissions), func(p string) bool { return p == "super_admin" })
		if route.access.kind == accessKey && !slices.Equal(permissions, route.access.permissions) {
			t.Errorf("%s: documented permissions %v, want %v", route.pattern, op.Permissions, route.access.permissions)
		}
	}
	for pattern := range documented {
		t.Errorf("%s is documented but not served", pattern)
	}
}

const contractKey = "contract-test-key"

type contract struct {
	t          *testing.T
	server     *Server
	operations map[string]*apidocs.Operation
	spec       *apidocs.Spec
	called     map[string]bool
}

// call sends a request and fails unless the response has the wanted status and
// the documented body.
func (c *contract) call(operation, path, body, credential string, want int) string {
	c.t.Helper()
	op := c.operations[operation]
	if op == nil {
		c.t.Fatalf("unknown operation %s", operation)
	}
	request := httptest.NewRequest(op.Method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	switch c.spec.Scheme(op) {
	case "AgentToken":
		request.Header.Set("X-Agent-Token", credential)
	case "ApiKey":
		request.Header.Set("X-API-Key", credential)
	}
	recorder := httptest.NewRecorder()
	c.server.ServeHTTP(recorder, request)
	if recorder.Code != want {
		c.t.Errorf("%s: status %d, want %d: %s", operation, recorder.Code, want, recorder.Body)
		return ""
	}
	for _, problem := range c.spec.CheckResponse(operation, recorder.Code, recorder.Body.Bytes()) {
		c.t.Errorf("%s answered %d: %s", operation, recorder.Code, problem)
	}
	c.called[operation] = c.called[operation] || want < 300
	return recorder.Body.String()
}

func newContract(t *testing.T) (*contract, *storage.SQLStore) {
	t.Helper()
	store, err := storage.NewSQLiteStore(filepath.Join(t.TempDir(), "asura.db"), 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	cfg := config.Defaults()
	cfg.Server.RateLimitPerSec, cfg.Server.RateLimitBurst = 10000, 10000
	cfg.Auth.APIKeys = []config.APIKeyConfig{{Name: "admin", Hash: config.HashAPIKey(contractKey), SuperAdmin: true}}
	cfg.Subscriptions.Enabled = true
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dispatcher := notifier.NewDispatcher(store, logger, true)

	subscribers := notifier.NewSubscriberNotifier(store, cfg.Subscriptions.SMTP, "", logger, true)
	pipeline := monitor.NewPipeline(store, checker.DefaultRegistry(nil, false), incident.NewManager(store, logger), 1, false, logger)

	spec, err := apidocs.Load()
	if err != nil {
		t.Fatal(err)
	}
	c := &contract{
		t: t, spec: spec, called: make(map[string]bool), operations: make(map[string]*apidocs.Operation),
		server: NewServer(cfg, store, pipeline, dispatcher, subscribers, logger, "test"),
	}
	t.Cleanup(c.server.Close)
	for _, op := range spec.Operations() {
		c.operations[op.ID] = op
	}
	return c, store
}

// fill replaces every path parameter.
func fill(path, value string) string {
	for strings.Contains(path, "{") {
		start, end := strings.Index(path, "{"), strings.Index(path, "}")
		path = path[:start] + value + path[end+1:]
	}
	return path
}

func TestFailuresMatchSpecification(t *testing.T) {
	c, _ := newContract(t)
	for _, op := range c.spec.Operations() {
		scheme := c.spec.Scheme(op)
		if scheme == "ApiKey" || scheme == "AgentToken" {
			c.call(op.ID, fill(op.Path, "1"), "", "wrong", http.StatusUnauthorized)
		}
		if scheme != "ApiKey" {
			continue
		}
		if strings.Contains(op.Path, "{id}") {
			c.call(op.ID, fill(op.Path, "first"), "", contractKey, http.StatusBadRequest)
			c.call(op.ID, fill(op.Path, "0"), "", contractKey, http.StatusBadRequest)
		}
		if strings.Contains(op.Path, "{id}") && (op.Method == http.MethodGet || op.Method == http.MethodDelete) {
			c.call(op.ID, fill(op.Path, "999"), "", contractKey, http.StatusNotFound)
		}
		if op.RequestBody != nil && !strings.Contains(op.Path, "{") {
			c.call(op.ID, op.Path, "{", contractKey, http.StatusBadRequest)
		}
		for _, parameter := range op.Parameters {
			if parameter.In == "query" && parameter.Name == "per_page" {
				c.call(op.ID, op.Path+"?per_page=0", "", contractKey, http.StatusBadRequest)
			}
		}
	}
}

func TestResponsesMatchSpecification(t *testing.T) {
	receiver := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(receiver.Close)
	c, store := newContract(t)
	key := func(operation, path, body string, want int) string {
		t.Helper()
		return c.call(operation, "/api/v1/"+path, body, contractKey, want)
	}

	c.call("getHealth", "/api/v1/health", "", "", 200)
	c.call("getOpenAPI", "/api/v1/openapi.json", "", "", 200)
	for _, empty := range []struct{ operation, path string }{
		{"listMonitors", "monitors"}, {"listIncidents", "incidents"}, {"listNotificationChannels", "notifications"},
		{"listNotificationHistory", "notifications/history"}, {"listEscalationPolicies", "escalation-policies"},
		{"listRotations", "on-call"}, {"getCurrentOnCall", "on-call/current"}, {"listMaintenance", "maintenance"},
		{"listGroups", "groups"}, {"listTags", "tags"}, {"listProxies", "proxies"}, {"listStatusPages", "status-pages"},
		{"listAgents", "agents"}, {"getAgentStatus", "agents/status"}, {"listRequestLogs", "request-logs"},
		{"getRequestLogStats", "request-logs/stats"}, {"listAuditLog", "audit"}, {"exportConfiguration", "export"},
		{"getOverview", "overview"}, {"getSLAReport", "reports/sla"}, {"exportSLAReport", "reports/sla/export"},
		{"getDatabaseSize", "db/size"},
	} {
		key(empty.operation, empty.path, "", 200)
	}

	key("createGroup", "groups", `{"name":"Production"}`, 201)
	key("updateGroup", "groups/1", `{"name":"Live","sort_order":1}`, 200)
	key("createTag", "tags", `{"name":"environment","color":"#2563eb"}`, 201)
	key("updateTag", "tags/1", `{"name":"env","color":"#2563eb"}`, 200)
	key("createProxy", "proxies", `{"name":"Frankfurt","protocol":"socks5","host":"proxy.example.com","port":1080,"enabled":true}`, 201)
	key("updateProxy", "proxies/1", `{"name":"Frankfurt","protocol":"http","host":"proxy.example.com","port":8080,"enabled":true}`, 200)
	key("getProxy", "proxies/1", "", 200)
	channel := `{"name":"Hook","type":"webhook","settings":{"url":"` + receiver.URL + `"}}`
	if body := key("createNotificationChannel", "notifications", channel, 201); !strings.Contains(body, `"min_severity":"warning"`) {
		t.Errorf("missing default severity: %s", body)
	}
	key("updateNotificationChannel", "notifications/1", `{"min_severity":"critical"}`, 200)
	for _, invalid := range []string{`{"min_severity":"high"}`, `{"min_severity":""}`} {
		key("updateNotificationChannel", "notifications/1", invalid, 400)
	}
	if body := key("updateNotificationChannel", "notifications/1", channel, 200); !strings.Contains(body, `"min_severity":"critical"`) {
		t.Errorf("update lost minimum severity: %s", body)
	}
	key("testNotificationChannel", "notifications/1/test", "", 200)
	policy := `{"name":"Production","enabled":true,"steps":[{"delay_minutes":0,"notification_channel_ids":[1]}]}`
	if body := key("createEscalationPolicy", "escalation-policies", policy, 201); !strings.Contains(body, `"min_severity":"warning"`) {
		t.Errorf("missing default step severity: %s", body)
	}
	steps := `{"steps":[{"min_severity":"major","notification_channel_ids":[1]}]}`
	key("updateEscalationPolicy", "escalation-policies/1", steps, 200)
	key("updateEscalationPolicy", "escalation-policies/1", strings.Replace(steps, "major", "high", 1), 400)
	key("updateEscalationPolicy", "escalation-policies/1", `{"enabled":true}`, 200)
	if body := key("getEscalationPolicy", "escalation-policies/1", "", 200); !strings.Contains(body, `"min_severity":"major"`) {
		t.Errorf("update lost step severity: %s", body)
	}
	key("createRotation", "on-call", `{"name":"Platform","channel_ids":[1],"period":"weekly"}`, 201)
	key("updateRotation", "on-call/1", `{"name":"Platform","channel_ids":[1],"period":"daily"}`, 200)
	key("overrideRotation", "on-call/1/override", `{"override_channel_id":1,"override_until":"2099-01-01T00:00:00Z"}`, 200)
	secret := func(body string) string {
		_, token, _ := strings.Cut(body, `"token":"`)
		token, _, _ = strings.Cut(token, `"`)
		return token
	}
	lost := secret(key("createAgent", "agents", `{"name":"frankfurt"}`, 201))
	key("updateAgent", "agents/1", `{"name":"frankfurt","location":"Frankfurt, DE"}`, 200)
	key("updateAgent", "agents/1", `{"name":""}`, 400)
	key("updateAgent", "agents/99", `{"name":"frankfurt"}`, 404)
	key("replaceAgentToken", "agents/99/token", "", 404)

	site := `{"name":"Shop","type":"http","target":"https://shop.example.com","interval":60,"timeout":10,"failure_threshold":3,"success_threshold":1,"retry_interval":15,"sla_target":99.9,"group_id":1,"proxy_id":1,
		"notification_channel_ids":[1],"escalation_policy_id":1,"monitor_tags":[{"tag_id":1,"value":"live"}],"agent_enabled":true,"agent_ids":[1],
		"settings":{"method":"GET","headers":{"X-Token":"secret"}},"assertions":{"operator":"and","groups":[{"operator":"and","conditions":[{"type":"status_code","operator":"eq","value":"200"}]}]}}`
	key("createMonitor", "monitors", site, 201)
	key("updateMonitor", "monitors/1", site, 200)
	key("cloneMonitor", "monitors/1/clone", "", 201)
	key("createMonitor", "monitors", `{"name":"Office","type":"manual"}`, 201)
	token := secret(key("replaceAgentToken", "agents/1/token", "", 200))
	c.call("getAgentJobs", "/api/v1/agent/jobs", "", lost, 401)
	lost = secret(key("createMonitor", "monitors", `{"name":"Backup","type":"heartbeat","interval":300}`, 201))
	ping := secret(key("replaceHeartbeatToken", "monitors/4/token", "", 200))
	c.call("sendHeartbeat", "/api/v1/heartbeat/"+lost, "", "", 404)
	key("replaceHeartbeatToken", "monitors/3/token", "", 400)
	key("replaceHeartbeatToken", "monitors/99/token", "", 404)

	ctx := context.Background()
	now := time.Now().UTC()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	expiry := now.Add(30 * 24 * time.Hour)
	must(store.InsertCheckResult(ctx, &storage.CheckResult{MonitorID: 1, Status: "up", ResponseTime: 120, StatusCode: 200, CertExpiry: &expiry, CreatedAt: now}))
	must(store.InsertCheckResult(ctx, &storage.CheckResult{MonitorID: 1, Status: "down", ResponseTime: 90, StatusCode: 500, Message: "server error", CreatedAt: now}))
	site1, err := store.GetMonitor(ctx, 1)
	must(err)
	must(store.RecordMonitorCheck(ctx, site1, &storage.CheckResult{MonitorID: 1, Status: "up"}, nil, &storage.CheckEffects{
		ContentChange: &storage.ContentChange{MonitorID: 1, OldHash: "a", NewHash: "b", Diff: "-a\n+b"}}))
	open := &storage.Incident{MonitorID: 1, Status: "open", Severity: "critical", Cause: "server error", StartedAt: now}
	must(store.CreateIncident(ctx, open))

	key("listMonitors", "monitors", "", 200)
	key("getMonitor", "monitors/1", "", 200)
	key("listChecks", "monitors/1/checks", "", 200)
	key("listChanges", "monitors/1/changes", "", 200)
	key("getMonitorMetrics", "monitors/1/metrics", "", 200)
	key("getMonitorChart", "monitors/1/chart?range=24h", "", 200)
	key("getMonitorSLA", "monitors/1/sla", "", 200)
	key("pauseMonitor", "monitors/2/pause", "", 200)
	key("resumeMonitor", "monitors/2/resume", "", 200)
	key("setMonitorStatus", "monitors/3/status", `{"status":"down","message":"closed"}`, 200)
	key("bulkMonitors", "monitors/bulk", `{"action":"pause","ids":[2]}`, 200)
	key("getIncident", "incidents/1", "", 200)
	key("acknowledgeIncident", "incidents/1/ack", "", 200)
	key("setIncidentSeverity", "incidents/1/severity", `{"severity":"warning"}`, 200)
	key("resolveIncident", "incidents/1/resolve", "", 200)
	key("getIncident", "incidents/1", "", 200)
	window := `{"name":"Upgrade","monitor_ids":[1],"recurring":"manual","time_zone":"Europe/Amsterdam","show_on_status_pages":true}`
	key("createMaintenance", "maintenance", window, 201)
	key("updateMaintenance", "maintenance/1", window, 200)
	key("toggleMaintenance", "maintenance/1/toggle", `{"active":true}`, 200)

	page := `{"title":"Status","slug":"status","enabled":true,"api_enabled":true,"show_incidents":true,"monitors":[{"monitor_id":1,"group_name":"Web"}]}`
	key("createStatusPage", "status-pages", page, 201)
	key("updateStatusPage", "status-pages/1", page, 200)
	key("getStatusPage", "status-pages/1", "", 200)
	key("getPublicStatusPage", "status-pages/1/public", "", 200)
	for _, badge := range []struct{ operation, path string }{
		{"getStatusBadge", "status"}, {"getUptimeBadge", "uptime"}, {"getResponseBadge", "response"}, {"getCertificateBadge", "cert"},
	} {
		c.call(badge.operation, "/api/v1/badge/1/"+badge.path, "", "", 200)
	}
	key("subscribe", "status-pages/1/subscribe", `{"type":"webhook","webhook_url":"https://1.1.1.1/asura"}`, 201)
	key("listSubscribers", "status-pages/1/subscribers", "", 200)
	key("deleteSubscriber", "status-pages/1/subscribers/1", "", 200)

	c.call("getAgentJobs", "/api/v1/agent/jobs", "", token, 200)
	c.call("postAgentResults", "/api/v1/agent/results", `[{"monitor_id":1,"config_revision":1,"status":"up","response_time":80}]`, token, 200)
	c.call("sendHeartbeat", "/api/v1/heartbeat/"+ping, "", "", 200)
	c.call("sendHeartbeatGet", "/api/v1/heartbeat/"+ping, "", "", 200)
	c.call("sendHeartbeatFailure", "/api/v1/heartbeat/"+ping+"/fail", "", "", 200)
	c.call("sendHeartbeatFailureGet", "/api/v1/heartbeat/"+ping+"/fail", "", "", 200)
	c.call("getMetrics", "/metrics", "", contractKey, 200)
	for _, full := range []struct{ operation, path string }{
		{"listIncidents", "incidents"}, {"listNotificationChannels", "notifications"}, {"listEscalationPolicies", "escalation-policies"},
		{"listRotations", "on-call"}, {"getCurrentOnCall", "on-call/current"}, {"listMaintenance", "maintenance"}, {"listGroups", "groups"},
		{"listTags", "tags"}, {"listProxies", "proxies"}, {"listStatusPages", "status-pages"}, {"listAgents", "agents"},
		{"getAgentStatus", "agents/status"}, {"listAuditLog", "audit"}, {"getOverview", "overview"}, {"getSLAReport", "reports/sla"},
		{"exportSLAReport", "reports/sla/export"},
	} {
		key(full.operation, full.path, "", 200)
	}
	key("importConfiguration", "import", key("exportConfiguration", "export", "", 200), 200)
	key("vacuumDatabase", "db/vacuum", "", 200)

	key("deleteIncident", "incidents/1", "", 204)
	key("deleteMaintenance", "maintenance/1", "", 200)
	key("deleteStatusPage", "status-pages/1", "", 200)
	key("deleteMonitor", "monitors/1", "", 200)
	key("deleteMonitor", "monitors/2", "", 200)
	key("deleteAgent", "agents/1", "", 200)
	key("deleteRotation", "on-call/1", "", 200)
	key("deleteEscalationPolicy", "escalation-policies/1", "", 200)
	key("deleteNotificationChannel", "notifications/1", "", 200)
	key("deleteProxy", "proxies/1", "", 200)
	key("deleteTag", "tags/1", "", 200)
	key("deleteGroup", "groups/1", "", 200)

	for operation := range c.operations {
		if !c.called[operation] && operation != "streamEvents" {
			t.Errorf("%s was never called", operation)
		}
	}
}
