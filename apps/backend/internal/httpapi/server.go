package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/auth"
	"github.com/JordaoViktor/pulseapi/backend/internal/cache"
	"github.com/JordaoViktor/pulseapi/backend/internal/config"
	"github.com/JordaoViktor/pulseapi/backend/internal/observability"
	"github.com/JordaoViktor/pulseapi/backend/internal/probe"
	"github.com/JordaoViktor/pulseapi/backend/internal/realtime"
	"github.com/JordaoViktor/pulseapi/backend/internal/ssrf"
	"github.com/JordaoViktor/pulseapi/backend/internal/store/postgres"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type Server struct {
	Cfg          *config.Config
	Store        *postgres.Store
	Metrics      *observability.Metrics
	Hub          *realtime.Hub
	Bus          realtime.Bus
	Cache        *cache.Cache
	Policy       *ssrf.Policy
	Prober       *probe.Prober
	LoginLimiter *rateLimiter
	DummyHash    string
	Logger       *slog.Logger
	Router       *gin.Engine
}

func NewServer(cfg *config.Config, store *postgres.Store, metrics *observability.Metrics, hub *realtime.Hub, bus realtime.Bus, cacheClient *cache.Cache, logger *slog.Logger) *Server {
	policy := ssrf.NewPolicy(cfg.DemoAllowedHosts)
	dummyHash, _ := auth.HashPassword("dummy-password-for-timing-only")
	s := &Server{
		Cfg: cfg, Store: store, Metrics: metrics, Hub: hub, Bus: bus, Cache: cacheClient,
		Policy: policy, Prober: probe.New(policy), LoginLimiter: newRateLimiter(), Logger: logger, DummyHash: dummyHash,
	}
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	_ = r.SetTrustedProxies(nil)
	r.Use(s.middlewareRequestID, s.middlewareRecovery, s.middlewareSecurityHeaders, s.middlewareCORS,
		s.middlewareBodyLimit, s.middlewareTracing, s.middlewareAccessLog, s.middlewareMetrics)

	r.GET("/health/live", s.healthLive)
	r.GET("/health/ready", s.healthReady)
	r.GET("/metrics", gin.WrapH(promhttp.Handler()))

	api := r.Group("/api/v1")
	api.Use(s.middlewareCSRF)

	api.POST("/session", s.login)
	api.GET("/session", s.requireAuth, s.getSession)
	api.DELETE("/session", s.requireAuth, s.logout)
	api.GET("/public/status/:slug", s.publicStatus)

	authed := api.Group("")
	authed.Use(s.requireAuth)
	authed.GET("/monitors", s.listMonitors)
	authed.POST("/monitors", s.createMonitor)
	authed.GET("/monitors/:id", s.getMonitor)
	authed.PATCH("/monitors/:id", s.updateMonitor)
	authed.DELETE("/monitors/:id", s.deleteMonitor)
	authed.POST("/monitors/:id/pause", s.pauseMonitor)
	authed.POST("/monitors/:id/resume", s.resumeMonitor)
	authed.POST("/monitors/:id/checks", s.manualCheck)
	authed.GET("/monitors/:id/checks", s.listChecks)
	authed.GET("/monitors/:id/metrics", s.monitorMetrics)
	authed.GET("/overview", s.overview)
	authed.GET("/incidents", s.listIncidents)
	authed.GET("/incidents/:id", s.getIncident)
	authed.GET("/channels", s.listChannels)
	authed.POST("/channels", s.createChannel)
	authed.PATCH("/channels/:id", s.updateChannel)
	authed.DELETE("/channels/:id", s.deleteChannel)
	authed.POST("/channels/:id/test", s.testChannel)
	authed.GET("/deliveries", s.listDeliveries)
	authed.GET("/status-page", s.getStatusPage)
	authed.PATCH("/status-page", s.updateStatusPage)
	authed.GET("/ws", s.websocket)
	s.Router = r
	return s
}

type rateLimiter struct {
	mu     sync.Mutex
	events map[string][]time.Time
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{events: map[string][]time.Time{}}
}

func (l *rateLimiter) allow(key string, limit int, window time.Duration) (bool, time.Duration) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-window)
	arr := l.events[key]
	kept := arr[:0]
	for _, t := range arr {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= limit {
		l.events[key] = kept
		return false, kept[0].Add(window).Sub(now)
	}
	l.events[key] = append(kept, now)
	if len(l.events) > 10000 {
		for k, v := range l.events {
			if len(v) == 0 || !v[len(v)-1].After(cutoff) {
				delete(l.events, k)
			}
		}
	}
	return true, 0
}

func (l *rateLimiter) reset(key string) {
	l.mu.Lock()
	delete(l.events, key)
	l.mu.Unlock()
}

type apiError struct {
	Code      string            `json:"code"`
	Message   string            `json:"message"`
	RequestID string            `json:"request_id"`
	Fields    map[string]string `json:"fields,omitempty"`
}

func requestID(c *gin.Context) string {
	if v, ok := c.Get(ctxRequestID); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func userID(c *gin.Context) string {
	if v, ok := c.Get(ctxUserID); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func respondError(c *gin.Context, status int, code, message string, fields map[string]string) {
	c.AbortWithStatusJSON(status, apiError{Code: code, Message: message, RequestID: requestID(c), Fields: fields})
}

func respondInternal(c *gin.Context, err error, logger *slog.Logger) {
	if logger != nil {
		logger.Error("request failed", "request_id", requestID(c), "error", err)
	}
	respondError(c, http.StatusInternalServerError, "internal_error", "An internal error occurred.", nil)
}

func decodeCursor(raw string) (*time.Time, string, error) {
	if raw == "" {
		return nil, "", nil
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, "", errors.New("invalid cursor")
	}
	parts := strings.SplitN(string(b), "|", 2)
	if len(parts) != 2 {
		return nil, "", errors.New("invalid cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return nil, "", errors.New("invalid cursor")
	}
	if _, err := uuid.Parse(parts[1]); err != nil {
		return nil, "", errors.New("invalid cursor")
	}
	return &t, parts[1], nil
}

func encodeCursor(t time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(t.UTC().Format(time.RFC3339Nano) + "|" + id))
}

func queryLimit(c *gin.Context, def, max int) int {
	n, err := strconv.Atoi(c.Query("limit"))
	if err != nil || n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

func (s *Server) publishEvent(ctx context.Context, ev realtime.Event) {
	if s.Bus != nil {
		pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := s.Bus.Publish(pctx, ev)
		cancel()
		if err == nil {
			return
		}
		if s.Logger != nil {
			s.Logger.Warn("realtime publish failed", "type", ev.Type, "error", err)
		}
	}
	if s.Hub != nil {
		s.Hub.Broadcast(ev)
	}
}
