package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestStatusPageSavesWhatItReturned(t *testing.T) {
	env := newTestEnv(t, nil, false, nil)
	do := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		if body == nil {
			return env.do(method, path, "", admin)
		}
		text, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		return env.do(method, path, string(text), admin)
	}
	m := &storage.Monitor{Name: "Shop", Type: "http", Target: "https://example.test", Interval: 60, Timeout: 10, FailureThreshold: 1, SuccessThreshold: 1}
	if err := env.store.CreateMonitor(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	created := do("POST", "/api/v1/status-pages", map[string]any{
		"title": "Page", "slug": "page", "enabled": true, "password": "page password",
		"monitors": []map[string]any{{"monitor_id": m.ID, "group_name": "API"}},
	})
	var page struct{ ID int64 }
	if err := json.Unmarshal(created.Body.Bytes(), &page); err != nil || created.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", created.Code, created.Body)
	}
	path := fmt.Sprintf("/api/v1/status-pages/%d", page.ID)
	before, err := env.store.GetStatusPage(t.Context(), page.ID)
	if err != nil {
		t.Fatal(err)
	}

	var read map[string]any
	if err := json.Unmarshal(do("GET", path, nil).Body.Bytes(), &read); err != nil {
		t.Fatal(err)
	}
	read["status_page"].(map[string]any)["title"] = "Renamed"
	if w := do("PUT", path, read); w.Code != http.StatusOK {
		t.Fatalf("saving what was read: %d %s", w.Code, w.Body)
	}
	after, err := env.store.GetStatusPage(t.Context(), page.ID)
	if err != nil || after.Title != "Renamed" || after.Slug != "page" || after.PasswordHash != before.PasswordHash {
		t.Fatalf("saved %+v, %v", after, err)
	}
	members, err := env.store.ListStatusPageMonitors(t.Context(), page.ID)
	if err != nil || len(members) != 1 || members[0].GroupName != "API" {
		t.Fatalf("monitors %+v, %v", members, err)
	}

	flat := read["status_page"].(map[string]any)
	if w := do("PUT", path, flat); w.Code != http.StatusOK {
		t.Errorf("saving the page alone: %d %s", w.Code, w.Body)
	}
	if w := do("PUT", path, map[string]any{"status_page": flat, "title": "Both"}); w.Code != http.StatusBadRequest {
		t.Errorf("a title in two places: %d %s", w.Code, w.Body)
	}
}
