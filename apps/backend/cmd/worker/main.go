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

	"github.com/JordaoViktor/pulseapi/backend/internal/cache"
	"github.com/JordaoViktor/pulseapi/backend/internal/config"
	"github.com/JordaoViktor/pulseapi/backend/internal/notifications"
	"github.com/JordaoViktor/pulseapi/backend/internal/observability"
	"github.com/JordaoViktor/pulseapi/backend/internal/probe"
	"github.com/JordaoViktor/pulseapi/backend/internal/queue"
	"github.com/JordaoViktor/pulseapi/backend/internal/realtime"
	"github.com/JordaoViktor/pulseapi/backend/internal/ssrf"
	"github.com/JordaoViktor/pulseapi/backend/internal/store/postgres"
	"github.com/JordaoViktor/pulseapi/backend/internal/worker"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type compositeSender struct {
	smtp    *notifications.SMTPSender
	webhook *notifications.WebhookSender
}

func (c *compositeSender) Send(ctx context.Context, channelType string, cfg notifications.ChannelConfig, msg notifications.Message) error {
	if channelType == "smtp" {
		return c.smtp.Send(ctx, channelType, cfg, msg)
	}
	return c.webhook.Send(ctx, channelType, cfg, msg)
}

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

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})).With("service", "worker")
	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	shutdownTracing, err := observability.SetupTracing(rootCtx, cfg.OTELServiceName+"-worker", cfg.OTELEndpoint, cfg.OTELSampleRatio)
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

	metrics := observability.NewMetrics(nil)

	cacheClient, err := cache.New(cfg.RedisURL)
	if err != nil {
		logger.Error("invalid REDIS_URL", "error", err)
		os.Exit(1)
	}
	defer cacheClient.Close()

	var q *queue.RedisQueue
	var bus realtime.Bus
	if cfg.QueueDriver == "redis" {
		q, err = queue.New(cfg.RedisURL)
		if err != nil {
			logger.Error("redis queue setup failed", "error", err)
			os.Exit(1)
		}
		defer q.Close()
		bus = &realtime.RedisBus{Client: q.Client()}
	} else {
		bus = &realtime.PostgresBus{Pool: store.Pool}
	}

	policy := ssrf.NewPolicy(cfg.DemoAllowedHosts)
	w := &worker.Worker{
		Cfg: cfg, Store: store, Metrics: metrics, Bus: bus, Cache: cacheClient, Queue: q,
		Prober: probe.New(policy), Logger: logger, ID: "worker",
		Sender: &compositeSender{
			smtp: &notifications.SMTPSender{Opts: notifications.SMTPOptions{
				Host: cfg.SMTPHost, Port: cfg.SMTPPort, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword, From: cfg.SMTPFrom,
			}},
			webhook: &notifications.WebhookSender{Policy: ssrf.NewPolicy(nil)},
		},
	}

	// Worker metrics and health on an internal address.
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/health/live", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/health/ready", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := store.Ping(ctx); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"not_ready","dependency":"postgres"}`))
			return
		}
		if q != nil {
			if err := q.Ping(ctx); err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"status":"not_ready","dependency":"redis"}`))
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ready"}`))
	})
	metricsServer := &http.Server{Addr: cfg.WorkerMetricsAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := metricsServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("worker metrics server failed", "error", err)
		}
	}()

	logger.Info("worker starting", "concurrency", cfg.WorkerConcurrency, "queue_driver", cfg.QueueDriver)
	if err := w.Run(rootCtx); err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("worker exited", "error", err)
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = metricsServer.Shutdown(shutdownCtx)
}
