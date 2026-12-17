package network

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/go-version"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
)

// The catalog finds server software and plugin downloads with their checksums. Every provider sits behind an
// interface and takes its base URL from CatalogURLs, so tests point them at httptest servers.

var (
	ErrCatalogUnsupported = pufferpanel.CreateError("the catalog has no source for this", "ErrNetworkCatalogUnsupported")
	ErrCatalogUpstream    = pufferpanel.CreateError("the download source did not answer as expected", "ErrNetworkCatalogUpstream")
	ErrCatalogNotFound    = pufferpanel.CreateError("version not found in the catalog", "ErrNetworkCatalogNotFound")
)

// CatalogVersion is a software version.
type CatalogVersion struct {
	Version string `json:"version"`
	Stable  bool   `json:"stable"`
	// Latest marks the version "latest" resolves to (the newest one with a stable build); only set by VersionsWithLatest.
	Latest bool `json:"latest,omitempty"`
}

// Checksums a download is verified with (any that are set).
type Checksums struct {
	SHA256 string `json:"sha256,omitempty"`
	SHA512 string `json:"sha512,omitempty"`
	SHA1   string `json:"sha1,omitempty"`
	MD5    string `json:"md5,omitempty"`
}

// CatalogBuild is one downloadable build of a software version.
type CatalogBuild struct {
	Type     string     `json:"type"`
	Version  string     `json:"version"`
	Build    string     `json:"build"`
	Channel  string     `json:"channel,omitempty"`
	FileName string     `json:"fileName"`
	URL      string     `json:"url"`
	Size     int64      `json:"size,omitempty"`
	Time     *time.Time `json:"time,omitempty"`
	Checksums
}

// CatalogPlugin is a plugin or mod project found by a search.
type CatalogPlugin struct {
	Source       string   `json:"source"`
	ID           string   `json:"id"`
	Slug         string   `json:"slug,omitempty"`
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	Author       string   `json:"author,omitempty"`
	Downloads    int64    `json:"downloads"`
	IconURL      string   `json:"iconUrl,omitempty"`
	Platforms    []string `json:"platforms,omitempty"`
	GameVersions []string `json:"gameVersions,omitempty"`
}

// CatalogPluginVersion is one downloadable version of a plugin or mod.
type CatalogPluginVersion struct {
	Source       string     `json:"source"`
	ProjectID    string     `json:"projectId"`
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Version      string     `json:"version"`
	Channel      string     `json:"channel,omitempty"`
	Platforms    []string   `json:"platforms,omitempty"`
	GameVersions []string   `json:"gameVersions,omitempty"`
	Published    *time.Time `json:"published,omitempty"`
	FileName     string     `json:"fileName"`
	URL          string     `json:"url"`
	Size         int64      `json:"size,omitempty"`
	Checksums
}

// PluginQuery filters plugin searches and versions.
type PluginQuery struct {
	Query string
	// Platform is a loader or server platform (paper, velocity, fabric, ...).
	Platform string
	// MC is a Minecraft version.
	MC string
	// Asset is a regular expression for GitHub release asset names (default: any .jar).
	Asset string
	// Prerelease lets "latest" pick GitHub prereleases (they are always listed, with channel "prerelease") and
	// beta builds of other sources.
	Prerelease bool
	Limit      int
}

// SoftwareProvider lists versions and builds of server software.
type SoftwareProvider interface {
	Versions(ctx context.Context, softwareType string) ([]CatalogVersion, error)
	Builds(ctx context.Context, softwareType, version string) ([]CatalogBuild, error)
}

// PluginProvider searches plugins and lists their versions.
type PluginProvider interface {
	Search(ctx context.Context, q PluginQuery) ([]CatalogPlugin, error)
	Versions(ctx context.Context, id string, q PluginQuery) ([]CatalogPluginVersion, error)
}

// CatalogURLs are the base URLs of the providers.
type CatalogURLs struct {
	PaperMC  string
	Purpur   string
	Fabric   string
	Mojang   string
	GitHub   string
	Modrinth string
	Hangar   string
	// InfernalSuite serves AdvancedSlimePaper builds.
	InfernalSuite string
}

