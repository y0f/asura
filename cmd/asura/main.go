package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/y0f/asura/v4/internal/checker"
	"github.com/y0f/asura/v4/internal/config"
	"github.com/y0f/asura/v4/internal/escalation"
	"github.com/y0f/asura/v4/internal/incident"
	"github.com/y0f/asura/v4/internal/monitor"
	"github.com/y0f/asura/v4/internal/notifier"
	"github.com/y0f/asura/v4/internal/server"
	"github.com/y0f/asura/v4/internal/storage"
)

var version = "dev"

func main() {
	configPath := flag.String("config", "config.yaml", "path to configuration file")
	hashKey := flag.String("hash-key", "", "hash an API key and exit; - reads the key from standard input")
	setup := flag.Bool("setup", false, "generate an API key and exit")
	showVersion := flag.Bool("version", false, "print version and exit")
	setupTOTP := flag.String("setup-totp", "", "set up TOTP for an API key name and exit")
	verifyTOTP := flag.String("verify-totp", "", "verify a TOTP code for an API key and exit")
	removeTOTP := flag.String("remove-totp", "", "remove TOTP secret for an API key and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("asura %s\n", version)
		os.Exit(0)
	}

	if *setup {
		key, hash, err := generateAPIKey()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		encryptionKey, err := generateEncryptionKey()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		fmt.Println()
		fmt.Printf("  API Key        : %s\n", key)
		fmt.Printf("  Hash           : %s\n", hash)
		fmt.Printf("  Encryption Key : %s\n", encryptionKey)
		fmt.Println()
		fmt.Println("  Put the hash in config.yaml under auth.api_keys[].hash")
		fmt.Println("  Put the encryption key in config.yaml under database.encryption_key")
		fmt.Println("  Back up the encryption key separately from the database.")
		fmt.Println("  Save the API key — it cannot be recovered.")
		fmt.Println()
		os.Exit(0)
	}

	if *hashKey == "-" {
		fmt.Fprint(os.Stderr, "Enter API key: ")
		key, err := readLine(os.Stdin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: read API key: %v\n", err)
			os.Exit(1)
		}
		*hashKey = key
	}
	if *hashKey != "" {
		if err := config.CheckAPIKeyStrength(*hashKey); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v; generate a key with --setup\n", err)
			os.Exit(1)
		}
		fmt.Println(config.HashAPIKey(*hashKey))
		os.Exit(0)
	}

	if *setupTOTP != "" || *verifyTOTP != "" || *removeTOTP != "" {
		if err := handleTOTPCommands(*configPath, *setupTOTP, *verifyTOTP, *removeTOTP, flag.Args()); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	logger := setupLogger(cfg.Logging)
	logger.Info("starting asura", "version", version, "listen", cfg.Server.Listen)
	os.Exit(serve(cfg, logger))
}

