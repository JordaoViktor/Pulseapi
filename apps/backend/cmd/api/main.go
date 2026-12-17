package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/auth"
	"github.com/JordaoViktor/pulseapi/backend/internal/cache"
	"github.com/JordaoViktor/pulseapi/backend/internal/config"
	"github.com/JordaoViktor/pulseapi/backend/internal/httpapi"
	"github.com/JordaoViktor/pulseapi/backend/internal/observability"
	"github.com/JordaoViktor/pulseapi/backend/internal/realtime"
	"github.com/JordaoViktor/pulseapi/backend/internal/store/postgres"
)

func main() {
	checkConfig := flag.Bool("check-config", false, "validate configuration and exit")
	flag.Parse()

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}
	if *checkConfig {
		fmt.Println("config ok")
		return
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})).With("service", "api")
	slog.SetDefault(logger)

	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	shutdownTracing, err := observability.SetupTracing(rootCtx, cfg.OTELServiceName+"-api", cfg.OTELEndpoint, cfg.OTELSampleRatio)
	if err != nil {
		logger.Warn("tracing setup failed; continuing without trace export", "error", err)
		shutdownTracing = func(context.Context) error { return nil }
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = shutdownTracing(ctx)
	}()

	store, err := postgres.Open(rootCtx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer store.Close()
	if err := ensureAdmin(rootCtx, cfg, store, logger); err != nil {
		logger.Error("admin bootstrap failed", "error", err)
		os.Exit(1)
	}

	cacheClient, err := cache.New(cfg.RedisURL)
	if err != nil {
		logger.Error("invalid REDIS_URL", "error", err)
		os.Exit(1)
	}
	defer cacheClient.Close()

	metrics := observability.NewMetrics(nil)
	hub := realtime.NewHub(logger)

	var bus realtime.Bus
	if cfg.QueueDriver == "redis" {
		if cacheClient.Client == nil {
			logger.Error("QUEUE_DRIVER=redis requires REDIS_URL")
			os.Exit(1)
		}
		bus = &realtime.RedisBus{Client: cacheClient.Client}
	} else {
		bus = &realtime.PostgresBus{Pool: store.Pool}
	}
	server := httpapi.NewServer(cfg, store, metrics, hub, bus, cacheClient, logger)

	go func() {
		if err := bus.Run(rootCtx, hub.Broadcast); err != nil && !errors.Is(err, context.Canceled) {
			logger.Warn("realtime bus stopped", "error", err)
		}
	}()

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           server.Router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      0, // WebSocket connections are long-lived
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		logger.Info("api listening", "addr", cfg.HTTPAddr, "env", cfg.AppEnv, "queue_driver", cfg.QueueDriver)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-rootCtx.Done():
		logger.Info("shutdown requested")
	case err := <-errCh:
		logger.Error("http server failed", "error", err)
		stop()
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
}

func ensureAdmin(ctx context.Context, cfg *config.Config, store *postgres.Store, logger *slog.Logger) error {
	_, err := store.GetUserByEmail(ctx, cfg.AdminEmail)
	if err == nil {
		return nil
	}
	if !errors.Is(err, postgres.ErrNotFound) {
		return err
	}
	hash, err := auth.HashPassword(cfg.AdminPassword)
	if err != nil {
		return err
	}
	created, err := store.BootstrapAdmin(ctx, cfg.AdminEmail, hash)
	if err != nil {
		return err
	}
	if created {
		logger.Info("bootstrapped owner account", "email", cfg.AdminEmail)
	}
	return nil
}
