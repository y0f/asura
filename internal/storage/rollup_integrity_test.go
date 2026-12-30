package storage

import (
	"context"
	"maps"
	"math"
	"math/rand/v2"
	"testing"
	"time"
)

func insertRollupCheck(t *testing.T, s *SQLStore, id int64, at time.Time, status string, rt int64) {
	t.Helper()
	if _, err := s.writeDB.Exec(`INSERT INTO check_results (monitor_id, status, response_time, created_at, observation_kind) VALUES (?, ?, ?, ?, 'probe')`, id, status, rt, formatTime(at)); err != nil {
		t.Fatal(err)
	}
}

func TestDailyRollupWeightsSamples(t *testing.T) {
	for _, tc := range []struct {
		name  string
		hours [][]int64
		want  int64
	}{
		{"unequal counts", [][]int64{{100, 100, 100, 100, 100, 100, 100, 100, 100}, {1000}}, 190},
		{"fractional hourly mean", [][]int64{{100, 101}, {102}}, 101},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			m := newTestMonitor(t, s, tc.name)
			ctx := context.Background()
			day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
			for h, samples := range tc.hours {
				hour := day.Add(time.Duration(h) * time.Hour)
				for _, rt := range samples {
					insertRollupCheck(t, s, m.ID, hour, "up", rt)
				}
				if err := s.RollupHourly(ctx, hour.Format("2006-01-02T15")); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.RollupDaily(ctx, day.Format("2006-01-02")); err != nil {
				t.Fatal(err)
			}
			points, err := s.GetTimeSeriesFromDaily(ctx, m.ID, day, day.AddDate(0, 0, 1))
			if err != nil {
				t.Fatal(err)
			}
			if len(points) != 1 {
				t.Fatalf("daily point count = %d, want 1", len(points))
			}
			if points[0].ResponseTime != tc.want {
				t.Errorf("daily mean = %d ms, want %d ms", points[0].ResponseTime, tc.want)
			}
		})
	}
}

