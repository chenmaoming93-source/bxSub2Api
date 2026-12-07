package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLogIngestRateLimiterRejectsBeyondLimit(t *testing.T) {
	limiter := NewLogIngestRateLimiter(2)

	allowed, _ := limiter.Allow("192.0.2.10")
	require.True(t, allowed)
	allowed, _ = limiter.Allow("192.0.2.10")
	require.True(t, allowed)
	allowed, retryAfter := limiter.Allow("192.0.2.10")
	require.False(t, allowed)
	require.Positive(t, retryAfter)

	allowed, _ = limiter.Allow("192.0.2.11")
	require.True(t, allowed, "each source must have an independent bucket")
}

func TestLogIngestRateLimitMiddlewareSetsRetryAfter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(LogIngestRateLimit(NewLogIngestRateLimiter(1)))
	router.POST("/ingest", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	for index, expected := range []int{http.StatusNoContent, http.StatusTooManyRequests} {
		request := httptest.NewRequest(http.MethodPost, "/ingest", nil)
		request.RemoteAddr = "192.0.2.20:1234"
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		require.Equal(t, expected, recorder.Code, "request %d", index+1)
		if expected == http.StatusTooManyRequests {
			require.NotEmpty(t, recorder.Header().Get("Retry-After"))
			require.JSONEq(t, `{"code":429,"message":"RATE_LIMITED"}`, recorder.Body.String())
			require.Contains(t, recorder.Body.String(), "RATE_LIMITED")
		}
	}
}
