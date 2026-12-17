package httpapi

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/domain"
	"github.com/JordaoViktor/pulseapi/backend/internal/metrics"
	"github.com/JordaoViktor/pulseapi/backend/internal/store/postgres"
	"github.com/gin-gonic/gin"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{2,48}$`)

type statusMonitorInput struct {
	MonitorID string `json:"monitor_id"`
	Label     string `json:"label"`
}

type statusPageRequest struct {
	Slug     *string               `json:"slug"`
	Title    *string               `json:"title"`
	Enabled  *bool                 `json:"enabled"`
	Monitors *[]statusMonitorInput `json:"monitors"`
}

type statusPageView struct {
	Slug      string               `json:"slug"`
	Title     string               `json:"title"`
	Enabled   bool                 `json:"enabled"`
	Monitors  []statusMonitorInput `json:"monitors"`
	UpdatedAt *time.Time           `json:"updated_at,omitempty"`
}

func (s *Server) getStatusPage(c *gin.Context) {
	page, err := s.Store.GetStatusPage(c.Request.Context())
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			c.JSON(http.StatusOK, statusPageView{Slug: "", Title: "Service Status", Enabled: false, Monitors: []statusMonitorInput{}})
			return
		}
		respondInternal(c, err, s.Logger)
		return
	}
	view := statusPageView{Slug: page.Slug, Title: page.Title, Enabled: page.Enabled, Monitors: []statusMonitorInput{}}
	for _, m := range page.Monitors {
		view.Monitors = append(view.Monitors, statusMonitorInput{MonitorID: m.MonitorID, Label: m.Label})
	}
	t := page.UpdatedAt
	view.UpdatedAt = &t
	c.JSON(http.StatusOK, view)
}

func (s *Server) updateStatusPage(c *gin.Context) {
	var req statusPageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON.", nil)
		return
	}
	existing, err := s.Store.GetStatusPage(c.Request.Context())
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		respondInternal(c, err, s.Logger)
		return
	}
	page := postgres.StatusPage{Slug: "", Title: "Service Status", Enabled: false}
	if existing != nil {
		page.Slug, page.Title, page.Enabled = existing.Slug, existing.Title, existing.Enabled
		for _, m := range existing.Monitors {
			page.Monitors = append(page.Monitors, postgres.StatusMonitor{MonitorID: m.MonitorID, Label: m.Label})
		}
	}
	if req.Slug != nil {
		page.Slug = strings.ToLower(strings.TrimSpace(*req.Slug))
	}
	if req.Title != nil {
		page.Title = strings.TrimSpace(*req.Title)
	}
	if req.Enabled != nil {
		page.Enabled = *req.Enabled
	}
	fields := map[string]string{}
	if !slugPattern.MatchString(page.Slug) {
		fields["slug"] = "slug must be 3-49 lowercase letters, digits or hyphens and start with a letter or digit"
	}
	if page.Title == "" || len(page.Title) > 120 {
		fields["title"] = "title is required and at most 120 characters"
	}
	if req.Monitors != nil {
		inputs := *req.Monitors
		if len(inputs) > 100 {
			fields["monitors"] = "at most 100 monitors may be published"
		}
		seen := map[string]struct{}{}
		clean := make([]postgres.StatusMonitor, 0, len(inputs))
		for _, in := range inputs {
			label := strings.TrimSpace(in.Label)
			if label == "" || len(label) > 80 {
				fields["monitors"] = "each published monitor needs a label of 1-80 characters"
				break
			}
			for _, r := range label {
				if r < 0x20 || r == 0x7f {
					fields["monitors"] = "labels must not contain control characters"
					break
				}
			}
			if !isUUID(in.MonitorID) {
				fields["monitors"] = "published monitor IDs must be valid"
				break
			}
			if _, dup := seen[in.MonitorID]; dup {
				fields["monitors"] = "duplicate monitor in publication list"
				break
			}
			if _, err := s.Store.GetMonitor(c.Request.Context(), in.MonitorID); err != nil {
				if errors.Is(err, postgres.ErrNotFound) {
					fields["monitors"] = "unknown monitor in publication list"
					break
				}
				respondInternal(c, err, s.Logger)
				return
			}
			seen[in.MonitorID] = struct{}{}
			clean = append(clean, postgres.StatusMonitor{MonitorID: in.MonitorID, Label: label})
		}
		page.Monitors = clean
	}
	if len(fields) > 0 {
		respondError(c, http.StatusUnprocessableEntity, "validation_error", "Validation failed.", fields)
		return
	}
	now := time.Now().UTC()
	if err := s.Store.UpsertStatusPage(c.Request.Context(), &page, now); err != nil {
		if errors.Is(err, postgres.ErrConflict) {
			respondError(c, http.StatusConflict, "slug_conflict", "That status page slug is already in use.", map[string]string{"slug": "already in use"})
			return
		}
		respondInternal(c, err, s.Logger)
		return
	}
	view := statusPageView{Slug: page.Slug, Title: page.Title, Enabled: page.Enabled, Monitors: []statusMonitorInput{}, UpdatedAt: &now}
	for _, m := range page.Monitors {
		view.Monitors = append(view.Monitors, statusMonitorInput{MonitorID: m.MonitorID, Label: m.Label})
	}
	c.JSON(http.StatusOK, view)
}

type publicStatusResponse struct {
	Slug        string                       `json:"slug"`
	Title       string                       `json:"title"`
	GeneratedAt time.Time                    `json:"generated_at"`
	Window      string                       `json:"window"`
	Monitors    []domain.PublicMonitorStatus `json:"monitors"`
	Incidents   []domain.PublicIncident      `json:"incidents"`
}

func (s *Server) publicStatus(c *gin.Context) {
	slug := strings.ToLower(c.Param("slug"))
	if !slugPattern.MatchString(slug) {
		respondError(c, http.StatusNotFound, "not_found", "Status page not found.", nil)
		return
	}
	page, err := s.Store.GetPublicStatusPageBySlug(c.Request.Context(), slug)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			respondError(c, http.StatusNotFound, "not_found", "Status page not found.", nil)
			return
		}
		respondInternal(c, err, s.Logger)
		return
	}
	now := time.Now().UTC()
	window, _ := metrics.ParseWindow("24h")
	from := now.Add(-window.Duration)
	resp := publicStatusResponse{
		Slug: page.Slug, Title: page.Title, GeneratedAt: now, Window: "24h",
		Monitors: []domain.PublicMonitorStatus{}, Incidents: []domain.PublicIncident{},
	}
	labels := map[string]string{}
	monitorIDs := make([]string, 0, len(page.Monitors))
	for _, pm := range page.Monitors {
		mon, err := s.Store.GetMonitor(c.Request.Context(), pm.MonitorID)
		if err != nil {
			continue
		}
		labels[mon.ID] = pm.Label
		monitorIDs = append(monitorIDs, mon.ID)
		samples, err := s.Store.GetSamples(c.Request.Context(), mon.ID, from, domain.SourceScheduled)
		if err != nil {
			respondInternal(c, err, s.Logger)
			return
		}
		m := metrics.Aggregate(samples, window, now)
		metrics.SetCoverage(&m, metrics.ExpectedChecks(mon.CreatedAt, now, window, mon.IntervalSeconds))
		pmStatus := domain.PublicMonitorStatus{
			Label: pm.Label, State: mon.State, Availability: m.Availability,
			LatencyP50Ms: m.LatencyP50Ms, LastCheckedAt: mon.LastCheckedAt,
			UptimeBuckets: make([]domain.PublicBucket, 0, len(m.Buckets)),
		}
		for _, b := range m.Buckets {
			pmStatus.UptimeBuckets = append(pmStatus.UptimeBuckets, domain.PublicBucket{
				Start: b.Start, State: bucketState(b), Availability: b.Availability,
			})
		}
		resp.Monitors = append(resp.Monitors, pmStatus)
	}
	incidents, err := s.Store.GetPublicIncidents(c.Request.Context(), monitorIDs, now.AddDate(0, 0, -30), 20)
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	for _, inc := range incidents {
		label := labels[inc.MonitorID]
		if label == "" {
			continue
		}
		summary := "Ongoing"
		if inc.ResolvedAt != nil {
			if inc.ResolutionReason != nil && *inc.ResolutionReason == "recovered" {
				summary = "Recovered"
			} else {
				summary = "Resolved by operator"
			}
		}
		var dur *int
		if inc.ResolvedAt != nil {
			d := int(inc.ResolvedAt.Sub(inc.OpenedAt).Seconds())
			if d < 0 {
				d = 0
			}
			dur = &d
		}
		resp.Incidents = append(resp.Incidents, domain.PublicIncident{
			MonitorLabel: label, OpenedAt: inc.OpenedAt, ResolvedAt: inc.ResolvedAt,
			DurationSeconds: dur, CauseCategory: publicCause(inc.OpeningReason), Summary: summary,
		})
	}
	c.JSON(http.StatusOK, resp)
}

func bucketState(b metrics.Bucket) string {
	switch {
	case b.Completed == 0:
		return "no_data"
	case b.Failed == 0:
		return "operational"
	case b.Success == 0:
		return "down"
	default:
		return "degraded"
	}
}

func publicCause(reason string) string {
	switch reason {
	case "dns", "timeout", "network", "tls", "unexpected_status":
		return reason
	case "rejected_target":
		return "blocked_target"
	case "failure", "threshold_reached":
		return "availability"
	default:
		return "other"
	}
}