// DefaultCatalogURLs are the public APIs.
func DefaultCatalogURLs() CatalogURLs {
	return CatalogURLs{
		PaperMC:  "https://fill.papermc.io",
		Purpur:   "https://api.purpurmc.org",
		Fabric:   "https://meta.fabricmc.net",
		Mojang:   "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json",
		GitHub:   "https://api.github.com",
		Modrinth: "https://api.modrinth.com",
		Hangar:   "https://hangar.papermc.io",
		// InfernalSuite: AdvancedSlimePaper server and plugin builds
		InfernalSuite: "https://api.infernalsuite.com",
	}
}

// Catalog bundles the providers.
type Catalog struct {
	Software map[string]SoftwareProvider
	Plugins  map[string]PluginProvider
	http     *catalogHTTP
}

// NewCatalog creates a catalog over the given base URLs.
func NewCatalog(urls CatalogURLs) *Catalog {
	h := newCatalogHTTP()
	paper := &paperFill{h: h, base: urls.PaperMC}
	github := &githubReleases{h: h, base: urls.GitHub, token: config.NetworkGitHubToken.Value}
	infernal := &infernalSuiteAPI{h: h, base: urls.InfernalSuite}
	return &Catalog{
		http: h,
		Software: map[string]SoftwareProvider{
			SoftwarePaper:     paper,
			SoftwareFolia:     paper,
			SoftwareVelocity:  paper,
			SoftwareWaterfall: paper,
			SoftwarePurpur:    &purpurAPI{h: h, base: urls.Purpur},
			SoftwareASP:       &aspSoftware{api: infernal},
			SoftwareFabric:    &fabricMeta{h: h, base: urls.Fabric},
			SoftwareVanilla:   &mojangManifest{h: h, url: urls.Mojang},
			SoftwareNanoLimbo: &githubSoftware{gh: github, repo: "Nan1t/NanoLimbo"},
		},
		Plugins: map[string]PluginProvider{
			"modrinth":                &modrinthAPI{h: h, base: urls.Modrinth},
			"hangar":                  &hangarAPI{h: h, base: urls.Hangar},
			"github":                  github,
			PluginSourceInfernalSuite: infernal,
		},
	}
}

var (
	catalogMu      sync.Mutex
	defaultCatalog *Catalog
)

// DefaultCatalog returns the catalog the API and actions use.
func DefaultCatalog() *Catalog {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	if defaultCatalog == nil {
		defaultCatalog = NewCatalog(DefaultCatalogURLs())
	}
	return defaultCatalog
}

// SetDefaultCatalog replaces the catalog (tests).
func SetDefaultCatalog(c *Catalog) {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	defaultCatalog = c
}

// Versions lists a software type's versions, newest first.
func (c *Catalog) Versions(ctx context.Context, softwareType string) ([]CatalogVersion, error) {
	p, ok := c.Software[softwareType]
	if !ok {
		return nil, ErrCatalogUnsupported
	}
	out, err := p.Versions(ctx, softwareType)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return compareVersions(out[i].Version, out[j].Version) > 0 })
	return out, nil
}

// VersionsWithLatest is Versions with Latest set on the version "latest" resolves to, so a UI can name it. When
// that lookup fails the list comes back unmarked.
func (c *Catalog) VersionsWithLatest(ctx context.Context, softwareType string) ([]CatalogVersion, error) {
	out, err := c.Versions(ctx, softwareType)
	if err != nil {
		return nil, err
	}
	if b, err := c.ResolveBuild(ctx, softwareType, "latest", "latest"); err == nil && b != nil {
		for i := range out {
			if out[i].Version == b.Version {
				out[i].Latest = true
				break
			}
		}
	}
	return out, nil
}

// Builds lists the builds of a software version, newest first.
func (c *Catalog) Builds(ctx context.Context, softwareType, version string) ([]CatalogBuild, error) {
	p, ok := c.Software[softwareType]
	if !ok {
		return nil, ErrCatalogUnsupported
	}
	return p.Builds(ctx, softwareType, version)
}

// StableLookback is how many of the newest stable versions ResolveBuild and the Software tab check for a stable
// build before they give up (a new Minecraft version can have only alpha or beta builds for a while).
const StableLookback = 5

