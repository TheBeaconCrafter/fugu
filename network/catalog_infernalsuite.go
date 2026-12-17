package network

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
)

// InfernalSuite's build API (api.infernalsuite.com) serves AdvancedSlimePaper (project "asp"): the server jar
// (asp-server.jar) and the ASP plugin (asp-plugin-<version>.jar) of every build, with checksums. Builds have
// no number and the plugin is versioned by commit, so updates are told apart by sha256.

// PluginSourceInfernalSuite is the plugin source of InfernalSuite projects (the ASP plugin).
const PluginSourceInfernalSuite = "infernalsuite"

// aspProject is the InfernalSuite project slug of AdvancedSlimePaper.
const aspProject = "asp"

// aspBuildLimit caps the builds listed per Minecraft version.
const aspBuildLimit = 50

type infernalSuiteAPI struct {
	h    *catalogHTTP
	base string
}

type infernalFile struct {
	ID         string `json:"id"`
	FileName   string `json:"fileName"`
	SHA256     string `json:"sha256Hash"`
	SHA512     string `json:"sha512Hash"`
	SHA1       string `json:"sha1Hash"`
	MD5        string `json:"mD5Hash"`
	UploadDate int64  `json:"uploadDate"`
}

type infernalBuild struct {
	ID        string         `json:"id"`
	Date      int64          `json:"date"`
	Branch    string         `json:"branch"`
	MCVersion []string       `json:"mcVersion"`
	Files     []infernalFile `json:"files"`
}

// aspBranchChannel is the channel of a build branch: main and develop are what InfernalSuite publishes as
// latest, dev/, ver/ and mc/ branches are previews of a Minecraft version; anything else (pull requests,
// feature branches, upstream merges) is not offered ("").
func aspBranchChannel(branch string) string {
	switch {
	case branch == "main" || branch == "develop":
		return "release"
	case strings.HasPrefix(branch, "dev/") || strings.HasPrefix(branch, "ver/") || strings.HasPrefix(branch, "mc/"):
		return "beta"
	}
	return ""
}

