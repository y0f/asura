package web

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/storage"
)

type passiveNoMetricsStore struct{ storage.Store }

func (s passiveNoMetricsStore) GetMonitorMetricsSnapshot(context.Context, int64, time.Time, time.Time, ...storage.MonitorAccess) (*storage.MonitorMetricsSnapshot, error) {
	return nil, errors.New("passive monitor requested sample metrics")
}
func (s passiveNoMetricsStore) GetDailyUptime(context.Context, int64, time.Time, time.Time, ...storage.MonitorAccess) ([]*storage.DailyUptime, error) {
	return nil, errors.New("passive monitor requested uptime")
}

func TestPassiveDetailUsesReportedStateWithoutSampleQueries(t *testing.T) {
	for _, kind := range []string{"manual", "heartbeat"} {
		t.Run(kind, func(t *testing.T) {
			h, s := storeHandler(t)
			ctx := context.Background()
			m := &storage.Monitor{Name: "state", Type: kind, Target: kind, Interval: 60, Timeout: 10, Enabled: true, SLATarget: 99.9}
			secret := "synthetic-private-ping-token"
			options := storage.MonitorCreateOptions{}
			if kind == "heartbeat" {
				options.Heartbeat = &storage.Heartbeat{Token: secret, Grace: 27, Status: "pending"}
			}
			if err := s.CreateMonitorWithRelations(ctx, m, options); err != nil {
				t.Fatal(err)
			}
			if kind == "heartbeat" {
				if err := s.UpdateHeartbeatPing(ctx, m.ID, secret, "up"); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := s.RecordManualStatus(ctx, m.ID, "down", "state changed"); err != nil {
					t.Fatal(err)
				}
			}
			h.useStore(passiveNoMetricsStore{s})
			r := adminRequest("GET", "/monitors/"+strconvI(m.ID), nil)
			r.SetPathValue("id", strconvI(m.ID))
			w := httptest.NewRecorder()
			h.MonitorDetail(w, r)
			body := w.Body.String()
			if w.Code != 200 || strings.Contains(body, secret) || strings.Contains(body, "percentile-summary") || strings.Contains(body, "daily-uptime") {
				t.Fatalf("passive detail failed safe state projection: HTTP%d", w.Code)
			}
			if kind == "heartbeat" && (!strings.Contains(body, "27 seconds") || strings.Contains(body, "No ping received")) {
				t.Fatal("heartbeat facts missing")
			}
			if kind == "manual" && !strings.Contains(body, "Recorded state history") {
				t.Fatal("manual history missing")
			}
		})
	}
}
