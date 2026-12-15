package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/config"
)

func TestRateLimiterAllow(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newRateLimiter(time.Minute)
	l.now = func() time.Time { return now }

	steps := []struct {
		advance time.Duration
		key     string
		want    bool
	}{
		{0, "a", true},
		{time.Second, "a", true},
		{time.Second, "a", true},
		{time.Second, "a", false},     //fourth attempt within the window
		{0, "b", true},                //other keys are counted separately
		{57 * time.Second, "a", true}, //window of "a" started at 1000, now 1060
		{0, "a", true},
		{0, "a", true},
		{0, "a", false},
	}
	for i, s := range steps {
		now = now.Add(s.advance)
		got, retry := l.allow(s.key, 3)
		if got != s.want {
			t.Fatalf("step %d: got %v, want %v", i, got, s.want)
		}
		if !got && retry <= 0 {
			t.Fatalf("step %d: a refusal must say when to retry", i)
		}
	}

	//stale buckets are swept
	now = now.Add(2 * time.Minute)
	l.allow("c", 3)
	if _, ok := l.buckets["a"]; ok {
		t.Fatalf("stale bucket kept")
	}
}

func TestLoginRateLimitMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	original := loginLimiter
	t.Cleanup(func() {
		loginLimiter = original
		_ = config.LoginRateLimit.Set(0, false)
	})
	loginLimiter = newRateLimiter(time.Minute)

	router := gin.New()
	router.POST("/login", LoginRateLimit, func(c *gin.Context) { c.Status(http.StatusNoContent) })
	do := func(ip string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/login", nil)
		req.RemoteAddr = ip + ":1234"
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	for i := 0; i < 5; i++ {
		if w := do("192.0.2.1"); w.Code != http.StatusNoContent {
			t.Fatalf("disabled limiter refused attempt %d: %d", i, w.Code)
		}
	}

	_ = config.LoginRateLimit.Set(2, false)
	if w := do("192.0.2.1"); w.Code != http.StatusNoContent {
		t.Fatalf("first attempt: %d", w.Code)
	}
	if w := do("192.0.2.1"); w.Code != http.StatusNoContent {
		t.Fatalf("second attempt: %d", w.Code)
	}
	w := do("192.0.2.1")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("third attempt: %d", w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Fatalf("missing Retry-After")
	}
	if w := do("192.0.2.2"); w.Code != http.StatusNoContent {
		t.Fatalf("another IP was limited: %d", w.Code)
	}
}
