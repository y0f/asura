package web

import (
	"encoding/json"
	"encoding/pem"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/assertion"
	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
)

func testWebHandler(t *testing.T) *Handler {
	t.Helper()
	cfg := config.Defaults()
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelError}))
	return &Handler{
		cfg:    cfg,
		logger: logger,
	}
}

func buildFormRequest(values url.Values) *http.Request {
	r, _ := http.NewRequest("POST", "/", strings.NewReader(values.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.ParseForm()
	return r
}

func TestAssembleHeaders(t *testing.T) {
	tests := []struct {
		name   string
		keys   []string
		values []string
		want   int
	}{
		{"empty", nil, nil, 0},
		{"single", []string{"X-Custom"}, []string{"val"}, 1},
		{"multiple", []string{"A", "B"}, []string{"1", "2"}, 2},
		{"skip blank key", []string{"", "B"}, []string{"1", "2"}, 1},
		{"mismatched lengths", []string{"A", "B", "C"}, []string{"1"}, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			form := url.Values{}
			for _, k := range tt.keys {
				form.Add("hk[]", k)
			}
			for _, v := range tt.values {
				form.Add("hv[]", v)
			}
			r := buildFormRequest(form)
			got := assembleHeaders(r, "hk", "hv")
			if tt.want == 0 {
				if got != nil {
					t.Errorf("expected nil, got %v", got)
				}
			} else if len(got) != tt.want {
				t.Errorf("expected %d headers, got %d", tt.want, len(got))
			}
		})
	}
}

func TestAssembleSettingsHTTP(t *testing.T) {
	form := url.Values{
		"settings_method":          {"POST"},
		"settings_body":            {`{"key":"val"}`},
		"settings_body_encoding":   {"json"},
		"settings_auth_method":     {"bearer"},
		"settings_bearer_token":    {"my-token"},
		"settings_expected_status": {"201"},
		"settings_max_redirects":   {"5"},
		"settings_skip_tls_verify": {"on"},
		"settings_cache_buster":    {"on"},
	}
	form.Add("settings_header_key[]", "X-Test")
	form.Add("settings_header_value[]", "abc")

	r := buildFormRequest(form)
	raw := assembleSettings(r, "http")

	var s storage.HTTPSettings
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}

	if s.Method != "POST" {
		t.Errorf("method = %q, want POST", s.Method)
	}
	if s.Body != `{"key":"val"}` {
		t.Errorf("body = %q", s.Body)
	}
	if s.BodyEncoding != "json" {
		t.Errorf("body_encoding = %q", s.BodyEncoding)
	}
	if s.AuthMethod != "bearer" {
		t.Errorf("auth_method = %q", s.AuthMethod)
	}
	if s.BearerToken != "my-token" {
		t.Errorf("bearer_token = %q", s.BearerToken)
	}
	if s.BasicAuthUser != "" {
		t.Errorf("basic_auth_user should be empty for bearer auth, got %q", s.BasicAuthUser)
	}
	if s.ExpectedStatus != 201 {
		t.Errorf("expected_status = %d", s.ExpectedStatus)
	}
	if s.MaxRedirects != 5 {
		t.Errorf("max_redirects = %d", s.MaxRedirects)
	}
	if !s.SkipTLSVerify {
		t.Error("skip_tls_verify should be true")
	}
	if !s.CacheBuster {
		t.Error("cache_buster should be true")
	}
	if s.Headers["X-Test"] != "abc" {
		t.Errorf("headers = %v", s.Headers)
	}
}

func TestAssembleSettingsHTTPBasicAuth(t *testing.T) {
	form := url.Values{
		"settings_method":          {"GET"},
		"settings_auth_method":     {"basic"},
		"settings_basic_auth_user": {"admin"},
		"settings_basic_auth_pass": {"secret"},
	}
	r := buildFormRequest(form)
	raw := assembleSettings(r, "http")

	var s storage.HTTPSettings
	json.Unmarshal(raw, &s)

	if s.BasicAuthUser != "admin" || s.BasicAuthPass != "secret" {
		t.Errorf("basic auth = %q / %q", s.BasicAuthUser, s.BasicAuthPass)
	}
	if s.BearerToken != "" {
		t.Errorf("bearer should be empty for basic auth, got %q", s.BearerToken)
	}
}

