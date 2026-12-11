package api_test

import (
	"io"
	"log/slog"

	"github.com/y0f/asura/v4/internal/api"
	"github.com/y0f/asura/v4/internal/app"
	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/monitor"
	"github.com/y0f/asura/v4/internal/storage"
	"github.com/y0f/asura/v4/internal/web"
)

var discardLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

func newServices(cfg *config.Config, store storage.Store, pipeline *monitor.Pipeline) *app.App {
	return app.New(app.Deps{Config: cfg, Store: store, Pipeline: pipeline, Logger: discardLogger})
}

func newHandler(cfg *config.Config, store storage.Store, pipeline *monitor.Pipeline, limiter *httputil.RateLimiter) *api.Handler {
	return api.New(cfg, store, newServices(cfg, store, pipeline), pipeline, discardLogger, limiter)
}

func newWebHandler(cfg *config.Config, store storage.Store, limiter *httputil.RateLimiter) *web.Handler {
	return web.New(cfg, store, newServices(cfg, store, nil), discardLogger, "test", "frame-ancestors 'none'", limiter)
}
