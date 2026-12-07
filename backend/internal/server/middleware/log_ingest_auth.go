package middleware

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

// LogIngestAuth protects the local log-file ingest endpoint with its own bearer token.
func LogIngestAuth(cfg config.LogIngestConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		expected := strings.TrimSpace(cfg.AccessToken)
		if !cfg.Enabled || expected == "" {
			response.Error(c, http.StatusNotFound, "NOT_FOUND")
			c.Abort()
			return
		}
		parts := strings.Fields(c.GetHeader("Authorization"))
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" ||
			subtle.ConstantTimeCompare([]byte(parts[1]), []byte(expected)) != 1 {
			response.Error(c, http.StatusUnauthorized, "INVALID_ACCESS_TOKEN")
			c.Abort()
			return
		}
		c.Next()
	}
}
