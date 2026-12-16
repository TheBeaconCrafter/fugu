package network

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// paperFill is the PaperMC fill API v3 (paper, folia, velocity, waterfall).
type paperFill struct {
	h    *catalogHTTP
	base string
}

func (p *paperFill) Versions(ctx context.Context, project string) ([]CatalogVersion, error) {
	var raw json.RawMessage
	if err := p.h.get(ctx, fmt.Sprintf("%s/v3/projects/%s/versions", p.base, url.PathEscape(project)), &raw); err != nil {
		return nil, err
	}
	type item struct {
		Version struct {
			ID      string `json:"id"`
			Support struct {
				Status string `json:"status"`
			} `json:"support"`
		} `json:"version"`
	}
	var items []item
	if len(raw) > 0 && raw[0] == '{' {
		var wrapped struct {
			Versions []item `json:"versions"`
		}
		if err := json.Unmarshal(raw, &wrapped); err != nil {
			return nil, ErrCatalogUpstream
		}
		items = wrapped.Versions
	} else if err := json.Unmarshal(raw, &items); err != nil {
		return nil, ErrCatalogUpstream
	}
	out := make([]CatalogVersion, 0, len(items))
	for _, it := range items {
		if it.Version.ID != "" {
			out = append(out, CatalogVersion{Version: it.Version.ID, Stable: isStableName(it.Version.ID)})
		}
	}
	return out, nil
}

func (p *paperFill) Builds(ctx context.Context, project, version string) ([]CatalogBuild, error) {
	var raw json.RawMessage
	if err := p.h.get(ctx, fmt.Sprintf("%s/v3/projects/%s/versions/%s/builds", p.base, url.PathEscape(project), url.PathEscape(version)), &raw); err != nil {
		return nil, err
	}
	type download struct {
		Name      string `json:"name"`
		Checksums struct {
			SHA256 string `json:"sha256"`
		} `json:"checksums"`
		Size int64  `json:"size"`
		URL  string `json:"url"`
	}
	type build struct {
		ID        int                 `json:"id"`
		Time      *time.Time          `json:"time"`
		Channel   string              `json:"channel"`
		Downloads map[string]download `json:"downloads"`
	}
	var builds []build
	if len(raw) > 0 && raw[0] == '{' {
		var wrapped struct {
			Builds []build `json:"builds"`
		}
		if err := json.Unmarshal(raw, &wrapped); err != nil {
			return nil, ErrCatalogUpstream
		}
		builds = wrapped.Builds
	} else if err := json.Unmarshal(raw, &builds); err != nil {
		return nil, ErrCatalogUpstream
	}
	sort.SliceStable(builds, func(i, j int) bool { return builds[i].ID > builds[j].ID })
	out := make([]CatalogBuild, 0, len(builds))
	for _, b := range builds {
		d, ok := b.Downloads["server:default"]
		if !ok {
			for _, x := range b.Downloads {
				d = x
				break
			}
		}
		if d.URL == "" {
			continue
		}
		out = append(out, CatalogBuild{Type: project, Version: version, Build: strconv.Itoa(b.ID), Channel: strings.ToLower(b.Channel),
			FileName: d.Name, URL: d.URL, Size: d.Size, Time: b.Time, Checksums: Checksums{SHA256: d.Checksums.SHA256}})
	}
	return out, nil
}

// purpurAPI is api.purpurmc.org v2.
type purpurAPI struct {
	h    *catalogHTTP
	base string
}

func (p *purpurAPI) Versions(ctx context.Context, _ string) ([]CatalogVersion, error) {
	var v struct {
		Versions []string `json:"versions"`
	}
	if err := p.h.get(ctx, p.base+"/v2/purpur", &v); err != nil {
		return nil, err
	}
	out := make([]CatalogVersion, 0, len(v.Versions))
	for _, s := range v.Versions {
		out = append(out, CatalogVersion{Version: s, Stable: isStableName(s)})
	}
	return out, nil
}

