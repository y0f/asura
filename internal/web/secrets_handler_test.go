package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"html"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

// storeHandler returns a Handler backed by a real temporary SQLite store.
func storeHandler(t *testing.T) (*Handler, *storage.SQLStore) {
	t.Helper()
	f, err := os.CreateTemp("", "asura-web-test-*.db")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	t.Cleanup(func() { os.Remove(f.Name()) })
	store, err := storage.NewSQLiteStore(f.Name(), 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	h := testWebHandler(t)
	h.useStore(store)
	return h, store
}

func adminRequest(method, target string, form url.Values) *http.Request {
	var r *http.Request
	if form != nil {
		r = httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		r = httptest.NewRequest(method, target, nil)
	}
	key := &config.APIKeyConfig{Name: "admin", SuperAdmin: true}
	return r.WithContext(context.WithValue(r.Context(), httputil.CtxKeyAPIKey, key))
}

func httpMonitorForm(token string, extra url.Values) url.Values {
	f := url.Values{
		"name": {"API"}, "type": {"http"}, "target": {"https://example.com"},
		"interval": {"60"}, "timeout": {"10"}, "failure_threshold": {"1"}, "success_threshold": {"1"},
		"settings_mode": {"form"}, "assertions_mode": {"form"},
		"settings_auth_method": {"bearer"}, "settings_bearer_token": {token},
	}
	for k, v := range extra {
		f[k] = v
	}
	return f
}

func storedBearer(t *testing.T, store *storage.SQLStore, id int64) string {
	t.Helper()
	m, err := store.GetMonitor(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var s storage.HTTPSettings
	json.Unmarshal(m.Settings, &s)
	return s.BearerToken
}

func TestRejectedMonitorNamesItsCredentialsWithoutShowingThem(t *testing.T) {
	h, _ := storeHandler(t)
	settings := func(settings string) url.Values {
		return url.Values{"settings_mode": {"json"}, "settings_json": {settings}}
	}
	for name, tc := range map[string]struct {
		extra url.Values
		want  string
	}{
		"fields":  {nil, "re-enter: bearer token."},
		"target":  {url.Values{"target": {"ftp://me:typed-secret@example.test/kept"}}, "ftp://example.test/kept"},
		"headers": {settings(`{"method":"KEPT","headers":{"X-Any":"typed-secret"}}`), "re-enter: header values."},
		"steps":   {settings(`{"steps":[{"url":"https://kept.example","headers":{"X-Any":"typed-secret"}}]}`), "kept.example"},
		"JSON":    {settings(`{"method":"KEPT","bearer_token":"typed-secret"}`), "KEPT"},
		"broken":  {settings(`{"method":"KEPT","bearer_token":"typed-secret`), "KEPT"},
	} {
		form := httpMonitorForm("typed-secret", url.Values{"target": {""}})
		maps.Copy(form, tc.extra)
		w := httptest.NewRecorder()
		h.MonitorCreate(w, adminRequest("POST", "/monitors", form))
		body := html.UnescapeString(w.Body.String())
		if strings.Contains(body, "typed-secret") {
			t.Errorf("%s: the form shows the credential", name)
		}
		if w.Code != http.StatusOK || !strings.Contains(body, tc.want) {
			t.Errorf("%s: %d, want the form with %q", name, w.Code, tc.want)
		}
		if !strings.Contains(body, `data-field="`) || strings.Contains(body, "Saved. Leave blank") {
			t.Errorf("%s: the form marks no field, or claims that a secret is saved", name)
		}
	}
}

func TestRejectedChannelKeepsItsTextWithoutCredentials(t *testing.T) {
	h, _ := storeHandler(t)
	asJSON := func(kind, settings string) url.Values {
		return url.Values{"type": {kind}, "notif_settings_mode": {"json"}, "settings_json": {settings}}
	}
	for name, tc := range map[string]struct {
		form  url.Values
		wants []string
	}{
		"fields": {url.Values{"type": {"telegram"}, "notif_telegram_bot_token": {"typed-secret"}},
			[]string{"re-enter: bot token.", "Chat ID is", `data-field="notif_telegram_chat_id"`}},
		"unknown key": {asJSON("telegram", `{"bot_tokn":"typed-secret","chat_id":"kept"}`),
			[]string{"kept", `data-field="settings_json"`}},
		"broken": {asJSON("telegram", `{"bot_token":"typed-secret","chat_id":"kept"`),
			[]string{"kept", "re-enter: bot token.", `data-field="settings_json"`}},
		"list as text": {asJSON("email", `{"to":"kept@example.test","password":"typed-secret"}`),
			[]string{"kept@example.test"}},
	} {
		tc.form.Set("name", "Channel")
		tc.form.Set("event_mode", "all")
		w := httptest.NewRecorder()
		h.NotificationCreate(w, adminRequest("POST", "/notifications", tc.form))
		body := html.UnescapeString(w.Body.String())
		if strings.Contains(body, "typed-secret") {
			t.Errorf("%s: the form shows the credential", name)
		}
		for _, want := range append(tc.wants, "data-draft=") {
			if w.Code != http.StatusOK || !strings.Contains(body, want) {
				t.Errorf("%s: %d, want the form with %q", name, w.Code, want)
			}
		}
	}
}

func TestMonitorUpdateSecretKeepReplaceClear(t *testing.T) {
	h, store := storeHandler(t)
	mon := &storage.Monitor{Name: "API", Type: "http", Target: "https://example.com", Interval: 60, Timeout: 10, Enabled: true,
		FailureThreshold: 1, SuccessThreshold: 1, Settings: json.RawMessage(`{"auth_method":"bearer","bearer_token":"stored-token"}`)}
	if err := store.CreateMonitor(context.Background(), mon); err != nil {
		t.Fatal(err)
	}
	id := strconvI(mon.ID)

	// The edit page never contains the stored token.
	w := httptest.NewRecorder()
	r := adminRequest("GET", "/monitors/"+id+"/edit", nil)
	r.SetPathValue("id", id)
	h.MonitorForm(w, r)
	if strings.Contains(w.Body.String(), "stored-token") {
		t.Fatal("edit page exposes the stored token")
	}
	if !strings.Contains(w.Body.String(), "Saved. Leave blank") {
		t.Fatal("edit page does not say the token is saved")
	}

	update := func(form url.Values) {
		t.Helper()
		w := httptest.NewRecorder()
		r := adminRequest("POST", "/monitors/"+id, form)
		r.SetPathValue("id", id)
		h.MonitorUpdate(w, r)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("update returned %d: %s", w.Code, w.Body.String())
		}
	}

	update(httpMonitorForm("", nil))
	if got := storedBearer(t, store, mon.ID); got != "stored-token" {
		t.Fatalf("blank field should keep the token, got %q", got)
	}
	update(httpMonitorForm("new-token", nil))
	if got := storedBearer(t, store, mon.ID); got != "new-token" {
		t.Fatalf("typed token should replace it, got %q", got)
	}
	update(httpMonitorForm("", url.Values{"clear_secrets": {"bearer_token"}}))
	if got := storedBearer(t, store, mon.ID); got != "" {
		t.Fatalf("remove saved value should clear it, got %q", got)
	}
}

func TestMonitorUpdateErrorDoesNotRenderStoredSecret(t *testing.T) {
	h, store := storeHandler(t)
	mon := &storage.Monitor{Name: "API", Type: "http", Target: "https://example.com", Interval: 60, Timeout: 10, Enabled: true,
		FailureThreshold: 1, SuccessThreshold: 1, Settings: json.RawMessage(`{"auth_method":"bearer","bearer_token":"stored-token"}`)}
	if err := store.CreateMonitor(context.Background(), mon); err != nil {
		t.Fatal(err)
	}
	id := strconvI(mon.ID)
	w := httptest.NewRecorder()
	r := adminRequest("POST", "/monitors/"+id, httpMonitorForm("", url.Values{"target": {""}}))
	r.SetPathValue("id", id)
	h.MonitorUpdate(w, r)
	if strings.Contains(w.Body.String(), "stored-token") {
		t.Fatal("validation error page exposes the stored token")
	}
}

func TestChannelMinimumSeveritySurvivesEdits(t *testing.T) {
	h, store := storeHandler(t)
	form := url.Values{"name": {"Ops"}, "type": {"webhook"}, "enabled": {"on"}, "event_mode": {"all"},
		"min_severity": {"critical"}, "notif_webhook_url": {"https://example.com/typed-secret"}}
	w := httptest.NewRecorder()
	h.NotificationCreate(w, adminRequest("POST", "/notifications", form))
	channels, err := store.ListNotificationChannels(t.Context())
	if err != nil || len(channels) != 1 || channels[0].MinSeverity != "critical" {
		t.Fatalf("create channel: %d, %v", w.Code, err)
	}
	ch := channels[0]
	w = httptest.NewRecorder()
	h.Notifications(w, adminRequest("GET", "/notifications", nil))
	body := html.UnescapeString(w.Body.String())
	if !strings.Contains(body, `"min_severity":"critical"`) || !strings.Contains(body, `name="min_severity"`) || strings.Contains(body, "typed-secret") {
		t.Fatal("edit dialog lost the threshold or exposed the credential")
	}

	form.Set("notif_webhook_url", "")
	id := strconvI(ch.ID)
	for _, minimum := range []string{"", "major", "invalid"} {
		form.Del("min_severity")
		if minimum != "" {
			form.Set("min_severity", minimum)
		}
		w = httptest.NewRecorder()
		r := adminRequest("POST", "/notifications/"+id, form)
		r.SetPathValue("id", id)
		h.NotificationUpdate(w, r)
		want := "major"
		if minimum == "" {
			want = "critical"
		}
		if minimum == "invalid" && !strings.Contains(w.Body.String(), `data-field="min_severity"`) {
			t.Error("rejected form did not identify the minimum severity field")
		}
		got, err := store.GetNotificationChannel(t.Context(), ch.ID)
		if err != nil || got.MinSeverity != want || !strings.Contains(string(got.Settings), "typed-secret") {
			t.Fatalf("edit with %q lost the threshold or credential: %v", minimum, err)
		}
	}
}

func TestNotificationTypeChangeRequiresNewSecret(t *testing.T) {
	h, store := storeHandler(t)
	ch := &storage.NotificationChannel{Name: "Ops", Type: "slack", Enabled: true,
		Settings: json.RawMessage(`{"webhook_url":"https://hooks.slack.com/x"}`), Events: []string{"incident.created"}}
	if err := store.CreateNotificationChannel(context.Background(), ch); err != nil {
		t.Fatal(err)
	}
	id := strconvI(ch.ID)
	form := url.Values{"name": {"Ops"}, "type": {"discord"}, "enabled": {"on"}, "notif_settings_mode": {"form"},
		"notif_discord_webhook_url": {""}, "event_incident_created": {"on"}}
	w := httptest.NewRecorder()
	r := adminRequest("POST", "/notifications/"+id, form)
	r.SetPathValue("id", id)
	h.NotificationUpdate(w, r)
	got, _ := store.GetNotificationChannel(context.Background(), ch.ID)
	if got.Type != "slack" {
		t.Fatalf("channel saved as %s without a webhook URL", got.Type)
	}
}

func TestAgentCreateRedirectsAndRevealsOnce(t *testing.T) {
	h, _ := storeHandler(t)
	w := httptest.NewRecorder()
	h.AgentCreate(w, adminRequest("POST", "/agents", url.Values{"name": {"eu"}}))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("create should redirect, got %d", w.Code)
	}
	loc := w.Header().Get("Location")
	u, _ := url.Parse(loc)
	created := u.Query().Get("created")
	if created == "" {
		t.Fatalf("redirect has no reveal id: %s", loc)
	}

	w = httptest.NewRecorder()
	h.Agents(w, adminRequest("GET", loc, nil))
	if !strings.Contains(w.Body.String(), "ASURA_AGENT_TOKEN=") {
		t.Fatal("token panel not shown after create")
	}
	w = httptest.NewRecorder()
	h.Agents(w, adminRequest("GET", loc, nil))
	if strings.Contains(w.Body.String(), "ASURA_AGENT_TOKEN=") {
		t.Fatal("token shown a second time on refresh")
	}
}

