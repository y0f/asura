package web

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/redact"
	"github.com/y0f/asura/v4/internal/sla"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

const (
	detailRowsPerPage = 10
	// detailIncidents is how many incidents the chart can mark.
	detailIncidents = 100
)

func (h *Handler) MonitorDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r)
	if !ok {
		return
	}
	m, ok := h.requireMonitor(w, r, id, "monitors.read")
	if !ok {
		return
	}
	detail := h.newMonitorDetail(r, m)
	for _, load := range []func(context.Context) error{
		detail.loadChecks, detail.loadChanges, detail.loadLatestCheck,
		detail.loadMetrics, detail.loadSLA, detail.loadHeartbeat,
		detail.loadOpenIncident, detail.loadIncidents, detail.loadTags,
	} {
		if err := load(r.Context()); err != nil {
			h.failRead(w, r, err, "failed to load monitor")
			return
		}
	}
	detail.params.LayoutParams = h.newLayoutParams(w, r, m.Name, "monitors")
	h.renderComponent(w, r, views.MonitorDetailPage(detail.params))
}

// monitorDetail gathers one monitor's page. history filters its checks and
// changes, and diagnostics tells whether these may be shown in full.
type monitorDetail struct {
	store       storage.Store
	actor       app.Actor
	monitor     *storage.Monitor
	now         time.Time
	read        []storage.MonitorAccess
	history     []storage.MonitorAccess
	diagnostics bool
	params      views.MonitorDetailParams
}

func (h *Handler) newMonitorDetail(r *http.Request, m *storage.Monitor) *monitorDetail {
	history, diagnostics := httputil.DiagnosticReadAccess(r.Context(), "monitors.read", m.ID, m.GroupID)
	detail := &monitorDetail{
		store:       h.store,
		actor:       actor(r),
		monitor:     m,
		now:         time.Now().UTC(),
		read:        actor(r).MonitorAccess("monitors.read"),
		history:     history,
		diagnostics: diagnostics,
		params: views.MonitorDetailParams{
			Monitor:      httputil.MonitorReadResponse(r.Context(), m),
			CloneAllowed: h.monitorCloneAllowed(r, m),
			ChecksPage:   httputil.PageNumber(r, "checks_page"),
			ChangesPage:  httputil.PageNumber(r, "changes_page"),
		},
	}
	if diagnostics {
		detail.params.ResponseLimit = responseLimit(m)
	}
	return detail
}

func (d *monitorDetail) loadChecks(ctx context.Context) error {
	read := d.store.ListCheckSummaries
	if d.diagnostics {
		read = d.store.ListCheckResults
	}
	page := storage.Pagination{Page: d.params.ChecksPage, PerPage: detailRowsPerPage}
	checks, err := lastPage(page, func(page storage.Pagination) (*storage.PaginatedResult, error) {
		return read(ctx, d.monitor.ID, page, d.history...)
	})
	if err != nil {
		return err
	}
	d.params.ChecksPage = checks.Page
	d.params.Checks, err = httputil.CheckResultsResponse(ctx, checks, d.diagnostics)
	return err
}

func (d *monitorDetail) loadChanges(ctx context.Context) error {
	read := d.store.ListContentChangeSummaries
	if d.diagnostics {
		read = d.store.ListContentChanges
	}
	page := storage.Pagination{Page: d.params.ChangesPage, PerPage: detailRowsPerPage}
	changes, err := lastPage(page, func(page storage.Pagination) (*storage.PaginatedResult, error) {
		return read(ctx, d.monitor.ID, page, d.history...)
	})
	if err != nil {
		return err
	}
	d.params.ChangesPage = changes.Page
	d.params.Changes, err = httputil.ContentChangesResponse(changes, d.diagnostics)
	return err
}

func (d *monitorDetail) loadLatestCheck(ctx context.Context) error {
	read := d.store.GetLatestCheckSummary
	if d.diagnostics {
		read = d.store.GetLatestCheckResult
	}
	check, err := read(ctx, d.monitor.ID, d.history...)
	if err != nil {
		return ignoreMissing(err)
	}
	d.params.LatestCheck = redact.Check(check, d.diagnostics, d.actor.Can("agents.read"))
	return nil
}

func (d *monitorDetail) loadMetrics(ctx context.Context) error {
	if !d.monitor.HasSampledMetrics() {
		return nil
	}
	if err := d.loadDayMetrics(ctx); err != nil {
		return err
	}
	week, err := d.dailyUptime(ctx, d.now.AddDate(0, 0, -7))
	if err != nil {
		return err
	}
	month, err := d.dailyUptime(ctx, d.now.AddDate(0, 0, -30))
	if err != nil {
		return err
	}
	if d.params.Days, err = d.dailyUptime(ctx, d.now.AddDate(-1, 0, 0)); err != nil {
		return err
	}
	d.params.Uptime7d, d.params.Uptime30d = views.SumUptime(week), views.SumUptime(month)
	return nil
}

