package server

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/logsafe"
	"github.com/y0f/asura/v4/internal/storage"
)

const (
	requestLogChanSize      = 4096
	requestLogBatchSize     = 100
	requestLogFlushInterval = 5 * time.Second
)

var _monitorIDRe = regexp.MustCompile(`(?:^/monitors/|^/api/v1/monitors/|^/api/v1/badge/)(\d+)`)

type RequestLogWriter struct {
	ch     chan *storage.RequestLog
	store  storage.Store
	logger *slog.Logger
}

func NewRequestLogWriter(store storage.Store, logger *slog.Logger) *RequestLogWriter {
	return &RequestLogWriter{
		ch:     make(chan *storage.RequestLog, requestLogChanSize),
		store:  store,
		logger: logger,
	}
}

func (w *RequestLogWriter) Send(log *storage.RequestLog) {
	select {
	case w.ch <- log:
	default:
	}
}

func (w *RequestLogWriter) Run(ctx context.Context) {
	ticker := time.NewTicker(requestLogFlushInterval)
	defer ticker.Stop()

	var batch []*storage.RequestLog

	flush := func(fctx context.Context) {
		if len(batch) == 0 {
			return
		}
		if err := w.store.InsertRequestLogBatch(fctx, batch); err != nil {
			w.logger.Error("request log batch insert failed", "count", len(batch), "error", err)
		}
		batch = batch[:0]
	}

	for {
		select {
		case <-ctx.Done():
			// Persist everything already queued; Send never blocks, so the
			// channel only holds logs from requests that have completed.
			fctx := context.Background()
			for {
				select {
				case log := <-w.ch:
					batch = append(batch, log)
					if len(batch) >= requestLogBatchSize {
						flush(fctx)
					}
				default:
					flush(fctx)
					return
				}
			}
		case log := <-w.ch:
			batch = append(batch, log)
			if len(batch) >= requestLogBatchSize {
				flush(ctx)
			}
		case <-ticker.C:
			flush(ctx)
		}
	}
}

func requestLogMiddleware(writer *RequestLogWriter, basePath string, trustedNets []net.IPNet) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := r.URL.Path

			if shouldSkipLog(path, basePath) {
				next.ServeHTTP(w, r)
				return
			}

			start := time.Now()
			sw := &httputil.StatusWriter{ResponseWriter: w, Code: 200}
			next.ServeHTTP(sw, r)
			latency := time.Since(start).Milliseconds()

			trimmed := strings.TrimPrefix(path, basePath)
			route := trimmed
			if _, pattern, ok := strings.Cut(r.Pattern, " "); ok {
				route = strings.TrimPrefix(pattern, basePath)
			}

			log := &storage.RequestLog{
				Method:     r.Method,
				Path:       truncate(logsafe.Path(path), 2048),
				StatusCode: sw.Code,
				LatencyMs:  latency,
				ClientIP:   httputil.ExtractIP(r, trustedNets),
				UserAgent:  truncate(r.UserAgent(), 512),
				Referer:    truncate(logsafe.Referer(r.Referer()), 512),
				RouteGroup: classifyRoute(route),
				CreatedAt:  start.UTC(),
			}

			if mid := extractMonitorID(trimmed); mid > 0 {
				log.MonitorID = &mid
			}

			writer.Send(log)
		})
	}
}

// shouldSkipLog leaves out what says nothing about use. An event stream stays
// open for as long as its page does.
func shouldSkipLog(path, basePath string) bool {
	switch path = strings.TrimPrefix(path, basePath); path {
	case "/api/v1/health", "/events", "/api/v1/events":
		return true
	default:
		return strings.HasPrefix(path, "/static/")
	}
}

// classifyRoute groups a request by the path of its route, or by its own path
// when it reached none.
func classifyRoute(path string) string {
	switch {
	case strings.HasPrefix(path, "/api/v1/badge/"):
		return "badge"
	case strings.HasPrefix(path, "/api/"):
		return "api"
	case path == "/login" || path == "/login/totp" || path == "/logout":
		return "auth"
	case strings.HasPrefix(path, "/metrics"):
		return "metrics"
	case strings.HasPrefix(path, "/{slug}"):
		return "status"
	default:
		return "web"
	}
}

func extractMonitorID(path string) int64 {
	matches := _monitorIDRe.FindStringSubmatch(path)
	if matches == nil {
		return 0
	}
	id, _ := strconv.ParseInt(matches[1], 10, 64)
	return id
}

// truncate cuts s to maxLen bytes of text that PostgreSQL accepts, so that one
// odd request does not cost the batch it is in.
func truncate(s string, maxLen int) string {
	s = strings.ToValidUTF8(s[:min(len(s), maxLen)], "")
	return strings.ReplaceAll(s, "\x00", "")
}
