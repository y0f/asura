package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/storage"
)

type transferSnapshotStore struct {
	storage.Store
	snapshot *storage.ConfigurationSnapshot
	err      error
}

func (s transferSnapshotStore) SnapshotConfiguration(context.Context) (*storage.ConfigurationSnapshot, error) {
	return s.snapshot, s.err
}

func TestConfigurationHTTPExportNeverStartsPartialDownload(t *testing.T) {
	for _, store := range []transferSnapshotStore{
		{err: errors.New("injected snapshot failure")},
		{snapshot: &storage.ConfigurationSnapshot{Monitors: []*storage.Monitor{{ID: 1, Name: "partial", Settings: json.RawMessage(`invalid`)}}}},
	} {
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		services := app.New(app.Deps{Config: config.Defaults(), Store: store, Logger: logger})
		h := New(config.Defaults(), store, services, nil, logger, nil)
		r := httptest.NewRequest(http.MethodGet, "/api/v1/export", nil)
		r = r.WithContext(context.WithValue(r.Context(), httputil.CtxKeyAPIKey, &config.APIKeyConfig{SuperAdmin: true}))
		w := httptest.NewRecorder()
		h.Export(w, r)
		if w.Code != http.StatusInternalServerError || w.Header().Get("Content-Disposition") != "" || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), `"version"`) {
			t.Fatalf("export started a partial successful download: %d %v %s", w.Code, w.Header(), w.Body.String())
		}
	}
}
