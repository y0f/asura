package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

func searchAs(t *testing.T, h *Handler, key *config.APIKeyConfig, q string) string {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/settings/search?q="+url.QueryEscape(q), nil)
	r = r.WithContext(context.WithValue(r.Context(), httputil.CtxKeyAPIKey, key))
	w := httptest.NewRecorder()
	h.Search(w, r)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("search %q: status %d, Cache-Control %q", q, w.Code, w.Header().Get("Cache-Control"))
	}
	return w.Body.String()
}

func searchFixture(t *testing.T) (*Handler, []*storage.Monitor) {
	t.Helper()
	h, store, _, monitors := webCollectionFixture(t)
	ctx := context.Background()
	for _, m := range monitors {
		if _, _, err := store.RecordIncidentFailure(ctx, m.ID, "warning", "private cause"); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.CreateStatusPage(ctx, &storage.StatusPage{Title: "Private status", Slug: "private"}); err != nil {
		t.Fatal(err)
	}
	return h, monitors
}

func TestSearchStaysInsideTheScopeOfTheKey(t *testing.T) {
	h, monitors := searchFixture(t)
	h.cfg.Auth.Roles = []config.RoleConfig{{Name: "scoped", Permissions: []string{"monitors.read", "incidents.read"}}}
	h.cfg.Auth.APIKeys = []config.APIKeyConfig{{Name: "one", Hash: config.HashAPIKey("one"), RoleBindings: []config.RoleBindingConfig{{Role: "scoped", Scope: config.MonitorAccess{MonitorIDs: []int64{monitors[0].ID}}}}}}
	if err := h.cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	body := searchAs(t, h, &h.cfg.Auth.APIKeys[0], "private")
	if strings.Count(body, `role="option"`) != 2 || !strings.Contains(body, `id="cmd-monitor-1"`) || !strings.Contains(body, `id="cmd-incident-1"`) {
		t.Fatalf("want the one monitor and its incident: %s", body)
	}
	for _, hidden := range []string{"private-monitor-1", "Private status", "Pause"} {
		if strings.Contains(body, hidden) {
			t.Errorf("result discloses %q", hidden)
		}
	}
	if body := searchAs(t, h, &h.cfg.Auth.APIKeys[0], "private-monitor-1"); strings.TrimSpace(body) != "" {
		t.Errorf("hidden monitor left a trace: %s", body)
	}
}

func TestSearchNeedsEachPermission(t *testing.T) {
	h, _ := searchFixture(t)
	kinds := map[string]string{
		"monitors.read":     `id="cmd-monitor-1"`,
		"incidents.read":    `id="cmd-incident-1"`,
		"status_pages.read": `id="cmd-status-page-`,
		"monitors.pause":    `id="cmd-pause-1"`,
	}
	all := []string{"diagnostics.read"}
	for permission := range kinds {
		all = append(all, permission)
	}
	body := searchAs(t, h, &config.APIKeyConfig{Permissions: all}, "private")
	for permission, marker := range kinds {
		if !strings.Contains(body, marker) {
			t.Errorf("%s: no result with the permission", permission)
		}
		var rest []string
		for _, other := range all {
			if other != permission {
				rest = append(rest, other)
			}
		}
		if strings.Contains(searchAs(t, h, &config.APIKeyConfig{Permissions: rest}, "private"), marker) {
			t.Errorf("%s: result without the permission", permission)
		}
	}
}

func TestSearchIsBounded(t *testing.T) {
	h, _ := searchFixture(t)
	for range 8 {
		if err := h.store.CreateMonitorWithRelations(context.Background(), &storage.Monitor{Name: "bulk", Type: "http", Interval: 60, Timeout: 10}, storage.MonitorCreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	key := &config.APIKeyConfig{Permissions: []string{"monitors.read"}}
	if got := strings.Count(searchAs(t, h, key, "bulk"), `id="cmd-monitor-`); got != searchPerKind {
		t.Errorf("got %d monitors, want %d", got, searchPerKind)
	}
	for _, q := range []string{"", "b", strings.Repeat("é", 5000)} {
		if body := searchAs(t, h, key, q); strings.TrimSpace(body) != "" {
			t.Errorf("query of %d bytes returned results", len(q))
		}
	}
}
