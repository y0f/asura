package web

import (
	"context"
	"html"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/storage"
)

func TestDuplicateStatusPageURLReturnsTheForm(t *testing.T) {
	h, store := storeHandler(t)
	ctx := context.Background()
	pages := []*storage.StatusPage{{Title: "Taken", Slug: "taken"}, {Title: "Mine", Slug: "mine"}}
	for _, page := range pages {
		if err := store.CreateStatusPage(ctx, page); err != nil {
			t.Fatal(err)
		}
	}
	form := url.Values{"title": {"What I typed"}, "slug": {"taken"}, "password": {"do-not-repeat"}}
	update := adminRequest("POST", "/status-pages/2", form)
	update.SetPathValue("id", "2")
	for name, submit := range map[string]func(http.ResponseWriter){
		"create": func(w http.ResponseWriter) { h.StatusPageCreate(w, adminRequest("POST", "/status-pages", form)) },
		"update": func(w http.ResponseWriter) { h.StatusPageUpdate(w, update) },
	} {
		w := httptest.NewRecorder()
		submit(w)
		body := w.Body.String()
		for _, want := range []string{"What I typed", "Another status page already uses this URL.", `data-field="slug"`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: the form does not hold %q", name, want)
			}
		}
		if strings.Contains(body, "do-not-repeat") {
			t.Errorf("%s: the password came back", name)
		}
	}
	if got, err := store.GetStatusPage(ctx, 2); err != nil || got.Slug != "mine" {
		t.Errorf("page after a refused update: %+v, %v", got, err)
	}
}

