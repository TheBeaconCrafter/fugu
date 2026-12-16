package networktest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// CatalogServer serves recorded catalog answers: request URI (path and query, or path only) -> body. "BASE" in a
// body is replaced with the server's URL, so download URLs point back at it. Unknown paths answer 404.
type CatalogServer struct {
	*httptest.Server
	mu sync.Mutex
	// Routes maps a request URI to its body.
	Routes map[string][]byte
	// Requests records every request URI.
	Requests []string
	// UserAgents records the User-Agent of every request.
	UserAgents []string
}

// NewCatalogServer starts a catalog server, stopped at the end of the test.
func NewCatalogServer(tb testing.TB, routes map[string][]byte) *CatalogServer {
	cs := &CatalogServer{Routes: routes}
	cs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cs.mu.Lock()
		cs.Requests = append(cs.Requests, r.URL.RequestURI())
		cs.UserAgents = append(cs.UserAgents, r.UserAgent())
		body, ok := cs.Routes[r.URL.RequestURI()]
		if !ok {
			body, ok = cs.Routes[r.URL.Path]
		}
		cs.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(strings.ReplaceAll(string(body), "BASE", cs.URL)))
	}))
	tb.Cleanup(cs.Close)
	return cs
}

// Set adds or replaces a route.
func (cs *CatalogServer) Set(uri string, body []byte) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	cs.Routes[uri] = body
}
