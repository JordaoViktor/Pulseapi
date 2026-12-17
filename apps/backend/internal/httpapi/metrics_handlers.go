package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/cache"
	"github.com/JordaoViktor/pulseapi/backend/internal/domain"
	"github.com/JordaoViktor/pulseapi/backend/internal/metrics"
	"github.com/JordaoViktor/pulseapi/backend/internal/store/postgres"
	"github.com/gin-gonic/gin"
)

type monitorMetricsResponse struct {
	metrics.Metrics
	MonitorID       string     `json:"monitor_id"`
	MonitorState    string     `json:"monitor_state"`
	IntervalSeconds int        `json:"interval_seconds"`
	TLSNotAfter     *time.Time `json:"tls_not_after,omitempty"`
	LastCheckedAt   *time.Time `json:"last_checked_at,omitempty"`
	ManualExcluded  bool       `json:"manual_excluded"`
}

func (s *Server) monitorMetrics(c *gin.Context) {
	id := c.Param("id")
	if !isUUID(id) {
		respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
		return
	}
	monitor, err := s.Store.GetMonitor(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			respondError(c, http.StatusNotFound, "not_found", "Monitor not found.", nil)
			return
		}
		respondInternal(c, err, s.Logger)
		return
	}
	windowKey := c.DefaultQuery("window", "24h")
	w, err := metrics.ParseWindow(windowKey)
	if err != nil {
		respondError(c, http.StatusUnprocessableEntity, "validation_error", "Invalid time window.", map[string]string{"window": "window must be one of 1h, 24h, 7d, 30d"})
		return
	}
	now := time.Now().UTC()
	cacheKey := cache.MetricsKey(id, w.Key, monitor.ConfigVersion)
	var resp monitorMetricsResponse
	if s.Cache.GetJSON(c.Request.Context(), cacheKey, &resp) {
		c.JSON(http.StatusOK, resp)
		return
	}
	samples, err := s.Store.GetSamples(c.Request.Context(), id, now.Add(-w.Duration), domain.SourceScheduled)
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	m := metrics.Aggregate(samples, w, now)
	metrics.SetCoverage(&m, metrics.ExpectedChecks(monitor.CreatedAt, now, w, monitor.IntervalSeconds))
	resp = monitorMetricsResponse{
		Metrics: m, MonitorID: monitor.ID, MonitorState: monitor.State, IntervalSeconds: monitor.IntervalSeconds,
		TLSNotAfter: monitor.TLSNotAfter, LastCheckedAt: monitor.LastCheckedAt, ManualExcluded: true,
	}
	_ = s.Cache.SetJSON(c.Request.Context(), cacheKey, resp)
	c.JSON(http.StatusOK, resp)
}

type overviewCounts struct {
	Total   int            `json:"total"`
	ByState map[string]int `json:"by_state"`
}

type overviewResponse struct {
	metrics.Metrics
	Counts          overviewCounts          `json:"counts"`
	EnabledMonitors int                     `json:"enabled_monitors"`
	ActiveIncidents int                     `json:"active_incidents"`
	RecentIncidents []incidentView          `json:"recent_incidents"`
	RecentEvents    []postgres.RecentResult `json:"recent_events"`
}

func (s *Server) overview(c *gin.Context) {
	windowKey := c.DefaultQuery("window", "24h")
	w, err := metrics.ParseWindow(windowKey)
	if err != nil {
		respondError(c, http.StatusUnprocessableEntity, "validation_error", "Invalid time window.", map[string]string{"window": "window must be one of 1h, 24h, 7d, 30d"})
		return
	}
	now := time.Now().UTC()
	cacheKey := cache.OverviewKey(w.Key)
	var resp overviewResponse
	if s.Cache.GetJSON(c.Request.Context(), cacheKey, &resp) {
		c.JSON(http.StatusOK, resp)
		return
	}
	monitors, err := s.Store.ListMonitors(c.Request.Context(), "", "")
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	samples, err := s.Store.GetAllScheduledSamples(c.Request.Context(), now.Add(-w.Duration))
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	m := metrics.Aggregate(samples, w, now)
	counts := overviewCounts{Total: len(monitors), ByState: map[string]int{}}
	expected := 0
	enabled := 0
	for _, mon := range monitors {
		counts.ByState[mon.State]++
		if mon.Enabled {
			enabled++
		}
		if mon.State != domain.StatePaused && mon.Enabled {
			expected += metrics.ExpectedChecks(mon.CreatedAt, now, w, mon.IntervalSeconds)
		}
	}
	metrics.SetCoverage(&m, expected)
	active, err := s.Store.CountOpenIncidents(c.Request.Context())
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	recentInc, _, err := s.Store.ListIncidents(c.Request.Context(), postgres.IncidentFilter{State: "open", Limit: 5})
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	recentEvents, err := s.Store.ListRecentResults(c.Request.Context(), 15)
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	views := make([]incidentView, 0, len(recentInc))
	for _, inc := range recentInc {
		views = append(views, toIncidentView(inc))
	}
	resp = overviewResponse{
		Metrics: m, Counts: counts, EnabledMonitors: enabled, ActiveIncidents: active,
		RecentIncidents: views, RecentEvents: recentEvents,
	}
	if resp.RecentEvents == nil {
		resp.RecentEvents = []postgres.RecentResult{}
	}
	_ = s.Cache.SetJSON(c.Request.Context(), cacheKey, resp)
	c.JSON(http.StatusOK, resp)
}