func TestReplacedAgentTokenIsRevealedOnce(t *testing.T) {
	h, store := storeHandler(t)
	agent := &storage.Agent{Name: "eu", Location: "Frankfurt", Enabled: true}
	if err := store.CreateAgent(t.Context(), agent); err != nil {
		t.Fatal(err)
	}
	id := strconvI(agent.ID)
	r := adminRequest("POST", "/agents/"+id+"/token", url.Values{})
	r.SetPathValue("id", id)
	w := httptest.NewRecorder()
	h.AgentReplaceToken(w, r)
	page := w.Header().Get("Location")
	h.store = failingCollectionStore{Store: store, fail: "agents"}
	w = httptest.NewRecorder()
	h.Agents(w, adminRequest("GET", page, nil))
	failed := w.Body.String()
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("a list that fails to load: %d", w.Code)
	}
	h.store = store
	w = httptest.NewRecorder()
	h.Agents(w, adminRequest("GET", page, nil))
	_, token, _ := strings.Cut(w.Body.String(), "ASURA_AGENT_TOKEN=")
	token, _, _ = strings.Cut(token, " ")
	if !strings.Contains(w.Body.String(), "The old token no longer works") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("replacement is not shown: %d %s", w.Code, page)
	}
	if saved, err := store.GetAgentByToken(t.Context(), token); err != nil || saved.ID != agent.ID || saved.Location != "Frankfurt" {
		t.Fatalf("the shown token does not open the agent: %+v, %v", saved, err)
	}
	if strings.Contains(failed, token) {
		t.Error("a list that fails to load shows the token")
	}
	if _, err := store.GetAgentByToken(t.Context(), agent.Token); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("the old token still works: %v", err)
	}
	w = httptest.NewRecorder()
	h.Agents(w, adminRequest("GET", page, nil))
	if strings.Contains(w.Body.String(), "ASURA_AGENT_TOKEN=") {
		t.Fatal("token shown a second time on refresh")
	}
}

