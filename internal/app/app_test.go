package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
)

var admin = Actor{Key: &config.APIKeyConfig{Name: "admin", SuperAdmin: true}}

func newTestApp(t *testing.T) (*App, storage.Store) {
	t.Helper()
	store, err := storage.NewSQLiteStore(filepath.Join(t.TempDir(), "app.db"), 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(Deps{Config: config.Defaults(), Store: store, Logger: logger}), store
}

func auditTrail(t *testing.T, store storage.Store) []string {
	t.Helper()
	page, err := store.ListAuditLog(context.Background(), storage.AuditLogFilter{}, storage.Pagination{Page: 1, PerPage: 100})
	if err != nil {
		t.Fatal(err)
	}
	var trail []string
	entries, _ := page.Data.([]*storage.AuditEntry)
	for _, entry := range entries {
		trail = append([]string{entry.APIKeyName + " " + entry.Action + " " + entry.Entity}, trail...)
	}
	return trail
}

func TestAuditEntrySurvivesClientDisconnect(t *testing.T) {
	services, store := newTestApp(t)
	ctx, disconnect := context.WithCancel(context.Background())
	disconnect()
	services.Audit.Record(ctx, storage.AuditEntry{Action: "create", Entity: "tag", APIKeyName: "admin"})
	if trail := auditTrail(t, store); len(trail) != 1 {
		t.Fatalf("audit trail after disconnect: %v", trail)
	}
}

func TestEveryMutationIsAudited(t *testing.T) {
	services, store := newTestApp(t)
	ctx := context.Background()
	text := func(value string) *string { return &value }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	mon := &storage.Monitor{Name: "site", Type: "manual", Interval: 60, Timeout: 10, Enabled: true}
	_, err := services.Monitors.Create(ctx, admin, mon)
	must(err)
	must(services.Monitors.Pause(ctx, admin, mon.ID))
	must(services.Monitors.Resume(ctx, admin, mon.ID))
	clone, _, err := services.Monitors.Clone(ctx, admin, mon.ID)
	must(err)
	_, err = services.Monitors.Bulk(ctx, admin, MonitorBulk{Action: "delete", IDs: []int64{clone.ID}})
	must(err)
	group := &storage.MonitorGroup{Name: "group"}
	must(services.Groups.Create(ctx, admin, group))
	must(services.Groups.Delete(ctx, admin, group.ID))
	tag := &storage.Tag{Name: "tag", Color: "#123456"}
	must(services.Tags.Create(ctx, admin, tag))
	must(services.Tags.Update(ctx, admin, tag))
	page, err := services.StatusPages.Create(ctx, admin, StatusPageInput{Title: text("Page"), Slug: text("page")})
	must(err)
	must(services.StatusPages.Delete(ctx, admin, page.ID))
	agent := &storage.Agent{Name: "agent"}
	must(services.Agents.Create(ctx, admin, agent))
	must(services.Agents.Update(ctx, admin, agent))
	_, err = services.Agents.ReplaceToken(ctx, admin, agent.ID)
	must(err)
	_, err = services.Agents.Delete(ctx, admin, agent.ID)
	must(err)
	_, err = services.Configuration.Export(ctx, admin, false)
	must(err)
	must(services.Database.Vacuum(ctx, admin))
	must(services.Monitors.Delete(ctx, admin, mon.ID))
	job := &storage.Monitor{Name: "job", Type: "heartbeat", Interval: 60, Timeout: 10}
	_, err = services.Monitors.Create(ctx, admin, job)
	must(err)
	_, err = services.Monitors.ReplaceHeartbeatToken(ctx, admin, job.ID)
	must(err)

	want := []string{
		"admin create monitor", "admin pause monitor", "admin resume monitor", "admin clone monitor", "admin bulk_delete monitor",
		"admin create monitor_group", "admin delete monitor_group",
		"admin create tag", "admin update tag",
		"admin create status_page", "admin delete status_page",
		"admin create agent", "admin update agent", "admin replace_token agent", "admin delete agent",
		"admin export config", "admin vacuum database",
		"admin delete monitor", "admin create monitor", "admin replace_token monitor",
	}
	if got := auditTrail(t, store); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("audit trail\n got %v\nwant %v", got, want)
	}
}

func TestRejectedOperationsAreClassifiedAndNotAudited(t *testing.T) {
	services, store := newTestApp(t)
	ctx, nobody := context.Background(), Actor{}
	for name, tc := range map[string]struct {
		kind Kind
		run  func() error
	}{
		"missing agent":             {NotFound, func() error { _, err := services.Agents.Delete(ctx, admin, 99); return err }},
		"missing rotation":          {NotFound, func() error { return services.OnCall.Delete(ctx, admin, 99) }},
		"missing status page":       {NotFound, func() error { _, err := services.StatusPages.Update(ctx, admin, 99, StatusPageInput{}); return err }},
		"missing monitor":           {NotFound, func() error { return services.Monitors.Delete(ctx, admin, 99) }},
		"unnamed group":             {Invalid, func() error { return services.Groups.Create(ctx, admin, &storage.MonitorGroup{}) }},
		"vacuum without permission": {Forbidden, func() error { return services.Database.Vacuum(ctx, nobody) }},
		"export without permission": {Forbidden, func() error { _, err := services.Configuration.Export(ctx, nobody, true); return err }},
		"manual status":             {Invalid, func() error { return services.Monitors.SetStatus(ctx, admin, 99, "unknown", "") }},
	} {
		t.Run(name, func(t *testing.T) {
			if err := tc.run(); err == nil || AsError(err).Kind != tc.kind {
				t.Fatalf("got %v, want kind %d", err, tc.kind)
			}
		})
	}
	if trail := auditTrail(t, store); len(trail) != 0 {
		t.Fatalf("rejected operations were audited: %v", trail)
	}
}

func TestErrorsNeverShowUnclassifiedCauses(t *testing.T) {
	cause := errors.New("SQL logic error near password")
	if got := AsError(cause); got.Kind != Internal || got.Message != "internal server error" {
		t.Fatalf("unclassified error: %+v", got)
	}
	got := AsError(StoreError(fmt.Errorf("%w: %w", storage.ErrTagNameConflict, cause), "missing", "failed"))
	if got.Kind != Conflict || got.Message != storage.ErrTagNameConflict.Error() || !errors.Is(got, cause) {
		t.Fatalf("wrapped sentinel: %+v", got)
	}
	if got := AsError(StoreError(sql.ErrNoRows, "missing", "failed")); got.Kind != NotFound || got.Message != "missing" {
		t.Fatalf("missing row: %+v", got)
	}
	if StoreError(nil, "missing", "failed") != nil {
		t.Fatal("success reported as a failure")
	}
}