// IsStableChannel reports whether a build channel is a stable one. Providers without channels report "".
func IsStableChannel(channel string) bool {
	switch strings.ToLower(channel) {
	case "", "stable", "release", "recommended", "default":
		return true
	}
	return false
}

// newestStableBuild returns the newest build of a stable channel (builds are newest first), or nil.
func newestStableBuild(builds []CatalogBuild) *CatalogBuild {
	for i := range builds {
		if IsStableChannel(builds[i].Channel) {
			return &builds[i]
		}
	}
	return nil
}

// ResolveBuild picks a build. Version "" or "latest" is the newest stable version that has a stable build (Paper
// lists alpha builds of a new Minecraft version for weeks), build "" or "latest" the newest stable build of the
// version, or its newest build when it has no stable one (an explicitly chosen version).
func (c *Catalog) ResolveBuild(ctx context.Context, softwareType, version, build string) (*CatalogBuild, error) {
	latestBuild := build == "" || build == "latest"
	if version == "" || version == "latest" {
		versions, err := c.Versions(ctx, softwareType)
		if err != nil {
			return nil, err
		}
		first, checked := "", 0
		for _, v := range versions {
			if !v.Stable {
				continue
			}
			if first == "" {
				first = v.Version
			}
			if !latestBuild || checked >= StableLookback {
				break
			}
			checked++
			builds, err := c.Builds(ctx, softwareType, v.Version)
			if err != nil {
				return nil, err
			}
			if b := newestStableBuild(builds); b != nil {
				return b, nil
			}
		}
		if first == "" {
			return nil, ErrCatalogNotFound
		}
		// no stable build anywhere (or an explicit build number): the newest stable version, as before
		version = first
	}
	builds, err := c.Builds(ctx, softwareType, version)
	if err != nil {
		return nil, err
	}
	if latestBuild {
		if b := newestStableBuild(builds); b != nil {
			return b, nil
		}
		if len(builds) > 0 {
			return &builds[0], nil
		}
		return nil, ErrCatalogNotFound
	}
	for i := range builds {
		if builds[i].Build == build {
			return &builds[i], nil
		}
	}
	return nil, ErrCatalogNotFound
}

// SearchPlugins searches a plugin source.
func (c *Catalog) SearchPlugins(ctx context.Context, source string, q PluginQuery) ([]CatalogPlugin, error) {
	p, ok := c.Plugins[source]
	if !ok {
		return nil, ErrCatalogUnsupported
	}
	return p.Search(ctx, q)
}

// PluginVersions lists a plugin's versions, newest first.
func (c *Catalog) PluginVersions(ctx context.Context, source, id string, q PluginQuery) ([]CatalogPluginVersion, error) {
	p, ok := c.Plugins[source]
	if !ok {
		return nil, ErrCatalogUnsupported
	}
	return p.Versions(ctx, id, q)
}

// ResolvePluginVersion picks a plugin version ("" or "latest": the newest). For GitHub, "latest" skips
// prereleases unless q.Prerelease; a prerelease can always be picked by its tag.
func (c *Catalog) ResolvePluginVersion(ctx context.Context, source, id, version string, q PluginQuery) (*CatalogPluginVersion, error) {
	versions, err := c.PluginVersions(ctx, source, id, q)
	if err != nil {
		return nil, err
	}
	latest := version == "" || version == "latest"
	if latest && source != "github" {
		// the newest offered release (stable, or beta when prerelease is set); a project that only publishes
		// other builds gets its newest one, as before
		for i := range versions {
			if versions[i].URL != "" && acceptChannel(versions[i].Channel, q.Prerelease) {
				return &versions[i], nil
			}
		}
	}
	for i := range versions {
		v := &versions[i]
		if latest {
			if source == "github" && !q.Prerelease && v.Channel == "prerelease" {
				continue
			}
			return v, nil
		}
		if v.Version == version || v.ID == version || v.Name == version || strings.TrimPrefix(version, "v") == v.Version {
			return v, nil
		}
	}
	return nil, ErrCatalogNotFound
}