// serve runs the server until a signal and returns the exit status, which is
// not zero when something else ended it.
func serve(cfg *config.Config, logger *slog.Logger) int {
	var failed atomic.Bool
	ctx, cancel := context.WithCancel(context.Background())
	store, err := storage.Open(ctx, storage.Options{
		Driver: cfg.Database.Driver, Path: cfg.Database.Path, DSN: cfg.Database.DSN,
		MaxReadConns: cfg.Database.MaxReadConns, EncryptionKey: cfg.Database.EncryptionKey,
		NotifySubscribers: cfg.Subscriptions.Enabled,
		RuntimeOwner:      true,
		Logger:            logger,
		OnOwnershipLoss: func() {
			logger.Error("database ownership lost; stopping server")
			failed.Store(true)
			cancel()
		},
	})
	if err != nil {
		logger.Error("failed to open database", "error", err)
		cancel()
		return 1
	}
	defer cancel()
	defer store.Close()
	logger.Info("database opened", "driver", cfg.Database.Driver)

	switch {
	case cfg.Database.EncryptionKey == "":
		logger.Warn("encryption at rest is disabled: stored credentials and TOTP secrets are kept in plaintext; set database.encryption_key (asura --setup generates one)")
	case len(cfg.Database.EncryptionKey) < minEncryptionKeyLength:
		logger.Warn("database.encryption_key is short; use a random key of at least 32 characters (asura --setup generates one)")
	default:
		logger.Info("encryption at rest enabled")
	}

	purgeStaleSessionsOnStartup(ctx, store, cfg, logger)

	registry := checker.DefaultRegistry(cfg.Monitor.CommandAllowlist, cfg.Monitor.AllowPrivateTargets)
	registry.Register(&checker.DockerChecker{Sockets: cfg.Monitor.DockerSockets})
	incMgr := incident.NewManager(store, logger)
	pipeline := monitor.NewPipeline(store, registry, incMgr, cfg.Monitor.Workers, cfg.Monitor.AdaptiveIntervals, logger)
	dispatcher := notifier.NewDispatcher(store, logger, cfg.Monitor.AllowPrivateTargets, cfg.Monitor.PrivateSMTPHosts...)

	var subNotifier *notifier.SubscriberNotifier
	if cfg.Subscriptions.Enabled {
		subNotifier = notifier.NewSubscriberNotifier(store, cfg.Subscriptions.SMTP, cfg.ResolvedExternalURL(), logger, cfg.Monitor.AllowPrivateTargets)
		logger.Info("status page subscriptions enabled")
	}

	srv := server.NewServer(cfg, store, pipeline, dispatcher, subNotifier, logger, version)

	escalationRunner := escalation.NewRunner(store, logger)
	heartbeatWatcher := monitor.NewHeartbeatWatcher(store, pipeline, cfg.Monitor.HeartbeatCheckInterval, logger)
	retentionWorker := storage.NewRetentionWorker(store, cfg.Database.RetentionDays, cfg.Database.RequestLogRetentionDays, cfg.Database.RetentionPeriod, logger)

	var wg sync.WaitGroup
	wg.Go(func() { escalationRunner.Start(ctx) })
	wg.Go(func() { pipeline.Run(ctx) })
	wg.Go(func() { heartbeatWatcher.Run(ctx) })
	wg.Go(func() { retentionWorker.Run(ctx) })
	wg.Go(func() { dispatcher.Run(ctx) })
	if subNotifier != nil {
		wg.Go(func() { subNotifier.Run(ctx) })
	}
	wg.Go(func() { forwardLiveUpdates(ctx, pipeline.NotifyChan(), srv.EventBroker()) })
	wg.Go(func() { srv.RequestLogWriter().Run(ctx) })
	wg.Go(func() { runBaselineWorker(ctx, store, logger) })
	wg.Go(func() { runRotationAdvancer(ctx, store, logger) })
	wg.Go(func() { runVacuumWorker(ctx, store, logger) })

	requests := &requestTracker{handler: srv}
	httpServer := startHTTPServer(cfg, requests, logger, func() {
		failed.Store(true)
		cancel()
	})
	// Shutdown does not cancel request contexts, so long-lived SSE streams
	// must be closed explicitly or they hold up graceful shutdown.
	httpServer.RegisterOnShutdown(srv.EventBroker().Close)

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-quit:
		logger.Info("received signal, shutting down", "signal", sig)
	case <-ctx.Done():
	}

	// Drain HTTP first so in-flight requests finish (and their request logs are
	// queued) while the background workers are still running; then stop them.
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer shutdownCancel()

	requests.Stop()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("server shutdown error", "error", err)
		_ = httpServer.Close()
	}
	requests.Wait()
	srv.Close()

	cancel()

	// Never close the database under a worker. Alerts still undelivered stay
	// in the outbox for the next start.
	wg.Wait()
	logger.Info("shutdown complete")
	if failed.Load() {
		return 1
	}
	return 0
}

// forwardLiveUpdates refreshes open dashboards.
func forwardLiveUpdates(ctx context.Context, events <-chan monitor.NotificationEvent, broker *server.EventBroker) {
	for {
		select {
		case <-ctx.Done():
			return
		case event := <-events:
			update := server.SSEEvent{Type: event.EventType, MonitorID: event.MonitorID}
			if event.Incident != nil {
				update.IncidentID = event.Incident.ID
				update.Status = event.Incident.Status
			}
			broker.Broadcast(update)
		}
	}
}

