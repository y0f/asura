package views

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/y0f/asura/v4/internal/storage"
)

type MonitorListParams struct {
	LayoutParams
	Result       *storage.PaginatedResult
	Search       string
	Type         string
	Groups       []*storage.MonitorGroup
	TagMap       map[int64][]storage.MonitorTag
	AllTags      []*storage.Tag
	TagFilter    *int64
	GroupFilter  *int64
	StatusFilter string
	SortParam    string
}

type MonitorDetailParams struct {
	LayoutParams
	Monitor          *storage.Monitor
	Checks           *storage.PaginatedResult
	Changes          *storage.PaginatedResult
	ChecksPage       int
	ChangesPage      int
	Uptime24h        float64
	Uptime7d         float64
	Uptime30d        float64
	Uptime24hHasData bool
	Uptime7dHasData  bool
	Uptime30dHasData bool
	P50              float64
	P95              float64
	P99              float64
	TotalChecks      int64
	UpChecks         int64
	ResponseSamples  int64
	DownChecks       int64
	LatestCheck      *storage.CheckResult
	OpenIncident     *storage.Incident
	Tags             []storage.MonitorTag
	SLA              *SLAData
	Heatmap          []HeatmapDay
	CloneAllowed     bool
	Heartbeat        *HeartbeatData
}

type SLAData struct {
	Target            float64
	TotalChecks       int64
	UptimeMonth       float64
	BudgetTotalSecs   int64
	BudgetRemainSecs  int64
	BudgetRemainPct   float64
	BudgetAtRisk      bool
	BudgetRemainHuman string
	Breached          bool
}

func (p MonitorListParams) monitors() []*storage.Monitor {
	if p.Result == nil || p.Result.Data == nil {
		return nil
	}
	m, _ := p.Result.Data.([]*storage.Monitor)
	return m
}

func (p MonitorListParams) hasBulkActions() bool {
	return p.HasCapability("monitors.pause") || p.HasCapability("monitors.resume") || p.HasCapability("monitors.delete") || (p.HasCapability("monitors.update") && p.HasCapability("monitors.assign") && p.Can("groups.read"))
}

func (p MonitorListParams) bulkPermissions() string {
	allowed := map[string][]int64{"pause": {}, "resume": {}, "delete": {}, "assign": {}}
	for _, monitor := range p.monitors() {
		for action := range allowed {
			if action == "assign" && (!p.Can("groups.read") || !p.CanMonitor("monitors.update", monitor.ID, monitor.GroupID)) {
				continue
			}
			if p.CanMonitor("monitors."+action, monitor.ID, monitor.GroupID) {
				allowed[action] = append(allowed[action], monitor.ID)
			}
		}
	}
	return ToJSON(allowed)
}

// query returns the list page's current filters as URL values, so every link
// (pager, clear, filter) keeps the other active filters and is escaped.
func (p MonitorListParams) query() url.Values {
	q := url.Values{}
	if p.Type != "" {
		q.Set("type", p.Type)
	}
	if p.Search != "" {
		q.Set("q", p.Search)
	}
	if p.TagFilter != nil {
		q.Set("tag", strconv.FormatInt(*p.TagFilter, 10))
	}
	if p.GroupFilter != nil {
		q.Set("group", strconv.FormatInt(*p.GroupFilter, 10))
	}
	if p.StatusFilter != "" {
		q.Set("status", p.StatusFilter)
	}
	if p.SortParam != "" {
		q.Set("sort", p.SortParam)
	}
	return q
}

func (p MonitorListParams) pageHref(page int) string {
	q := p.query()
	q.Set("page", strconv.Itoa(page))
	return p.BasePath + "/monitors?" + q.Encode()
}

func (p MonitorListParams) filtered() bool {
	return p.Type != "" || p.Search != "" || p.TagFilter != nil || p.GroupFilter != nil || p.StatusFilter != ""
}

func (p MonitorListParams) filterCount() int {
	count := 0
	for _, active := range []bool{p.Type != "", p.TagFilter != nil, p.GroupFilter != nil, p.StatusFilter != "", p.SortParam != ""} {
		if active {
			count++
		}
	}
	return count
}

var monitorTypes = []string{"http", "http_multi", "tcp", "icmp", "dns", "smtp", "ssh", "tls", "domain", "redis", "postgresql", "websocket", "grpc", "mqtt", "udp", "docker", "command", "heartbeat", "manual"}

func tagTooltip(t storage.MonitorTag) string {
	if t.Value != "" {
		return t.Name + ": " + t.Value
	}
	return t.Name
}

func (p MonitorDetailParams) checks() []*storage.CheckResult {
	if p.Checks == nil || p.Checks.Data == nil {
		return nil
	}
	c, _ := p.Checks.Data.([]*storage.CheckResult)
	return c
}

func (p MonitorDetailParams) changes() []*storage.ContentChange {
	if p.Changes == nil || p.Changes.Data == nil {
		return nil
	}
	c, _ := p.Changes.Data.([]*storage.ContentChange)
	return c
}

func (p MonitorDetailParams) checksPageHref(page int) string {
	href := fmt.Sprintf("%s/monitors/%d?checks_page=%d", p.BasePath, p.Monitor.ID, page)
	if p.ChangesPage > 1 {
		href += fmt.Sprintf("&changes_page=%d", p.ChangesPage)
	}
	return href
}

func (p MonitorDetailParams) changesPageHref(page int) string {
	href := fmt.Sprintf("%s/monitors/%d?changes_page=%d", p.BasePath, p.Monitor.ID, page)
	if p.ChecksPage > 1 {
		href += fmt.Sprintf("&checks_page=%d", p.ChecksPage)
	}
	return href
}

func (p MonitorDetailParams) heatmapHasData() bool {
	for _, d := range p.Heatmap {
		if d.HasData {
			return true
		}
	}
	return false
}

func (p MonitorDetailParams) showPercentiles() bool {
	switch p.Monitor.Type {
	case "http", "tcp", "dns", "icmp", "websocket":
		return true
	}
	return false
}

func durationPercentile(value float64, samples int64) string {
	if samples == 0 {
		return "—"
	}
	if value == 0 {
		return "0ms"
	}
	return FormatFloat(value)
}

func (p MonitorDetailParams) canClone() bool {
	return p.CanMonitor("monitors.read", p.Monitor.ID, p.Monitor.GroupID) &&
		p.CanMonitor("monitors.clone", p.Monitor.ID, p.Monitor.GroupID) &&
		p.CanMonitor("monitors.clone", 0, p.Monitor.GroupID) &&
		(p.Access == nil || p.CloneAllowed)
}

func (p MonitorDetailParams) meta() string {
	parts := []string{TypeLabel(p.Monitor.Type)}
	if target := monitorTargetLabel(p.Monitor); target != "" {
		parts = append(parts, target)
	}
	if p.Monitor.Type != "heartbeat" && p.Monitor.Type != "manual" {
		parts = append(parts, fmt.Sprintf("every %ds", p.Monitor.Interval))
	}
	return strings.Join(parts, " · ")
}

func (p MonitorDetailParams) showsDiagnostics() bool {
	return p.canReadDiagnostics("monitors.read", p.Monitor.ID, p.Monitor.GroupID)
}

// probed reports whether the latest result is a real check by a monitor of
// the given type.
func (p MonitorDetailParams) probed(monitorType string) bool {
	return p.Monitor.Type == monitorType && p.LatestCheck != nil && p.LatestCheck.ObservationKind == storage.ObservationProbe
}