func (d *monitorDetail) loadDayMetrics(ctx context.Context) error {
	metrics, err := d.store.GetMonitorMetricsSnapshot(ctx, d.monitor.ID, d.now.Add(-24*time.Hour), d.now, d.read...)
	if err != nil || !metrics.Sampled {
		return err
	}
	d.params.Uptime24h = views.Uptime{Checks: metrics.Total, Up: metrics.Up, Failed: metrics.Down}
	if response := metrics.Response; response != nil {
		d.params.P50, d.params.P95, d.params.P99 = response.P50, response.P95, response.P99
		d.params.ResponseSamples = response.Samples
	}
	return nil
}

func (d *monitorDetail) dailyUptime(ctx context.Context, from time.Time) ([]*storage.DailyUptime, error) {
	return d.store.GetDailyUptime(ctx, d.monitor.ID, from, d.now, d.read...)
}

func (d *monitorDetail) loadSLA(ctx context.Context) error {
	m := d.monitor
	if !m.HasSampledMetrics() || m.SLATarget <= 0 || !d.actor.Key.AllowsMonitor("sla.read", m.ID, m.GroupID) {
		return nil
	}
	s, err := sla.Compute(ctx, d.store, m.ID, d.actor.MonitorAccess("monitors.read", "sla.read")...)
	if err != nil || s == nil || s.Target <= 0 {
		return err
	}
	d.params.SLA = &views.SLAData{
		Target:            s.Target,
		TotalChecks:       s.TotalChecks,
		UptimeMonth:       s.UptimePctMonth,
		BudgetTotalSecs:   s.BudgetTotalSecs,
		BudgetRemainSecs:  s.BudgetRemainSecs,
		BudgetRemainPct:   s.BudgetRemainPct,
		BudgetAtRisk:      s.BudgetAtRisk,
		BudgetRemainHuman: s.BudgetRemainHuman,
		Breached:          s.Breached,
	}
	return nil
}

func (d *monitorDetail) loadHeartbeat(ctx context.Context) error {
	if d.monitor.Type != "heartbeat" {
		return nil
	}
	heartbeat, err := d.store.GetHeartbeatByMonitorID(ctx, d.monitor.ID, d.read...)
	if err != nil {
		return err
	}
	d.params.Heartbeat = &views.HeartbeatData{LastPingAt: heartbeat.LastPingAt, GraceSecs: heartbeat.Grace}
	return nil
}

func (d *monitorDetail) loadOpenIncident(ctx context.Context) error {
	if !d.actor.Key.AllowsMonitor("incidents.read", d.monitor.ID, d.monitor.GroupID) {
		return nil
	}
	access := append(append([]storage.MonitorAccess{}, d.history...), d.actor.MonitorAccess("incidents.read")...)
	open, err := d.store.GetOpenIncident(ctx, d.monitor.ID, access...)
	if err != nil || open == nil {
		return ignoreMissing(err)
	}
	shown := *open
	if !d.diagnostics {
		shown.Cause = redact.IncidentCause()
	}
	d.params.OpenIncident = &shown
	return nil
}

func (d *monitorDetail) loadIncidents(ctx context.Context) error {
	if !d.actor.Key.AllowsMonitor("incidents.read", d.monitor.ID, d.monitor.GroupID) {
		return nil
	}
	result, err := d.store.ListIncidentsFiltered(ctx, storage.IncidentListFilter{
		MonitorID:             d.monitor.ID,
		Access:                d.actor.MonitorAccess("incidents.read"),
		MonitorReadAccess:     d.read,
		DiagnosticsReadAccess: d.actor.MonitorAccess("diagnostics.read"),
	}, storage.Pagination{Page: 1, PerPage: detailIncidents})
	if err == nil {
		result, err = httputil.IncidentListResponse(ctx, result)
	}
	if err != nil {
		return err
	}
	d.params.Incidents, err = httputil.PageRows[*storage.Incident](result)
	return err
}

func (d *monitorDetail) loadTags(ctx context.Context) error {
	if !d.actor.Can("tags.read") {
		return nil
	}
	var err error
	d.params.Tags, err = d.store.GetMonitorTags(ctx, d.monitor.ID, d.read...)
	return err
}

func ignoreMissing(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}