func startHTTPServer(cfg *config.Config, handler http.Handler, logger *slog.Logger, fail func()) *http.Server {
	httpServer := &http.Server{
		Addr:         cfg.Server.Listen,
		Handler:      handler,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
		IdleTimeout:  cfg.Server.IdleTimeout,
	}

	if cfg.Server.TLSCert != "" && cfg.Server.TLSKey != "" {
		httpServer.TLSConfig = &tls.Config{
			MinVersion: tls.VersionTLS12,
		}
		go func() {
			logger.Info("starting HTTPS server", "listen", cfg.Server.Listen)
			if err := httpServer.ListenAndServeTLS(cfg.Server.TLSCert, cfg.Server.TLSKey); err != nil && err != http.ErrServerClosed {
				logger.Error("HTTPS server error", "error", err)
				fail()
			}
		}()
	} else {
		go func() {
			logger.Info("starting HTTP server", "listen", cfg.Server.Listen)
			if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				logger.Error("HTTP server error", "error", err)
				fail()
			}
		}()
	}

	return httpServer
}

func setupLogger(cfg config.LoggingConfig) *slog.Logger {
	level := slog.LevelInfo
	switch strings.ToLower(cfg.Level) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}

	opts := &slog.HandlerOptions{Level: level}

	var handler slog.Handler
	if cfg.Format == "json" {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	} else {
		handler = slog.NewTextHandler(os.Stdout, opts)
	}

	return slog.New(handler)
}

func runBaselineWorker(ctx context.Context, store storage.Store, logger *slog.Logger) {
	recalculate := func() {
		monitors, err := store.GetAllEnabledMonitors(ctx)
		if err != nil {
			logger.Error("baseline: list monitors", "error", err)
			return
		}
		from := time.Now().UTC().AddDate(0, 0, -7)
		for _, mon := range monitors {
			if mon.AnomalySensitivity == "" || mon.AnomalySensitivity == "off" {
				continue
			}
			avg, stddev, count, err := store.GetResponseTimeStats(ctx, mon.ID, from)
			if err != nil {
				logger.Error("baseline: response times", "monitor_id", mon.ID, "error", err)
				continue
			}
			if count < 30 {
				// Slow checks are degraded and do not count, so keeping an old
				// baseline could leave the monitor degraded forever.
				avg, stddev = 0, 0
			}
			if err := store.UpdateBaseline(ctx, mon.ID, avg, stddev); err != nil {
				logger.Error("baseline: update", "monitor_id", mon.ID, "error", err)
			}
		}
	}

	recalculate()

	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			recalculate()
		}
	}
}

func runRotationAdvancer(ctx context.Context, store storage.Store, logger *slog.Logger) {
	advance := func() {
		rotations, err := store.ListOnCallRotations(ctx)
		if err != nil {
			logger.Error("rotation advancer: list", "error", err)
			return
		}
		for _, rot := range rotations {
			if err := store.AdvanceRotation(ctx, rot.ID); err != nil {
				logger.Error("rotation advancer: advance", "id", rot.ID, "error", err)
			}
		}
	}
	advance()
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			advance()
		}
	}
}

func runVacuumWorker(ctx context.Context, store storage.Store, logger *slog.Logger) {
	if err := store.IncrementalVacuum(ctx); err != nil {
		logger.Error("incremental vacuum failed", "error", err)
	}

	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := store.IncrementalVacuum(ctx); err != nil {
				logger.Error("incremental vacuum failed", "error", err)
			}
		}
	}
}

func purgeStaleSessionsOnStartup(ctx context.Context, store storage.Store, cfg *config.Config, logger *slog.Logger) {
	validNames := make([]string, len(cfg.Auth.APIKeys))
	for i, k := range cfg.Auth.APIKeys {
		validNames[i] = k.Name
	}
	deleted, err := store.DeleteSessionsExceptKeyNames(ctx, validNames)
	if err != nil {
		logger.Warn("failed to purge stale sessions", "error", err)
		return
	}
	if deleted > 0 {
		logger.Info("purged sessions for removed API keys", "deleted", deleted)
	}
}
