package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/JordaoViktor/pulseapi/backend/internal/auth"
	"github.com/JordaoViktor/pulseapi/backend/internal/store/postgres"
	"github.com/gin-gonic/gin"
)

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (s *Server) login(c *gin.Context) {
	key := "login:" + c.ClientIP()
	if ok, retry := s.LoginLimiter.allow(key, 10, time.Minute); !ok {
		c.Header("Retry-After", itoaSeconds(retry))
		respondError(c, http.StatusTooManyRequests, "rate_limited", "Too many login attempts. Try again later.", nil)
		return
	}
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, "invalid_json", "Request body must be valid JSON.", nil)
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if email == "" || req.Password == "" {
		respondError(c, http.StatusUnauthorized, "invalid_credentials", "Invalid email or password.", nil)
		return
	}
	user, err := s.Store.GetUserByEmail(c.Request.Context(), email)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			_, _ = auth.VerifyPassword(s.DummyHash, req.Password)
			respondError(c, http.StatusUnauthorized, "invalid_credentials", "Invalid email or password.", nil)
			return
		}
		respondInternal(c, err, s.Logger)
		return
	}
	ok, err := auth.VerifyPassword(user.PasswordHash, req.Password)
	if err != nil || !ok {
		respondError(c, http.StatusUnauthorized, "invalid_credentials", "Invalid email or password.", nil)
		return
	}
	raw, hash, err := auth.NewSessionToken()
	if err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	now := time.Now().UTC()
	expires := now.Add(s.Cfg.SessionTTL)
	if err := s.Store.CreateSession(c.Request.Context(), user.ID, hash, expires, now); err != nil {
		respondInternal(c, err, s.Logger)
		return
	}
	s.LoginLimiter.reset(key)
	s.setSessionCookie(c, raw, expires)
	c.JSON(http.StatusOK, gin.H{"user": gin.H{"id": user.ID, "email": user.Email}})
}

func (s *Server) getSession(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"user": gin.H{"id": userID(c), "email": c.GetString(ctxUserEmail)}})
}

func (s *Server) logout(c *gin.Context) {
	if raw, err := c.Cookie(sessionCookieName); err == nil && raw != "" {
		_ = s.Store.RevokeSession(c.Request.Context(), auth.HashToken(raw), time.Now().UTC())
	}
	s.clearSessionCookie(c)
	c.Status(http.StatusNoContent)
}

func itoaSeconds(d time.Duration) string {
	n := int(d.Seconds())
	if n < 1 {
		n = 1
	}
	const digits = "0123456789"
	if n < 10 {
		return string(digits[n])
	}
	buf := make([]byte, 0, 12)
	for n > 0 {
		buf = append([]byte{digits[n%10]}, buf...)
		n /= 10
	}
	return string(buf)
}
