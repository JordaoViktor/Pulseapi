package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/domain"
	"github.com/JordaoViktor/pulseapi/backend/internal/observability"
	"github.com/JordaoViktor/pulseapi/backend/internal/realtime"
	"github.com/JordaoViktor/pulseapi/backend/internal/ssrf"
	"github.com/JordaoViktor/pulseapi/backend/internal/store/postgres"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const manualCheckCooldown = 10 * time.Second

type monitorRequest struct {
	Name              *string   `json:"name"`
	URL               *string   `json:"url"`
	Method            *string   `json:"method"`
	IntervalSeconds   *int      `json:"interval_seconds"`
	TimeoutMs         *int      `json:"timeout_ms"`
	ExpectedStatusMin *int      `json:"expected_status_min"`
	ExpectedStatusMax *int      `json:"expected_status_max"`
	FailureThreshold  *int      `json:"failure_threshold"`
	RecoveryThreshold *int      `json:"recovery_threshold"`
	TLSWarnDays       *int      `json:"tls_warn_days"`
	FollowRedirects   *bool     `json:"follow_redirects"`
	ChannelIDs        *[]string `json:"channel_ids"`
}

func isUUID(s string) bool {
	_, err := uuid.Parse(s)
	return err == nil
}

func (s *Server) validateMonitorURL(ctx context.Context, raw string) (string, error) {
	target, err := s.Policy.ValidateURL(ctx, strings.TrimSpace(raw))
	if err != nil {
		if errors.Is(err, ssrf.ErrRejected) {
			return "", errors.New(strings.TrimPrefix(err.Error(), "target rejected by SSRF policy: "))
		}
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) {
			return "", errors.New("URL host could not be resolved")
		}
		return "", errors.New("URL is invalid")
	}
	return target.URL.String(), nil
}