func TestAssembleSettingsHTTPMaxRedirectsZero(t *testing.T) {
	form := url.Values{
		"settings_method":        {"GET"},
		"settings_auth_method":   {"none"},
		"settings_max_redirects": {"0"},
	}
	r := buildFormRequest(form)
	raw := assembleSettings(r, "http")

	var s storage.HTTPSettings
	json.Unmarshal(raw, &s)

	if s.FollowRedirects == nil || *s.FollowRedirects != false {
		t.Error("follow_redirects should be false when max_redirects=0")
	}
}

func TestMonitorFormTakesPrivateCAWithoutMTLS(t *testing.T) {
	h, store := storeHandler(t)
	post := func(ca string) string {
		w := httptest.NewRecorder()
		h.MonitorCreate(w, adminRequest("POST", "/monitors", httpMonitorForm("token", url.Values{"settings_mtls_ca_cert": {ca}})))
		return w.Body.String()
	}

	if page := post("not-a-cert"); !strings.Contains(page, `data-field="settings_mtls_ca_cert"`) {
		t.Error("the rejected form does not point at the CA certificate")
	}
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	post(ca)
	saved, err := store.GetMonitor(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	var s storage.HTTPSettings
	if err := json.Unmarshal(saved.Settings, &s); err != nil || s.MTLSCACert != ca || s.MTLSEnabled {
		t.Errorf("settings = %s, %v", saved.Settings, err)
	}
}

func TestAssembleSettingsTCP(t *testing.T) {
	form := url.Values{
		"settings_send_data":   {"PING"},
		"settings_expect_data": {"PONG"},
	}
	r := buildFormRequest(form)
	raw := assembleSettings(r, "tcp")

	var s storage.TCPSettings
	json.Unmarshal(raw, &s)

	if s.SendData != "PING" || s.ExpectData != "PONG" {
		t.Errorf("tcp settings = %+v", s)
	}
}

func TestAssembleSettingsDNS(t *testing.T) {
	form := url.Values{
		"settings_record_type": {"MX"},
		"settings_dns_server":  {"8.8.8.8"},
	}
	r := buildFormRequest(form)
	raw := assembleSettings(r, "dns")

	var s storage.DNSSettings
	json.Unmarshal(raw, &s)

	if s.RecordType != "MX" || s.Server != "8.8.8.8" {
		t.Errorf("dns settings = %+v", s)
	}
}

func TestAssembleSettingsTLS(t *testing.T) {
	form := url.Values{"settings_warn_days_before": {"14"}}
	r := buildFormRequest(form)
	raw := assembleSettings(r, "tls")

	var s storage.TLSSettings
	json.Unmarshal(raw, &s)

	if s.WarnDaysBefore != 14 {
		t.Errorf("warn_days_before = %d", s.WarnDaysBefore)
	}
}

func TestAssembleSettingsWebSocket(t *testing.T) {
	form := url.Values{
		"settings_send_message": {"ping"},
		"settings_expect_reply": {"pong"},
	}
	form.Add("settings_ws_header_key[]", "Auth")
	form.Add("settings_ws_header_value[]", "tok")

	r := buildFormRequest(form)
	raw := assembleSettings(r, "websocket")

	var s storage.WebSocketSettings
	json.Unmarshal(raw, &s)

	if s.SendMessage != "ping" || s.ExpectReply != "pong" {
		t.Errorf("ws settings = %+v", s)
	}
	if s.Headers["Auth"] != "tok" {
		t.Errorf("ws headers = %v", s.Headers)
	}
}

func TestAssembleSettingsCommand(t *testing.T) {
	form := url.Values{
		"settings_command": {"/usr/bin/check"},
		"settings_args":    {"--host, db.local, --verbose"},
	}
	r := buildFormRequest(form)
	raw := assembleSettings(r, "command")

	var s storage.CommandSettings
	json.Unmarshal(raw, &s)

	if s.Command != "/usr/bin/check" {
		t.Errorf("command = %q", s.Command)
	}
	if len(s.Args) != 3 || s.Args[0] != "--host" || s.Args[1] != "db.local" || s.Args[2] != "--verbose" {
		t.Errorf("args = %v", s.Args)
	}
}

func TestAssembleSettingsUnknownType(t *testing.T) {
	r := buildFormRequest(url.Values{})
	raw := assembleSettings(r, "icmp")
	if raw != nil {
		t.Errorf("expected nil for icmp, got %s", raw)
	}
}

func TestAssembleAssertions(t *testing.T) {
	form := url.Values{
		"group_count":            {"1"},
		"condition_set_operator": {"and"},
		"group_0_operator":       {"and"},
		"group_0_count":          {"2"},
		"group_0_type_0":         {"status_code"},
		"group_0_operator_0":     {"eq"},
		"group_0_value_0":        {"200"},
		"group_0_type_1":         {"response_time"},
		"group_0_operator_1":     {"lt"},
		"group_0_value_1":        {"5000"},
		"group_0_degraded_1":     {"on"},
	}
	r := buildFormRequest(form)
	raw := assembleAssertions(r)

	var cs assertion.ConditionSet
	if err := json.Unmarshal(raw, &cs); err != nil {
		t.Fatal(err)
	}

	if len(cs.Groups) != 1 {
		t.Fatalf("expected 1 group, got %d", len(cs.Groups))
	}
	if len(cs.Groups[0].Conditions) != 2 {
		t.Fatalf("expected 2 conditions, got %d", len(cs.Groups[0].Conditions))
	}
	c0 := cs.Groups[0].Conditions[0]
	if c0.Type != "status_code" || c0.Operator != "eq" || c0.Value != "200" {
		t.Errorf("condition[0] = %+v", c0)
	}
	c1 := cs.Groups[0].Conditions[1]
	if c1.Type != "response_time" || !c1.Degraded {
		t.Errorf("condition[1] = %+v", c1)
	}
}

func TestAssembleAssertionsEmpty(t *testing.T) {
	r := buildFormRequest(url.Values{})
	raw := assembleAssertions(r)
	if raw != nil {
		t.Errorf("expected nil for empty form, got %s", raw)
	}
}

func TestAssembleAssertionsSkipsEmptyType(t *testing.T) {
	form := url.Values{
		"group_count":            {"1"},
		"condition_set_operator": {"and"},
		"group_0_operator":       {"and"},
		"group_0_count":          {"2"},
		"group_0_type_0":         {"status_code"},
		"group_0_operator_0":     {"eq"},
		"group_0_value_0":        {"200"},
		"group_0_type_1":         {""},
		"group_0_operator_1":     {"lt"},
		"group_0_value_1":        {"5000"},
	}
	r := buildFormRequest(form)
	raw := assembleAssertions(r)

	var cs assertion.ConditionSet
	json.Unmarshal(raw, &cs)

	if len(cs.Groups) != 1 || len(cs.Groups[0].Conditions) != 1 {
		t.Fatalf("expected 1 condition (skipping empty type), got %d", len(cs.Groups[0].Conditions))
	}
}

func TestAssembleAssertionsKeepsEveryGroup(t *testing.T) {
	form := url.Values{
		"group_count":            {"30"},
		"condition_set_operator": {"and"},
	}
	for g := 0; g < 30; g++ {
		gi := strconv.Itoa(g)
		form.Set("group_"+gi+"_operator", "and")
		form.Set("group_"+gi+"_count", "1")
		form.Set("group_"+gi+"_type_0", "status_code")
		form.Set("group_"+gi+"_operator_0", "eq")
		form.Set("group_"+gi+"_value_0", "200")
	}
	r := buildFormRequest(form)
	raw := assembleAssertions(r)

	var cs assertion.ConditionSet
	json.Unmarshal(raw, &cs)

	if len(cs.Groups) != 30 {
		t.Fatalf("expected 30 groups, got %d", len(cs.Groups))
	}
}

func TestMonitorToFormDataNil(t *testing.T) {
	fd := monitorToFormData(nil)

	if fd.Monitor == nil {
		t.Fatal("Monitor should not be nil")
	}
	if !fd.FollowRedirects {
		t.Error("FollowRedirects should default to true")
	}
	if fd.MaxRedirects != 10 {
		t.Errorf("MaxRedirects = %d, want 10", fd.MaxRedirects)
	}
	if fd.HTTP.AuthMethod != "none" {
		t.Errorf("AuthMethod = %q, want none", fd.HTTP.AuthMethod)
	}
	if fd.HeadersJSON != "[]" {
		t.Errorf("HeadersJSON = %s, want []", fd.HeadersJSON)
	}
}

func TestMonitorToFormDataHTTP(t *testing.T) {
	settings, _ := json.Marshal(storage.HTTPSettings{
		Method:        "POST",
		Headers:       map[string]string{"X-A": "1"},
		BasicAuthUser: "admin",
		BasicAuthPass: "pass",
	})
	assertions, _ := json.Marshal([]assertion.Assertion{
		{Type: "status_code", Operator: "eq", Value: "200"},
	})
	mon := &storage.Monitor{
		ID:         1,
		Type:       "http",
		Settings:   settings,
		Assertions: assertions,
	}
	fd := monitorToFormData(mon)

	if fd.HTTP.Method != "POST" {
		t.Errorf("Method = %q", fd.HTTP.Method)
	}
	if fd.HTTP.AuthMethod != "basic" {
		t.Errorf("AuthMethod = %q, want basic (inferred)", fd.HTTP.AuthMethod)
	}
	if fd.HeadersJSON == "[]" {
		t.Error("HeadersJSON should not be empty")
	}
	if fd.AssertionsJSON == "[]" {
		t.Error("AssertionsJSON should not be empty")
	}
}

func TestUnusedBearerTokenDoesNotTurnAuthenticationOn(t *testing.T) {
	settings, _ := json.Marshal(storage.HTTPSettings{BearerToken: "tok123"})
	mon := &storage.Monitor{Type: "http", Settings: settings}
	fd := monitorToFormData(mon)

	if fd.HTTP.AuthMethod != "none" {
		t.Errorf("AuthMethod = %q, want none", fd.HTTP.AuthMethod)
	}
}

func TestParseMonitorFormFormMode(t *testing.T) {
	form := url.Values{
		"name":                   {"My Monitor"},
		"description":            {"A test monitor"},
		"type":                   {"http"},
		"target":                 {"https://example.com"},
		"interval":               {"30"},
		"timeout":                {"5"},
		"failure_threshold":      {"3"},
		"success_threshold":      {"1"},
		"tag_ids[]":              {"1", "2"},
		"tag_values[]":           {"prod-val", "api-val"},
		"track_changes":          {"on"},
		"upside_down":            {"on"},
		"resend_interval":        {"60"},
		"settings_mode":          {"form"},
		"settings_method":        {"GET"},
		"settings_auth_method":   {"none"},
		"assertions_mode":        {"form"},
		"group_count":            {"1"},
		"condition_set_operator": {"and"},
		"group_0_operator":       {"and"},
		"group_0_count":          {"1"},
		"group_0_type_0":         {"status_code"},
		"group_0_operator_0":     {"eq"},
		"group_0_value_0":        {"200"},
	}

	r := buildFormRequest(form)
	mon := parseMonitorForm(r)
	monTags := mon.MonitorTags

	if mon.Name != "My Monitor" {
		t.Errorf("Name = %q", mon.Name)
	}
	if mon.Description != "A test monitor" {
		t.Errorf("Description = %q", mon.Description)
	}
	if !mon.UpsideDown {
		t.Error("UpsideDown should be true")
	}
	if mon.ResendInterval != 60 {
		t.Errorf("ResendInterval = %d", mon.ResendInterval)
	}
	if len(monTags) != 2 || monTags[0].TagID != 1 || monTags[1].TagID != 2 {
		t.Errorf("MonitorTags = %v", monTags)
	}
	if monTags[0].Value != "prod-val" || monTags[1].Value != "api-val" {
		t.Errorf("MonitorTag values = %q, %q", monTags[0].Value, monTags[1].Value)
	}
	if mon.Settings == nil {
		t.Error("Settings should not be nil")
	}
	if mon.Assertions == nil {
		t.Error("Assertions should not be nil")
	}
}

func TestParseMonitorFormJSONMode(t *testing.T) {
	form := url.Values{
		"name":              {"JSON Monitor"},
		"type":              {"http"},
		"target":            {"https://example.com"},
		"interval":          {"60"},
		"timeout":           {"10"},
		"failure_threshold": {"3"},
		"success_threshold": {"1"},
		"settings_mode":     {"json"},
		"settings_json":     {`{"method":"PUT","body":"test"}`},
		"assertions_mode":   {"json"},
		"assertions_json":   {`[{"type":"status_code","operator":"eq","value":"200"}]`},
	}

	r := buildFormRequest(form)
	mon := parseMonitorForm(r)

	var s storage.HTTPSettings
	json.Unmarshal(mon.Settings, &s)
	if s.Method != "PUT" {
		t.Errorf("Settings method = %q, want PUT", s.Method)
	}

	var a []assertion.Assertion
	json.Unmarshal(mon.Assertions, &a)
	if len(a) != 1 {
		t.Errorf("expected 1 assertion, got %d", len(a))
	}
}

func TestParseMonitorFormJSONModeInvalidJSON(t *testing.T) {
	form := url.Values{
		"name":              {"Bad JSON"},
		"type":              {"http"},
		"target":            {"https://example.com"},
		"interval":          {"60"},
		"timeout":           {"10"},
		"failure_threshold": {"3"},
		"success_threshold": {"1"},
		"settings_mode":     {"json"},
		"settings_json":     {`{invalid`},
		"assertions_mode":   {"json"},
		"assertions_json":   {`[broken`},
	}

	r := buildFormRequest(form)
	mon := parseMonitorForm(r)

	if mon.Settings != nil {
		t.Errorf("invalid JSON settings should be nil, got %s", mon.Settings)
	}
	if mon.Assertions != nil {
		t.Errorf("invalid JSON assertions should be nil, got %s", mon.Assertions)
	}
}

func TestValidateMonitorFormRejectsInvalidJSON(t *testing.T) {
	r := buildFormRequest(url.Values{"settings_mode": {"json"}, "settings_json": {"{not json"}})
	if err := validateMonitorForm(r); err == nil || !strings.Contains(err.Error(), "Settings JSON") {
		t.Fatalf("expected settings JSON error, got %v", err)
	}
	r = buildFormRequest(url.Values{"assertions_mode": {"json"}, "assertions_json": {"[1,"}})
	if err := validateMonitorForm(r); err == nil || !strings.Contains(err.Error(), "Conditions JSON") {
		t.Fatalf("expected conditions JSON error, got %v", err)
	}
	r = buildFormRequest(url.Values{"settings_mode": {"json"}, "settings_json": {`{"method":"GET"}`}})
	if err := validateMonitorForm(r); err != nil {
		t.Fatalf("valid JSON rejected: %v", err)
	}
}

func TestMonitorFormDataRedactsSecrets(t *testing.T) {
	mon := &storage.Monitor{Type: "http", Settings: json.RawMessage(`{"auth_method":"bearer","bearer_token":"tok-123"}`)}
	fd := monitorToFormData(mon)
	if strings.Contains(fd.SettingsJSON, "tok-123") {
		t.Fatalf("settings JSON exposes the token: %s", fd.SettingsJSON)
	}
}

func TestHeartbeatScheduleFromTheForm(t *testing.T) {
	h, store := storeHandler(t)
	form := url.Values{
		"name": {"Backup"}, "type": {"heartbeat"}, "interval": {"60"}, "timeout": {"10"}, "failure_threshold": {"3"}, "success_threshold": {"1"},
		"heartbeat_interval": {"6"}, "heartbeat_interval_unit": {"3600"}, "heartbeat_grace": {"15"}, "heartbeat_grace_unit": {"60"},
	}
	post := func(submit http.HandlerFunc, form url.Values) *httptest.ResponseRecorder {
		r := adminRequest("POST", "/", form)
		r.SetPathValue("id", "1")
		w := httptest.NewRecorder()
		submit(w, r)
		return w
	}
	check := func(interval, grace int) {
		t.Helper()
		m, err := store.GetMonitor(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		heartbeat, err := store.GetHeartbeatByMonitorID(t.Context(), 1)
		if err != nil || m.Interval != interval || heartbeat.Grace != grace {
			t.Fatalf("interval %d, grace %+v, error %v; want %d and %d", m.Interval, heartbeat, err, interval, grace)
		}
	}
	post(h.MonitorCreate, form)
	check(6*3600, 15*60)

	r := adminRequest("GET", "/monitors/1/edit", nil)
	r.SetPathValue("id", "1")
	w := httptest.NewRecorder()
	h.MonitorForm(w, r)
	for _, want := range []string{`value="6"`, `<option value="3600" selected>`, `value="15"`, `<option value="60" selected>`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("the edit form lacks %s", want)
		}
	}

	form.Set("heartbeat_grace", "2")
	form.Set("heartbeat_grace_unit", "3600")
	post(h.MonitorUpdate, form)
	check(6*3600, 2*3600)

	form.Set("heartbeat_interval", "9223372036854775807")
	if w := post(h.MonitorUpdate, form); !strings.Contains(w.Body.String(), `data-field="heartbeat_interval"`) {
		t.Errorf("an interval that is too long: %d", w.Code)
	}
	check(6*3600, 2*3600)
}

func TestNewMonitorFormOffersTheConfiguredDefaults(t *testing.T) {
	h, store := storeHandler(t)
	h.cfg.Monitor.DefaultInterval, h.cfg.Monitor.DefaultTimeout = 5*time.Minute, 30*time.Second
	h.cfg.Monitor.FailureThreshold, h.cfg.Monitor.SuccessThreshold = 5, 2
	check := func(page string, w *httptest.ResponseRecorder, want map[string]string) {
		t.Helper()
		for name, value := range want {
			input := regexp.MustCompile(`<input[^>]* name="` + name + `"[^>]*>`).FindString(w.Body.String())
			if !strings.Contains(input, ` value="`+value+`"`) {
				t.Errorf("%s: %s is %q, want the value %s", page, name, input, value)
			}
		}
	}

	w := httptest.NewRecorder()
	h.MonitorForm(w, adminRequest("GET", "/monitors/new", nil))
	check("new", w, map[string]string{"interval": "300", "timeout": "30", "failure_threshold": "5", "success_threshold": "2"})

	// This is rejected before the service fills in the blank fields.
	w = httptest.NewRecorder()
	h.MonitorCreate(w, adminRequest("POST", "/monitors", httpMonitorForm("", url.Values{
		"interval": {""}, "timeout": {"7"}, "failure_threshold": {""}, "sla_target": {"101"},
	})))
	check("rejected", w, map[string]string{"interval": "300", "timeout": "7", "failure_threshold": "5", "success_threshold": "1"})

	saved := savedMonitor(t, store, nil)
	r := adminRequest("GET", "/monitors/1/edit", nil)
	r.SetPathValue("id", strconvI(saved.ID))
	w = httptest.NewRecorder()
	h.MonitorForm(w, r)
	check("edit", w, map[string]string{"interval": "60", "timeout": "10", "failure_threshold": "1", "success_threshold": "1"})
}

func TestMonitorFormSetsAndClearsTheRetryInterval(t *testing.T) {
	h, store := storeHandler(t)
	saved := savedMonitor(t, store, nil)
	check := func(submitted string, want int, shown string) {
		t.Helper()
		w := submitMonitor(h, saved.ID, httpMonitorForm("", url.Values{"interval": {"60"}, "retry_interval": {submitted}}))
		m, err := store.GetMonitor(t.Context(), saved.ID)
		if err != nil || m.RetryInterval != want {
			t.Fatalf("submitted %q, saved %d, error %v; want %d", submitted, m.RetryInterval, err, want)
		}
		if rejected := strings.Contains(w.Body.String(), `data-field="retry_interval"`); rejected != (shown == "") {
			t.Errorf("submitted %q: rejected at the field is %t", submitted, rejected)
		}
		if shown == "" {
			return
		}
		r := adminRequest("GET", "/monitors/1/edit", nil)
		r.SetPathValue("id", strconvI(saved.ID))
		w = httptest.NewRecorder()
		h.MonitorForm(w, r)
		if input := regexp.MustCompile(`<input[^>]* name="retry_interval"[^>]*>`).FindString(w.Body.String()); !strings.Contains(input, shown) {
			t.Errorf("the edit form has %q, want %s", input, shown)
		}
	}
	check("20", 20, ` value="20"`)
	check("1e1", 10, ` value="10"`)
	check("61", 10, "")
	check("", 0, ` value=""`)
}
