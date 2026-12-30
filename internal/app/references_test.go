package app

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
)

func TestDeletingANeededChannelIsAConflict(t *testing.T) {
	services, store := newTestApp(t)
	channel := &storage.NotificationChannel{Name: "c", Type: "webhook", Settings: json.RawMessage(`{"url":"https://example.test"}`)}
	if err := store.CreateNotificationChannel(t.Context(), channel); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveEscalationPolicy(t.Context(), 0, func(*storage.EscalationPolicy) (*storage.EscalationPolicy, error) {
		return &storage.EscalationPolicy{Name: "Ops", Steps: []*storage.EscalationPolicyStep{{NotificationChannelIDs: []int64{channel.ID}}}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	err := services.Notifications.Delete(t.Context(), admin, channel.ID)
	if got := AsError(err); got.Kind != Conflict || got.Message != `this channel is the only one in escalation policy "Ops": give it another channel first` {
		t.Fatalf("error = %v (%d)", err, got.Kind)
	}
	limited := Actor{Key: relationKey(t, []string{"notifications.delete"})}
	err = services.Notifications.Delete(t.Context(), limited, channel.ID)
	if got := AsError(err); got.Kind != Conflict || got.Message != "this channel is the only one in an escalation policy: give it another channel first" {
		t.Fatalf("without escalation_policies.read: %v (%d)", err, got.Kind)
	}
	if _, err := services.Configuration.Export(t.Context(), admin, false); err != nil {
		t.Fatal(err)
	}
}

func TestDeletingTheOnlyChannelOfAMonitorIsAConflict(t *testing.T) {
	services, store := newTestApp(t)
	channel := &storage.NotificationChannel{Name: "c", Type: "webhook", Settings: json.RawMessage(`{"url":"https://example.test"}`)}
	if err := store.CreateNotificationChannel(t.Context(), channel); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, name := range []string{"mine", "secret"} {
		m := &storage.Monitor{Name: name, Type: "http", Target: "https://example.test", Interval: 60, Timeout: 10, NotificationChannelIDs: []int64{channel.ID}}
		if err := store.CreateMonitorWithRelations(t.Context(), m, storage.MonitorCreateOptions{}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	scoped := relationKey(t, []string{"notifications.delete"}, config.RoleBindingConfig{Role: "viewer", Scope: config.MonitorAccess{MonitorIDs: ids[:1]}})
	for name, tt := range map[string]struct {
		actor Actor
		want  string
	}{
		"admin":         {admin, `monitor "mine", monitor "secret"`},
		"scoped":        {Actor{Key: scoped}, `monitor "mine", a monitor you may not see`},
		"no monitors":   {Actor{Key: relationKey(t, []string{"notifications.delete"})}, "a monitor you may not see"},
		"every monitor": {Actor{Key: relationKey(t, []string{"notifications.delete", "monitors.read"})}, `monitor "mine", monitor "secret"`},
	} {
		err := services.Notifications.Delete(t.Context(), tt.actor, channel.ID)
		if got := AsError(err); got.Kind != Conflict || got.Message != "this channel is the only one in "+tt.want+": give it another channel first" {
			t.Errorf("%s: error = %v (%d)", name, err, got.Kind)
		}
	}
}

// Cleaning turns each ampersand into five characters. Earlier versions checked
// the length before that, so what they stored can exceed the limit.
func TestStoredBrandingOverTheLimitStaysUsable(t *testing.T) {
	services, store := newTestApp(t)
	stored := strings.Repeat("&amp;\n", 2000)
	saved, err := store.SaveStatusPage(t.Context(), 0, func(*storage.StatusPage) (*storage.StatusPage, *[]storage.StatusPageMonitor, error) {
		return &storage.StatusPage{Title: "Page", Slug: "page", CustomHeaderHTML: stored}, nil, nil
	}, storage.StatusPageAccess{Monitors: []storage.MonitorAccess{{All: true}}, Incidents: []storage.MonitorAccess{{All: true}}})
	if err != nil {
		t.Fatal(err)
	}
	submitted := strings.ReplaceAll(stored, "\n", "\r\n") // as a browser sends it
	page, err := services.StatusPages.Update(t.Context(), admin, saved.ID, StatusPageInput{CustomHeaderHTML: &submitted})
	if err != nil || page.CustomHeaderHTML != stored {
		t.Fatalf("saving it unchanged: %v", err)
	}
	body, err := services.Configuration.Export(t.Context(), admin, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"merge", "replace"} {
		if _, err := services.Configuration.Import(t.Context(), admin, ImportRequest{Body: bytes.NewReader(body), Mode: mode}); err != nil {
			t.Fatalf("import (%s): %v", mode, err)
		}
	}
	other := strings.Repeat("&", 2000)
	if _, err := (StatusPageInput{CustomHeaderHTML: &other}).applyPage(page); err == nil || !strings.Contains(err.Error(), "at most 5000") {
		t.Fatalf("new value over the limit: %v", err)
	}
	short := strings.Repeat("&", 1000)
	if _, err := (StatusPageInput{CustomHeaderHTML: &short}).applyPage(page); err != nil {
		t.Fatal(err)
	}
}

func (in StatusPageInput) applyPage(page *storage.StatusPage) (*storage.StatusPage, error) {
	next, _, err := in.apply(page, true)
	return next, err
}

func TestHiddenTagValuesAreNotAChange(t *testing.T) {
	key := relationKey(t, []string{"monitors.update"})
	current := &storage.Monitor{ID: 1, MonitorTags: []storage.MonitorTag{{TagID: 7, Value: "production"}}}
	fields := storage.MonitorRelationChanges{Tags: true}
	next := &storage.Monitor{ID: 1, MonitorTags: []storage.MonitorTag{{TagID: 7}}}
	if changes, err := prepareMonitorRelations(key, next, current, fields); err != nil || changes.Tags || next.MonitorTags[0].Value != "production" {
		t.Fatalf("unchanged monitor: %+v, %v", changes, err)
	}
	for _, tags := range [][]storage.MonitorTag{nil, {{TagID: 8}}, {{TagID: 7, Value: "other"}}} {
		if _, err := prepareMonitorRelations(key, &storage.Monitor{ID: 1, MonitorTags: tags}, current, fields); err == nil {
			t.Errorf("tags %+v accepted without permission", tags)
		}
	}
}