func TestReplacedPingURLKeepsTheMonitor(t *testing.T) {
	h, store := storeHandler(t)
	job := &storage.Monitor{Name: "job", Type: "heartbeat", Target: "heartbeat", Interval: 60, Timeout: 10, Enabled: true}
	heartbeat := &storage.Heartbeat{Token: "lost", Status: "pending"}
	if err := store.CreateMonitorWithRelations(t.Context(), job, storage.MonitorCreateOptions{Heartbeat: heartbeat}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateHeartbeatPing(t.Context(), job.ID, "lost", "up"); err != nil {
		t.Fatal(err)
	}
	id := strconvI(job.ID)
	r := adminRequest("POST", "/monitors/"+id+"/token", url.Values{})
	r.SetPathValue("id", id)
	w := httptest.NewRecorder()
	h.HeartbeatReplaceURL(w, r)
	_, token, _ := strings.Cut(w.Body.String(), "/api/v1/heartbeat/")
	token, _, _ = strings.Cut(token, `"`)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Body.String(), "Ping URL replaced") {
		t.Fatalf("replacement is not shown: %d", w.Code)
	}
	if saved, err := store.GetHeartbeatByToken(t.Context(), token); err != nil || saved.MonitorID != job.ID || saved.Status != "up" || saved.LastPingAt == nil {
		t.Fatalf("the shown URL does not reach the heartbeat: %+v, %v", saved, err)
	}
	if err := store.UpdateHeartbeatPing(t.Context(), job.ID, "lost", "up"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("the old URL still works: %v", err)
	}
}

