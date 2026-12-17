package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"
)

func main() {
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":9100"
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "demo-targets")
	var mode atomic.Value
	mode.Store("healthy")

	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{
			"service":   "pulseapi-demo-targets",
			"warning":   "synthetic demo target; never expose in production",
			"endpoints": []string{"/healthy", "/slow", "/controllable", "/control?mode=healthy|503|slow|timeout"},
		})
	})
	mux.HandleFunc("/healthy", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"status": "ok"})
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(1500 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		writeJSON(w, 200, map[string]any{"status": "ok", "note": "deliberately slow"})
	})
	mux.HandleFunc("/controllable", func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load().(string) {
		case "503":
			writeJSON(w, 503, map[string]any{"status": "unavailable", "mode": "503"})
		case "slow":
			select {
			case <-time.After(1500 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
			writeJSON(w, 200, map[string]any{"status": "ok", "mode": "slow"})
		case "timeout":
			select {
			case <-time.After(20 * time.Second):
			case <-r.Context().Done():
				return
			}
			writeJSON(w, 200, map[string]any{"status": "ok", "mode": "timeout"})
		default:
			writeJSON(w, 200, map[string]any{"status": "ok", "mode": "healthy"})
		}
	})
	mux.HandleFunc("/control", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Query().Get("mode") != "" {
			m := r.URL.Query().Get("mode")
			switch m {
			case "healthy", "503", "slow", "timeout":
				mode.Store(m)
			default:
				writeJSON(w, 422, map[string]any{"error": "mode must be healthy, 503, slow or timeout"})
				return
			}
		}
		writeJSON(w, 200, map[string]any{"mode": mode.Load()})
	})
	mux.HandleFunc("/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"mode": mode.Load()})
	})

	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	logger.Info("demo targets listening (synthetic data only)", "addr", addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "server error: %v\n", err)
		os.Exit(1)
	}
}
