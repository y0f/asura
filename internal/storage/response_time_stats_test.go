package storage

import (
	"math"
	"testing"
	"time"
)

func TestResponseTimeStatsCoverRecentSuccessfulChecks(t *testing.T) {
	s := testStore(t)
	m, other := newTestMonitor(t, s, "api"), newTestMonitor(t, s, "other")
	from := time.Now().UTC().Add(-time.Hour)
	add := func(id int64, at time.Time, kind, status string, ms int64) {
		t.Helper()
		if _, err := s.writeDB.Exec(`INSERT INTO check_results
			(monitor_id,status,response_time,created_at,observation_kind) VALUES(?,?,?,?,?)`,
			id, status, ms, formatTime(at), kind); err != nil {
			t.Fatal(err)
		}
	}
	want := func(avg, stddev float64, count int64) {
		t.Helper()
		gotAvg, gotStddev, gotCount, err := s.GetResponseTimeStats(t.Context(), m.ID, from)
		if err != nil || gotAvg != avg || math.Abs(gotStddev-stddev) > 1e-9 || gotCount != count {
			t.Fatalf("stats = %v, %v, %d, %v; want %v, %v, %d", gotAvg, gotStddev, gotCount, err, avg, stddev, count)
		}
	}

	add(other.ID, from, ObservationProbe, "up", 9000)
	add(m.ID, from.Add(-time.Second), ObservationProbe, "up", 9000)
	add(m.ID, from, ObservationProbe, "down", 9000)
	add(m.ID, from, ObservationProbe, "degraded", 9000)
	add(m.ID, from, ObservationManual, "up", 9000)
	want(0, 0, 0)
	add(m.ID, from, ObservationProbe, "up", 10)
	want(10, 0, 1)
	for i, ms := range []int64{20, 30, 40} {
		add(m.ID, from.Add(time.Duration(i+1)*time.Minute), ObservationProbe, "up", ms)
	}
	want(25, math.Sqrt(500.0/3), 4)
}
