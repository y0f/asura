package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
)

func actorWith(t *testing.T, permissions ...string) Actor {
	t.Helper()
	return Actor{Key: relationKey(t, permissions)}
}

func rejected(t *testing.T, err error, kind Kind) {
	t.Helper()
	if err == nil || AsError(err).Kind != kind {
		t.Fatalf("got %v, want kind %d", err, kind)
	}
}

func TestRejectedMonitorEditChangesNothing(t *testing.T) {
	services, store := newTestApp(t)
	ctx := context.Background()
	group := &storage.MonitorGroup{Name: "group"}
	if err := services.Groups.Create(ctx, admin, group); err != nil {
		t.Fatal(err)
	}
	mon := &storage.Monitor{Name: "site", Type: "http", Target: "https://example.test", Settings: []byte(`{"auth_method":"bearer","bearer_token":"secret"}`)}
	if _, err := services.Monitors.Create(ctx, admin, mon); err != nil {
		t.Fatal(err)
	}
	editor := actorWith(t, "monitors.read", "monitors.update")
	edit := func(change func(*MonitorUpdate)) error {
		in := MonitorUpdate{Monitor: *mon}
		in.Monitor.Name, in.Monitor.Settings = "renamed", []byte(`{"auth_method":"bearer","bearer_token":""}`)
		change(&in)
		_, err := services.Monitors.Update(ctx, editor, mon.ID, in)
		return err
	}
	rejected(t, edit(func(in *MonitorUpdate) {
		in.Monitor.GroupID, in.Relations.Group = &group.ID, true
	}), Forbidden)
	rejected(t, edit(func(in *MonitorUpdate) { in.Monitor.Target = "https://elsewhere.test" }), Invalid)
	rejected(t, edit(func(in *MonitorUpdate) { in.Monitor.Interval = 1 }), Invalid)
	rejected(t, edit(func(in *MonitorUpdate) { in.Monitor.Type = "command" }), Forbidden)

	after, err := store.GetMonitor(ctx, mon.ID)
	if err != nil || after.Name != "site" || after.GroupID != nil || after.Target != mon.Target || string(after.Settings) != string(mon.Settings) {
		t.Fatalf("a rejected edit was saved: %+v, %v", after, err)
	}
	if trail := auditTrail(t, store); slices.Contains(trail, "admin update monitor") || len(trail) != 2 {
		t.Fatalf("a rejected edit was audited: %v", trail)
	}
	if err := edit(func(*MonitorUpdate) {}); err != nil {
		t.Fatalf("an allowed edit: %v", err)
	}
}

func TestBulkChangesAllMonitorsOrNone(t *testing.T) {
	services, store := newTestApp(t)
	ctx := context.Background()
	group := &storage.MonitorGroup{Name: "mine"}
	if err := services.Groups.Create(ctx, admin, group); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, groupID := range []*int64{&group.ID, nil} {
		mon := &storage.Monitor{Name: "site", Type: "manual", Enabled: true, GroupID: groupID}
		if _, err := services.Monitors.Create(ctx, admin, mon); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, mon.ID)
	}
	scoped := Actor{Key: relationKey(t, nil, config.RoleBindingConfig{Role: "remove", Scope: config.MonitorAccess{GroupIDs: []int64{group.ID}}})}
	for _, action := range []string{"pause", "delete"} {
		if _, err := services.Monitors.Bulk(ctx, scoped, MonitorBulk{Action: action, IDs: ids}); err == nil {
			t.Errorf("%s reached a monitor out of scope", action)
		}
	}
	_, err := services.Monitors.Bulk(ctx, scoped, MonitorBulk{Action: "resume", IDs: ids[:1]})
	rejected(t, err, Forbidden)
	for _, id := range ids {
		if m, err := store.GetMonitor(ctx, id); err != nil || !m.Enabled {
			t.Errorf("monitor %d changed: %+v, %v", id, m, err)
		}
	}
	if affected, err := services.Monitors.Bulk(ctx, scoped, MonitorBulk{Action: "pause", IDs: ids[:1]}); err != nil || affected != 1 {
		t.Errorf("a monitor in scope: %d, %v", affected, err)
	}
}