func (p *purpurAPI) Builds(ctx context.Context, _, version string) ([]CatalogBuild, error) {
	var v struct {
		Builds struct {
			Latest string   `json:"latest"`
			All    []string `json:"all"`
		} `json:"builds"`
	}
	base := p.base + "/v2/purpur/" + url.PathEscape(version)
	if err := p.h.get(ctx, base, &v); err != nil {
		return nil, err
	}
	all := append([]string{}, v.Builds.All...)
	sort.SliceStable(all, func(i, j int) bool {
		a, _ := strconv.Atoi(all[i])
		b, _ := strconv.Atoi(all[j])
		return a > b
	})
	if len(all) > 50 {
		all = all[:50]
	}
	out := make([]CatalogBuild, 0, len(all))
	for i, b := range all {
		build := CatalogBuild{Type: SoftwarePurpur, Version: version, Build: b, FileName: fmt.Sprintf("purpur-%s-%s.jar", version, b),
			URL: base + "/" + url.PathEscape(b) + "/download"}
		if i == 0 {
			var d struct {
				MD5       string `json:"md5"`
				Timestamp int64  `json:"timestamp"`
			}
			if err := p.h.get(ctx, base+"/"+url.PathEscape(b), &d); err == nil {
				build.MD5 = d.MD5
				if d.Timestamp > 0 {
					t := time.UnixMilli(d.Timestamp).UTC()
					build.Time = &t
				}
			}
		}
		out = append(out, build)
	}
	return out, nil
}

// fabricMeta is meta.fabricmc.net v2. A build is a loader version; the jar is the server launcher.
type fabricMeta struct {
	h    *catalogHTTP
	base string
}

func (f *fabricMeta) Versions(ctx context.Context, _ string) ([]CatalogVersion, error) {
	var v []struct {
		Version string `json:"version"`
		Stable  bool   `json:"stable"`
	}
	if err := f.h.get(ctx, f.base+"/v2/versions/game", &v); err != nil {
		return nil, err
	}
	out := make([]CatalogVersion, 0, len(v))
	for _, x := range v {
		out = append(out, CatalogVersion{Version: x.Version, Stable: x.Stable})
	}
	return out, nil
}

func (f *fabricMeta) Builds(ctx context.Context, _, mc string) ([]CatalogBuild, error) {
	var loaders []struct {
		Loader struct {
			Version string `json:"version"`
			Stable  bool   `json:"stable"`
		} `json:"loader"`
	}
	if err := f.h.get(ctx, f.base+"/v2/versions/loader/"+url.PathEscape(mc), &loaders); err != nil {
		return nil, err
	}
	var installers []struct {
		Version string `json:"version"`
		Stable  bool   `json:"stable"`
	}
	if err := f.h.get(ctx, f.base+"/v2/versions/installer", &installers); err != nil {
		return nil, err
	}
	installer := ""
	for _, i := range installers {
		if i.Stable {
			installer = i.Version
			break
		}
	}
	if installer == "" && len(installers) > 0 {
		installer = installers[0].Version
	}
	if installer == "" {
		return nil, ErrCatalogUpstream
	}
	out := make([]CatalogBuild, 0, len(loaders))
	for _, l := range loaders {
		channel := "stable"
		if !l.Loader.Stable {
			channel = "beta"
		}
		out = append(out, CatalogBuild{Type: SoftwareFabric, Version: mc, Build: l.Loader.Version, Channel: channel,
			FileName: fmt.Sprintf("fabric-server-mc.%s-loader.%s-launcher.%s.jar", mc, l.Loader.Version, installer),
			URL:      fmt.Sprintf("%s/v2/versions/loader/%s/%s/%s/server/jar", f.base, url.PathEscape(mc), url.PathEscape(l.Loader.Version), url.PathEscape(installer))})
	}
	return out, nil
}

// mojangManifest is Mojang's version manifest (vanilla).
type mojangManifest struct {
	h   *catalogHTTP
	url string
}