func TestRollupPreservesDegraded(t *testing.T) {
	for _, tc := range []struct {
		statuses []string
		want     string
	}{
		{[]string{"up"}, "up"},
		{[]string{"degraded"}, "degraded"},
		{[]string{"up", "degraded"}, "degraded"},
		{[]string{"up", "degraded", "down"}, "down"},
	} {
		t.Run(tc.want+"/"+tc.statuses[0], func(t *testing.T) {
			s := testStore(t)
			m := newTestMonitor(t, s, "status rollup")
			ctx := context.Background()
			day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
			for _, status := range tc.statuses {
				insertRollupCheck(t, s, m.ID, day, status, 100)
			}
			if err := s.RollupHourly(ctx, day.Format("2006-01-02T15")); err != nil {
				t.Fatal(err)
			}
			if err := s.RollupDaily(ctx, day.Format("2006-01-02")); err != nil {
				t.Fatal(err)
			}
			hourly, err := s.GetTimeSeriesFromHourly(ctx, m.ID, day, day.Add(time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			daily, err := s.GetTimeSeriesFromDaily(ctx, m.ID, day, day.AddDate(0, 0, 1))
			if err != nil {
				t.Fatal(err)
			}
			for name, points := range map[string][]*TimeSeriesPoint{"hourly": hourly, "daily": daily} {
				if len(points) != 1 {
					t.Fatalf("%s point count = %d, want 1", name, len(points))
				}
				if points[0].Status != tc.want {
					t.Errorf("%s status = %s, want %s", name, points[0].Status, tc.want)
				}
			}
		})
	}
}

func TestUptimeRollupGapsAndPartialDays(t *testing.T) {
	for _, tc := range []struct {
		name           string
		rolled         []int
		partial, purge bool
	}{
		{name: "missing middle", rolled: []int{0, 2}},
		{name: "missing oldest", rolled: []int{1, 2}},
		{name: "partial edges", rolled: []int{0, 2}, partial: true},
		{name: "purged covered days", rolled: []int{0, 2}, purge: true},
		{name: "all covered", rolled: []int{0, 1, 2}, purge: true},
		{name: "raw only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			m := newTestMonitor(t, s, "uptime gaps")
			ctx := context.Background()
			day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
			from, to := day, day.AddDate(0, 0, 3)
			for d, status := range []string{"up", "down", "up"} {
				at := day.AddDate(0, 0, d).Add(12 * time.Hour)
				if tc.partial && d == 0 {
					at = at.Add(3 * time.Hour)
				}
				if tc.partial && d == 2 {
					at = at.Add(-3 * time.Hour)
				}
				insertRollupCheck(t, s, m.ID, at, status, 100)
			}
			if tc.partial {
				insertRollupCheck(t, s, m.ID, day.Add(9*time.Hour), "down", 100)
				insertRollupCheck(t, s, m.ID, day.AddDate(0, 0, 2).Add(15*time.Hour), "down", 100)
				from, to = day.Add(12*time.Hour), day.AddDate(0, 0, 2).Add(12*time.Hour)
			}
			for _, d := range tc.rolled {
				start := day.AddDate(0, 0, d)
				for h := 0; h < 24; h++ {
					if err := s.RollupHourly(ctx, start.Add(time.Duration(h)*time.Hour).Format("2006-01-02T15")); err != nil {
						t.Fatal(err)
					}
				}
				if err := s.RollupDaily(ctx, start.Format("2006-01-02")); err != nil {
					t.Fatal(err)
				}
				if tc.purge {
					if _, err := s.writeDB.Exec(`DELETE FROM check_results WHERE monitor_id=? AND created_at>=? AND created_at<?`, m.ID, formatTime(start), formatTime(start.AddDate(0, 0, 1))); err != nil {
						t.Fatal(err)
					}
				}
			}
			pct, err := uptimePercent(ctx, s, m.ID, from, to)
			if err != nil {
				t.Fatal(err)
			}
			if math.Abs(pct-200.0/3) > 0.001 {
				t.Errorf("uptime = %f, want 66.6667", pct)
			}
			days, err := s.GetDailyUptime(ctx, m.ID, from, to)
			if err != nil {
				t.Fatal(err)
			}
			if len(days) != 3 {
				t.Fatalf("daily uptime has %d days, want 3", len(days))
			}
			for i, d := range days {
				want := 100.0
				if i == 1 {
					want = 0
				}
				if d.TotalChecks != 1 || d.UptimePct != want {
					t.Errorf("day %s = %+v, want one sample and %g%%", d.Date, d, want)
				}
			}
		})
	}
}

func TestUptimeOfRandomHistories(t *testing.T) {
	now := time.Date(2026, 1, 6, 14, 20, 0, 0, time.UTC)
	start := now.AddDate(0, 0, -4)
	for _, tc := range []struct {
		name      string
		late      int
		kept      time.Time
		keptHours time.Time
	}{
		{"checks saved after their hour was summed", 20, start, start},
		{"checks removed after two days", 0, now.AddDate(0, 0, -2).Truncate(time.Hour), start},
		{"hourly sums removed before the checks", 0, start, now.AddDate(0, 0, -1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(1, 2))
			s := testStore(t)
			m := newTestMonitor(t, s, "random")
			checks := make(map[time.Time]string)
			add := func(at time.Time) {
				if checks[at] == "" {
					checks[at] = []string{"up", "up", "down", "degraded"}[rng.IntN(4)]
					insertRollupCheck(t, s, m.ID, at, checks[at], 100)
				}
			}
			for at := start; at.Before(now); at = at.Add(time.Duration(1+rng.IntN(1800)) * time.Second) {
				add(at)
				if rng.IntN(40) == 0 {
					at = at.Add(time.Duration(rng.IntN(10)) * time.Hour)
				}
			}
			if _, err := s.purgeCheckHistory(t.Context(), tc.kept, now); err != nil {
				t.Fatal(err)
			}
			if tc.keptHours.After(start) {
				if _, err := s.PurgeHourlyBefore(t.Context(), tc.keptHours); err != nil {
					t.Fatal(err)
				}
			}
			for range tc.late {
				add(now.Truncate(time.Hour).Add(-time.Duration(1+rng.IntN(lateCheckHours*3600)) * time.Second))
			}
			for range 200 {
				from := start.Add(time.Duration(rng.Int64N(int64(now.Sub(start))))).Truncate(time.Second)
				to := now
				if rng.IntN(2) == 0 {
					to = from.Add(time.Duration(rng.Int64N(int64(now.Sub(from))))).Truncate(time.Second)
				}
				want := make(map[string]DailyUptime)
				for at, status := range checks {
					hour := at.Truncate(time.Hour)
					wholeHour := !hour.Before(from) && !hour.Add(time.Hour).After(to)
					if at.Before(from) || !at.Before(to) || at.Before(tc.kept) && !wholeHour {
						continue
					}
					day := want[at.Format("2006-01-02")]
					day.TotalChecks++
					switch status {
					case "up":
						day.UpChecks++
					case "down":
						day.DownChecks++
					}
					want[at.Format("2006-01-02")] = day
				}
				days, err := s.GetDailyUptime(t.Context(), m.ID, from, to)
				if err != nil {
					t.Fatal(err)
				}
				got := make(map[string]DailyUptime)
				for _, d := range days {
					got[d.Date] = DailyUptime{TotalChecks: d.TotalChecks, UpChecks: d.UpChecks, DownChecks: d.DownChecks}
				}
				if len(days) != len(want) || !maps.Equal(got, want) {
					t.Fatalf("%s to %s: %v, want %v", from, to, got, want)
				}
			}
		})
	}
}