func (s *Server) validateChannelIDs(ctx context.Context, ids []string) ([]string, error) {
	out := make([]string, 0, len(ids))
	seen := map[string]struct{}{}
	for _, id := range ids {
		if !isUUID(id) {
			return nil, fmt.Errorf("unknown channel %q", id)
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		if _, err := s.Store.GetChannel(ctx, id); err != nil {
			if errors.Is(err, postgres.ErrNotFound) {
				return nil, fmt.Errorf("unknown channel %q", id)
			}
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}

// buildMonitor merges request fields into base (or defaults for create) and validates.
func (s *Server) buildMonitor(ctx context.Context, base *domain.Monitor, req monitorRequest, create bool) (*domain.Monitor, []string, map[string]string, error) {
	m := base
	now := time.Now().UTC()
	if create {
		m = &domain.Monitor{
			Name: "", URL: "", Method: "GET", IntervalSeconds: 60, TimeoutMs: 10000,
			ExpectedStatusMin: 200, ExpectedStatusMax: 299, Enabled: true, NextCheckAt: now,
			State: domain.StatePending, FailureThreshold: 3, RecoveryThreshold: 2,
			TLSWarnDays: 14, FollowRedirects: false, CreatedAt: now, UpdatedAt: now,
		}
	}
	fields := map[string]string{}
	if req.Name != nil {
		m.Name = strings.TrimSpace(*req.Name)
	}
	if req.URL != nil {
		m.URL = strings.TrimSpace(*req.URL)
	}
	if req.Method != nil {
		m.Method = strings.ToUpper(strings.TrimSpace(*req.Method))
	}
	if req.IntervalSeconds != nil {
		m.IntervalSeconds = *req.IntervalSeconds
	}
	if req.TimeoutMs != nil {
		m.TimeoutMs = *req.TimeoutMs
	}
	if req.ExpectedStatusMin != nil {
		m.ExpectedStatusMin = *req.ExpectedStatusMin
	}
	if req.ExpectedStatusMax != nil {
		m.ExpectedStatusMax = *req.ExpectedStatusMax
	}
	if req.FailureThreshold != nil {
		m.FailureThreshold = *req.FailureThreshold
	}
	if req.RecoveryThreshold != nil {
		m.RecoveryThreshold = *req.RecoveryThreshold
	}
	if req.TLSWarnDays != nil {
		m.TLSWarnDays = *req.TLSWarnDays
	}
	if req.FollowRedirects != nil {
		m.FollowRedirects = *req.FollowRedirects
	}

	if m.Name == "" || len(m.Name) > 120 {
		fields["name"] = "name is required and must be at most 120 characters"
	}
	for _, r := range m.Name {
		if r < 0x20 || r == 0x7f {
			fields["name"] = "name contains disallowed control characters"
			break
		}
	}
	if m.URL == "" {
		fields["url"] = "url is required"
	} else if canonical, err := s.validateMonitorURL(ctx, m.URL); err != nil {
		fields["url"] = err.Error()
	} else {
		m.URL = canonical
	}
	if m.Method != "GET" && m.Method != "HEAD" {
		fields["method"] = "method must be GET or HEAD"
	}
	minInterval := s.Cfg.MinIntervalSeconds()
	if m.IntervalSeconds < minInterval || m.IntervalSeconds > 86400 {
		fields["interval_seconds"] = fmt.Sprintf("interval_seconds must be between %d and 86400", minInterval)
	}
	if m.TimeoutMs < 100 || m.TimeoutMs > 120000 || (m.IntervalSeconds > 0 && m.TimeoutMs >= m.IntervalSeconds*1000) {
		fields["timeout_ms"] = "timeout_ms must be at least 100ms and less than interval_seconds*1000"
	}
	if m.ExpectedStatusMin < 100 || m.ExpectedStatusMin > 599 || m.ExpectedStatusMax < 100 || m.ExpectedStatusMax > 599 {
		fields["expected_status_min"] = "expected status range must be between 100 and 599"
	} else if m.ExpectedStatusMin > m.ExpectedStatusMax {
		fields["expected_status_min"] = "expected_status_min must be <= expected_status_max"
	}
	if m.FailureThreshold < 1 || m.FailureThreshold > 100 {
		fields["failure_threshold"] = "failure_threshold must be between 1 and 100"
	}
	if m.RecoveryThreshold < 1 || m.RecoveryThreshold > 100 {
		fields["recovery_threshold"] = "recovery_threshold must be between 1 and 100"
	}
	if m.TLSWarnDays < 0 || m.TLSWarnDays > 365 {
		fields["tls_warn_days"] = "tls_warn_days must be between 0 and 365"
	}

	channelIDs := []string{}
	if create {
		if req.ChannelIDs != nil {
			channelIDs = *req.ChannelIDs
		}
	} else {
		channelIDs = append([]string{}, base.ChannelIDs...)
		if req.ChannelIDs != nil {
			channelIDs = *req.ChannelIDs
		}
	}
	cleanChannels, err := s.validateChannelIDs(ctx, channelIDs)
	if err != nil {
		fields["channel_ids"] = err.Error()
	} else {
		channelIDs = cleanChannels
	}
	if len(fields) > 0 {
		return nil, nil, fields, nil
	}
	return m, channelIDs, nil, nil
}

func (s *Server) listMonitors(c *gin.Context) {
	state := c.Query("state")
	if state != "" {
		switch state {
		case domain.StatePending, domain.StateOperational, domain.StateDegraded, domain.StateDown, domain.StatePaused:
		default:
			respondError(c, http.StatusUnprocessableEntity, "validation_error", "Invalid state filter.", map[string]string{"state": "unknown state"})
			return
		}
	}
	items, err := s.Store.ListMonitors(c.Request.Context(), c.Query("search"), state)
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	if items == nil {
		items = []domain.Monitor{}
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "count": len(items)})
}

func (s *Server) createMonitor(c *gin.Context) {
	var req monitorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON.", nil)
		return
	}
	m, channelIDs, fields, err := s.buildMonitor(c.Request.Context(), nil, req, true)
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	if len(fields) > 0 {
		respondError(c, http.StatusUnprocessableEntity, "validation_error", "Validation failed.", fields)
		return
	}
	if err := s.Store.CreateMonitor(c.Request.Context(), m, channelIDs); err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	s.invalidateListCache(c.Request.Context(), m.ID)
	s.publishEvent(c.Request.Context(), realtime.NewEvent("monitor.updated", m.ID, map[string]any{
		"state": m.State, "enabled": m.Enabled, "config_version": m.ConfigVersion, "name": m.Name, "created": true,
	}))
	c.JSON(http.StatusCreated, m)
}

func (s *Server) getMonitor(c *gin.Context) {
	id := c.Param("id")
	if !isUUID(id) {
		respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
		return
	}
	m, err := s.Store.GetMonitor(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
			return
		}
		respondInternal(c, err, s.Logger)
		return
	}
	c.JSON(http.StatusOK, m)
}

func (s *Server) updateMonitor(c *gin.Context) {
	id := c.Param("id")
	if !isUUID(id) {
		respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
		return
	}
	current, err := s.Store.GetMonitor(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
			return
		}
		respondInternal(c, err, s.Logger)
		return
	}
	var req monitorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON.", nil)
		return
	}
	copyMon := *current
	m, channelIDs, fields, err := s.buildMonitor(c.Request.Context(), &copyMon, req, false)
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	if len(fields) > 0 {
		respondError(c, http.StatusUnprocessableEntity, "validation_error", "Validation failed.", fields)
		return
	}
	major := m.URL != current.URL || m.Method != current.Method || m.IntervalSeconds != current.IntervalSeconds ||
		m.TimeoutMs != current.TimeoutMs || m.ExpectedStatusMin != current.ExpectedStatusMin ||
		m.ExpectedStatusMax != current.ExpectedStatusMax || m.FollowRedirects != current.FollowRedirects
	updated, err := s.Store.UpdateMonitor(c.Request.Context(), m, major, channelIDs, time.Now().UTC())
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
			return
		}
		respondInternal(c, err, s.Logger)
		return
	}
	s.invalidateListCache(c.Request.Context(), id)
	s.publishEvent(c.Request.Context(), realtime.NewEvent("monitor.updated", id, map[string]any{
		"state": updated.State, "enabled": updated.Enabled, "config_version": updated.ConfigVersion, "name": updated.Name,
	}))
	c.JSON(http.StatusOK, updated)
}