// shortBuild is the build id people see (the first 8 characters of the build's UUID).
func shortBuild(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func (a *infernalSuiteAPI) project(p string) string {
	if p == "" || p == SoftwareASP {
		return aspProject
	}
	return p
}

// mcVersions lists the Minecraft versions a project has builds for, newest first.
func (a *infernalSuiteAPI) mcVersions(ctx context.Context, project string) ([]CatalogVersion, error) {
	var branches map[string][]string
	if err := a.h.get(ctx, fmt.Sprintf("%s/v1/projects/%s/branches", a.base, url.PathEscape(a.project(project))), &branches); err != nil {
		return nil, err
	}
	out := make([]CatalogVersion, 0, len(branches))
	for v, bs := range branches {
		usable := false
		for _, b := range bs {
			if aspBranchChannel(b) != "" {
				usable = true
				break
			}
		}
		if usable && reMCVersion.MatchString(v) {
			out = append(out, CatalogVersion{Version: v, Stable: isStableName(v)})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return compareVersions(out[i].Version, out[j].Version) > 0 })
	return out, nil
}

// builds lists the usable builds of a Minecraft version, newest first.
func (a *infernalSuiteAPI) builds(ctx context.Context, project, mc string) ([]infernalBuild, error) {
	var raw []infernalBuild
	if err := a.h.get(ctx, fmt.Sprintf("%s/v1/projects/%s/mcVersion/%s", a.base, url.PathEscape(a.project(project)), url.PathEscape(mc)), &raw); err != nil {
		return nil, err
	}
	out := make([]infernalBuild, 0, len(raw))
	for _, b := range raw {
		if b.ID != "" && aspBranchChannel(b.Branch) != "" {
			out = append(out, b)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date > out[j].Date })
	if len(out) > aspBuildLimit {
		out = out[:aspBuildLimit]
	}
	return out, nil
}

func (a *infernalSuiteAPI) downloadURL(project, build, file string) string {
	return fmt.Sprintf("%s/v1/projects/%s/%s/download/%s", a.base, url.PathEscape(a.project(project)), url.PathEscape(build), url.PathEscape(file))
}

func infernalTime(ms int64) *time.Time {
	if ms <= 0 {
		return nil
	}
	t := time.UnixMilli(ms).UTC()
	return &t
}

// isSideJar reports source and javadoc jars, which every build carries next to the real ones.
func isSideJar(name string) bool {
	l := strings.ToLower(name)
	return strings.HasSuffix(l, "-sources.jar") || strings.HasSuffix(l, "-javadoc.jar")
}

// aspSoftware is the SoftwareProvider of ASP.
type aspSoftware struct{ api *infernalSuiteAPI }

// Versions implements SoftwareProvider for ASP.
func (s *aspSoftware) Versions(ctx context.Context, _ string) ([]CatalogVersion, error) {
	return s.api.mcVersions(ctx, aspProject)
}

// Builds implements SoftwareProvider for ASP: the asp-server.jar of each build.
func (s *aspSoftware) Builds(ctx context.Context, _, version string) ([]CatalogBuild, error) {
	a := s.api
	builds, err := a.builds(ctx, aspProject, version)
	if err != nil {
		return nil, err
	}
	out := make([]CatalogBuild, 0, len(builds))
	for _, b := range builds {
		for _, f := range b.Files {
			if f.FileName != "asp-server.jar" || f.ID == "" {
				continue
			}
			out = append(out, CatalogBuild{Type: SoftwareASP, Version: version, Build: shortBuild(b.ID), Channel: aspBranchChannel(b.Branch),
				FileName: fmt.Sprintf("asp-%s-%s.jar", version, shortBuild(b.ID)), URL: a.downloadURL(aspProject, b.ID, f.ID), Time: infernalTime(b.Date),
				Checksums: Checksums{SHA256: f.SHA256, SHA512: f.SHA512, SHA1: f.SHA1, MD5: f.MD5}})
			break
		}
	}
	return out, nil
}

// Search implements PluginProvider: InfernalSuite has no plugin search.
func (a *infernalSuiteAPI) Search(context.Context, PluginQuery) ([]CatalogPlugin, error) {
	return []CatalogPlugin{}, nil
}

// aspPluginAsset is the default asset of the ASP plugin.
const aspPluginAsset = `^asp-plugin-.*\.jar$`

// Versions implements PluginProvider: the plugin jars (q.Asset, default the ASP plugin) of the builds for q.MC
// (default the newest Minecraft version), newest first. A version is "<build>" with the jar's sha256.
func (a *infernalSuiteAPI) Versions(ctx context.Context, id string, q PluginQuery) ([]CatalogPluginVersion, error) {
	project := a.project(strings.ToLower(strings.TrimSpace(id)))
	asset := firstNonEmpty(q.Asset, aspPluginAsset)
	re, err := regexp.Compile(asset)
	if err != nil {
		return nil, Invalid("asset is not a regular expression: %v", err)
	}
	mc := VersionNumber(q.MC)
	if mc == "" {
		versions, err := a.mcVersions(ctx, project)
		if err != nil {
			return nil, err
		}
		for _, v := range versions {
			if v.Stable {
				mc = v.Version
				break
			}
		}
		if mc == "" {
			return []CatalogPluginVersion{}, nil
		}
	}
	builds, err := a.builds(ctx, project, mc)
	if err != nil {
		if isCatalogNotFound(err) {
			return []CatalogPluginVersion{}, nil
		}
		return nil, err
	}
	out := make([]CatalogPluginVersion, 0, len(builds))
	for _, b := range builds {
		for _, f := range b.Files {
			if f.ID == "" || isSideJar(f.FileName) || !re.MatchString(f.FileName) {
				continue
			}
			out = append(out, CatalogPluginVersion{Source: PluginSourceInfernalSuite, ProjectID: project, ID: b.ID, Name: f.FileName,
				Version: shortBuild(b.ID), Channel: aspBranchChannel(b.Branch), Platforms: []string{PlatformPaper}, GameVersions: b.MCVersion,
				Published: infernalTime(b.Date), FileName: f.FileName, URL: a.downloadURL(project, b.ID, f.ID),
				Checksums: Checksums{SHA256: f.SHA256, SHA512: f.SHA512, SHA1: f.SHA1, MD5: f.MD5}})
			break
		}
	}
	return out, nil
}

func isCatalogNotFound(err error) bool {
	var perr *pufferpanel.Error
	return errors.As(err, &perr) && perr.Code == ErrCatalogNotFound.Code
}
