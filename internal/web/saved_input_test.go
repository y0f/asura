package web

import (
	"fmt"
	"html"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/assertion"
	"github.com/y0f/asura/v4/internal/pageauth"
	"github.com/y0f/asura/v4/internal/storage"
)

func savedMonitor(t *testing.T, store *storage.SQLStore, change func(*storage.Monitor)) *storage.Monitor {
	t.Helper()
	monitor := &storage.Monitor{Name: "API", Type: "http", Target: "https://example.com", Interval: 60, Timeout: 10, FailureThreshold: 1, SuccessThreshold: 1}
	if change != nil {
		change(monitor)
	}
	if err := store.CreateMonitor(t.Context(), monitor); err != nil {
		t.Fatal(err)
	}
	return monitor
}

func submitMonitor(h *Handler, id int64, form url.Values) *httptest.ResponseRecorder {
	r := adminRequest("POST", "/monitors/1", form)
	r.SetPathValue("id", strconvI(id))
	w := httptest.NewRecorder()
	h.MonitorUpdate(w, r)
	return w
}

func TestEditFormKeepsFieldsItDoesNotShow(t *testing.T) {
	h, store := storeHandler(t)
	saved := savedMonitor(t, store, func(m *storage.Monitor) {
		m.Type, m.Target, m.Timeout, m.FailureThreshold, m.Tags = "heartbeat", "heartbeat", 25, 4, []string{"legacy"}
	})
	form := url.Values{"name": {"renamed"}, "type": {"heartbeat"}, "target": {"heartbeat"}, "heartbeat_interval": {"60"}, "heartbeat_interval_unit": {"1"}, "heartbeat_grace": {"5"}, "heartbeat_grace_unit": {"60"}}
	if w := submitMonitor(h, saved.ID, form); w.Code != 303 {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	got, err := store.GetMonitor(t.Context(), saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "renamed" || got.Timeout != 25 || got.FailureThreshold != 4 || !slices.Equal(got.Tags, []string{"legacy"}) {
		t.Errorf("saved monitor = %+v", got)
	}
}

func TestSavedBodyWithoutEncodingStaysRaw(t *testing.T) {
	monitor := &storage.Monitor{Type: "http", Settings: []byte(`{"method":"POST","body":"a=b"}`)}
	if got := storedMonitorFormData(monitor, false).HTTP.BodyEncoding; got != "raw" {
		t.Errorf("body encoding = %q, want raw", got)
	}
	if got := monitorToFormData(nil).HTTP.BodyEncoding; got != "json" {
		t.Errorf("body encoding of a new monitor = %q, want json", got)
	}
}

func TestTooManyConditionsAreRejected(t *testing.T) {
	h, store := storeHandler(t)
	saved := savedMonitor(t, store, nil)
	count := assertion.MaxConditions + 1
	form := url.Values{"group_count": {"1"}, "group_0_count": {fmt.Sprint(count)}}
	for i := range count {
		form.Set(fmt.Sprintf("group_0_type_%d", i), "status_code")
		form.Set(fmt.Sprintf("group_0_operator_%d", i), "eq")
		form.Set(fmt.Sprintf("group_0_value_%d", i), "200")
	}
	body := submitMonitor(h, saved.ID, httpMonitorForm("", form)).Body.String()
	if !strings.Contains(body, "Use at most 100 conditions in a group.") {
		t.Error("the form does not say how many conditions are allowed")
	}
	if got := strings.Count(html.UnescapeString(body), `"type":"status_code"`); got < count {
		t.Errorf("%d of %d conditions came back", got, count)
	}
}

func TestConditionsThatNeedTheJSONEditor(t *testing.T) {
	for raw, want := range map[string]bool{
		``: false,
		`{"operator":"and","groups":[{"operator":"and","conditions":[{"type":"body_contains","operator":"contains","value":"ok"}]}]}`:   false,
		`{"operator":"and","groups":[{"operator":"and","conditions":[{"type":"body_contains","operator":"contains","value":"a\nb"}]}]}`: true,
		`{"operator":"or","groups":[{"operator":"and"}]}`: true,
	} {
		if got := conditionsNeedJSON([]byte(raw)); got != want {
			t.Errorf("conditionsNeedJSON(%s) = %v", raw, got)
		}
	}
}

func TestHeadersThatWouldBeDroppedAreRejected(t *testing.T) {
	h, store := storeHandler(t)
	saved := savedMonitor(t, store, nil)
	for want, names := range map[string][]string{
		"Every header needs a name.":           {"X-One", ""},
		`The header "x-one" is entered twice.`: {"X-One", "x-one"},
	} {
		form := httpMonitorForm("", url.Values{"settings_header_key[]": names, "settings_header_value[]": {"a", "b"}})
		if body := html.UnescapeString(submitMonitor(h, saved.ID, form).Body.String()); !strings.Contains(body, want) {
			t.Errorf("headers %q: no %q", names, want)
		}
	}
}

func TestSubmittedLineBreaksAreKeptAsTyped(t *testing.T) {
	h, store := storeHandler(t)
	saved := savedMonitor(t, store, nil)
	form := httpMonitorForm("", url.Values{"description": {"one\r\ntwo"}})
	if w := submitMonitor(h, saved.ID, form); w.Code != 303 {
		t.Fatalf("update: %d", w.Code)
	}
	if got, _ := store.GetMonitor(t.Context(), saved.ID); got.Description != "one\ntwo" {
		t.Errorf("description = %q", got.Description)
	}
}

func TestAddressList(t *testing.T) {
	for typed, want := range map[string][]string{
		`a@example.test, b@example.test,`:              {"a@example.test", "b@example.test"},
		`"Doe, John" <j@example.test>, b@example.test`: {`"Doe, John" <j@example.test>`, "b@example.test"},
		"Zo\u00eb <z@example.test>":                    {"\"Zo\u00eb\" <z@example.test>"},
		`a@example.test, not an address`:               {"a@example.test", "not an address"},
		``:                                             nil,
	} {
		if got := addressList(typed); !slices.Equal(got, want) {
			t.Errorf("addressList(%s) = %q, want %q", typed, got, want)
		}
	}
}

func TestRejectedFormsKeepWhatTheyWouldRemove(t *testing.T) {
	h, store := storeHandler(t)
	hash, err := pageauth.Hash("long-enough-password")
	if err != nil {
		t.Fatal(err)
	}
	page := &storage.StatusPage{Title: "Page", Slug: "page", PasswordHash: hash}
	if err := store.CreateStatusPage(t.Context(), page); err != nil {
		t.Fatal(err)
	}
	channel := &storage.NotificationChannel{Name: "Hook", Type: "webhook", Settings: []byte(`{"url":"https://hooks.example.test","secret":"s"}`)}
	if err := store.CreateNotificationChannel(t.Context(), channel); err != nil {
		t.Fatal(err)
	}

	r := adminRequest("POST", "/status-pages/1", url.Values{"title": {""}, "slug": {"page"}, "clear_secrets": {"password"}})
	r.SetPathValue("id", strconvI(page.ID))
	w := httptest.NewRecorder()
	h.StatusPageUpdate(w, r)
	if want := `data-removals="["password"]"`; !strings.Contains(html.UnescapeString(w.Body.String()), want) {
		t.Errorf("status page: no %s", want)
	}

	r = adminRequest("POST", "/notifications/1", url.Values{"name": {""}, "type": {"webhook"}, "event_mode": {"all"}, "clear_secrets": {"secret"}})
	r.SetPathValue("id", strconvI(channel.ID))
	w = httptest.NewRecorder()
	h.NotificationUpdate(w, r)
	if want := `"clear_secrets":["secret"]`; !strings.Contains(html.UnescapeString(w.Body.String()), want) {
		t.Errorf("channel: no %s", want)
	}
}

func TestRejectedStatusPagePositionKeepsTheMonitors(t *testing.T) {
	h, store := storeHandler(t)
	monitor := savedMonitor(t, store, nil)
	name := "monitor_" + strconvI(monitor.ID)
	w := httptest.NewRecorder()
	h.StatusPageCreate(w, adminRequest("POST", "/status-pages", url.Values{
		"title": {"Page"}, "slug": {"page"}, "sort_order": {"-1"}, "monitors_present": {"1"},
		name + "_enabled": {"on"}, name + "_sort": {"0"}, name + "_group": {"What I typed"},
	}))
	body := html.UnescapeString(w.Body.String())
	for _, want := range []string{"Position must be a whole number", `data-field="sort_order"`, "What I typed", `"shown":true`} {
		if !strings.Contains(body, want) {
			t.Errorf("the form does not hold %q", want)
		}
	}
}

func TestRejectedLogoNamesItsField(t *testing.T) {
	h, _ := storeHandler(t)
	w := httptest.NewRecorder()
	h.StatusPageCreate(w, adminRequest("POST", "/status-pages", url.Values{"title": {"Page"}, "slug": {"page"}, "logo_url": {"http://example.test/a.png"}}))
	for _, want := range []string{"Image URL must be", `data-field="logo_url"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("the form does not hold %q", want)
		}
	}
}

func TestMaintenanceFormKeepsTimes(t *testing.T) {
	h, store := storeHandler(t)
	start := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	window := &storage.MaintenanceWindow{Name: "By hand", Recurring: "manual", StartTime: start, EndTime: start.Add(90 * time.Second)}
	if err := store.CreateMaintenanceWindow(t.Context(), window); err != nil {
		t.Fatal(err)
	}
	r := adminRequest("POST", "/maintenance/1", url.Values{
		"name": {"By hand"}, "recurring": {"manual"}, "all_monitors": {"true"},
		"start_time": {"2030-01-02T03:04:05"}, "end_time": {"2030-01-02T03:05:35"},
	})
	r.SetPathValue("id", strconvI(window.ID))
	w := httptest.NewRecorder()
	h.MaintenanceUpdate(w, r)
	windows, err := store.ListMaintenanceWindows(t.Context())
	if err != nil || len(windows) != 1 || w.Code != 303 {
		t.Fatalf("%d, %d windows, %v", w.Code, len(windows), err)
	}
	if got := windows[0]; !got.StartTime.Equal(start) || !got.EndTime.Equal(window.EndTime) {
		t.Errorf("times = %s to %s", got.StartTime, got.EndTime)
	}
}

func TestCronMaintenanceAsksHowLongItLasts(t *testing.T) {
	h, store := storeHandler(t)
	start := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	window := &storage.MaintenanceWindow{Name: "Backup", Recurring: "cron", CronExpr: "0 2 * * *", StartTime: start, EndTime: start.Add(90 * time.Second)}
	if err := store.CreateMaintenanceWindow(t.Context(), window); err != nil {
		t.Fatal(err)
	}
	page := httptest.NewRecorder()
	h.Maintenance(page, adminRequest("GET", "/maintenance", nil))
	if want := `&#34;lasts&#34;:90,&#34;lasts_unit&#34;:1,`; !strings.Contains(page.Body.String(), want) {
		t.Errorf("the dialog does not hold %s", want)
	}
	form := func(lasts, unit string) url.Values {
		return url.Values{"name": {"Backup"}, "recurring": {"cron"}, "cron_expr": {"0 2 * * *"}, "all_monitors": {"true"}, "lasts": {lasts}, "lasts_unit": {unit}}
	}

	edit := form("2", "3600")
	edit.Set("start_time", "2030-01-02T03:04:05")
	edit.Set("end_time", "2030-01-02T03:05:35")
	r := adminRequest("POST", "/maintenance/1", edit)
	r.SetPathValue("id", strconvI(window.ID))
	h.MaintenanceUpdate(httptest.NewRecorder(), r)
	if saved, err := store.GetMaintenanceWindow(t.Context(), window.ID); err != nil || !saved.StartTime.Equal(start) || saved.EndTime.Sub(saved.StartTime) != 2*time.Hour {
		t.Errorf("edited: %+v %v", saved, err)
	}

	h.MaintenanceCreate(httptest.NewRecorder(), adminRequest("POST", "/maintenance", form("45", "60")))
	if saved, err := store.GetMaintenanceWindow(t.Context(), window.ID+1); err != nil || saved.EndTime.Sub(saved.StartTime) != 45*time.Minute {
		t.Errorf("created: %+v %v", saved, err)
	}

	for _, lasts := range []string{"0", "-5", "", "9223372036854775807", "-9223372036854775807"} {
		wrong := form(lasts, "60")
		wrong.Del("all_monitors")
		wrong.Set("monitor_ids", "4,5")
		w := httptest.NewRecorder()
		h.MaintenanceCreate(w, adminRequest("POST", "/maintenance", wrong))
		if body := w.Body.String(); !strings.Contains(body, `data-field="lasts"`) || !strings.Contains(body, `&#34;monitor_ids&#34;:[4,5]`) {
			t.Errorf("%q: %d, want the reason at the length and the chosen monitors", lasts, w.Code)
		}
	}
}

func TestMaintenanceFormSetsWhatVisitorsSee(t *testing.T) {
	h, store := storeHandler(t)
	window := &storage.MaintenanceWindow{Name: "By hand", Recurring: "manual"}
	if err := store.CreateMaintenanceWindow(t.Context(), window); err != nil {
		t.Fatal(err)
	}
	for _, shown := range []bool{true, false} {
		form := url.Values{"name": {"By hand"}, "recurring": {"manual"}, "all_monitors": {"true"}}
		if shown {
			form.Set("show_on_status_pages", "on")
		}
		r := adminRequest("POST", "/maintenance/1", form)
		r.SetPathValue("id", strconvI(window.ID))
		h.MaintenanceUpdate(httptest.NewRecorder(), r)
		saved, err := store.GetMaintenanceWindow(t.Context(), window.ID)
		if err != nil || saved.ShowOnStatusPages != shown {
			t.Errorf("switch %v: %+v %v", shown, saved, err)
		}
		w := httptest.NewRecorder()
		h.Maintenance(w, adminRequest("GET", "/maintenance", nil))
		if want := fmt.Sprintf("&#34;show_on_status_pages&#34;:%v", shown); !strings.Contains(w.Body.String(), want) {
			t.Errorf("the dialog does not hold %s", want)
		}
	}
}

func TestMaintenanceFormSetsTheTimeZone(t *testing.T) {
	h, store := storeHandler(t)
	start := time.Date(2026, 1, 10, 1, 0, 0, 0, time.UTC)
	window := &storage.MaintenanceWindow{Name: "Backup", Recurring: "daily", StartTime: start, EndTime: start.Add(time.Hour)}
	if err := store.CreateMaintenanceWindow(t.Context(), window); err != nil {
		t.Fatal(err)
	}
	for _, zone := range []string{"Europe/Amsterdam", ""} {
		r := adminRequest("POST", "/maintenance/1", url.Values{
			"name": {"Backup"}, "recurring": {"daily"}, "all_monitors": {"true"}, "time_zone": {zone},
			"start_time": {"2026-01-10T01:00"}, "end_time": {"2026-01-10T02:00"},
		})
		r.SetPathValue("id", strconvI(window.ID))
		h.MaintenanceUpdate(httptest.NewRecorder(), r)
		saved, err := store.GetMaintenanceWindow(t.Context(), window.ID)
		if err != nil || saved.TimeZone != zone {
			t.Errorf("time zone %q: %+v %v", zone, saved, err)
		}
		w := httptest.NewRecorder()
		h.Maintenance(w, adminRequest("GET", "/maintenance", nil))
		if want := fmt.Sprintf("&#34;time_zone&#34;:&#34;%s&#34;", zone); !strings.Contains(w.Body.String(), want) {
			t.Errorf("the dialog does not hold %s", want)
		}
	}
}

func TestOverrideDialogHoldsTheCurrentOverride(t *testing.T) {
	h, store := storeHandler(t)
	channel := &storage.NotificationChannel{Name: "Hook", Type: "webhook", Settings: []byte(`{"url":"https://hooks.example.test"}`)}
	if err := store.CreateNotificationChannel(t.Context(), channel); err != nil {
		t.Fatal(err)
	}
	until := time.Date(2099, 1, 2, 3, 4, 0, 0, time.UTC)
	rotation := &storage.OnCallRotation{Name: "Primary", Period: "daily", ChannelIDs: []int64{channel.ID}}
	if err := store.CreateOnCallRotation(t.Context(), rotation); err != nil {
		t.Fatal(err)
	}
	r := adminRequest("POST", "/on-call/1/override", url.Values{"override_channel_id": {strconvI(channel.ID)}, "override_until": {"2099-01-02T03:04"}})
	r.SetPathValue("id", strconvI(rotation.ID))
	h.OnCallOverride(httptest.NewRecorder(), r)
	w := httptest.NewRecorder()
	h.OnCallRotations(w, adminRequest("GET", "/on-call", nil))
	for _, want := range []string{`data-overridden="true"`, `data-channel="` + strconvI(channel.ID) + `"`, `data-until="` + until.Format("2006-01-02T15:04:05") + `"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("the page does not hold %s", want)
		}
	}
	r = adminRequest("POST", "/on-call/1/override", url.Values{"override_channel_id": {strconvI(channel.ID)}, "override_until": {"2001-01-02T03:04"}})
	r.SetPathValue("id", strconvI(rotation.ID))
	w = httptest.NewRecorder()
	h.OnCallOverride(w, r)
	if !strings.Contains(w.Body.String(), "&#34;overridden&#34;:true") {
		t.Error("the rejected form does not offer to clear the current override")
	}
}

func TestRejectedJSONSettingsNameTheJSONField(t *testing.T) {
	h, store := storeHandler(t)
	saved := savedMonitor(t, store, nil)
	for _, settings := range []string{`{"expected_status":999}`, `{"expected_status":"200"}`, `{"expected_statuss":200}`} {
		body := submitMonitor(h, saved.ID, httpMonitorForm("", url.Values{"settings_mode": {"json"}, "settings_json": {settings}})).Body.String()
		if !strings.Contains(body, `data-field="settings_json"`) {
			t.Errorf("%s: the reason is not shown at the JSON editor", settings)
		}
	}
}

func TestUntypedHeaderValuesNeedNoReentry(t *testing.T) {
	h, store := storeHandler(t)
	saved := savedMonitor(t, store, func(m *storage.Monitor) { m.Settings = []byte(`{"headers":{"X-Key":"saved"}}`) })
	for value, want := range map[string]bool{"": false, "typed": true} {
		form := httpMonitorForm("", url.Values{"target": {"not a url"}, "settings_header_key[]": {"X-Key"}, "settings_header_value[]": {value}})
		if got := strings.Contains(submitMonitor(h, saved.ID, form).Body.String(), "header values"); got != want {
			t.Errorf("value %q: asked to enter it again: %v", value, got)
		}
	}
}

func TestRejectedConditionNamesItsInput(t *testing.T) {
	h, store := storeHandler(t)
	saved := savedMonitor(t, store, nil)
	tooMany := url.Values{"group_count": {"1"}, "group_0_count": {"101"}}
	for i := range 101 {
		tooMany.Set(fmt.Sprintf("group_0_type_%d", i), "body_contains")
	}
	form := func(kind, operator, target, value string) url.Values {
		return url.Values{
			"group_count": {"2"}, "group_0_count": {"0"}, "group_1_count": {"2"},
			"group_1_type_0": {"status_code"}, "group_1_operator_0": {"eq"}, "group_1_value_0": {"200"},
			"group_1_type_1": {kind}, "group_1_operator_1": {operator}, "group_1_target_1": {target}, "group_1_value_1": {value},
		}
	}
	for _, tc := range []struct {
		form           url.Values
		field, message string
	}{
		// The form comes back without the empty first group.
		{form("response_time", "lt", "", ""), "group_0_value_1", "This condition needs a whole number."},
		{form("body_regex", "matches", "", "("), "group_0_value_1", "This condition has an invalid pattern."},
		{form("body_regex", "matches", "", strings.Repeat("(.?){1000}", 40)), "group_0_value_1", "This condition makes the patterns too large together."},
		{form("header", "exists", "", ""), "group_0_target_1", "This condition needs a header name or JSON path."},
		{form("json_path", "gt", "load", "high"), "group_0_value_1", "This condition needs a number."},
		{form("dns_record", "neq", "", "a"), "group_0_operator_1", "This condition cannot use this operator."},
		{form("ping", "eq", "", "a"), "group_0_type_1", "This condition has an unknown type."},
		// Not at the JSON editor, which is hidden.
		{tooMany, "", "Use at most 100 conditions in a group."},
		{url.Values{"assertions_mode": {"json"}, "assertions_json": {`{"groups":[{},{"conditions":[{"type":"status_code"}]}]}`}}, "assertions_json", "Condition 1 of group 2 needs a whole number."},
		{url.Values{"assertions_mode": {"json"}, "assertions_json": {`{"groups":7}`}}, "assertions_json", "The conditions must be an object with groups of conditions."},
	} {
		body := submitMonitor(h, saved.ID, httpMonitorForm("", tc.form)).Body.String()
		if !strings.Contains(body, tc.message) || !strings.Contains(body, `data-field="`+tc.field+`"`) {
			t.Errorf("the form does not say %q at %s", tc.message, tc.field)
		}
	}
}