func (s *Server) deleteMonitor(c *gin.Context) {
	id := c.Param("id")
	if !isUUID(id) {
		respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
		return
	}
	if err := s.Store.DeleteMonitor(c.Request.Context(), id); err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
			return
		}
		respondInternal(c, err, s.Logger)
		return
	}
	s.invalidateListCache(c.Request.Context(), id)
	s.publishEvent(c.Request.Context(), realtime.NewEvent("monitor.updated", id, map[string]any{"deleted": true}))
	c.Status(http.StatusNoContent)
}

func (s *Server) pauseMonitor(c *gin.Context) {
	id := c.Param("id")
	if !isUUID(id) {
		respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
		return
	}
	m, inc, err := s.Store.PauseMonitor(c.Request.Context(), id, time.Now().UTC())
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
			return
		}
		respondInternal(c, err, s.Logger)
		return
	}
	s.invalidateListCache(c.Request.Context(), id)
	s.publishEvent(c.Request.Context(), realtime.NewEvent("monitor.updated", id, map[string]any{
		"state": m.State, "enabled": m.Enabled, "config_version": m.ConfigVersion, "name": m.Name,
	}))
	if inc != nil {
		if s.Metrics != nil {
			s.Metrics.IncidentTransitions.WithLabelValues("paused").Inc()
		}
		s.publishEvent(c.Request.Context(), realtime.NewEvent("incident.resolved", id, map[string]any{
			"incident_id": inc.ID, "resolution_reason": "paused", "resolved_at": inc.ResolvedAt,
		}))
	}
	c.JSON(http.StatusOK, m)
}

func (s *Server) resumeMonitor(c *gin.Context) {
	id := c.Param("id")
	if !isUUID(id) {
		respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
		return
	}
	m, err := s.Store.ResumeMonitor(c.Request.Context(), id, time.Now().UTC())
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
			return
		}
		respondInternal(c, err, s.Logger)
		return
	}
	s.invalidateListCache(c.Request.Context(), id)
	s.publishEvent(c.Request.Context(), realtime.NewEvent("monitor.updated", id, map[string]any{
		"state": m.State, "enabled": m.Enabled, "config_version": m.ConfigVersion, "name": m.Name,
	}))
	c.JSON(http.StatusOK, m)
}

func (s *Server) manualCheck(c *gin.Context) {
	id := c.Param("id")
	if !isUUID(id) {
		respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
		return
	}
	traceParent := c.GetHeader("Traceparent")
	if traceParent == "" {
		traceParent = observability.InjectTraceParent(c.Request.Context())
	}
	jobID, retryAfter, err := s.Store.CreateManualJob(c.Request.Context(), id, time.Now().UTC(), manualCheckCooldown, traceParent)
	if err != nil {
		switch {
		case errors.Is(err, postgres.ErrNotFound):
			respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
		case errors.Is(err, postgres.ErrMonitorPaused):
			respondError(c, http.StatusConflict, "monitor_paused", "The monitor is paused.", nil)
		case errors.Is(err, postgres.ErrRateLimited):
			c.Header("Retry-After", itoaSeconds(retryAfter))
			respondError(c, http.StatusTooManyRequests, "rate_limited", "A manual check was requested recently. Try again shortly.", nil)
		default:
			respondInternal(c, err, s.Logger)
		}
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"job_id": jobID, "status": "queued"})
}

func (s *Server) listChecks(c *gin.Context) {
	id := c.Param("id")
	if !isUUID(id) {
		respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
		return
	}
	if _, err := s.Store.GetMonitor(c.Request.Context(), id); err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
			return
		}
		respondInternal(c, err, s.Logger)
		return
	}
	cursorTime, cursorID, err := decodeCursor(c.Query("cursor"))
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid_cursor", "Invalid pagination cursor.", nil)
		return
	}
	limit := queryLimit(c, 50, 100)
	items, hasMore, err := s.Store.ListResults(c.Request.Context(), id, limit, cursorTime, cursorID)
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	if items == nil {
		items = []domain.CheckResult{}
	}
	var next string
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		next = encodeCursor(last.ScheduledAt, last.ID)
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "next_cursor": next})
}

func (s *Server) invalidateListCache(ctx context.Context, monitorID string) {
	if s.Cache == nil {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if monitorID != "" {
		s.Cache.DeletePattern(cctx, "pulseapi:cache:metrics:"+monitorID+":*")
	}
	s.Cache.DeletePattern(cctx, "pulseapi:cache:overview:*")
}
