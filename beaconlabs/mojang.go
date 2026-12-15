package beaconlabs

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// MojangNames resolves online-mode UUIDs the plugin database does not know
// (e.g. players whose stats were purged) through Mojang's session server.
// Answers are cached: names for a day, unknown UUIDs for six hours. Only
// version 4 UUIDs are looked up; offline-mode servers use version 3 UUIDs
// that Mojang cannot know.
type MojangNames struct {
	// BaseURL of the profile endpoint; the dashless UUID is appended.
	BaseURL string
	Client  *http.Client
	// MaxPerCall caps lookups per Lookup call (Mojang rate limits).
	MaxPerCall int

	mu    sync.Mutex
	cache map[string]mojangEntry
}

type mojangEntry struct {
	name string
	at   time.Time
}

const (
	mojangHit  = 24 * time.Hour
	mojangMiss = 6 * time.Hour
)

// DefaultMojang is used by the API.
var DefaultMojang = &MojangNames{
	BaseURL:    "https://sessionserver.mojang.com/session/minecraft/profile/",
	Client:     &http.Client{Timeout: 3 * time.Second},
	MaxPerCall: 10,
}

// OnlineUUID reports whether u is a version 4 (Mojang account) UUID.
func OnlineUUID(u string) bool {
	return ValidUUID(u) && u[14] == '4'
}

// Lookup returns the names it found for uuids, from the cache or Mojang.
func (m *MojangNames) Lookup(ctx context.Context, uuids []string) map[string]string {
	out := map[string]string{}
	m.mu.Lock()
	if m.cache == nil {
		m.cache = map[string]mojangEntry{}
	}
	todo := []string{}
	for _, u := range uuids {
		u = strings.ToLower(u)
		if !OnlineUUID(u) {
			continue
		}
		if e, ok := m.cache[u]; ok {
			ttl := mojangMiss
			if e.name != "" {
				ttl = mojangHit
			}
			if time.Since(e.at) < ttl {
				if e.name != "" {
					out[u] = e.name
				}
				continue
			}
		}
		todo = append(todo, u)
	}
	m.mu.Unlock()

	max := m.MaxPerCall
	if max <= 0 {
		max = 10
	}
	for i, u := range todo {
		if i >= max || ctx.Err() != nil {
			break
		}
		name, ok := m.fetch(ctx, u)
		if !ok {
			// network trouble: do not cache, try again next time
			continue
		}
		m.mu.Lock()
		if len(m.cache) > 10000 {
			m.cache = map[string]mojangEntry{}
		}
		m.cache[u] = mojangEntry{name, time.Now()}
		m.mu.Unlock()
		if name != "" {
			out[u] = name
		}
	}
	return out
}

// fetch returns the name ("" when Mojang does not know the UUID) and whether
// the answer is definitive.
func (m *MojangNames) fetch(ctx context.Context, u string) (string, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.BaseURL+strings.ReplaceAll(u, "-", ""), nil)
	if err != nil {
		return "", false
	}
	client := m.Client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return "", false
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNoContent || res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusBadRequest:
		return "", true
	case res.StatusCode != http.StatusOK:
		return "", false
	}
	var p struct {
		Name string `json:"name"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 64*1024)).Decode(&p) != nil || !ValidPlayerName(p.Name) {
		return "", false
	}
	return p.Name, true
}

// Reset clears the cache (tests).
func (m *MojangNames) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cache = nil
}