func strconvI(v int64) string { return strconv.FormatInt(v, 10) }

func TestMonitorUpdateKeepsRequiredOAuthSecret(t *testing.T) {
	h, store := storeHandler(t)
	mon := &storage.Monitor{Name: "API", Type: "http", Target: "https://example.com", Interval: 60, Timeout: 10, Enabled: true,
		FailureThreshold: 1, SuccessThreshold: 1,
		Settings: json.RawMessage(`{"auth_method":"oauth2","oauth2_token_url":"https://auth.example.com/token","oauth2_client_id":"id","oauth2_client_secret":"s3cret"}`)}
	if err := store.CreateMonitor(context.Background(), mon); err != nil {
		t.Fatal(err)
	}
	id := strconvI(mon.ID)
	form := httpMonitorForm("", url.Values{
		"name":                          {"API renamed"},
		"settings_auth_method":          {"oauth2"},
		"settings_oauth2_token_url":     {"https://auth.example.com/token"},
		"settings_oauth2_client_id":     {"id"},
		"settings_oauth2_client_secret": {""},
	})
	w := httptest.NewRecorder()
	r := adminRequest("POST", "/monitors/"+id, form)
	r.SetPathValue("id", id)
	h.MonitorUpdate(w, r)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("saving with the secret left blank failed (%d): %s", w.Code, w.Body.String())
	}
	got, _ := store.GetMonitor(context.Background(), mon.ID)
	if got.Name != "API renamed" || !strings.Contains(string(got.Settings), `"oauth2_client_secret":"s3cret"`) {
		t.Fatalf("unexpected saved monitor: %s %s", got.Name, got.Settings)
	}
}

