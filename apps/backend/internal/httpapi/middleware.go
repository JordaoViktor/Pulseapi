package httpapi

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/auth"
	"github.com/JordaoViktor/pulseapi/backend/internal/observability"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	ctxRequestID      = "request_id"
	ctxUserID         = "user_id"
	ctxUserEmail      = "user_email"
	ctxTraceID        = "trace_id"
	sessionCookieName = "pulseapi_session"
)

func (s *Server) middlewareRequestID(c *gin.Context) {
	id := uuid.NewString()
	c.Set(ctxRequestID, id)
	c.Header("X-Request-ID", id)
	c.Next()
}

func (s *Server) middlewareRecovery(c *gin.Context) {
	defer func() {
		if r := recover(); r != nil {
			if s.Logger != nil {
				s.Logger.Error("panic recovered", "request_id", requestID(c), "panic", r)
			}
			respondError(c, http.StatusInternalServerError, "internal_error", "An internal error occurred.", nil)
		}
	}()
	c.Next()
}

func (s *Server) middlewareSecurityHeaders(c *gin.Context) {
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	c.Next()
}

func (s *Server) middlewareCORS(c *gin.Context) {
	origin := c.GetHeader("Origin")
	if origin != "" && s.Cfg.IsAllowedOrigin(origin) {
		c.Header("Access-Control-Allow-Origin", origin)
		c.Header("Access-Control-Allow-Credentials", "true")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type, X-Requested-With, Traceparent")
		c.Header("Access-Control-Max-Age", "600")
		c.Header("Vary", "Origin")
	}
	if c.Request.Method == http.MethodOptions {
		if origin != "" && !s.Cfg.IsAllowedOrigin(origin) {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		c.AbortWithStatus(http.StatusNoContent)
		return
	}
	c.Next()
}

func (s *Server) middlewareBodyLimit(c *gin.Context) {
	if c.Request.Method == http.MethodPost || c.Request.Method == http.MethodPatch || c.Request.Method == http.MethodPut || c.Request.Method == http.MethodDelete {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	}
	c.Next()
}

func (s *Server) middlewareTracing(c *gin.Context) {
	ctx := observability.ExtractTraceParent(c.Request.Context(), c.GetHeader("Traceparent"))
	route := c.FullPath()
	if route == "" {
		route = c.Request.Method + " " + c.Request.URL.Path
	}
	ctx, span := observability.Span(ctx, route)
	defer span.End()
	if sc := span.SpanContext(); sc.HasTraceID() {
		c.Header("X-Trace-ID", sc.TraceID().String())
		c.Set(ctxTraceID, sc.TraceID().String())
	}
	c.Request = c.Request.WithContext(ctx)
	c.Next()
}

func (s *Server) middlewareAccessLog(c *gin.Context) {
	start := time.Now()
	c.Next()
	if s.Logger == nil {
		return
	}
	path := c.Request.URL.Path
	if path == "/metrics" || path == "/health/live" {
		return
	}
	route := c.FullPath()
	if route == "" {
		route = "unmatched"
	}
	attrs := []any{
		"method", c.Request.Method, "route", route, "path", path, "status", c.Writer.Status(),
		"duration_ms", time.Since(start).Milliseconds(), "request_id", requestID(c),
	}
	if tid, ok := c.Get(ctxTraceID); ok {
		attrs = append(attrs, "trace_id", tid)
	}
	if v, ok := c.Get(ctxUserID); ok {
		attrs = append(attrs, "user_id", v)
	}
	s.Logger.Log(c.Request.Context(), slog.LevelInfo, "http_request", attrs...)
}

func (s *Server) middlewareMetrics(c *gin.Context) {
	start := time.Now()
	c.Next()
	if c.Request.URL.Path == "/metrics" {
		return
	}
	route := c.FullPath()
	if route == "" {
		route = "unmatched"
	}
	method := c.Request.Method
	status := c.Writer.Status()
	if s.Metrics != nil {
		s.Metrics.HTTPRequests.WithLabelValues(route, method, observability.StatusClassFor(status)).Inc()
		s.Metrics.HTTPDuration.WithLabelValues(route, method).Observe(time.Since(start).Seconds())
	}
}

func (s *Server) middlewareCSRF(c *gin.Context) {
	switch c.Request.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		c.Next()
		return
	}
	if c.GetHeader("X-Requested-With") == "pulseapi" {
		c.Next()
		return
	}
	if origin := c.GetHeader("Origin"); origin != "" && s.Cfg.IsAllowedOrigin(origin) {
		c.Next()
		return
	}
	respondError(c, http.StatusForbidden, "csrf_rejected", "Mutation requests require an allowed Origin or the X-Requested-With header.", nil)
}

func (s *Server) requireAuth(c *gin.Context) {
	raw, err := c.Cookie(sessionCookieName)
	if err != nil || raw == "" {
		respondError(c, http.StatusUnauthorized, "unauthenticated", "Authentication required.", nil)
		return
	}
	uid, email, err := s.Store.GetSessionUser(c.Request.Context(), auth.HashToken(raw), time.Now().UTC())
	if err != nil {
		s.clearSessionCookie(c)
		respondError(c, http.StatusUnauthorized, "unauthenticated", "Session is invalid or expired.", nil)
		return
	}
	c.Set(ctxUserID, uid)
	c.Set(ctxUserEmail, email)
	c.Next()
}

func (s *Server) setSessionCookie(c *gin.Context, raw string, expires time.Time) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     sessionCookieName,
		Value:    raw,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.Cfg.SecureCookies(),
		SameSite: http.SameSiteLaxMode,
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
	})
}

func (s *Server) clearSessionCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: sessionCookieName, Value: "", Path: "/", HttpOnly: true, Secure: s.Cfg.SecureCookies(),
		SameSite: http.SameSiteLaxMode, Expires: time.Unix(0, 0), MaxAge: -1,
	})
}
