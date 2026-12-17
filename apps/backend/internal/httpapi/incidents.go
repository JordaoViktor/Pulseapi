package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/domain"
	"github.com/JordaoViktor/pulseapi/backend/internal/store/postgres"
	"github.com/gin-gonic/gin"
)

type incidentView struct {
	ID               string     `json:"id"`
	MonitorID        string     `json:"monitor_id"`
	MonitorName      string     `json:"monitor_name"`
	OpenedAt         time.Time  `json:"opened_at"`
	ResolvedAt       *time.Time `json:"resolved_at"`
	DurationSeconds  *int       `json:"duration_seconds"`
	OpeningReason    string     `json:"opening_reason"`
	ResolutionReason *string    `json:"resolution_reason"`
	LastFailureAt    time.Time  `json:"last_failure_at"`
}

func toIncidentView(i domain.Incident) incidentView {
	var dur *int
	if i.ResolvedAt != nil {
		d := int(i.ResolvedAt.Sub(i.OpenedAt).Seconds())
		if d < 0 {
			d = 0
		}
		dur = &d
	}
	return incidentView{
		ID: i.ID, MonitorID: i.MonitorID, MonitorName: i.MonitorName, OpenedAt: i.OpenedAt,
		ResolvedAt: i.ResolvedAt, DurationSeconds: dur, OpeningReason: i.OpeningReason,
		ResolutionReason: i.ResolutionReason, LastFailureAt: i.LastFailureAt,
	}
}

func (s *Server) listIncidents(c *gin.Context) {
	state := c.DefaultQuery("state", "all")
	if state != "all" && state != "open" && state != "resolved" {
		respondError(c, http.StatusUnprocessableEntity, "validation_error", "Invalid state filter.", map[string]string{"state": "state must be all, open or resolved"})
		return
	}
	monitorID := c.Query("monitor_id")
	if monitorID != "" && !isUUID(monitorID) {
		respondError(c, http.StatusUnprocessableEntity, "validation_error", "Invalid monitor filter.", map[string]string{"monitor_id": "monitor_id must be a UUID"})
		return
	}
	cursorTime, cursorID, err := decodeCursor(c.Query("cursor"))
	if err != nil {
		respondError(c, http.StatusBadRequest, "invalid_cursor", "Invalid pagination cursor.", nil)
		return
	}
	limit := queryLimit(c, 50, 100)
	items, hasMore, err := s.Store.ListIncidents(c.Request.Context(), postgres.IncidentFilter{
		MonitorID: monitorID, State: state, Limit: limit, CursorTime: cursorTime, CursorID: cursorID,
	})
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	if items == nil {
		items = []domain.Incident{}
	}
	views := make([]incidentView, 0, len(items))
	for _, inc := range items {
		views = append(views, toIncidentView(inc))
	}
	next := ""
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		next = encodeCursor(last.OpenedAt, last.ID)
	}
	c.JSON(http.StatusOK, gin.H{"items": views, "next_cursor": next})
}

func (s *Server) getIncident(c *gin.Context) {
	id := c.Param("id")
	if !isUUID(id) {
		respondError(c, http.StatusNotFound, "not_found", "Incident not found.", nil)
		return
	}
	inc, deliveries, err := s.Store.GetIncident(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			respondError(c, http.StatusNotFound, "not_found", "Incident not found.", nil)
			return
		}
		respondInternal(c, err, s.Logger)
		return
	}
	if deliveries == nil {
		deliveries = []domain.Delivery{}
	}
	c.JSON(http.StatusOK, gin.H{"incident": toIncidentView(*inc), "deliveries": deliveries})
}
