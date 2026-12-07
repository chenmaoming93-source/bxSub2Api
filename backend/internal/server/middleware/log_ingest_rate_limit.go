package middleware

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

// LogIngestRateLimiter limits log uploads independently from provisioning APIs.
type LogIngestRateLimiter struct {
	mu          sync.Mutex
	window      time.Duration
	limit       int
	buckets     map[string]*tokenBucket
	lastCleanup time.Time
}

func NewLogIngestRateLimiter(requestsPerMinute int) *LogIngestRateLimiter {
	if requestsPerMinute <= 0 {
		return nil
	}
	return &LogIngestRateLimiter{
		window:      time.Minute,
		limit:       requestsPerMinute,
		buckets:     make(map[string]*tokenBucket),
		lastCleanup: time.Now(),
	}
}

// Allow reports whether the source may upload now and how many seconds to wait when denied.
func (l *LogIngestRateLimiter) Allow(source string) (bool, int) {
	if l == nil {
		return true, 0
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cleanupLocked(now)

	bucket := l.buckets[source]
	if bucket == nil {
		l.buckets[source] = &tokenBucket{tokens: float64(l.limit) - 1, lastTime: now}
		return true, 0
	}
	refillPerSecond := float64(l.limit) / l.window.Seconds()
	bucket.tokens += now.Sub(bucket.lastTime).Seconds() * refillPerSecond
	if bucket.tokens > float64(l.limit) {
		bucket.tokens = float64(l.limit)
	}
	bucket.lastTime = now
	if bucket.tokens >= 1 {
		bucket.tokens--
		return true, 0
	}
	retryAfter := int(math.Ceil((1 - bucket.tokens) / refillPerSecond))
	if retryAfter < 1 {
		retryAfter = 1
	}
	return false, retryAfter
}

func (l *LogIngestRateLimiter) cleanupLocked(now time.Time) {
	if now.Sub(l.lastCleanup) < l.window {
		return
	}
	cutoff := now.Add(-2 * l.window)
	for source, bucket := range l.buckets {
		if bucket.lastTime.Before(cutoff) {
			delete(l.buckets, source)
		}
	}
	l.lastCleanup = now
}

// LogIngestRateLimit rejects uploads that exceed the configured per-source budget.
func LogIngestRateLimit(limiter *LogIngestRateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		source := c.ClientIP()
		if source == "" {
			source = "unknown"
		}
		allowed, retryAfter := limiter.Allow(source)
		if !allowed {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
			response.Error(c, http.StatusTooManyRequests, "RATE_LIMITED")
			c.Abort()
			return
		}
		c.Next()
	}
}
