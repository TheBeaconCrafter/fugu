package network

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/go-version"
	"github.com/pufferpanel/pufferpanel/v3"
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
	Limit int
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
	github := &githubReleases{h: h, base: urls.GitHub}
	return &Catalog{
		http: h,
		Software: map[string]SoftwareProvider{
			SoftwarePaper:     paper,
			SoftwareFolia:     paper,
			SoftwareVelocity:  paper,
			SoftwareWaterfall: paper,
			SoftwarePurpur:    &purpurAPI{h: h, base: urls.Purpur},
			SoftwareFabric:    &fabricMeta{h: h, base: urls.Fabric},
			SoftwareVanilla:   &mojangManifest{h: h, url: urls.Mojang},
			SoftwareNanoLimbo: &githubSoftware{gh: github, repo: "Nan1t/NanoLimbo"},
		},
		Plugins: map[string]PluginProvider{
			"modrinth": &modrinthAPI{h: h, base: urls.Modrinth},
			"hangar":   &hangarAPI{h: h, base: urls.Hangar},
			"github":   github,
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

// Builds lists the builds of a software version, newest first.
func (c *Catalog) Builds(ctx context.Context, softwareType, version string) ([]CatalogBuild, error) {
	p, ok := c.Software[softwareType]
	if !ok {
		return nil, ErrCatalogUnsupported
	}
	return p.Builds(ctx, softwareType, version)
}

// ResolveBuild picks a build: version "" or "latest" is the newest stable version, build "" or "latest" the
// newest build.
func (c *Catalog) ResolveBuild(ctx context.Context, softwareType, version, build string) (*CatalogBuild, error) {
	if version == "" || version == "latest" {
		versions, err := c.Versions(ctx, softwareType)
		if err != nil {
			return nil, err
		}
		for _, v := range versions {
			if v.Stable {
				version = v.Version
				break
			}
		}
		if version == "" || version == "latest" {
			return nil, ErrCatalogNotFound
		}
	}
	builds, err := c.Builds(ctx, softwareType, version)
	if err != nil {
		return nil, err
	}
	for i := range builds {
		if build == "" || build == "latest" || builds[i].Build == build {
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

// ResolvePluginVersion picks a plugin version ("" or "latest": the newest).
func (c *Catalog) ResolvePluginVersion(ctx context.Context, source, id, version string, q PluginQuery) (*CatalogPluginVersion, error) {
	versions, err := c.PluginVersions(ctx, source, id, q)
	if err != nil {
		return nil, err
	}
	for i := range versions {
		v := &versions[i]
		if version == "" || version == "latest" || v.Version == version || v.ID == version || v.Name == version {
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

// catalogHTTP makes catalog requests with timeouts and a small in-memory cache.
type catalogHTTP struct {
	client *http.Client
	ttl    time.Duration
	mu     sync.Mutex
	cache  map[string]cachedBody
}

type cachedBody struct {
	data []byte
	at   time.Time
}

const maxCatalogBody = 16 << 20

func newCatalogHTTP() *catalogHTTP {
	return &catalogHTTP{client: &http.Client{Timeout: 20 * time.Second}, ttl: 10 * time.Minute, cache: map[string]cachedBody{}}
}

func (h *catalogHTTP) get(ctx context.Context, url string, out any) error {
	h.mu.Lock()
	c, ok := h.cache[url]
	h.mu.Unlock()
	if !ok || time.Since(c.at) > h.ttl {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", CatalogUserAgent())
		req.Header.Set("Accept", "application/json")
		res, err := h.client.Do(req)
		if err != nil {
			return pufferpanel.CreateError(fmt.Sprintf("%s: %v", ErrCatalogUpstream.Message, err), ErrCatalogUpstream.Code)
		}
		defer res.Body.Close()
		if res.StatusCode == http.StatusNotFound {
			return ErrCatalogNotFound
		}
		if res.StatusCode != http.StatusOK {
			return pufferpanel.CreateError(fmt.Sprintf("%s (HTTP %d from %s)", ErrCatalogUpstream.Message, res.StatusCode, req.URL.Host), ErrCatalogUpstream.Code)
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, maxCatalogBody))
		if err != nil {
			return pufferpanel.CreateError(fmt.Sprintf("%s: %v", ErrCatalogUpstream.Message, err), ErrCatalogUpstream.Code)
		}
		c = cachedBody{data: data, at: time.Now()}
		h.mu.Lock()
		if len(h.cache) > 500 {
			h.cache = map[string]cachedBody{}
		}
		h.cache[url] = c
		h.mu.Unlock()
	}
	if err := json.Unmarshal(c.data, out); err != nil {
		return pufferpanel.CreateError(fmt.Sprintf("%s: %v", ErrCatalogUpstream.Message, err), ErrCatalogUpstream.Code)
	}
	return nil
}
