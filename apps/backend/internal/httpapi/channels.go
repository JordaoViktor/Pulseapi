package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/domain"
	"github.com/JordaoViktor/pulseapi/backend/internal/notifications"
	"github.com/JordaoViktor/pulseapi/backend/internal/store/postgres"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type channelRequest struct {
	Type    *string                      `json:"type"`
	Name    *string                      `json:"name"`
	Enabled *bool                        `json:"enabled"`
	Config  *notifications.ChannelConfig `json:"config"`
}

func (s *Server) decryptChannelConfig(stored postgres.StoredChannel) (notifications.ChannelConfig, error) {
	var cfg notifications.ChannelConfig
	plain, err := notifications.DecryptConfig(s.Cfg.EncryptionKey, stored.Cipher, stored.Nonce)
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(plain, &cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (s *Server) channelView(stored postgres.StoredChannel) domain.Channel {
	summary := "configuration unavailable"
	if cfg, err := s.decryptChannelConfig(stored); err == nil {
		summary = notifications.Summarize(stored.Type, cfg)
	}
	return domain.Channel{
		ID: stored.ID, Type: stored.Type, Name: stored.Name, Enabled: stored.Enabled,
		Summary: summary, CreatedAt: stored.CreatedAt, UpdatedAt: stored.UpdatedAt,
	}
}

func (s *Server) listChannels(c *gin.Context) {
	channels, err := s.Store.ListChannels(c.Request.Context())
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	items := make([]domain.Channel, 0, len(channels))
	for _, ch := range channels {
		items = append(items, s.channelView(ch))
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) createChannel(c *gin.Context) {
	var req channelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON.", nil)
		return
	}
	fields := map[string]string{}
	typ, name := "", ""
	if req.Type != nil {
		typ = strings.ToLower(strings.TrimSpace(*req.Type))
	}
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
	}
	if typ != "smtp" && typ != "slack" && typ != "discord" {
		fields["type"] = "type must be smtp, slack or discord"
	}
	if name == "" || len(name) > 80 {
		fields["name"] = "name is required and at most 80 characters"
	}
	if req.Config == nil {
		fields["config"] = "config is required"
	}
	if len(fields) > 0 {
		respondError(c, http.StatusUnprocessableEntity, "validation_error", "Validation failed.", fields)
		return
	}
	cfg, err := notifications.ValidateChannel(typ, *req.Config)
	if err != nil {
		respondError(c, http.StatusUnprocessableEntity, "validation_error", "Validation failed.", map[string]string{"config": err.Error()})
		return
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	cipher, nonce, err := notifications.EncryptConfig(s.Cfg.EncryptionKey, raw)
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	now := time.Now().UTC()
	stored := postgres.StoredChannel{
		ID: uuid.NewString(), Type: typ, Name: name, Enabled: enabled, Cipher: cipher, Nonce: nonce,
		KeyVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.Store.CreateChannel(c.Request.Context(), &stored, now); err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	c.JSON(http.StatusCreated, s.channelView(stored))
}

func (s *Server) updateChannel(c *gin.Context) {
	id := c.Param("id")
	if !isUUID(id) {
		respondError(c, http.StatusNotFound, "not_found", "Channel not found.", nil)
		return
	}
	stored, err := s.Store.GetChannel(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			respondError(c, http.StatusNotFound, "not_found", "Channel not found.", nil)
			return
		}
		respondInternal(c, err, s.Logger)
		return
	}
	var req channelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON.", nil)
		return
	}
	typ := stored.Type
	if req.Type != nil {
		typ = strings.ToLower(strings.TrimSpace(*req.Type))
	}
	name := stored.Name
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
	}
	enabled := stored.Enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	cfg, err := s.decryptChannelConfig(*stored)
	if err != nil && req.Config == nil {
		respondError(c, http.StatusConflict, "channel_unreadable", "Existing channel configuration cannot be decrypted; supply a new config.", nil)
		return
	}
	if req.Config != nil {
		cfg = *req.Config
	}
	fields := map[string]string{}
	if typ != "smtp" && typ != "slack" && typ != "discord" {
		fields["type"] = "type must be smtp, slack or discord"
	}
	if name == "" || len(name) > 80 {
		fields["name"] = "name is required and at most 80 characters"
	}
	if len(fields) > 0 {
		respondError(c, http.StatusUnprocessableEntity, "validation_error", "Validation failed.", fields)
		return
	}
	cfg, err = notifications.ValidateChannel(typ, cfg)
	if err != nil {
		respondError(c, http.StatusUnprocessableEntity, "validation_error", "Validation failed.", map[string]string{"config": err.Error()})
		return
	}
	raw, _ := json.Marshal(cfg)
	cipher, nonce, err := notifications.EncryptConfig(s.Cfg.EncryptionKey, raw)
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	now := time.Now().UTC()
	stored.Type, stored.Name, stored.Enabled = typ, name, enabled
	stored.Cipher, stored.Nonce, stored.KeyVersion, stored.UpdatedAt = cipher, nonce, 1, now
	if err := s.Store.UpdateChannel(c.Request.Context(), stored, now); err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	c.JSON(http.StatusOK, s.channelView(*stored))
}

func (s *Server) deleteChannel(c *gin.Context) {
	id := c.Param("id")
	if !isUUID(id) {
		respondError(c, http.StatusNotFound, "not_found", "Channel not found.", nil)
		return
	}
	if err := s.Store.DeleteChannel(c.Request.Context(), id); err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			respondError(c, http.StatusNotFound, "not_found", "Channel not found.", nil)
			return
		}
		respondInternal(c, err, s.Logger)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) testChannel(c *gin.Context) {
	id := c.Param("id")
	if !isUUID(id) {
		respondError(c, http.StatusNotFound, "not_found", "Channel not found.", nil)
		return
	}
	stored, err := s.Store.GetChannel(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			respondError(c, http.StatusNotFound, "not_found", "Channel not found.", nil)
			return
		}
		respondInternal(c, err, s.Logger)
		return
	}
	now := time.Now().UTC()
	recent, err := s.Store.HasRecentOutboxEvent(c.Request.Context(), notifications.EventChannelTest, id, now.Add(-10*time.Second))
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	if recent {
		c.Header("Retry-After", "10")
		respondError(c, http.StatusTooManyRequests, "rate_limited", "A test alert was queued recently. Try again shortly.", nil)
		return
	}
	eventID, err := s.Store.CreateOutboxEvent(c.Request.Context(), notifications.EventChannelTest,
		notifications.TestPayload{ChannelID: id, ChannelName: stored.Name}, "channel.test:"+uuid.NewString(), now)
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"outbox_event_id": eventID, "status": "queued"})
}

func (s *Server) listDeliveries(c *gin.Context) {
	limit := queryLimit(c, 50, 100)
	deliveries, err := s.Store.ListDeliveries(c.Request.Context(), limit)
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	if deliveries == nil {
		deliveries = []domain.Delivery{}
	}
	c.JSON(http.StatusOK, gin.H{"items": deliveries})
}
