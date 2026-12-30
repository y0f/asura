package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/storage"
)

func TestServeFailsWhenItCannotListen(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	cfg := config.Defaults()
	cfg.Server.Listen = ln.Addr().String()
	cfg.Database.Path = filepath.Join(t.TempDir(), "asura.db")
	if code := serve(cfg, slog.New(slog.DiscardHandler)); code == 0 {
		t.Fatal("a server that never listened exited successfully")
	}
}

func TestShortEncryptionKeyWarningKeepsAKeyInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	cfg := config.Defaults()
	cfg.Server.Listen = ln.Addr().String() // taken, so serve returns
	cfg.Database.Path = filepath.Join(t.TempDir(), "asura.db")
	cfg.Database.EncryptionKey = "short"
	var log strings.Builder
	serve(cfg, slog.New(slog.NewTextHandler(&log, nil)))
	if !strings.Contains(log.String(), "encryption_key is short") || !strings.Contains(log.String(), "only on a new installation") {
		t.Fatalf("log: %q", log.String())
	}
}

func TestChannelTestOutlastsServerTimeouts(t *testing.T) {
	srv := httptest.NewUnstartedServer(&requestTracker{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		select {
		case <-time.After(500 * time.Millisecond):
			w.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
		}
	})})
	srv.Config.ReadTimeout, srv.Config.WriteTimeout = 100*time.Millisecond, 100*time.Millisecond
	srv.Start()
	defer srv.Close()
	resp, err := http.Post(srv.URL+"/notifications/1/test", "application/x-www-form-urlencoded", strings.NewReader("csrf=1"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

type brokenStatsStore struct{ storage.Store }

func (brokenStatsStore) GetAllEnabledMonitors(context.Context) ([]*storage.Monitor, error) {
	return []*storage.Monitor{{ID: 7, AnomalySensitivity: "high"}}, nil
}

func (brokenStatsStore) GetResponseTimeStats(context.Context, int64, time.Time) (avg, stddev float64, count int64, err error) {
	return 0, 0, 0, errors.New("database is broken")
}

func TestBaselineWorkerLogsFailedReads(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var log strings.Builder
	runBaselineWorker(ctx, brokenStatsStore{}, slog.New(slog.NewTextHandler(&log, nil)))
	if !strings.Contains(log.String(), "database is broken") || !strings.Contains(log.String(), "monitor_id=7") {
		t.Fatalf("log: %q", log.String())
	}
}
