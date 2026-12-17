package httpapi

import (
	"net/http"
	"net/url"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"
)

func (s *Server) websocket(c *gin.Context) {
	if origin := c.GetHeader("Origin"); origin != "" && !s.Cfg.IsAllowedOrigin(origin) {
		respondError(c, http.StatusForbidden, "origin_rejected", "WebSocket origin is not allowed.", nil)
		return
	}
	patterns := make([]string, 0, len(s.Cfg.CORSAllowedOrigins))
	for _, raw := range s.Cfg.CORSAllowedOrigins {
		u, err := url.Parse(raw)
		if err == nil && u.Host != "" {
			patterns = append(patterns, u.Host)
		}
	}
	if len(patterns) == 0 {
		patterns = []string{"localhost:3000"}
	}
	conn, err := websocket.Accept(c.Writer, c.Request, &websocket.AcceptOptions{
		OriginPatterns:     patterns,
		CompressionMode:    websocket.CompressionDisabled,
		InsecureSkipVerify: false,
	})
	if err != nil {
		return
	}
	if s.Metrics != nil {
		s.Metrics.WSConnections.Inc()
		defer s.Metrics.WSConnections.Dec()
	}
	s.Hub.Serve(c.Request.Context(), conn)
}