type mojangVersions struct {
	Versions []struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		URL  string `json:"url"`
	} `json:"versions"`
}

func (m *mojangManifest) Versions(ctx context.Context, _ string) ([]CatalogVersion, error) {
	var v mojangVersions
	if err := m.h.get(ctx, m.url, &v); err != nil {
		return nil, err
	}
	out := make([]CatalogVersion, 0, len(v.Versions))
	for _, x := range v.Versions {
		if x.Type == "release" || x.Type == "snapshot" {
			out = append(out, CatalogVersion{Version: x.ID, Stable: x.Type == "release"})
		}
	}
	return out, nil
}

func (m *mojangManifest) Builds(ctx context.Context, _, version string) ([]CatalogBuild, error) {
	var v mojangVersions
	if err := m.h.get(ctx, m.url, &v); err != nil {
		return nil, err
	}
	for _, x := range v.Versions {
		if x.ID != version {
			continue
		}
		var d struct {
			Downloads struct {
				Server struct {
					SHA1 string `json:"sha1"`
					Size int64  `json:"size"`
					URL  string `json:"url"`
				} `json:"server"`
			} `json:"downloads"`
		}
		if err := m.h.get(ctx, x.URL, &d); err != nil {
			return nil, err
		}
		if d.Downloads.Server.URL == "" {
			return []CatalogBuild{}, nil
		}
		return []CatalogBuild{{Type: SoftwareVanilla, Version: version, FileName: "minecraft_server." + version + ".jar",
			URL: d.Downloads.Server.URL, Size: d.Downloads.Server.Size, Checksums: Checksums{SHA1: d.Downloads.Server.SHA1}}}, nil
	}
	return nil, ErrCatalogNotFound
}

// githubReleases lists GitHub releases with jar assets. As a plugin source the id is "owner:repo" or
// "owner/repo". The version is the release tag without a leading "v"; the asset is the first .jar that matches
// the query's Asset regular expression (any .jar but -sources/-javadoc without one). Releases are listed newest
// published first; drafts are skipped, prereleases are listed with channel "prerelease". GitHub releases carry no
// Minecraft version metadata, so GameVersions stays empty (compatible with every Minecraft version; the jar's
// descriptor decides the platform). The token (panel.network.githubToken) is only sent to the API base.
type githubReleases struct {
	h     *catalogHTTP
	base  string
	token func() string
}

