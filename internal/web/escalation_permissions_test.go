package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

type unreadableEscalationChannels struct{ storage.Store }

func (unreadableEscalationChannels) ListNotificationChannels(context.Context) ([]*storage.NotificationChannel, error) {
	panic("policy reads must not fetch unrelated channel metadata")
}

type failedEscalationSave struct{ storage.Store }

func (failedEscalationSave) SaveEscalationPolicy(context.Context, int64, storage.EscalationPolicyPrepare) (*storage.EscalationPolicy, error) {
	return nil, errors.New("injected transaction failure")
}

func TestEscalationWebPreservesHiddenAssignmentsAndRejectsBrokenForms(t *testing.T) {
	h, store := storeHandler(t)
	h.cfg.Server.BasePath = "/console"
	ctx := context.Background()
	channel := &storage.NotificationChannel{Name: "hidden-channel", Type: "webhook", Settings: json.RawMessage(`{}`)}
	if err := store.CreateNotificationChannel(ctx, channel); err != nil {
		t.Fatal(err)
	}
	policy, err := store.SaveEscalationPolicy(ctx, 0, func(*storage.EscalationPolicy) (*storage.EscalationPolicy, error) {
		return &storage.EscalationPolicy{Name: "original", Enabled: true, Steps: []*storage.EscalationPolicyStep{{MinSeverity: "major", NotificationChannelIDs: []int64{channel.ID}}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	h.useStore(unreadableEscalationChannels{store})
	do := func(handler http.HandlerFunc, form url.Values, permissions ...string) *httptest.ResponseRecorder {
		method := http.MethodGet
		if form != nil {
			method = http.MethodPost
		}
		r := adminRequest(method, "/console/escalation-policies", form)
		r.SetPathValue("id", fmt.Sprint(policy.ID))
		r = r.WithContext(context.WithValue(ctx, httputil.CtxKeyAPIKey, &config.APIKeyConfig{Name: "operator", Permissions: permissions}))
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}
	w := do(h.EscalationPolicies, nil, "escalation_policies.read", "escalation_policies.update")
	if w.Code != 200 || strings.Contains(w.Body.String(), channel.Name) || strings.Contains(w.Body.String(), `name="steps_present"`) || !strings.Contains(w.Body.String(), fmt.Sprintf("Channel #%d", channel.ID)) {
		t.Fatalf("policy page exposed channel editor/labels: %d %.300s", w.Code, w.Body.String())
	}
	w = do(h.EscalationPolicyUpdate, url.Values{"name": {"metadata-only"}, "enabled": {"on"}}, "escalation_policies.update", "notification_history.read")
	if w.Code != 303 || w.Header().Get("Location") != "/console/notifications/history" {
		t.Fatalf("metadata edit redirected to unreadable policy list: %d %v", w.Code, w.Header())
	}
	stored, err := store.GetEscalationPolicy(ctx, policy.ID)
	if err != nil {
		t.Fatal(err)
	}
	steps := stored.Steps
	if len(steps) != 1 || steps[0].ID != policy.Steps[0].ID || steps[0].MinSeverity != "major" || steps[0].NotificationChannelIDs[0] != channel.ID {
		t.Fatalf("hidden step assignment lost: %+v %v", steps, err)
	}
	for _, form := range []url.Values{
		{"name": {"not saved"}, "steps_present": {"1"}},
		{"name": {"not saved"}, "step_delay_minutes[]": {"1"}, "step_channels[]": {"[1]"}, "step_min_severity[]": {"high"}},
		{"name": {"not saved"}, "step_delay_minutes[]": {"1", "2"}, "step_channels[]": {"[1]", "[1]"}, "step_min_severity[]": {"critical"}},
		{"name": {"not saved"}, "step_delay_minutes[]": {"bad"}, "step_channels[]": {"[1]"}},
		{"name": {"not saved"}, "step_delay_minutes[]": {"1"}, "step_channels[]": {"invalid"}},
		{"name": {"not saved"}, "step_delay_minutes[]": {"1", "2"}, "step_channels[]": {"[1]"}},
	} {
		w = do(h.EscalationPolicyUpdate, form, "escalation_policies.update", "notifications.read")
		if w.Code != 400 || w.Header().Get("Set-Cookie") != "" {
			t.Fatalf("invalid form claimed success: %d %v", w.Code, w.Header())
		}
	}
	h.useStore(failedEscalationSave{store})
	w = do(h.EscalationPolicyUpdate, url.Values{"name": {"failed"}}, "escalation_policies.update")
	if w.Code != 500 || w.Header().Get("Location") != "" || w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("failed save claimed success: %d %v", w.Code, w.Header())
	}
}

func TestEscalationFormKeepsMinimumSeverityWithEachStep(t *testing.T) {
	h, store := storeHandler(t)
	ch := &storage.NotificationChannel{Name: "Team", Type: "webhook", Settings: json.RawMessage(`{}`)}
	if err := store.CreateNotificationChannel(t.Context(), ch); err != nil {
		t.Fatal(err)
	}
	ids := fmt.Sprintf("[%d]", ch.ID)
	form := url.Values{
		"name": {"Ops"}, "enabled": {"on"}, "step_delay_minutes[]": {"5", "10"},
		"step_channels[]": {ids, ids}, "step_min_severity[]": {"critical", "warning"},
	}
	w := httptest.NewRecorder()
	h.EscalationPolicyCreate(w, adminRequest("POST", "/escalation-policies", form))
	policies, err := store.ListEscalationPolicies(t.Context())
	if err != nil || len(policies) != 1 || len(policies[0].Steps) != 2 {
		t.Fatalf("create policy: %d %v", w.Code, err)
	}
	steps := policies[0].Steps
	if steps[0].MinSeverity != "critical" || steps[1].MinSeverity != "warning" {
		t.Fatal("step thresholds did not survive the form submission")
	}
	w = httptest.NewRecorder()
	h.EscalationPolicies(w, adminRequest("GET", "/escalation-policies", nil))
	if !strings.Contains(w.Body.String(), `name="step_min_severity[]"`) || !strings.Contains(w.Body.String(), "Critical incidents only") {
		t.Fatal("policy page omitted the severity control or saved threshold")
	}
}
