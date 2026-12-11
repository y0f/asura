package web

import (
	"net/http"
	"time"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web/views"
)

func (h *Handler) Settings(w http.ResponseWriter, r *http.Request) {
	key := actor(r).Key
	if !key.HasPermission("settings.read") {
		h.forbidden(w, r)
		return
	}
	var dbSize, monitorCount int64
	if key.HasPermission("database.read") {
		var err error
		dbSize, err = h.store.DBSize()
		if err != nil {
			h.failRead(w, r, err, "failed to read database information")
			return
		}
	}
	if key.HasCapability("monitors.read") {
		filter := storage.MonitorListFilter{Access: actor(r).MonitorAccess("monitors.read")}
		result, err := h.store.ListMonitors(r.Context(), filter, storage.Pagination{Page: 1, PerPage: 1})
		if err != nil {
			h.failRead(w, r, err, "failed to read monitor information")
			return
		}
		monitorCount = result.Total
	}
	lp := h.newLayoutParams(w, r, "Settings", "settings")
	uptime := time.Since(h.startTime).Truncate(time.Second).String()
	h.renderComponent(w, r, views.SettingsPage(views.SettingsParams{
		LayoutParams:  lp,
		DBSizeBytes:   dbSize,
		AppVersion:    h.version,
		Uptime:        uptime,
		MonitorCount:  monitorCount,
		WorkerCount:   h.cfg.Monitor.Workers,
		RetentionDays: h.cfg.Database.RetentionDays,
		EncryptionOn:  h.cfg.Database.EncryptionKey != "",
	}))
}

func (h *Handler) DBVacuum(w http.ResponseWriter, r *http.Request) {
	if !actor(r).Can("database.maintain") {
		h.setError(w, "Vacuum requires database.maintain")
		h.redirect(w, r, "/settings")
		return
	}
	if err := h.app.Database.Vacuum(r.Context(), actor(r)); err != nil {
		h.failOn(w, r, "/settings", err)
		return
	}
	h.done(w, r, "Database vacuumed successfully", "/settings")
}

func (h *Handler) ExportConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	redacted := r.URL.Query().Get("redact_secrets") != "false"
	body, err := h.app.Configuration.Export(r.Context(), actor(r), redacted)
	if err != nil {
		h.failOn(w, r, "/settings", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="asura-export.json"`)
	w.Write(body)
}

func (h *Handler) ImportConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if err := h.app.Configuration.Authorize(actor(r)); err != nil {
		h.fail(w, r, err)
		return
	}
	stats, err := h.importUpload(w, r)
	if err != nil {
		h.failOn(w, r, "/settings", err)
		return
	}
	h.renderImportResult(w, r, stats)
}

func (h *Handler) importUpload(w http.ResponseWriter, r *http.Request) (*app.ImportStats, error) {
	// Bound the whole multipart request before parsing or spilling uploaded
	// files to private temporary storage.
	r.Body = http.MaxBytesReader(w, r.Body, app.MaxConfigurationBytes+(1<<20))
	defer r.Body.Close()
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		return nil, app.InvalidInput("invalid configuration upload or upload exceeds the 32 MiB file limit")
	}
	form := r.MultipartForm
	defer func() { _ = form.RemoveAll() }()
	if len(form.Value["mode"]) > 1 || len(form.Value["agent_mapping"]) > 1 || len(form.File) != 1 || len(form.File["file"]) != 1 {
		return nil, app.InvalidInput("upload exactly one configuration file with one set of import options")
	}
	file, err := form.File["file"][0].Open()
	if err != nil {
		return nil, app.InvalidInput("no file uploaded")
	}
	defer file.Close()
	return h.app.Configuration.Import(r.Context(), actor(r), app.ImportRequest{
		Body:         file,
		Mode:         r.PostForm.Get("mode"),
		AgentMapping: r.PostForm.Get("agent_mapping"),
	})
}

func (h *Handler) renderImportResult(w http.ResponseWriter, r *http.Request, stats *app.ImportStats) {
	result := views.ImportResultParams{LayoutParams: h.newLayoutParams(w, r, "Configuration imported", "settings"), Stats: *stats}
	result.Stats.Heartbeats = nil
	for _, heartbeat := range stats.Heartbeats {
		result.Heartbeats = append(result.Heartbeats, views.ImportedHeartbeatEnrollment{
			MonitorID: heartbeat.MonitorID, MonitorName: heartbeat.MonitorName, PingURL: h.pingURL(heartbeat.Token),
		})
	}
	h.renderComponent(w, r, views.ImportResultPage(result))
}

// pingURL is the address a heartbeat monitor's job calls.
func (h *Handler) pingURL(token string) string {
	return h.cfg.ResolvedExternalURL() + "/api/v1/heartbeat/" + token
}
