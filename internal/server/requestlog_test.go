package server

import (
	"net/http/httptest"
	"testing"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
)

func TestClassifyRoute(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{"/", "web"},
		{"/monitors", "web"},
		{"/monitors/1", "web"},
		{"/incidents", "web"},
		{"/logs", "web"},
		{"/api/v1/monitors", "api"},
		{"/api/v1/monitors/1", "api"},
		{"/api/v1/incidents", "api"},
		{"/api/v1/badge/1/status", "badge"},
		{"/api/v1/badge/1/uptime", "badge"},
		{"/login", "auth"},
		{"/logout", "auth"},
		{"/metrics", "metrics"},
		{"/{slug}", "status"},
		{"/{slug}/rss", "status"},
		{"/status-pages", "web"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got := classifyRoute(tt.path)
			if got != tt.want {
				t.Errorf("classifyRoute(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func TestExtractMonitorID(t *testing.T) {
	tests := []struct {
		path string
		want int64
	}{
		{"/monitors/4", 4},
		{"/monitors/123", 123},
		{"/api/v1/monitors/7", 7},
		{"/api/v1/monitors/7/checks", 7},
		{"/api/v1/badge/42/status", 42},
		{"/api/v1/badge/42/uptime", 42},
		{"/", 0},
		{"/monitors", 0},
		{"/api/v1/monitors", 0},
		{"/incidents/5", 0},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got := extractMonitorID(tt.path)
			if got != tt.want {
				t.Errorf("extractMonitorID(%q) = %d, want %d", tt.path, got, tt.want)
			}
		})
	}
}

func TestShouldSkipLog(t *testing.T) {
	tests := []struct {
		path     string
		basePath string
		want     bool
	}{
		{"/static/htmx.min.js", "", true},
		{"/static/favicon.svg", "", true},
		{"/api/v1/health", "", true},
		{"/events", "", true},
		{"/myapp/api/v1/events", "/myapp", true},
		{"/myapp/static/htmx.min.js", "/myapp", true},
		{"/myapp/api/v1/health", "/myapp", true},
		{"/", "", false},
		{"/monitors", "", false},
		{"/api/v1/monitors", "", false},
		{"/logs", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got := shouldSkipLog(tt.path, tt.basePath)
			if got != tt.want {
				t.Errorf("shouldSkipLog(%q, %q) = %v, want %v", tt.path, tt.basePath, got, tt.want)
			}
		})
	}
}

func TestTruncate(t *testing.T) {
	if truncate("hello", 10) != "hello" {
		t.Error("short string should not be truncated")
	}
	if truncate("hello world", 5) != "hello" {
		t.Error("long string should be truncated to maxLen")
	}
	if got := truncate("caf\u00e9", 4); got != "caf" {
		t.Errorf("a cut character left %q", got)
	}
	if got := truncate("/\x00\xff", 5); got != "/" {
		t.Errorf("unstorable bytes left %q", got)
	}
	if truncate("", 5) != "" {
		t.Error("empty string should stay empty")
	}
}

func TestRequestsAreGroupedByRoute(t *testing.T) {
	for _, base := range []string{"", "/asura"} {
		srv, store := regressionServer(t, func(c *config.Config) { c.Server.BasePath = base })
		t.Cleanup(srv.Close)
		if err := store.CreateStatusPage(t.Context(), &storage.StatusPage{Slug: "status", Title: "Status", Enabled: true}); err != nil {
			t.Fatal(err)
		}
		srv.refreshStatusSlugs()
		for path, want := range map[string]string{
			"/status": "status", "/status/rss": "status", "/status/confirm?token=x": "status",
			"/status/elsewhere": "web", "/monitors": "web", "/login": "auth", "/api/v1/nowhere": "api", "/api/v1/badge/1/status": "badge",
		} {
			srv.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", base+path, nil))
			if entry := <-srv.reqLogWriter.ch; entry.RouteGroup != want {
				t.Errorf("%s%s counted as %q, want %q", base, path, entry.RouteGroup, want)
			}
		}
	}
}
