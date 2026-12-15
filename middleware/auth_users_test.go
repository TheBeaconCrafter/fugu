package middleware

import (
	"net/http"
	"testing"
)

func TestAllowedDuringPasswordChange(t *testing.T) {
	cases := []struct {
		method, path string
		want         bool
	}{
		{http.MethodGet, "/api/self", true},
		{http.MethodPut, "/api/self", true},
		{http.MethodDelete, "/api/self", false},
		{http.MethodGet, "/api/userSettings", true},
		{http.MethodPut, "/api/userSettings/theme", false},
		{http.MethodPost, "/auth/logout", true},
		{http.MethodPost, "/auth/reauth", true},
		{http.MethodGet, "/api/servers", false},
		{http.MethodGet, "/api/self/sessions", false},
		{http.MethodGet, "/api/selfish", false},
		{http.MethodGet, "/daemon/server/abc", false},
	}
	for _, c := range cases {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			if got := allowedDuringPasswordChange(c.method, c.path); got != c.want {
				t.Errorf("expected %v, got %v", c.want, got)
			}
		})
	}
}
