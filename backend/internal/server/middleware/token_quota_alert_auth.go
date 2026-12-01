package middleware

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

// TokenQuotaAlertAuth protects the consumer claim endpoint with its own token.
func TokenQuotaAlertAuth(cfg config.TokenQuotaAlertConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		expected := strings.TrimSpace(cfg.ConsumerToken)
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
