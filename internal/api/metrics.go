package api

import (
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/httputil"
)

func (h *Handler) MonitorMetrics(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	now := time.Now().UTC()
	q := httputil.NewQuery(r)
	from, to := q.Time("from", now.Add(-24*time.Hour)), q.Time("to", now)
	if err := q.Err(); err != nil {
		httputil.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !from.Before(to) {
		httputil.WriteError(w, http.StatusBadRequest, "from must precede to")
		return
	}
	data, err := h.store.GetMonitorMetricsSnapshot(r.Context(), id, from, to, actor(r).MonitorAccess("monitors.read")...)
	if err != nil {
		h.fail(w, r, app.StoreError(err, monitorMissing, "failed to get monitor metrics"))
		return
	}
	var responseTime, checks any
	var responseSamples int64
	if data.Sampled {
		checks = map[string]int64{"total": data.Total, "up": data.Up, "down": data.Down, "degraded": data.Degraded}
		responseSamples = data.Response.Samples
		if responseSamples > 0 {
			responseTime = map[string]float64{"p50": data.Response.P50, "p95": data.Response.P95, "p99": data.Response.P99}
		}
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"monitor_id":       id,
		"from":             from.Format(time.RFC3339),
		"to":               to.Format(time.RFC3339),
		"sampled_metrics":  data.Sampled,
		"uptime_pct":       data.UptimePercent,
		"response_time":    responseTime,
		"response_samples": responseSamples,
		"checks":           checks,
	})
}

var chartRanges = map[string]time.Duration{
	"":    24 * time.Hour,
	"1h":  time.Hour,
	"6h":  6 * time.Hour,
	"24h": 24 * time.Hour,
	"7d":  7 * 24 * time.Hour,
	"30d": 30 * 24 * time.Hour,
}

func (h *Handler) MonitorChart(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	q := httputil.NewQuery(r)
	span := chartRanges[q.OneOf("range", "1h", "6h", "24h", "7d", "30d")]
	if err := q.Err(); err != nil {
		httputil.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, ok := h.requireMonitor(w, r, id, "monitors.read"); !ok {
		return
	}
	now := time.Now().UTC()
	points, err := h.store.GetResponseTimeSeries(r.Context(), id, now.Add(-span), now, 500, actor(r).MonitorAccess("monitors.read")...)
	if err != nil {
		h.fail(w, r, app.StoreError(err, monitorMissing, "failed to get chart data"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{"points": nonNil(points)})
}

func (h *Handler) Overview(w http.ResponseWriter, r *http.Request) {
	up, down, degraded, paused, pending, err := h.store.CountMonitorsByStatus(r.Context(), actor(r).MonitorAccess("monitors.read")...)
	if err != nil {
		h.fail(w, r, app.StoreError(err, "", "failed to get overview"))
		return
	}
	httputil.WriteJSON(w, http.StatusOK, map[string]any{
		"monitors": map[string]int64{
			"up":       up,
			"down":     down,
			"degraded": degraded,
			"paused":   paused,
			"pending":  pending,
			"total":    up + down + degraded + paused + pending,
		},
	})
}