type githubRelease struct {
	TagName     string     `json:"tag_name"`
	Name        string     `json:"name"`
	Prerelease  bool       `json:"prerelease"`
	Draft       bool       `json:"draft"`
	PublishedAt *time.Time `json:"published_at"`
	Assets      []struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Size   int64  `json:"size"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

var reGitHubRepo = regexp.MustCompile(`^[A-Za-z0-9_.-]+[:/][A-Za-z0-9_.-]+$`)

func (g *githubReleases) releases(ctx context.Context, repo string) ([]githubRelease, error) {
	if !reGitHubRepo.MatchString(repo) {
		return nil, Invalid("a GitHub source is written owner:repo")
	}
	repo = strings.Replace(repo, ":", "/", 1)
	headers := map[string]string{"Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28"}
	if g.token != nil {
		if t := strings.TrimSpace(g.token()); t != "" {
			headers["Authorization"] = "Bearer " + t
		}
	}
	var out []githubRelease
	if err := g.h.getWith(ctx, g.base+"/repos/"+repo+"/releases?per_page=30", headers, &out); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].PublishedAt == nil || out[j].PublishedAt == nil {
			return out[i].PublishedAt != nil
		}
		return out[i].PublishedAt.After(*out[j].PublishedAt)
	})
	return out, nil
}

func (g *githubReleases) Search(context.Context, PluginQuery) ([]CatalogPlugin, error) {
	return nil, ErrCatalogUnsupported
}

func (g *githubReleases) Versions(ctx context.Context, repo string, q PluginQuery) ([]CatalogPluginVersion, error) {
	releases, err := g.releases(ctx, repo)
	if err != nil {
		return nil, err
	}
	var re *regexp.Regexp
	if q.Asset != "" {
		if re, err = regexp.Compile(q.Asset); err != nil {
			return nil, Invalid("asset pattern: %v", err)
		}
	}
	out := []CatalogPluginVersion{}
	for _, r := range releases {
		if r.Draft {
			continue
		}
		for _, a := range r.Assets {
			if !strings.HasSuffix(strings.ToLower(a.Name), ".jar") || (re != nil && !re.MatchString(a.Name)) {
				continue
			}
			if re == nil && (strings.Contains(a.Name, "-sources") || strings.Contains(a.Name, "-javadoc")) {
				continue
			}
			channel := "release"
			if r.Prerelease {
				channel = "prerelease"
			}
			v := CatalogPluginVersion{Source: "github", ProjectID: repo, ID: r.TagName, Name: firstNonEmpty(r.Name, r.TagName),
				Version: strings.TrimPrefix(r.TagName, "v"), Channel: channel, Published: r.PublishedAt, FileName: a.Name, URL: a.URL, Size: a.Size}
			if algo, sum, ok := strings.Cut(a.Digest, ":"); ok && algo == "sha256" {
				v.SHA256 = sum
			}
			out = append(out, v)
			break
		}
	}
	return out, nil
}

// githubSoftware serves server software from a repository's releases (NanoLimbo).
type githubSoftware struct {
	gh   *githubReleases
	repo string
}

func (g *githubSoftware) Versions(ctx context.Context, _ string) ([]CatalogVersion, error) {
	versions, err := g.gh.Versions(ctx, g.repo, PluginQuery{})
	if err != nil {
		return nil, err
	}
	out := make([]CatalogVersion, 0, len(versions))
	for _, v := range versions {
		out = append(out, CatalogVersion{Version: v.Version, Stable: v.Channel == "release"})
	}
	return out, nil
}

func (g *githubSoftware) Builds(ctx context.Context, softwareType, version string) ([]CatalogBuild, error) {
	versions, err := g.gh.Versions(ctx, g.repo, PluginQuery{})
	if err != nil {
		return nil, err
	}
	for _, v := range versions {
		if v.Version == version {
			return []CatalogBuild{{Type: softwareType, Version: v.Version, Build: v.ID, Channel: v.Channel, FileName: v.FileName, URL: v.URL,
				Size: v.Size, Time: v.Published, Checksums: v.Checksums}}, nil
		}
	}
	return nil, ErrCatalogNotFound
}

// modrinthAPI is Modrinth API v2.
type modrinthAPI struct {
	h    *catalogHTTP
	base string
}

// modLoaders are platforms whose add-ons are mods, not plugins.
var modLoaders = map[string]bool{PlatformFabric: true, PlatformForge: true, PlatformNeoForge: true, PlatformQuilt: true}

func (m *modrinthAPI) Search(ctx context.Context, q PluginQuery) ([]CatalogPlugin, error) {
	limit := q.Limit
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	facets := [][]string{}
	if q.Platform != "" {
		kind := "plugin"
		if modLoaders[q.Platform] {
			kind = "mod"
		}
		facets = append(facets, []string{"project_type:" + kind}, []string{"categories:" + q.Platform})
	}
	if q.MC != "" {
		facets = append(facets, []string{"versions:" + q.MC})
	}
	v := url.Values{"query": {q.Query}, "limit": {strconv.Itoa(limit)}}
	if len(facets) > 0 {
		data, _ := json.Marshal(facets)
		v.Set("facets", string(data))
	}
	var res struct {
		Hits []struct {
			ProjectID   string   `json:"project_id"`
			Slug        string   `json:"slug"`
			Title       string   `json:"title"`
			Description string   `json:"description"`
			Author      string   `json:"author"`
			Downloads   int64    `json:"downloads"`
			IconURL     string   `json:"icon_url"`
			Categories  []string `json:"categories"`
			Versions    []string `json:"versions"`
		} `json:"hits"`
	}
	if err := m.h.get(ctx, m.base+"/v2/search?"+v.Encode(), &res); err != nil {
		return nil, err
	}
	out := make([]CatalogPlugin, 0, len(res.Hits))
	for _, h := range res.Hits {
		out = append(out, CatalogPlugin{Source: "modrinth", ID: h.ProjectID, Slug: h.Slug, Name: h.Title, Description: h.Description,
			Author: h.Author, Downloads: h.Downloads, IconURL: h.IconURL, Platforms: h.Categories, GameVersions: h.Versions})
	}
	return out, nil
}

func (m *modrinthAPI) Versions(ctx context.Context, id string, q PluginQuery) ([]CatalogPluginVersion, error) {
	v := url.Values{}
	if q.Platform != "" {
		data, _ := json.Marshal(modrinthLoaders(q.Platform))
		v.Set("loaders", string(data))
	}
	if q.MC != "" {
		data, _ := json.Marshal([]string{q.MC})
		v.Set("game_versions", string(data))
	}
	u := m.base + "/v2/project/" + url.PathEscape(id) + "/version"
	if len(v) > 0 {
		u += "?" + v.Encode()
	}
	var res []struct {
		ID            string     `json:"id"`
		ProjectID     string     `json:"project_id"`
		Name          string     `json:"name"`
		VersionNumber string     `json:"version_number"`
		VersionType   string     `json:"version_type"`
		GameVersions  []string   `json:"game_versions"`
		Loaders       []string   `json:"loaders"`
		DatePublished *time.Time `json:"date_published"`
		Files         []struct {
			Hashes struct {
				SHA512 string `json:"sha512"`
				SHA1   string `json:"sha1"`
			} `json:"hashes"`
			URL      string `json:"url"`
			Filename string `json:"filename"`
			Primary  bool   `json:"primary"`
			Size     int64  `json:"size"`
		} `json:"files"`
	}
	if err := m.h.get(ctx, u, &res); err != nil {
		return nil, err
	}
	out := make([]CatalogPluginVersion, 0, len(res))
	for _, r := range res {
		if len(r.Files) == 0 {
			continue
		}
		f := r.Files[0]
		for _, x := range r.Files {
			if x.Primary {
				f = x
				break
			}
		}
		out = append(out, CatalogPluginVersion{Source: "modrinth", ProjectID: r.ProjectID, ID: r.ID, Name: r.Name, Version: r.VersionNumber,
			Channel: r.VersionType, Platforms: r.Loaders, GameVersions: r.GameVersions, Published: r.DatePublished, FileName: f.Filename,
			URL: f.URL, Size: f.Size, Checksums: Checksums{SHA512: f.Hashes.SHA512, SHA1: f.Hashes.SHA1}})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Published == nil || out[j].Published == nil {
			return false
		}
		return out[i].Published.After(*out[j].Published)
	})
	return out, nil
}

// modrinthLoaders maps a platform to the Modrinth loaders whose plugins run on it.
func modrinthLoaders(platform string) []string {
	switch platform {
	case PlatformPaper, SoftwarePurpur, SoftwareFolia:
		return []string{"paper", "spigot", "bukkit", "purpur", "folia"}
	case PlatformBukkit, SoftwareSpigot:
		return []string{"spigot", "bukkit"}
	case SoftwareBungeeCord, SoftwareWaterfall, PlatformBungee:
		return []string{"bungeecord", "waterfall"}
	}
	return []string{platform}
}

// hangarAPI is Hangar API v1 (hangar.papermc.io).
type hangarAPI struct {
	h    *catalogHTTP
	base string
}

func hangarPlatform(p string) string {
	switch p {
	case SoftwareVelocity:
		return "VELOCITY"
	case SoftwareWaterfall, SoftwareBungeeCord, PlatformBungee:
		return "WATERFALL"
	case "":
		return ""
	}
	return "PAPER"
}

func (h *hangarAPI) Search(ctx context.Context, q PluginQuery) ([]CatalogPlugin, error) {
	limit := q.Limit
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	v := url.Values{"q": {q.Query}, "limit": {strconv.Itoa(limit)}, "offset": {"0"}}
	if p := hangarPlatform(q.Platform); p != "" {
		v.Set("platform", p)
	}
	if q.MC != "" {
		v.Set("version", q.MC)
	}
	var res struct {
		Result []struct {
			Name      string `json:"name"`
			Namespace struct {
				Owner string `json:"owner"`
				Slug  string `json:"slug"`
			} `json:"namespace"`
			Description string `json:"description"`
			AvatarURL   string `json:"avatarUrl"`
			Stats       struct {
				Downloads int64 `json:"downloads"`
			} `json:"stats"`
		} `json:"result"`
	}
	if err := h.h.get(ctx, h.base+"/api/v1/projects?"+v.Encode(), &res); err != nil {
		return nil, err
	}
	out := make([]CatalogPlugin, 0, len(res.Result))
	for _, r := range res.Result {
		out = append(out, CatalogPlugin{Source: "hangar", ID: r.Namespace.Slug, Slug: r.Namespace.Slug, Name: r.Name, Description: r.Description,
			Author: r.Namespace.Owner, Downloads: r.Stats.Downloads, IconURL: r.AvatarURL})
	}
	return out, nil
}

func (h *hangarAPI) Versions(ctx context.Context, id string, q PluginQuery) ([]CatalogPluginVersion, error) {
	v := url.Values{"limit": {"25"}, "offset": {"0"}}
	platform := hangarPlatform(q.Platform)
	if platform != "" {
		v.Set("platform", platform)
	}
	if q.MC != "" && platform != "" {
		v.Set("platformVersion", q.MC)
	}
	var res struct {
		Result []struct {
			Name      string     `json:"name"`
			CreatedAt *time.Time `json:"createdAt"`
			Channel   struct {
				Name string `json:"name"`
			} `json:"channel"`
			Downloads map[string]struct {
				FileInfo *struct {
					Name       string `json:"name"`
					SizeBytes  int64  `json:"sizeBytes"`
					SHA256Hash string `json:"sha256Hash"`
				} `json:"fileInfo"`
				ExternalURL string `json:"externalUrl"`
				DownloadURL string `json:"downloadUrl"`
			} `json:"downloads"`
			PlatformDependencies map[string][]string `json:"platformDependencies"`
		} `json:"result"`
	}
	if err := h.h.get(ctx, h.base+"/api/v1/projects/"+url.PathEscape(id)+"/versions?"+v.Encode(), &res); err != nil {
		return nil, err
	}
	out := []CatalogPluginVersion{}
	for _, r := range res.Result {
		keys := sortedMapKeys(r.Downloads)
		if platform != "" {
			if _, ok := r.Downloads[platform]; ok {
				keys = []string{platform}
			}
		}
		for _, k := range keys {
			d := r.Downloads[k]
			u := firstNonEmpty(d.DownloadURL, d.ExternalURL)
			if u == "" {
				continue
			}
			pv := CatalogPluginVersion{Source: "hangar", ProjectID: id, ID: r.Name, Name: r.Name, Version: r.Name, Channel: strings.ToLower(r.Channel.Name),
				Platforms: []string{strings.ToLower(k)}, GameVersions: r.PlatformDependencies[k], Published: r.CreatedAt, URL: u}
			if d.FileInfo != nil {
				pv.FileName, pv.Size, pv.SHA256 = d.FileInfo.Name, d.FileInfo.SizeBytes, d.FileInfo.SHA256Hash
			}
			if pv.FileName == "" {
				pv.FileName = path.Base(u)
			}
			out = append(out, pv)
			break
		}
	}
	return out, nil
}