// compareVersions compares version strings semantically when they parse, else lexically.
func compareVersions(a, b string) int {
	va, ea := version.NewVersion(strings.TrimPrefix(a, "v"))
	vb, eb := version.NewVersion(strings.TrimPrefix(b, "v"))
	if ea == nil && eb == nil {
		return va.Compare(vb)
	}
	return strings.Compare(a, b)
}

func isStableName(v string) bool {
	l := strings.ToLower(v)
	for _, s := range []string{"pre", "rc", "snapshot", "alpha", "beta", "w"} {
		if s == "w" {
			// snapshots like 24w14a
			if len(l) > 3 && l[2] == 'w' {
				return false
			}
			continue
		}
		if strings.Contains(l, s) {
			return false
		}
	}
	return true
}

// CatalogUserAgent identifies Fugu to the download sources (no personal data).
func CatalogUserAgent() string {
	return "Fugu/" + pufferpanel.Version + " (network catalog)"
}

// catalogHTTP makes catalog requests with timeouts and a small in-memory cache. Expired entries with an ETag
// are revalidated (If-None-Match; GitHub does not count 304 answers against the rate limit). When a host answers
// with a rate limit (HTTP 403/429 with X-RateLimit-Remaining 0 or Retry-After), the host is not asked again until
// the limit resets: cached answers are used (even expired ones), else ErrCatalogRateLimited is returned.
type catalogHTTP struct {
	client *http.Client
	ttl    time.Duration
	mu     sync.Mutex
	cache  map[string]cachedBody
	// limited is the time until which a host is rate limited.
	limited map[string]time.Time
	// flights are the upstream requests running now, by URL.
	flights map[string]*catalogFlight
	now     func() time.Time
}

type cachedBody struct {
	data []byte
	etag string
	at   time.Time
}

const maxCatalogBody = 16 << 20

// ErrCatalogRateLimited is returned while a download source rate limits Fugu and nothing is cached.
var ErrCatalogRateLimited = pufferpanel.CreateError("the download source rate limits requests", "ErrNetworkCatalogRateLimited")

func newCatalogHTTP() *catalogHTTP {
	// lookups run in parallel (CatalogConcurrency): keep enough idle connections per host that they are reused
	// instead of a new TLS handshake for every request
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 16
	return &catalogHTTP{client: &http.Client{Timeout: 20 * time.Second, Transport: transport}, ttl: 10 * time.Minute, cache: map[string]cachedBody{},
		limited: map[string]time.Time{}, now: time.Now}
}

func (h *catalogHTTP) get(ctx context.Context, url string, out any) error {
	return h.getWith(ctx, url, nil, out)
}

func (h *catalogHTTP) decode(data []byte, out any) error {
	if err := json.Unmarshal(data, out); err != nil {
		return pufferpanel.CreateError(fmt.Sprintf("%s: %v", ErrCatalogUpstream.Message, err), ErrCatalogUpstream.Code)
	}
	return nil
}

// getWith is get with extra request headers (such as Authorization); they are not part of the cache key.
// Concurrent requests for the same URL share one upstream request.
func (h *catalogHTTP) getWith(ctx context.Context, rawURL string, headers map[string]string, out any) error {
	data, err := h.fetchShared(ctx, rawURL, headers)
	if err != nil {
		return err
	}
	return h.decode(data, out)
}

// catalogFlight is an upstream request other callers of the same URL wait for.
type catalogFlight struct {
	done chan struct{}
	data []byte
	err  error
	// canceled is set when the request ended because its caller's context did: waiters with a live context
	// ask again instead of taking that error.
	canceled bool
}