func TestRotationsNeedTheirPermissions(t *testing.T) {
	services, store := newTestApp(t)
	ctx := context.Background()
	channel := &storage.NotificationChannel{Name: "hook", Type: "webhook", Settings: []byte(`{}`)}
	if err := store.CreateNotificationChannel(ctx, channel); err != nil {
		t.Fatal(err)
	}
	future, past := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)
	rotation := func() *storage.OnCallRotation {
		return &storage.OnCallRotation{Name: "rotation", Period: "daily", ChannelIDs: []int64{channel.ID}}
	}
	overridden := func(until time.Time) *storage.OnCallRotation {
		r := rotation()
		r.OverrideChannelID, r.OverrideUntil = &channel.ID, &until
		return r
	}
	writer := actorWith(t, "on_call.read", "on_call.create", "on_call.update")
	assigner := actorWith(t, "on_call.read", "on_call.create", "on_call.update", "notifications.read")
	rejected(t, services.OnCall.Create(ctx, writer, rotation()), Forbidden)
	rejected(t, services.OnCall.Create(ctx, assigner, overridden(future)), Forbidden)
	rejected(t, services.OnCall.Create(ctx, admin, overridden(past)), Invalid)
	unnamed := rotation()
	unnamed.Name = ""
	rejected(t, services.OnCall.Create(ctx, admin, unnamed), Invalid)

	saved := rotation()
	if err := services.OnCall.Create(ctx, assigner, saved); err != nil {
		t.Fatal(err)
	}
	update := func(actor Actor, patch func(*storage.OnCallRotation)) error {
		_, err := services.OnCall.Update(ctx, actor, saved.ID, func(r *storage.OnCallRotation) error { patch(r); return nil })
		return err
	}
	rejected(t, update(writer, func(r *storage.OnCallRotation) { r.ChannelIDs = nil }), Forbidden)
	rejected(t, update(assigner, func(r *storage.OnCallRotation) { r.OverrideChannelID, r.OverrideUntil = &channel.ID, &future }), Forbidden)
	rejected(t, update(admin, func(r *storage.OnCallRotation) { r.OverrideChannelID, r.OverrideUntil = &channel.ID, &past }), Invalid)
	rejected(t, update(admin, func(r *storage.OnCallRotation) { r.Name = " " }), Invalid)
	rotations, err := store.ListOnCallRotations(ctx)
	if err != nil || len(rotations) != 1 {
		t.Fatalf("%d rotations, %v", len(rotations), err)
	}
	if after := rotations[0]; after.Name != "rotation" || len(after.ChannelIDs) != 1 || after.OverrideChannelID != nil {
		t.Fatalf("a rejected edit was saved: %+v", after)
	}
	if err := update(writer, func(r *storage.OnCallRotation) { r.Name = "renamed" }); err != nil {
		t.Fatalf("a rename: %v", err)
	}
}

func TestTCPAndUDPTargetsNeedAPort(t *testing.T) {
	services, store := newTestApp(t)
	ctx := context.Background()
	for _, kind := range []string{"tcp", "udp"} {
		for _, target := range []string{"db.example.test", "db.example.test:", "https://db.example.test", "2001:db8::1"} {
			_, err := services.Monitors.Create(ctx, admin, &storage.Monitor{Name: "port", Type: kind, Target: target})
			rejected(t, err, Invalid)
		}
		if _, err := services.Monitors.Create(ctx, admin, &storage.Monitor{Name: "port", Type: kind, Target: "[2001:db8::1]:53"}); err != nil {
			t.Errorf("%s with a port: %v", kind, err)
		}
	}

	old := &storage.Monitor{Name: "old", Type: "tcp", Target: "db.example.test", Interval: 60, Timeout: 10, FailureThreshold: 1, SuccessThreshold: 1}
	if err := store.CreateMonitorWithRelations(ctx, old, storage.MonitorCreateOptions{}); err != nil {
		t.Fatal(err)
	}
	edit := func(target string) error {
		in := MonitorUpdate{Monitor: *old}
		in.Monitor.Name, in.Monitor.Target = "renamed", target
		_, err := services.Monitors.Update(ctx, admin, old.ID, in)
		return err
	}
	rejected(t, edit("other.example.test"), Invalid)
	if err := edit(old.Target); err != nil {
		t.Errorf("an edit that keeps the target: %v", err)
	}
	if err := validateImportedConfiguration(&storage.ConfigurationSnapshot{Monitors: []*storage.Monitor{old}}); err != nil {
		t.Errorf("an import: %v", err)
	}
}