func TestRejectedDialogsComeBackWithWhatWasTyped(t *testing.T) {
	h, store := storeHandler(t)
	ctx := context.Background()
	if err := store.CreateMaintenanceWindow(ctx, &storage.MaintenanceWindow{Name: "Window"}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateNotificationChannel(ctx, &storage.NotificationChannel{Name: "Mail", Type: "webhook", Settings: []byte(`{"url":"https://hooks.example.test"}`)}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateOnCallRotation(ctx, &storage.OnCallRotation{Name: "What I typed", Period: "weekly", ChannelIDs: []int64{1}}); err != nil {
		t.Fatal(err)
	}
	maintenance := func(extra url.Values) url.Values {
		form := url.Values{"name": {"What I typed"}, "recurring": {""}, "monitors_present": {"1"}, "start_time": {"2030-01-02T10:00"}, "end_time": {"2030-01-02T11:00"}}
		maps.Copy(form, extra)
		return form
	}
	for name, tc := range map[string]struct {
		submit http.HandlerFunc
		form   url.Values
		want   string
	}{
		"maintenance edit without monitors": {h.MaintenanceUpdate, maintenance(nil), `"all_monitors":false`},
		"maintenance edit of all monitors": {h.MaintenanceUpdate, maintenance(url.Values{
			"all_monitors": {"on"}, "end_time": {"2030-01-02T09:00"},
		}), `"all_monitors":true`},
		"maintenance for an unknown monitor": {h.MaintenanceCreate, maintenance(url.Values{
			"monitor_ids": {"999"},
		}), "Choose only monitors that your API key may manage"},
		"override": {h.OnCallOverride, url.Values{
			"override_channel_id": {"1"}, "override_until": {"2001-02-03T04:05"},
		}, `"until":"2001-02-03T04:05"`},
		"agent":      {h.AgentCreate, url.Values{"name": {""}, "location": {"What I typed"}}, "data-draft"},
		"agent name": {h.AgentCreate, url.Values{"name": {"What I typed" + strings.Repeat("x", 300)}}, "data-field=\"name\""},
		"agent edit": {h.AgentUpdate, url.Values{"name": {""}, "location": {"What I typed"}}, `"id":1`},
		"group":      {h.GroupCreate, url.Values{"name": {"What I typed"}, "sort_order": {"first"}}, "Position must be a whole number"},
		"escalation": {h.EscalationPolicyCreate, url.Values{
			"name": {"What I typed"}, "steps_present": {"1"},
			"step_delay_minutes[]": {"0", ""}, "step_channels[]": {"[1]", "[1]"},
		}, "Enter how many minutes step 2 waits"},
		"maintenance": {h.MaintenanceCreate, url.Values{
			"name": {"What I typed"}, "recurring": {"once"}, "all_monitors": {"on"},
			"start_time": {"2030-01-02T10:00"}, "end_time": {"2030-01-02T09:00"},
		}, "The end must be after the start."},
		"rotation": {h.OnCallCreate, url.Values{
			"name": {"What I typed"}, "period": {"weekly"}, "channel_ids[]": {"999"},
		}, ""},
	} {
		w := httptest.NewRecorder()
		r := adminRequest("POST", "/", tc.form)
		r.SetPathValue("id", "1")
		tc.submit(w, r)
		body := html.UnescapeString(w.Body.String())
		if w.Code != http.StatusOK || !strings.Contains(body, "What I typed") || !strings.Contains(body, tc.want) {
			t.Errorf("%s: %d, want the form with the reason %q", name, w.Code, tc.want)
		}
		if strings.Contains(body, "end_time must") {
			t.Errorf("%s: the reason names an API field", name)
		}
	}
}

func TestRejectionPointsAtThePartOfTheForm(t *testing.T) {
	h, store := storeHandler(t)
	if err := store.CreateNotificationChannel(context.Background(), &storage.NotificationChannel{Name: "Mail", Type: "webhook", Settings: []byte(`{"url":"https://hooks.example.test"}`)}); err != nil {
		t.Fatal(err)
	}
	policy := func(delays, channels []string) url.Values {
		return url.Values{"name": {"Policy"}, "steps_present": {"1"}, "step_delay_minutes[]": delays, "step_channels[]": channels}
	}
	window := url.Values{"name": {"Window"}, "monitors_present": {"1"}, "start_time": {"2030-01-02T10:00"}, "end_time": {"2030-01-02T11:00"}}
	unknown := maps.Clone(window)
	unknown.Set("monitor_ids", "999")
	for name, tc := range map[string]struct {
		submit http.HandlerFunc
		form   url.Values
		field  string
		// part is how the page names what is at fault.
		part string
	}{
		"step without channel": {h.EscalationPolicyCreate, policy([]string{"0", "5"}, []string{"[1]", "[]"}), "step-2-channels", ":id=\"`step-${idx + 1}-channels`\""},
		"step without wait":    {h.EscalationPolicyCreate, policy([]string{"0", ""}, []string{"[1]", "[1]"}), "step-2-delay", ":id=\"`step-${idx + 1}-delay`\""},
		"step with long wait":  {h.EscalationPolicyCreate, policy([]string{"999999999999999"}, []string{"[1]"}), "step-1-delay", ":id=\"`step-${idx + 1}-delay`\""},
		"no steps":             {h.EscalationPolicyCreate, policy(nil, nil), "add-step", `id="add-step"`},
		"rotation":             {h.OnCallCreate, url.Values{"name": {"Rotation"}, "period": {"daily"}, "channels_present": {"1"}}, "rot-channels", `<fieldset id="rot-channels"`},
		"deleted channel":      {h.OnCallCreate, url.Values{"name": {"Rotation"}, "period": {"daily"}, "channel_ids[]": {"999"}}, "rot-channels", `<fieldset id="rot-channels"`},
		"maintenance":          {h.MaintenanceCreate, window, "mw-monitors", `<fieldset id="mw-monitors"`},
		"unknown monitor":      {h.MaintenanceCreate, unknown, "mw-monitors", `<fieldset id="mw-monitors"`},
		"MQTT without topic": {h.MonitorCreate, url.Values{
			"name": {"Broker"}, "type": {"mqtt"}, "target": {"mqtt.example.test:1883"}, "interval": {"60"}, "timeout": {"10"}, "settings_mqtt_expect": {"up"},
		}, "settings_mqtt_topic", `id="settings_mqtt_topic"`},
		"MQTT with a wrong topic": {h.MonitorCreate, url.Values{
			"name": {"Broker"}, "type": {"mqtt"}, "target": {"mqtt.example.test:1883"}, "interval": {"60"}, "timeout": {"10"}, "settings_mqtt_topic": {"home/#/door"},
		}, "settings_mqtt_topic", `id="settings_mqtt_topic"`},
	} {
		w := httptest.NewRecorder()
		tc.submit(w, adminRequest("POST", "/", tc.form))
		body := html.UnescapeString(w.Body.String())
		if w.Code != http.StatusOK || !strings.Contains(body, `data-field="`+tc.field+`"`) || !strings.Contains(body, tc.part) {
			t.Errorf("%s: %d, want the reason at %s", name, w.Code, tc.field)
		}
	}
}

func TestEditingARotationKeepsTheCurrentTurn(t *testing.T) {
	for _, tc := range []struct {
		channels []int64
		want     int
	}{
		{[]int64{3, 1, 2}, 2},
		{[]int64{2}, 0},
		{[]int64{1, 3}, 0},
	} {
		rotation := &storage.OnCallRotation{ChannelIDs: []int64{1, 2, 3}, CurrentIndex: 1}
		reassign(rotation, tc.channels)
		if !slices.Equal(rotation.ChannelIDs, tc.channels) || rotation.CurrentIndex != tc.want {
			t.Errorf("%v: turn %d, want %d", tc.channels, rotation.CurrentIndex, tc.want)
		}
	}
}
