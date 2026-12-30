package storage

import (
	"context"
	"time"
)

// Store defines the complete storage interface.
type Store interface {
	// Global metrics: one bounded, scalar read snapshot (requires metrics.read).
	VisitPrometheus(ctx context.Context, from, to time.Time, visit func(PrometheusRow) error) (*PrometheusSummary, error)

	// Portable configuration (history and auth/runtime YAML are separate backups).
	SnapshotConfiguration(ctx context.Context) (*ConfigurationSnapshot, error)
	ApplyConfiguration(ctx context.Context, data *ConfigurationSnapshot, options ConfigurationImportOptions) (*ConfigurationImportResult, error)

	// Monitors
	CreateMonitorWithRelations(ctx context.Context, m *Monitor, options MonitorCreateOptions, access ...MonitorAccess) error
	CloneMonitorWithRelations(ctx context.Context, id int64, prepare MonitorClone, source, destination []MonitorAccess) (*Monitor, *Heartbeat, error)
	GetMonitor(ctx context.Context, id int64, access ...MonitorAccess) (*Monitor, error)
	MonitorMatchesAccess(ctx context.Context, id int64, access ...MonitorAccess) (bool, error)
	ListMonitors(ctx context.Context, f MonitorListFilter, p Pagination) (*PaginatedResult, error)
	UpdateMonitorWithRelations(ctx context.Context, id int64, prepare MonitorUpdate, access ...MonitorAccess) (*Monitor, error)
	DeleteMonitor(ctx context.Context, id int64, access ...MonitorAccess) error
	SetMonitorEnabled(ctx context.Context, id int64, enabled bool, access ...MonitorAccess) error
	BulkSetMonitorsEnabled(ctx context.Context, ids []int64, enabled bool, access ...MonitorAccess) (int64, error)
	BulkDeleteMonitors(ctx context.Context, ids []int64, access ...MonitorAccess) (int64, error)
	BulkSetMonitorGroup(ctx context.Context, ids []int64, groupID *int64, access ...MonitorAccess) (int64, error)
	GetAllEnabledMonitors(ctx context.Context) ([]*Monitor, error)
	ListSLAMonitorIDs(ctx context.Context, afterID int64, limit int) ([]int64, error)

	// Monitor status (runtime state)
	GetMonitorStatus(ctx context.Context, monitorID int64) (*MonitorStatus, error)
	RecordManualStatus(ctx context.Context, monitorID int64, status, message string, access ...MonitorAccess) (*ManualTransition, error)

	// Check results
	RecordMonitorCheck(ctx context.Context, expected *Monitor, result *CheckResult, status *MonitorStatus, effects *CheckEffects) error
	ListCheckResults(ctx context.Context, monitorID int64, p Pagination, access ...MonitorAccess) (*PaginatedResult, error)
	ListCheckSummaries(ctx context.Context, monitorID int64, p Pagination, access ...MonitorAccess) (*PaginatedResult, error)
	GetLatestCheckResult(ctx context.Context, monitorID int64, access ...MonitorAccess) (*CheckResult, error)
	GetCheckBody(ctx context.Context, monitorID int64, hash string) (string, error)
	GetLatestCheckSummary(ctx context.Context, monitorID int64, access ...MonitorAccess) (*CheckResult, error)
	GetMonitorHours(ctx context.Context, monitorIDs []int64, from, to time.Time, access ...MonitorAccess) (map[int64][]*MonitorHour, error)

	// Incidents
	TransitionIncident(ctx context.Context, id int64, change IncidentTransition, access ...MonitorAccess) (*Incident, error)
	RecordIncidentFailure(ctx context.Context, monitorID int64, severity, cause string) (*Incident, bool, error)
	RecordIncidentRecovery(ctx context.Context, monitorID int64) (*Incident, bool, error)
	GetIncident(ctx context.Context, id int64, access ...MonitorAccess) (*Incident, error)
	ListIncidentsFiltered(ctx context.Context, f IncidentListFilter, p Pagination) (*PaginatedResult, error)
	AnnounceIncident(ctx context.Context, id int64) (bool, error)
	PrepareIncidentEscalation(ctx context.Context, incidentID int64, state *EscalationState) error
	ListPendingIncidentIDs(ctx context.Context, afterID int64, limit int) ([]int64, error)
	DeleteIncident(ctx context.Context, id int64, access ...MonitorAccess) error
	GetOpenIncident(ctx context.Context, monitorID int64, access ...MonitorAccess) (*Incident, error)

	// Incident events
	ListIncidentEvents(ctx context.Context, incidentID int64, access ...MonitorAccess) ([]*IncidentEvent, error)

	// Notification channels
	CreateNotificationChannel(ctx context.Context, ch *NotificationChannel) error
	GetNotificationChannel(ctx context.Context, id int64) (*NotificationChannel, error)
	ListNotificationChannels(ctx context.Context) ([]*NotificationChannel, error)
	UpdateNotificationChannelWith(ctx context.Context, id int64, prepare NotificationUpdate) (*NotificationChannel, error)
	DeleteNotificationChannel(ctx context.Context, id int64, access ...MonitorAccess) error

	// Notification history
	InsertNotificationHistory(ctx context.Context, h *NotificationHistory) error
	ListNotificationHistory(ctx context.Context, f NotifHistoryFilter, p Pagination) (*PaginatedResult, error)

	// Notification outbox
	EnqueueNotification(ctx context.Context, event OutboxEvent) error
	EnqueueSubscriberConfirmation(ctx context.Context, subscriberID int64) error
	ClaimDeliveries(ctx context.Context, queue string, limit int, lease time.Duration) ([]*OutboxDelivery, error)
	FinishDelivery(ctx context.Context, d *OutboxDelivery, status, reason string) error
	RetryDelivery(ctx context.Context, d *OutboxDelivery, at time.Time, reason string) error
	ReleaseDelivery(ctx context.Context, d *OutboxDelivery) error

	// Maintenance windows
	CreateMaintenanceWindow(ctx context.Context, mw *MaintenanceWindow, access ...MonitorAccess) error
	GetMaintenanceWindow(ctx context.Context, id int64, access ...MonitorAccess) (*MaintenanceWindow, error)
	ListMaintenanceWindows(ctx context.Context, access ...MonitorAccess) ([]*MaintenanceWindow, error)
	UpdateMaintenanceWindowWithActions(ctx context.Context, id int64, prepare MaintenanceUpdate, access MaintenanceUpdateAccess) (*MaintenanceWindow, error)
	DeleteMaintenanceWindow(ctx context.Context, id int64, access ...MonitorAccess) error
	FlipMaintenanceWindow(ctx context.Context, id int64, access []MonitorAccess) (*MaintenanceWindow, error)
	IsMonitorInMaintenance(ctx context.Context, monitorID int64, at time.Time) (bool, error)

	// Content changes
	ListContentChanges(ctx context.Context, monitorID int64, p Pagination, access ...MonitorAccess) (*PaginatedResult, error)
	ListContentChangeSummaries(ctx context.Context, monitorID int64, p Pagination, access ...MonitorAccess) (*PaginatedResult, error)

	// Heartbeats
	GetHeartbeatByToken(ctx context.Context, token string) (*Heartbeat, error)
	GetHeartbeatByMonitorID(ctx context.Context, monitorID int64, access ...MonitorAccess) (*Heartbeat, error)
	ReplaceHeartbeatToken(ctx context.Context, monitorID int64, access ...MonitorAccess) (string, error)
	UpdateHeartbeatPing(ctx context.Context, monitorID int64, token, status string) error
	ListExpiredHeartbeats(ctx context.Context) ([]*Heartbeat, error)
	ExpireHeartbeat(ctx context.Context, monitorID int64) (bool, error)

	// Analytics
	GetResponseTimeSeries(ctx context.Context, monitorID int64, from, to time.Time, maxPoints int, access ...MonitorAccess) ([]*TimeSeriesPoint, error)
	GetMonitorSLASnapshot(ctx context.Context, monitorID int64, from, to, rollingFrom time.Time, access ...MonitorAccess) (*MonitorSLASnapshot, error)
	GetMonitorMetricsSnapshot(ctx context.Context, monitorID int64, from, to time.Time, access ...MonitorAccess) (*MonitorMetricsSnapshot, error)
	GetPublicBadgeMonitor(ctx context.Context, monitorID int64) (*Monitor, error)
	GetPublicBadgeData(ctx context.Context, monitorID int64, metric PublicBadgeMetric, now time.Time) (*PublicBadgeData, error)
	CountMonitorsByStatus(ctx context.Context, access ...MonitorAccess) (up, down, degraded, paused, pending int64, err error)
	GetLatestResponseTimes(ctx context.Context, access ...MonitorAccess) (map[int64]int64, error)

	// Monitor notification routing
	GetMonitorNotificationChannelIDs(ctx context.Context, monitorID int64, access ...MonitorAccess) ([]int64, error)

	// Monitor groups
	CreateMonitorGroup(ctx context.Context, g *MonitorGroup) error
	GetMonitorGroup(ctx context.Context, id int64) (*MonitorGroup, error)
	ListMonitorGroups(ctx context.Context) ([]*MonitorGroup, error)
	UpdateMonitorGroup(ctx context.Context, g *MonitorGroup) error
	DeleteEmptyMonitorGroup(ctx context.Context, id int64) error

	// Tags
	CreateTag(ctx context.Context, t *Tag) error
	ListTags(ctx context.Context) ([]*Tag, error)
	UpdateTag(ctx context.Context, t *Tag) error
	DeleteTag(ctx context.Context, id int64) error
	GetMonitorTags(ctx context.Context, monitorID int64, access ...MonitorAccess) ([]MonitorTag, error)
	GetMonitorTagsBatch(ctx context.Context, monitorIDs []int64, access ...MonitorAccess) (map[int64][]MonitorTag, error)

	// Audit
	InsertAudit(ctx context.Context, entry *AuditEntry) error
	ListAuditLog(ctx context.Context, f AuditLogFilter, p Pagination) (*PaginatedResult, error)

	// TOTP keys
	CreateTOTPKey(ctx context.Context, key *TOTPKey) error
	GetTOTPKey(ctx context.Context, apiKeyName string) (*TOTPKey, error)
	DeleteTOTPKey(ctx context.Context, apiKeyName string) error
	AdvanceTOTPCounter(ctx context.Context, apiKeyName string, counter uint64) (bool, error)

	// Sessions
	CreateSession(ctx context.Context, s *Session) error
	GetSessionByTokenHash(ctx context.Context, tokenHash string) (*Session, error)
	DeleteSession(ctx context.Context, tokenHash string) error
	ExtendSession(ctx context.Context, tokenHash string, newExpiry time.Time) error
	DeleteSessionsExceptKeyNames(ctx context.Context, validNames []string) (int64, error)

	// Request logs
	InsertRequestLogBatch(ctx context.Context, logs []*RequestLog) error
	ListRequestLogs(ctx context.Context, f RequestLogFilter, p Pagination) (*PaginatedResult, error)
	ListTopClientIPs(ctx context.Context, from, to time.Time, limit int, access ...MonitorAccess) ([]string, error)
	GetRequestLogStats(ctx context.Context, from, to time.Time, access ...MonitorAccess) (*RequestLogStats, error)

	// Status pages
	GetDailyUptime(ctx context.Context, monitorID int64, from, to time.Time, access ...MonitorAccess) ([]*DailyUptime, error)
	SaveStatusPage(ctx context.Context, id int64, prepare StatusPagePrepare, access StatusPageAccess) (*StatusPage, error)
	GetStatusPage(ctx context.Context, id int64) (*StatusPage, error)
	GetPublicStatusPageSnapshot(ctx context.Context, id int64, access PublicStatusPageAccess, now time.Time, includeUptime bool) (*PublicStatusPageSnapshot, error)
	GetStatusPageBySlug(ctx context.Context, slug string) (*StatusPage, error)
	ListStatusPages(ctx context.Context) ([]*StatusPage, error)
	// UpgradeStatusPagePasswordHash replaces oldHash with newHash only while
	// oldHash is still current, and reports whether it did.
	UpgradeStatusPagePasswordHash(ctx context.Context, id int64, oldHash, newHash string) (bool, error)
	DeleteStatusPage(ctx context.Context, id int64) error
	ListStatusPageMonitors(ctx context.Context, pageID int64, access ...MonitorAccess) ([]StatusPageMonitor, error)

	// Anomaly detection baselines
	UpdateBaseline(ctx context.Context, monitorID int64, avg, stddev float64) error
	GetResponseTimeStats(ctx context.Context, monitorID int64, from time.Time) (avg, stddev float64, count int64, err error)

	// Status page subscribers
	CreatePublicStatusPageSubscriber(ctx context.Context, sub *StatusPageSubscriber, access PublicStatusPageAccess) (*StatusPage, error)
	ConfirmPageSubscriber(ctx context.Context, pageID int64, token string) error
	DeletePageSubscriberByToken(ctx context.Context, pageID int64, token string) error
	GetSubscriber(ctx context.Context, id int64) (*StatusPageSubscriber, error)
	GetSubscriberByToken(ctx context.Context, token string) (*StatusPageSubscriber, error)
	CountSubscribersByPage(ctx context.Context, pageID int64) (int64, error)
	ListConfirmedSubscribers(ctx context.Context, pageID int64) ([]*StatusPageSubscriber, error)
	DeleteSubscriber(ctx context.Context, pageID, id int64) error

	// Proxies
	CreateProxy(ctx context.Context, p *Proxy) error
	GetProxy(ctx context.Context, id int64) (*Proxy, error)
	ListProxies(ctx context.Context) ([]*Proxy, error)
	UpdateProxyWith(ctx context.Context, id int64, mayMove ProxyMove, prepare ProxyUpdate, access ...MonitorAccess) (*Proxy, error)
	DeleteProxy(ctx context.Context, id int64) error

	// Escalation policies
	SaveEscalationPolicy(ctx context.Context, id int64, prepare EscalationPolicyPrepare) (*EscalationPolicy, error)
	GetEscalationPolicy(ctx context.Context, id int64) (*EscalationPolicy, error)
	ListEscalationPolicies(ctx context.Context) ([]*EscalationPolicy, error)
	DeleteEscalationPolicy(ctx context.Context, id int64) error

	// Escalation state
	ListPendingEscalationStates(ctx context.Context, before time.Time) ([]*EscalationState, error)
	AdvanceEscalation(ctx context.Context, state, next *EscalationState, step EscalationStepAlert) (bool, error)
	DeleteEscalationStateByIncident(ctx context.Context, incidentID int64) error

	// On-call rotations
	CreateOnCallRotation(ctx context.Context, r *OnCallRotation) error
	ListOnCallRotations(ctx context.Context) ([]*OnCallRotation, error)
	UpdateOnCallRotation(ctx context.Context, id int64, edit func(*OnCallRotation) error) (*OnCallRotation, error)
	DeleteOnCallRotation(ctx context.Context, id int64) error
	AdvanceRotation(ctx context.Context, id int64) error

	// Agents
	CreateAgent(ctx context.Context, a *Agent) error
	GetAgentByToken(ctx context.Context, token string) (*Agent, error)
	ListAgents(ctx context.Context) ([]*Agent, error)
	UpdateAgent(ctx context.Context, a *Agent) error
	ReplaceAgentToken(ctx context.Context, id int64, mayReplace func(*Monitor) error) (*Agent, error)
	UpdateAgentHeartbeat(ctx context.Context, agentID int64) error
	// DeleteAgent returns the monitors it disabled for agents because the
	// deleted agent was the only one they were assigned to.
	DeleteAgent(ctx context.Context, id int64) ([]int64, error)
	ListAgentJobs(ctx context.Context, agentID int64) ([]*AgentJob, error)
	GetMonitorAgentIDs(ctx context.Context, monitorID int64, access ...MonitorAccess) ([]int64, error)

	// Database maintenance
	Vacuum(ctx context.Context) error
	IncrementalVacuum(ctx context.Context) error
	DBSize() (int64, error)

	// Lifecycle
	Close() error
}