func TestStoredSecretHintIsScopedToSavedType(t *testing.T) {
	h, store := storeHandler(t)
	mon := &storage.Monitor{Name: "Broker", Type: "mqtt", Target: "broker:1883", Interval: 60, Timeout: 10, Enabled: true,
		FailureThreshold: 1, SuccessThreshold: 1, Settings: json.RawMessage(`{"password":"pw"}`)}
	if err := store.CreateMonitor(context.Background(), mon); err != nil {
		t.Fatal(err)
	}
	id := strconvI(mon.ID)
	w := httptest.NewRecorder()
	r := adminRequest("GET", "/monitors/"+id+"/edit", nil)
	r.SetPathValue("id", id)
	h.MonitorForm(w, r)
	body := w.Body.String()
	redis := body[strings.Index(body, `id="settings_redis_password"`):]
	redis = redis[:strings.Index(redis, ">")]
	if strings.Contains(redis, "Saved") {
		t.Fatal("Redis password claims to be saved although the stored password belongs to MQTT")
	}
	mqtt := body[strings.Index(body, `id="settings_mqtt_password"`):]
	mqtt = mqtt[:strings.Index(mqtt, ">")]
	if !strings.Contains(mqtt, "Saved") {
		t.Fatal("MQTT password should say it is saved")
	}
}

func TestNotificationInvalidJSONDoesNotWipeSettings(t *testing.T) {
	h, store := storeHandler(t)
	ch := &storage.NotificationChannel{Name: "TG", Type: "telegram", Enabled: true,
		Settings: json.RawMessage(`{"bot_token":"tok","chat_id":"-100"}`), Events: []string{"incident.created"}}
	if err := store.CreateNotificationChannel(context.Background(), ch); err != nil {
		t.Fatal(err)
	}
	id := strconvI(ch.ID)
	for _, raw := range []string{`{"bot_token":"","chat_id":"-100"`, ``, `null`, `{"bot_token":"","bot_token":null,"chat_id":"changed"}`, `{"bot_token":42,"chat_id":"changed"}`} {
		form := url.Values{"name": {"TG"}, "type": {"telegram"}, "enabled": {"on"}, "notif_settings_mode": {"json"},
			"settings_json": {raw}, "event_incident_created": {"on"}}
		w := httptest.NewRecorder()
		r := adminRequest("POST", "/notifications/"+id, form)
		r.SetPathValue("id", id)
		h.NotificationUpdate(w, r)
		got, _ := store.GetNotificationChannel(context.Background(), ch.ID)
		if !strings.Contains(string(got.Settings), `"chat_id":"-100"`) {
			t.Fatalf("settings JSON %q wiped the channel: %s", raw, got.Settings)
		}
	}
}

func TestMonitorAuthSwitchDropsOldSecret(t *testing.T) {
	h, store := storeHandler(t)
	mon := &storage.Monitor{Name: "API", Type: "http", Target: "https://example.com", Interval: 60, Timeout: 10, Enabled: true,
		FailureThreshold: 1, SuccessThreshold: 1,
		Settings: json.RawMessage(`{"auth_method":"basic","basic_auth_user":"u","basic_auth_pass":"old-pass","mtls_enabled":true,"mtls_client_key":"KEY"}`)}
	if err := store.CreateMonitor(context.Background(), mon); err != nil {
		t.Fatal(err)
	}
	id := strconvI(mon.ID)
	form := httpMonitorForm("", url.Values{"settings_auth_method": {"none"}})
	w := httptest.NewRecorder()
	r := adminRequest("POST", "/monitors/"+id, form)
	r.SetPathValue("id", id)
	h.MonitorUpdate(w, r)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("update failed (%d)", w.Code)
	}
	got, _ := store.GetMonitor(context.Background(), mon.ID)
	if strings.Contains(string(got.Settings), "old-pass") || strings.Contains(string(got.Settings), "KEY") {
		t.Fatalf("secrets for disabled auth/mTLS were kept: %s", got.Settings)
	}
}

