package middleware

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
)

// rateLimiter counts attempts per key in fixed one-minute windows. It lives in memory, so the count starts
// over when the panel restarts and is not shared between panel instances.
type rateLimiter struct {
	mu        sync.Mutex
	window    time.Duration
	buckets   map[string]*rateBucket
	now       func() time.Time
	lastSweep time.Time
}

type rateBucket struct {
	start time.Time
	count int
}

func newRateLimiter(window time.Duration) *rateLimiter {
	return &rateLimiter{window: window, buckets: map[string]*rateBucket{}, now: time.Now}
}

// allow records an attempt for key and reports whether it is within limit. When it is not, it also returns
// how long until the window resets.
func (l *rateLimiter) allow(key string, limit int) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	if now.Sub(l.lastSweep) > l.window {
		for k, b := range l.buckets {
			if now.Sub(b.start) >= l.window {
				delete(l.buckets, k)
			}
		}
		l.lastSweep = now
	}

	b, ok := l.buckets[key]
	if !ok || now.Sub(b.start) >= l.window {
		b = &rateBucket{start: now}
		l.buckets[key] = b
	}
	if b.count >= limit {
		return false, b.start.Add(l.window).Sub(now)
	}
	b.count++
	return true, 0
}

var loginLimiter = newRateLimiter(time.Minute)

// LoginRateLimit limits authentication attempts per client IP to panel.security.loginRateLimit per minute.
// A limit of 0 (the default) turns it off, which is the upstream behaviour.
func LoginRateLimit(c *gin.Context) {
	limit := config.LoginRateLimit.Value()
	if limit <= 0 {
		return
	}

	ok, retry := loginLimiter.allow(c.ClientIP(), limit)
	if ok {
		return
	}

	seconds := int(retry.Seconds())
	if seconds < 1 {
		seconds = 1
	}
	c.Header("Retry-After", strconv.Itoa(seconds))
	c.AbortWithStatusJSON(http.StatusTooManyRequests, &pufferpanel.ErrorResponse{Error: pufferpanel.ErrTooManyRequests})
}