func (h *catalogHTTP) fetchShared(ctx context.Context, rawURL string, headers map[string]string) ([]byte, error) {
	for {
		h.mu.Lock()
		if c, ok := h.cache[rawURL]; ok && h.now().Sub(c.at) <= h.ttl {
			h.mu.Unlock()
			return c.data, nil
		}
		if f, ok := h.flights[rawURL]; ok {
			h.mu.Unlock()
			select {
			case <-f.done:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if f.canceled && ctx.Err() == nil {
				continue
			}
			return f.data, f.err
		}
		f := &catalogFlight{done: make(chan struct{})}
		if h.flights == nil {
			h.flights = map[string]*catalogFlight{}
		}
		h.flights[rawURL] = f
		h.mu.Unlock()

		f.data, f.err = h.fetch(ctx, rawURL, headers)
		f.canceled = f.err != nil && ctx.Err() != nil
		h.mu.Lock()
		delete(h.flights, rawURL)
		h.mu.Unlock()
		close(f.done)
		return f.data, f.err
	}
}

// fetch returns the body of a catalog URL: cached while fresh, else asked upstream (revalidated with its ETag).
func (h *catalogHTTP) fetch(ctx context.Context, rawURL string, headers map[string]string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	host := req.URL.Host
	h.mu.Lock()
	c, ok := h.cache[rawURL]
	until := h.limited[host]
	h.mu.Unlock()
	now := h.now()
	if ok && now.Sub(c.at) <= h.ttl {
		return c.data, nil
	}
	if now.Before(until) {
		if ok {
			return c.data, nil
		}
		return nil, rateLimitedError(host, until)
	}
	req.Header.Set("User-Agent", CatalogUserAgent())
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if ok && c.etag != "" {
		req.Header.Set("If-None-Match", c.etag)
	}
	res, err := h.client.Do(req)
	if err != nil {
		return nil, pufferpanel.CreateError(fmt.Sprintf("%s: %v", ErrCatalogUpstream.Message, err), ErrCatalogUpstream.Code)
	}
	defer res.Body.Close()
	if ok && res.StatusCode == http.StatusNotModified {
		c.at = now
		h.store(rawURL, c)
		return c.data, nil
	}
	if reset, limited := rateLimitReset(res, now); limited {
		h.mu.Lock()
		h.limited[host] = reset
		h.mu.Unlock()
		if ok {
			return c.data, nil
		}
		return nil, rateLimitedError(host, reset)
	}
	if res.StatusCode == http.StatusNotFound {
		return nil, ErrCatalogNotFound
	}
	if res.StatusCode != http.StatusOK {
		return nil, pufferpanel.CreateError(fmt.Sprintf("%s (HTTP %d from %s)", ErrCatalogUpstream.Message, res.StatusCode, host), ErrCatalogUpstream.Code)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxCatalogBody))
	if err != nil {
		return nil, pufferpanel.CreateError(fmt.Sprintf("%s: %v", ErrCatalogUpstream.Message, err), ErrCatalogUpstream.Code)
	}
	h.store(rawURL, cachedBody{data: data, etag: res.Header.Get("ETag"), at: now})
	return data, nil
}

func (h *catalogHTTP) store(rawURL string, c cachedBody) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.cache[rawURL]; !ok && len(h.cache) > 500 {
		h.cache = map[string]cachedBody{}
	}
	h.cache[rawURL] = c
}

func rateLimitedError(host string, until time.Time) error {
	return pufferpanel.CreateError(fmt.Sprintf("%s: %s until %s (set panel.network.githubToken for a higher GitHub limit)",
		ErrCatalogRateLimited.Message, host, until.UTC().Format(time.RFC3339)), ErrCatalogRateLimited.Code)
}

// rateLimitReset reports whether an answer is a rate limit and when it ends: Retry-After (seconds), else
// X-RateLimit-Reset (unix time), else one minute.
func rateLimitReset(res *http.Response, now time.Time) (time.Time, bool) {
	if res.StatusCode != http.StatusForbidden && res.StatusCode != http.StatusTooManyRequests {
		return time.Time{}, false
	}
	retry := res.Header.Get("Retry-After")
	if res.StatusCode == http.StatusForbidden && res.Header.Get("X-RateLimit-Remaining") != "0" && retry == "" {
		return time.Time{}, false
	}
	if n, err := strconv.Atoi(strings.TrimSpace(retry)); err == nil && n >= 0 {
		return now.Add(time.Duration(n) * time.Second), true
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(res.Header.Get("X-RateLimit-Reset")), 10, 64); err == nil && n > 0 {
		if t := time.Unix(n, 0); t.After(now) {
			return t, true
		}
	}
	return now.Add(time.Minute), true
}
