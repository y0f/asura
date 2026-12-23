package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

func monitorPage(t *testing.T, handler http.HandlerFunc, path string, id int64, permissions ...string) string {
	t.Helper()
	r := adminRequest("GET", path, nil)
	r.SetPathValue("id", strconvI(id))
	r = r.WithContext(context.WithValue(r.Context(), httputil.CtxKeyAPIKey, &config.APIKeyConfig{Permissions: permissions}))
	w := httptest.NewRecorder()
	handler(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("%s: HTTP %d", path, w.Code)
	}
	return w.Body.String()
}

func TestMonitorPageShowsWhatTheKeyMayRead(t *testing.T) {
	h, store := storeHandler(t)
	m := &storage.Monitor{Name: "Search", Type: "http", Target: "https://example.test", Enabled: true, Interval: 60, Timeout: 10,
		Assertions: json.RawMessage(`{"groups":[{"conditions":[{"type":"response_time","operator":"lt","value":"1500"}]}]}`)}
	if err := store.CreateMonitor(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.RecordIncidentFailure(t.Context(), m.ID, "warning", "private cause"); err != nil {
		t.Fatal(err)
	}
	const limit, incidents, cause = "Limit 1,500 ms", `id="incidents-title"`, "private cause"
	for _, tc := range []struct {
		name        string
		permissions []string
		shown       []string
		hidden      []string
	}{
		{"monitors", []string{"monitors.read"}, nil, []string{limit, incidents, cause, `&#34;status&#34;:&#34;degraded&#34;`}},
		{"incidents", []string{"monitors.read", "incidents.read"}, []string{incidents, `&#34;status&#34;:&#34;degraded&#34;`}, []string{limit, cause}},
		{"diagnostics", []string{"monitors.read", "diagnostics.read"}, []string{limit}, []string{incidents, cause}},
		{"everything", []string{"monitors.read", "incidents.read", "diagnostics.read"}, []string{limit, incidents, cause}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := monitorPage(t, h.MonitorDetail, "/monitors/"+strconvI(m.ID), m.ID, tc.permissions...)
			for _, want := range tc.shown {
				if !strings.Contains(body, want) {
					t.Errorf("page lacks %q", want)
				}
			}
			for _, private := range tc.hidden {
				if strings.Contains(body, private) {
					t.Errorf("page shows %q", private)
				}
			}
		})
	}
}

func TestIncidentListOfOneMonitor(t *testing.T) {
	h, store := storeHandler(t)
	var monitors []*storage.Monitor
	for _, name := range []string{"first-monitor", "second-monitor"} {
		m := &storage.Monitor{Name: name, Type: "http", Target: "https://example.test", Enabled: true, Interval: 60, Timeout: 10}
		if err := store.CreateMonitor(t.Context(), m); err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.RecordIncidentFailure(t.Context(), m.ID, "critical", "refused"); err != nil {
			t.Fatal(err)
		}
		monitors = append(monitors, m)
	}
	for _, tc := range []struct {
		query  string
		second bool
	}{
		{"", true},
		{fmt.Sprintf("?monitor=%d", monitors[0].ID), false},
		{"?monitor=999", true},
		{"?monitor=x", true},
	} {
		body := monitorPage(t, h.Incidents, "/incidents"+tc.query, 0, "monitors.read", "incidents.read")
		if !strings.Contains(body, "first-monitor") || strings.Contains(body, "second-monitor") != tc.second {
			t.Errorf("incidents%s: wrong monitors", tc.query)
		}
	}
}