func TestMonitorJSONEditWithoutAuthMethodKeepsToken(t *testing.T) {
	h, store := storeHandler(t)
	mon := &storage.Monitor{Name: "API", Type: "http", Target: "https://example.com", Interval: 60, Timeout: 10, Enabled: true,
		FailureThreshold: 1, SuccessThreshold: 1, Settings: json.RawMessage(`{"bearer_token":"legacy-token"}`)}
	if err := store.CreateMonitor(context.Background(), mon); err != nil {
		t.Fatal(err)
	}
	id := strconvI(mon.ID)
	form := httpMonitorForm("", url.Values{"settings_mode": {"json"}, "settings_json": {`{"bearer_token":"","method":"GET"}`}})
	w := httptest.NewRecorder()
	r := adminRequest("POST", "/monitors/"+id, form)
	r.SetPathValue("id", id)
	h.MonitorUpdate(w, r)
	if got := storedBearer(t, store, mon.ID); got != "legacy-token" {
		t.Fatalf("legacy bearer token dropped on JSON save, got %q", got)
	}
}

func TestMonitorJSONAuthSwitchDropsLegacySecret(t *testing.T) {
	for _, submitted := range []string{`{"basic_auth_user":"u","basic_auth_pass":"p"}`, `{}`} {
		h, store := storeHandler(t)
		mon := &storage.Monitor{Name: "API", Type: "http", Target: "https://example.com", Interval: 60, Timeout: 10, Enabled: true,
			FailureThreshold: 1, SuccessThreshold: 1, Settings: json.RawMessage(`{"bearer_token":"legacy-token"}`)}
		if err := store.CreateMonitor(context.Background(), mon); err != nil {
			t.Fatal(err)
		}
		id := strconvI(mon.ID)
		form := httpMonitorForm("", url.Values{"settings_mode": {"json"}, "settings_json": {submitted}})
		w := httptest.NewRecorder()
		r := adminRequest("POST", "/monitors/"+id, form)
		r.SetPathValue("id", id)
		h.MonitorUpdate(w, r)
		if got := storedBearer(t, store, mon.ID); got != "" {
			t.Fatalf("JSON %s kept the old bearer token %q", submitted, got)
		}
	}
}

// The web form must reject agent ids that do not exist, like the API does,
// instead of saving the monitor and silently dropping the assignment.
func TestMonitorFormRejectsUnknownAgentIDs(t *testing.T) {
	h, store := storeHandler(t)
	ctx := context.Background()
	agent := &storage.Agent{Name: "eu", Token: "tok", Enabled: true}
	if err := store.CreateAgent(ctx, agent); err != nil {
		t.Fatal(err)
	}
	agentIDs := url.Values{"agent_ids[]": {strconv.FormatInt(agent.ID, 10), "999999"}}

	w := httptest.NewRecorder()
	h.MonitorCreate(w, adminRequest("POST", "/monitors", httpMonitorForm("tok", agentIDs)))
	if w.Code == http.StatusSeeOther || !strings.Contains(w.Body.String(), "selected related resource no longer exists") {
		t.Fatalf("create with an unknown agent id: code %d, want the form re-shown with an error", w.Code)
	}

	mon := &storage.Monitor{Name: "API", Type: "http", Target: "https://example.com", Interval: 60, Timeout: 10, Enabled: true,
		FailureThreshold: 1, SuccessThreshold: 1}
	if err := store.CreateMonitor(ctx, mon); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMonitorAgentIDs(ctx, mon.ID, []int64{agent.ID}); err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(mon.ID, 10)
	w = httptest.NewRecorder()
	r := adminRequest("POST", "/monitors/"+id, httpMonitorForm("tok", agentIDs))
	r.SetPathValue("id", id)
	h.MonitorUpdate(w, r)
	if w.Code == http.StatusSeeOther || !strings.Contains(w.Body.String(), "selected related resource no longer exists") {
		t.Fatalf("update with an unknown agent id: code %d, want the form re-shown with an error", w.Code)
	}
	if got, _ := store.GetMonitorAgentIDs(ctx, mon.ID); len(got) != 1 || got[0] != agent.ID {
		t.Fatalf("assignment changed to %v, want [%d]", got, agent.ID)
	}
}
