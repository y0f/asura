package web

import (
	"context"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestMonitorFormFillsInTheTarget(t *testing.T) {
	h, store := storeHandler(t)
	ctx := context.Background()
	const oneStep = `{"steps":[{"url":"https://shop.example.test/login?key=private"}]}`
	command := func(name string) url.Values {
		return url.Values{"type": {"command"}, "settings_command": {name}}
	}
	steps := func(settings string) url.Values {
		return url.Values{"type": {"http_multi"}, "settings_mode": {"json"}, "settings_json": {settings}}
	}
	for name, tc := range map[string]struct {
		saved storage.Monitor // Without a type, the form creates a monitor.
		form  url.Values
		want  string
	}{
		"new command":        {form: command("/bin/check"), want: "/bin/check"},
		"new steps":          {form: steps(oneStep), want: "https://shop.example.test"},
		"another command":    {storage.Monitor{Type: "command", Target: "/bin/old", Settings: []byte(`{"command":"/bin/old"}`)}, command("/bin/new"), "/bin/new"},
		"label of a command": {storage.Monitor{Type: "command", Target: "nightly", Settings: []byte(`{"command":"/bin/old"}`)}, command("/bin/new"), "nightly"},
		"same first step":    {storage.Monitor{Type: "http_multi", Target: "https://shop.example.test/home", Settings: []byte(oneStep)}, steps(`{"steps":[{"url":"https://shop.example.test"}]}`), "https://shop.example.test/home"},
		"other first step":   {storage.Monitor{Type: "http_multi", Target: "https://shop.example.test/home", Settings: []byte(oneStep)}, steps(`{"steps":[{"url":"https://new.example.test/a"}]}`), "https://new.example.test"},
		"label of the steps": {storage.Monitor{Type: "http_multi", Target: "https://label.example.test", Settings: []byte(oneStep)}, steps(`{"steps":[{"url":"https://new.example.test/a"}]}`), "https://label.example.test"},
		"blank steps":        {storage.Monitor{Type: "http_multi", Target: "https://shop.example.test", Settings: []byte(oneStep)}, steps(""), "https://shop.example.test"},
		"another type":       {storage.Monitor{Type: "tcp", Target: "db.example.test:5432"}, command("/bin/check"), "/bin/check"},
	} {
		saved, submit := tc.saved, h.MonitorCreate
		if saved.Type != "" {
			saved.Name, saved.Interval, saved.Timeout = "saved", 60, 10
			if err := store.CreateMonitor(ctx, &saved); err != nil {
				t.Fatal(err)
			}
			submit = h.MonitorUpdate
		}
		tc.form.Set("name", name)
		tc.form.Set("interval", "60")
		tc.form.Set("timeout", "10")
		tc.form.Set("failure_threshold", "1")
		tc.form.Set("success_threshold", "1")
		r := adminRequest("POST", "/monitors", tc.form)
		r.SetPathValue("id", strconvI(saved.ID))
		w := httptest.NewRecorder()
		submit(w, r)
		page, err := store.ListMonitors(ctx, storage.MonitorListFilter{}, storage.Pagination{Page: 1, PerPage: 100})
		if err != nil {
			t.Fatal(err)
		}
		got := "not saved"
		for _, m := range page.Data.([]*storage.Monitor) {
			if m.Name == name {
				got = m.Target
			}
		}
		if got != tc.want {
			t.Errorf("%s: target %q, want %q", name, got, tc.want)
		}
	}
}

func TestMonitorTargetErrorsSayWhatToDo(t *testing.T) {
	h, _ := storeHandler(t)
	for name, tc := range map[string]struct {
		form        url.Values
		field, want string
	}{
		"address without a scheme": {url.Values{"type": {"http"}, "target": {"example.test"}}, "target", "starting with https:// or http://"},
		"TCP without a port":       {url.Values{"type": {"tcp"}, "target": {"db.example.test"}}, "target", "must include a port"},
		"container name":           {url.Values{"type": {"docker"}, "target": {"team/web"}}, "target", "invalid characters"},
		"second container name":    {url.Values{"type": {"docker"}, "target": {"web"}, "settings_container_name": {"team/web"}}, "settings_container_name", "invalid characters"},
		"no command":               {url.Values{"type": {"command"}}, "settings_command", "require a command"},
		"long command":             {url.Values{"type": {"command"}, "settings_command": {strings.Repeat("x", 2049)}}, "settings_command", "at most 2048 characters"},
		"no steps":                 {url.Values{"type": {"http_multi"}, "settings_mode": {"json"}, "settings_json": {"{}"}}, "settings_json", "requires 1 to 5 steps"},
	} {
		tc.form.Set("name", name)
		w := httptest.NewRecorder()
		h.MonitorCreate(w, adminRequest("POST", "/monitors", tc.form))
		body := w.Body.String()
		if !strings.Contains(body, `data-field="`+tc.field+`"`) || !strings.Contains(body, tc.want) {
			t.Errorf("%s: want %q at %s", name, tc.want, tc.field)
		}
	}
}

func TestDockerFormAsksForOneContainer(t *testing.T) {
	h, store := storeHandler(t)
	for name, tc := range map[string]struct {
		container string
		shown     bool
	}{
		"same":  {"web", false},
		"other": {"web-1", true},
	} {
		m := &storage.Monitor{Name: name, Type: "docker", Target: "web", Interval: 60, Timeout: 10, Settings: []byte(`{"container_name":"` + tc.container + `"}`)}
		if err := store.CreateMonitor(context.Background(), m); err != nil {
			t.Fatal(err)
		}
		r := adminRequest("GET", "/monitors/"+strconvI(m.ID)+"/edit", nil)
		r.SetPathValue("id", strconvI(m.ID))
		w := httptest.NewRecorder()
		h.MonitorForm(w, r)
		if shown := strings.Contains(w.Body.String(), `name="settings_container_name"`); w.Code != 200 || shown != tc.shown {
			t.Errorf("%s: %d, second container field %v, want %v", name, w.Code, shown, tc.shown)
		}
	}
}
