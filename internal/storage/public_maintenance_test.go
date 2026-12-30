package storage

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestStatusPageShowsPublishedMaintenance(t *testing.T) {
	local := time.Local
	time.Local = time.FixedZone("server", 5*60*60)
	t.Cleanup(func() { time.Local = local })
	s := testStore(t)
	ctx := t.Context()
	member, paused, other := newTestMonitor(t, s, "member"), newTestMonitor(t, s, "paused"), newTestMonitor(t, s, "other")
	if err := s.SetMonitorEnabled(ctx, paused.ID, false); err != nil {
		t.Fatal(err)
	}
	page := &StatusPage{Slug: "public", Enabled: true}
	if err := s.CreateStatusPage(ctx, page); err != nil {
		t.Fatal(err)
	}
	read := func(now time.Time) []string {
		t.Helper()
		snapshot, err := s.GetPublicStatusPageSnapshot(ctx, page.ID, PublicStatusPageAccess{Audience: PublicStatusPageWeb}, now, true)
		if err != nil {
			t.Fatal(err)
		}
		shown := []string{}
		for _, m := range snapshot.Maintenance {
			text := fmt.Sprintf("%s %v", m.Name, m.Active)
			if m.StartTime != nil {
				text += m.StartTime.Format(" 02 15:04") + m.EndTime.Format(" 02 15:04")
			}
			shown = append(shown, text)
		}
		return shown
	}
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) // Wednesday
	for _, mw := range []MaintenanceWindow{
		{Name: "tomorrow", StartTime: now.Add(24 * time.Hour), EndTime: now.Add(25 * time.Hour)},
		{Name: "later", StartTime: now.Add(24*time.Hour + time.Second), EndTime: now.Add(25 * time.Hour)},
		{Name: "ended", StartTime: now.Add(-time.Hour), EndTime: now},
		{Name: "running", StartTime: now.Add(-time.Hour), EndTime: now.Add(time.Hour), MonitorIDs: []int64{other.ID, member.ID}},
		{Name: "past midnight", Recurring: "daily", StartTime: now.Add(-49 * time.Hour), EndTime: now.Add(-23 * time.Hour)},
		{Name: "weekly", Recurring: "weekly", StartTime: now.Add(-6*24*time.Hour - 2*time.Hour), EndTime: now.Add(-6*24*time.Hour - time.Hour)},
		{Name: "another day", Recurring: "weekly", StartTime: now.Add(-5 * 24 * time.Hour), EndTime: now.Add(-5*24*time.Hour + time.Hour)},
		{Name: "cron", Recurring: "cron", CronExpr: "30 18 * * *", StartTime: now, EndTime: now.Add(time.Hour)},
		{Name: "cron in New York", Recurring: "cron", CronExpr: "0 8 * * *", TimeZone: "America/New_York", StartTime: now, EndTime: now.Add(time.Hour)},
		{Name: "by hand", Recurring: "manual", Active: true},
		{Name: "switched off", Recurring: "manual"},
		{Name: "other", Recurring: "manual", Active: true, MonitorIDs: []int64{other.ID, paused.ID}},
	} {
		mw.ShowOnStatusPages = true
		if err := s.CreateMaintenanceWindow(ctx, &mw); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateMaintenanceWindow(ctx, &MaintenanceWindow{Name: "internal", Recurring: "manual", Active: true}); err != nil {
		t.Fatal(err)
	}
	if got := read(now); len(got) != 0 {
		t.Errorf("a page without services shows %q", got)
	}
	if err := s.SetStatusPageMonitors(ctx, page.ID, []StatusPageMonitor{{MonitorID: member.ID}, {MonitorID: paused.ID}}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"by hand true",
		"past midnight true 08 11:00 09 13:00",
		"running true 09 11:00 09 13:00",
		"cron in New York false 09 13:00 09 14:00",
		"cron false 09 13:30 09 14:30",
		"weekly false 10 10:00 10 11:00",
		"tomorrow false 10 12:00 10 13:00",
	}
	if got := read(now); !slices.Equal(got, want) {
		t.Errorf("shown = %q, want %q", got, want)
	}
}