func TestUptimeAfterAClockThatWasAhead(t *testing.T) {
	s := testStore(t)
	m := newTestMonitor(t, s, "clock ahead")
	now := time.Now().UTC()
	if err := s.RollupPending(t.Context(), now.Add(5*time.Hour)); err != nil {
		t.Fatal(err)
	}
	insertRollupCheck(t, s, m.ID, now.Add(-time.Hour), "up", 100)
	pct, err := uptimePercent(t.Context(), s, m.ID, now.Add(-3*time.Hour), now)
	if err != nil || pct != 100 {
		t.Errorf("uptime = %g, %v, want the check saved since", pct, err)
	}
}

func TestLongTimeSeriesOfANewMonitor(t *testing.T) {
	s := testStore(t)
	mon := newTestMonitor(t, s, "new")
	start := time.Date(2026, 1, 2, 10, 5, 0, 0, time.UTC)
	now := start.Add(30 * time.Minute)
	for i := range 30 {
		status := "up"
		if i == 29 {
			status = "down"
		}
		insertRollupCheck(t, s, mon.ID, start.Add(time.Duration(i)*time.Minute), status, 100)
	}
	all := MonitorAccess{All: true}
	for _, days := range []int{30, 180} {
		series := func(maxPoints int) []*TimeSeriesPoint {
			t.Helper()
			points, err := s.GetResponseTimeSeries(t.Context(), mon.ID, now.AddDate(0, 0, -days), now, maxPoints, all)
			if err != nil {
				t.Fatal(err)
			}
			return points
		}
		if points := series(500); len(points) != 30 || points[0].Timestamp != start.Unix() || points[29].Status != "down" {
			t.Errorf("%d days: %d points", days, len(points))
		}
		if points := series(10); len(points) < 10 || len(points) > 11 || points[0].ResponseTime != 100 || points[len(points)-1].Status != "down" {
			t.Errorf("%d days in 10 points: %d points", days, len(points))
		}
	}
	if err := s.RollupHourly(t.Context(), start.Format("2006-01-02T15")); err != nil {
		t.Fatal(err)
	}
	points, err := s.GetResponseTimeSeries(t.Context(), mon.ID, now.AddDate(0, 0, -30), start.Add(time.Hour), 500, all)
	if err != nil || len(points) != 1 {
		t.Errorf("with a rollup: %d points, %v", len(points), err)
	}
	if _, err := s.GetResponseTimeSeries(t.Context(), mon.ID, now.AddDate(0, 0, -30), now, 500, MonitorAccess{}); err == nil {
		t.Error("read without access")
	}
}
