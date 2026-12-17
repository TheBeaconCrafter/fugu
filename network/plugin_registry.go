package network

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// Plugin registry: one logical plugin (LuckPerms) has a different download per server platform (the Bukkit jar
// on Paper, the Velocity jar on Velocity, a mod on Fabric). A logical plugin lists variants keyed by platform,
// each with its catalog source. Sources are resolved per server, in this order:
//
//  1. remembered mapping (network_plugin_mappings) for the plugin's descriptor id and the server's platform,
//     then for every platform ("");
//  2. the built-in registry (known_plugins.json) by descriptor id or name;
//  3. catalog plugins of stored blueprints with the same name;
//  4. a catalog search (Modrinth, then Hangar), only where the caller allows it.
//
// SpigotMC is not a source: its API has no reliable downloads for many plugins.

//go:embed known_plugins.json
var knownPluginsJSON []byte

// Plugin platform keys of variants.
const (
	PlatformKeyPaper      = "paper"
	PlatformKeyPurpur     = "purpur"
	PlatformKeyASP        = "asp"
	PlatformKeyFolia      = "folia"
	PlatformKeySpigot     = "spigot"
	PlatformKeyBukkit     = "bukkit"
	PlatformKeyVelocity   = "velocity"
	PlatformKeyBungeeCord = "bungeecord"
	PlatformKeyWaterfall  = "waterfall"
	PlatformKeyFabric     = "fabric"
	PlatformKeyForge      = "forge"
	PlatformKeyNeoForge   = "neoforge"
	PlatformKeySponge     = "sponge"
)

// PlatformKeys are the variant platform keys a server software runs, most specific first.
func PlatformKeys(software string) []string {
	switch software {
	case SoftwarePaper:
		return []string{PlatformKeyPaper, PlatformKeySpigot, PlatformKeyBukkit}
	case SoftwarePurpur:
		return []string{PlatformKeyPurpur, PlatformKeyPaper, PlatformKeySpigot, PlatformKeyBukkit}
	case SoftwareASP:
		// ASP plugins are listed under paper; the ASP plugin itself comes from InfernalSuite
		return []string{PlatformKeyASP, PlatformKeyPaper, PlatformKeySpigot, PlatformKeyBukkit}
	case SoftwareFolia:
		return []string{PlatformKeyFolia}
	case SoftwareSpigot:
		return []string{PlatformKeySpigot, PlatformKeyBukkit}
	case SoftwareVelocity:
		return []string{PlatformKeyVelocity}
	case SoftwareBungeeCord:
		return []string{PlatformKeyBungeeCord, PlatformKeyWaterfall}
	case SoftwareWaterfall:
		return []string{PlatformKeyWaterfall, PlatformKeyBungeeCord}
	case SoftwareFabric:
		return []string{PlatformKeyFabric}
	case SoftwareForge:
		return []string{PlatformKeyForge}
	case SoftwareNeoForge:
		return []string{PlatformKeyNeoForge}
	}
	return nil
}

// queryPlatform is the catalog platform (PluginQuery.Platform) of a server software (as sourcePlatform).
func queryPlatform(software string) string {
	switch software {
	case SoftwareVelocity:
		return PlatformVelocity
	case SoftwareBungeeCord, SoftwareWaterfall:
		return SoftwareWaterfall
	case SoftwareFabric, SoftwareForge, SoftwareNeoForge:
		return software
	case SoftwarePaper, SoftwarePurpur, SoftwareASP, SoftwareFolia, SoftwareSpigot:
		return PlatformPaper
	}
	return ""
}

var validPlatformKeys = map[string]bool{PlatformKeyPaper: true, PlatformKeyPurpur: true, PlatformKeyASP: true, PlatformKeyFolia: true, PlatformKeySpigot: true,
	PlatformKeyBukkit: true, PlatformKeyVelocity: true, PlatformKeyBungeeCord: true, PlatformKeyWaterfall: true, PlatformKeyFabric: true,
	PlatformKeyForge: true, PlatformKeyNeoForge: true, PlatformKeySponge: true}

// PluginVariant is the download of a logical plugin for some platforms.
type PluginVariant struct {
	// Platforms are platform keys (paper, purpur, folia, spigot, bukkit, velocity, bungeecord, waterfall, fabric,
	// forge, neoforge, sponge).
	Platforms []string `json:"platforms"`
	// Source is modrinth, hangar or github; ID the project id/slug or owner/repo.
	Source string `json:"source"`
	ID     string `json:"id"`
	// Asset is a GitHub asset regular expression.
	Asset      string `json:"asset,omitempty"`
	Prerelease bool   `json:"prerelease,omitempty"`
}

// LogicalPlugin is one plugin across platforms.
type LogicalPlugin struct {
	// Key names the plugin in blueprints (source auto) and update requests.
	Key  string `json:"key"`
	Name string `json:"name"`
	// IDs are the lowercased descriptor ids the plugin's jars have on the platforms.
	IDs      []string        `json:"ids"`
	Notes    string          `json:"notes,omitempty"`
	Variants []PluginVariant `json:"variants"`
}

// Variant returns the variant for a server software (nil: none) and the platform key it matched.
func (l *LogicalPlugin) Variant(software string) (*PluginVariant, string) {
	for _, k := range PlatformKeys(software) {
		for i := range l.Variants {
			if containsString(l.Variants[i].Platforms, k) {
				return &l.Variants[i], k
			}
		}
	}
	return nil, ""
}

var (
	knownPluginsOnce sync.Once
	knownPlugins     []LogicalPlugin
	// knownByID and knownByName index knownPlugins (the first entry wins): by key and descriptor id, and by
	// normalized name and key. Lists resolve every installed plugin, so a scan with a regexp per entry added up.
	knownByID    map[string]int
	knownByName  map[string]int
	reLogicalKey = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,99}$`)
)

// KnownPlugins returns the built-in registry.
func KnownPlugins() []LogicalPlugin {
	knownPluginsOnce.Do(func() {
		if err := json.Unmarshal(knownPluginsJSON, &knownPlugins); err != nil {
			panic("network: known_plugins.json: " + err.Error())
		}
		knownByID, knownByName = map[string]int{}, map[string]int{}
		first := func(m map[string]int, k string, i int) {
			if _, ok := m[k]; !ok {
				m[k] = i
			}
		}
		for i := range knownPlugins {
			first(knownByID, knownPlugins[i].Key, i)
			for _, id := range knownPlugins[i].IDs {
				first(knownByID, id, i)
			}
			for _, n := range []string{normName(knownPlugins[i].Name), normName(knownPlugins[i].Key)} {
				if n != "" {
					first(knownByName, n, i)
				}
			}
		}
	})
	return knownPlugins
}

// normName lowercases a name and drops everything but a-z and 0-9 ("Fancy Holograms" -> "fancyholograms").
func normName(s string) string {
	s = strings.ToLower(s)
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if c := s[i]; c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			b = append(b, c)
		}
	}
	return string(b)
}

// FindKnownPlugin finds a logical plugin by key, descriptor id or name.
func FindKnownPlugin(ref string) *LogicalPlugin {
	all := KnownPlugins()
	if i, ok := knownByID[strings.ToLower(strings.TrimSpace(ref))]; ok {
		return &all[i]
	}
	if n := normName(ref); n != "" {
		if i, ok := knownByName[n]; ok {
			return &all[i]
		}
	}
	return nil
}

// PluginRef is a catalog source of a plugin.
type PluginRef struct {
	Source     string `json:"source"`
	ID         string `json:"id"`
	Asset      string `json:"asset,omitempty"`
	Prerelease bool   `json:"prerelease,omitempty"`
}

// Resolution kinds (PluginResolution.By) and confidences.
const (
	ResolvedRemembered = "remembered"
	ResolvedKnown      = "known"
	ResolvedBlueprint  = "blueprint"
	ResolvedSearch     = "search"
	ResolvedNone       = "none"

	// ConfidenceNone is a resolution without a source (high, medium and low are the detection confidences).
	ConfidenceNone = "none"
)

// PluginResolution says where a plugin on a platform comes from.
type PluginResolution struct {
	// Logical is the registry key, when the plugin is a known one.
	Logical string `json:"logical,omitempty"`
	// Platform is the variant platform key that matched ("" for remembered all-platform mappings and searches).
	Platform string     `json:"platform,omitempty"`
	Source   *PluginRef `json:"source,omitempty"`
	// By is remembered, known, blueprint, search or none; Confidence high, medium, low or none.
	By         string `json:"by"`
	Confidence string `json:"confidence"`
	Message    string `json:"message,omitempty"`
}

// PluginIdent identifies an installed plugin for resolution.
type PluginIdent struct {
	// ID is the descriptor id (lowercase), Name the display name.
	ID   string
	Name string
	// Main is the main class, when known (search scoring only).
	Main     string
	Software string
	MC       string
}

// confidenceRank orders confidences (higher is better).
func confidenceRank(c string) int {
	switch c {
	case ConfidenceHigh:
		return 3
	case ConfidenceMedium:
		return 2
	case ConfidenceLow:
		return 1
	}
	return 0
}

// pluginResolver resolves installed plugins to catalog sources (remembered mapping, built-in registry,
// blueprints). One made by newPluginResolver reads the mappings and blueprints once, for lists and plans that
// resolve hundreds of plugins; the zero value with only db set reads them per plugin, as a single lookup needs.
type pluginResolver struct {
	db *gorm.DB
	// mappings holds every remembered mapping by plugin (nil: query per plugin).
	mappings map[string][]models.NetworkPluginMapping
	// blueprints are the stored blueprints' specs by name, parsed once on first use.
	blueprints       []*BlueprintSpec
	blueprintsOnce   sync.Once
	blueprintsFailed bool
}

// newPluginResolver reads every remembered mapping now; the blueprints are read when a plugin first needs them.
// When the mappings cannot be read, it queries them per plugin (and reports the error there).
func newPluginResolver(db *gorm.DB) *pluginResolver {
	r := &pluginResolver{db: db}
	if db == nil {
		return r
	}
	var rows []models.NetworkPluginMapping
	if err := db.Order("plugin, platform").Find(&rows).Error; err != nil {
		return r
	}
	r.mappings = map[string][]models.NetworkPluginMapping{}
	for _, row := range rows {
		r.mappings[row.Plugin] = append(r.mappings[row.Plugin], row)
	}
	return r
}

// remembered returns the remembered mapping of a plugin for a server software.
func (r *pluginResolver) remembered(pluginID, software string) (*models.NetworkPluginMapping, string, error) {
	var rows []models.NetworkPluginMapping
	if r.mappings != nil {
		rows = r.mappings[strings.ToLower(pluginID)]
	} else if err := r.db.Where("plugin = ?", strings.ToLower(pluginID)).Find(&rows).Error; err != nil {
		return nil, "", err
	}
	for _, k := range append(PlatformKeys(software), "") {
		for i := range rows {
			if rows[i].Platform == k {
				return &rows[i], k, nil
			}
		}
	}
	return nil, "", nil
}

// loadBlueprints reads and parses the stored blueprints (by name; broken ones are left out).
func (r *pluginResolver) loadBlueprints() {
	r.blueprintsOnce.Do(r.readBlueprints)
}

func (r *pluginResolver) readBlueprints() {
	var rows []models.NetworkBlueprint
	if r.db.Order("name").Find(&rows).Error != nil {
		r.blueprintsFailed = true
		return
	}
	for _, row := range rows {
		var spec BlueprintSpec
		if row.RawSpec == "" || json.Unmarshal([]byte(row.RawSpec), &spec) != nil {
			continue
		}
		r.blueprints = append(r.blueprints, &spec)
	}
}

// blueprintRef finds a catalog plugin of a stored blueprint with this name.
func (r *pluginResolver) blueprintRef(ident PluginIdent) *PluginRef {
	r.loadBlueprints()
	if r.blueprintsFailed {
		return nil
	}
	want := normName(firstNonEmpty(ident.Name, ident.ID))
	for _, spec := range r.blueprints {
		if PlatformKeys(spec.Software.Type) != nil && ident.Software != "" && queryPlatform(spec.Software.Type) != queryPlatform(ident.Software) {
			continue
		}
		for _, p := range spec.Plugins {
			if IsPluginCatalog(p.Source) && want != "" && normName(p.Name) == want {
				return &PluginRef{Source: p.Source, ID: p.ID, Asset: p.Asset, Prerelease: p.Prerelease}
			}
		}
	}
	return nil
}

// ResolvePlugin finds the catalog source of an installed plugin on a server software without searching:
// remembered mapping, built-in registry, blueprints. By is "none" when nothing matched.
func ResolvePlugin(db *gorm.DB, ident PluginIdent) (PluginResolution, error) {
	return (&pluginResolver{db: db}).resolve(ident)
}

func (r *pluginResolver) resolve(ident PluginIdent) (PluginResolution, error) {
	id := strings.ToLower(firstNonEmpty(ident.ID, ident.Name))
	m, platform, err := r.remembered(id, ident.Software)
	if err != nil {
		return PluginResolution{}, err
	}
	known := FindKnownPlugin(id)
	if known == nil && ident.Name != "" {
		known = FindKnownPlugin(ident.Name)
	}
	if m == nil && known != nil && known.Key != id {
		// a mapping remembered under the logical key
		if m, platform, err = r.remembered(known.Key, ident.Software); err != nil {
			return PluginResolution{}, err
		}
	}
	res := PluginResolution{By: ResolvedNone, Confidence: ConfidenceNone}
	if known != nil {
		res.Logical = known.Key
	}
	if m != nil {
		res.By, res.Confidence, res.Platform = ResolvedRemembered, ConfidenceHigh, platform
		res.Source = &PluginRef{Source: m.Source, ID: m.ProjectID, Asset: m.Asset, Prerelease: m.Prerelease}
		return res, nil
	}
	if known != nil {
		v, k := known.Variant(ident.Software)
		if v != nil {
			res.By, res.Confidence, res.Platform = ResolvedKnown, ConfidenceHigh, k
			res.Source = &PluginRef{Source: v.Source, ID: v.ID, Asset: v.Asset, Prerelease: v.Prerelease}
			return res, nil
		}
		res.Message = fmt.Sprintf("%s has no known build for %s", known.Name, firstNonEmpty(ident.Software, "this software"))
		if known.Notes != "" {
			res.Message += " (" + known.Notes + ")"
		}
		return res, nil
	}
	if ref := r.blueprintRef(ident); ref != nil {
		res.By, res.Confidence, res.Source = ResolvedBlueprint, ConfidenceMedium, ref
		return res, nil
	}
	return res, nil
}

// PluginCandidate is a catalog project that may be an installed plugin.
type PluginCandidate struct {
	Source    string `json:"source"`
	ID        string `json:"id"`
	Slug      string `json:"slug,omitempty"`
	Name      string `json:"name"`
	Author    string `json:"author,omitempty"`
	Downloads int64  `json:"downloads"`
	IconURL   string `json:"iconUrl,omitempty"`
	Asset     string `json:"asset,omitempty"`
	// Match is remembered, known, blueprint, exact (same name), slug (same slug) or partial; Score orders them.
	Match string `json:"match"`
	Score int    `json:"score"`
	// Latest is the newest release for the platform and Minecraft version (when looked up).
	Latest *CandidateVersion `json:"latest,omitempty"`
	// Error is set when the latest lookup failed.
	Error string `json:"error,omitempty"`
}

// CandidateVersion is a short catalog version.
type CandidateVersion struct {
	// Version is the catalog version string; Number its comparable version number ("v5.5.95-bukkit" -> 5.5.95).
	Version      string     `json:"version"`
	Number       string     `json:"number,omitempty"`
	Channel      string     `json:"channel,omitempty"`
	FileName     string     `json:"fileName,omitempty"`
	Published    *time.Time `json:"published,omitempty"`
	GameVersions []string   `json:"gameVersions,omitempty"`
}

// searchCandidates searches Modrinth, then Hangar for a plugin name and scores the hits.
func searchCandidates(ctx context.Context, env *Env, ident PluginIdent) ([]PluginCandidate, []string) {
	name := firstNonEmpty(ident.Name, ident.ID)
	want := normName(name)
	var out []PluginCandidate
	var warnings []string
	main := strings.ToLower(ident.Main)
	for _, source := range []string{PluginSourceModrinth, PluginSourceHangar} {
		hits, err := CatalogFor(env).SearchPlugins(ctx, source, PluginQuery{Query: name, Platform: queryPlatform(ident.Software), Limit: 10})
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s search: %v", source, err))
			continue
		}
		for i, h := range hits {
			c := PluginCandidate{Source: source, ID: h.ID, Slug: h.Slug, Name: h.Name, Author: h.Author, Downloads: h.Downloads, IconURL: h.IconURL}
			switch {
			case normName(h.Name) == want:
				c.Match, c.Score = "exact", 80
			case normName(h.Slug) == want:
				c.Match, c.Score = "slug", 70
			case want != "" && (strings.Contains(normName(h.Name), want) || strings.Contains(want, normName(h.Name))):
				c.Match, c.Score = "partial", 30
			default:
				c.Match, c.Score = "partial", 10
			}
			c.Score -= i // the catalog's own ranking breaks ties
			if source == PluginSourceModrinth {
				c.Score++
			}
			if a := strings.ToLower(h.Author); a != "" && main != "" && strings.Contains(main, normName(a)) {
				c.Score += 5
			}
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Downloads > out[j].Downloads
	})
	return out, warnings
}

// ResolvePluginWithSearch is ResolvePlugin, falling back to a catalog search: an exact name match is used with
// confidence medium (low when two projects share the name). The candidates are returned either way (search
// candidates only when a search ran).
func ResolvePluginWithSearch(ctx context.Context, env *Env, ident PluginIdent) (PluginResolution, []PluginCandidate, []string, error) {
	return (&pluginResolver{db: env.DB}).resolveWithSearch(ctx, env, ident)
}

func (r *pluginResolver) resolveWithSearch(ctx context.Context, env *Env, ident PluginIdent) (PluginResolution, []PluginCandidate, []string, error) {
	res, err := r.resolve(ident)
	if err != nil {
		return res, nil, nil, err
	}
	if !needsSearch(res) {
		return res, nil, nil, nil
	}
	cands, warnings := searchResolve(ctx, env, ident, &res)
	return res, cands, warnings, nil
}

// needsSearch reports whether a resolution without search found nothing a search could improve on.
func needsSearch(res PluginResolution) bool {
	return res.By == ResolvedNone && res.Logical == ""
}

// searchResolve searches the catalogs for an unresolved plugin and takes an exact match into res.
func searchResolve(ctx context.Context, env *Env, ident PluginIdent, res *PluginResolution) ([]PluginCandidate, []string) {
	cands, warnings := searchCandidates(ctx, env, ident)
	if len(cands) > 0 && (cands[0].Match == "exact" || cands[0].Match == "slug") {
		res.By, res.Confidence = ResolvedSearch, ConfidenceMedium
		if len(cands) > 1 && cands[1].Match == cands[0].Match {
			res.Confidence = ConfidenceLow
		}
		res.Source = &PluginRef{Source: cands[0].Source, ID: cands[0].ID}
	}
	return cands, warnings
}

// PluginQueryFor is the catalog query of a resolved source on a server.
func PluginQueryFor(ref PluginRef, software, mc string) PluginQuery {
	q := PluginQuery{Platform: queryPlatform(software), Asset: ref.Asset, Prerelease: ref.Prerelease}
	if !IsProxySoftware(software) {
		q.MC = mc
	}
	return q
}

// resolveAutoPlugin turns a blueprint plugin with source auto into a concrete catalog plugin for a software.
func resolveAutoPlugin(db *gorm.DB, p BlueprintPlugin, software string) (BlueprintPlugin, error) {
	if p.Source != PluginSourceAuto {
		return p, nil
	}
	res, err := ResolvePlugin(db, PluginIdent{ID: p.ID, Name: firstNonEmpty(p.Name, p.ID), Software: software})
	if err != nil {
		return p, err
	}
	if res.Source == nil {
		msg := res.Message
		if msg == "" {
			msg = fmt.Sprintf("no known source for %s on %s", p.ID, firstNonEmpty(software, "this software"))
		}
		return p, Invalid("%s; remember one with PUT /api/network/plugins/mappings/%s", msg, p.ID)
	}
	out := p
	out.Source, out.ID, out.Asset = res.Source.Source, res.Source.ID, firstNonEmpty(p.Asset, res.Source.Asset)
	out.Prerelease = p.Prerelease || res.Source.Prerelease
	return out, nil
}

// Remembered mappings.

// PluginMappingRequest is PUT /api/network/plugins/mappings/:plugin.
type PluginMappingRequest struct {
	// Platform is a platform key or "" for every platform.
	Platform   string `json:"platform,omitempty"`
	Source     string `json:"source"`
	ID         string `json:"id"`
	Asset      string `json:"asset,omitempty"`
	Prerelease bool   `json:"prerelease,omitempty"`
}

// ListPluginMappings returns every remembered mapping, by plugin and platform.
func ListPluginMappings(db *gorm.DB) ([]models.NetworkPluginMapping, error) {
	out := []models.NetworkPluginMapping{}
	err := db.Order("plugin, platform").Find(&out).Error
	return out, err
}

// SavePluginMapping remembers where a plugin comes from.
func SavePluginMapping(db *gorm.DB, plugin string, req PluginMappingRequest, user uint) (*models.NetworkPluginMapping, error) {
	plugin = strings.ToLower(strings.TrimSpace(plugin))
	if plugin == "" || len(plugin) > 200 || strings.ContainsAny(plugin, "/\\ ") {
		return nil, Invalid("give the plugin's id (as in the plugin list)")
	}
	if req.Platform != "" && !validPlatformKeys[req.Platform] {
		return nil, Invalid("platform must be empty or one of paper, purpur, asp, folia, spigot, bukkit, velocity, bungeecord, waterfall, fabric, forge, neoforge, sponge")
	}
	switch req.Source {
	case PluginSourceModrinth, PluginSourceHangar:
		if req.ID == "" || len(req.ID) > 200 {
			return nil, Invalid("give the %s project id or slug", req.Source)
		}
		if req.Asset != "" {
			return nil, Invalid("asset is only for github")
		}
	case PluginSourceInfernalSuite:
		if req.ID == "" || len(req.ID) > 200 || strings.ContainsAny(req.ID, "/\\ ") {
			return nil, Invalid("give the InfernalSuite project (like asp)")
		}
		if req.Asset != "" {
			if _, err := regexp.Compile(req.Asset); err != nil {
				return nil, Invalid("asset is not a regular expression: %v", err)
			}
		}
	case PluginSourceGitHub:
		if strings.Count(req.ID, "/") != 1 || !reGitHubRepo.MatchString(req.ID) {
			return nil, Invalid("give the GitHub repository as owner/repo")
		}
		if len(req.Asset) > 500 {
			return nil, Invalid("asset is too long")
		}
		if req.Asset != "" {
			if _, err := regexp.Compile(req.Asset); err != nil {
				return nil, Invalid("asset is not a regular expression: %v", err)
			}
		}
	default:
		return nil, Invalid("source must be modrinth, hangar, github or infernalsuite")
	}
	row := models.NetworkPluginMapping{Plugin: plugin, Platform: req.Platform, Source: req.Source, ProjectID: req.ID, Asset: req.Asset,
		Prerelease: req.Prerelease, CreatedBy: user}
	var cur models.NetworkPluginMapping
	err := db.Where("plugin = ? AND platform = ?", plugin, req.Platform).First(&cur).Error
	switch {
	case err == nil:
		row.CreatedAt = cur.CreatedAt
		if err := db.Model(&models.NetworkPluginMapping{}).Where("plugin = ? AND platform = ?", plugin, req.Platform).
			Updates(map[string]any{"source": row.Source, "project_id": row.ProjectID, "asset": row.Asset, "prerelease": row.Prerelease,
				"created_by": user, "updated_at": time.Now()}).Error; err != nil {
			return nil, err
		}
	case errors.Is(err, gorm.ErrRecordNotFound):
		if err := db.Create(&row).Error; err != nil {
			return nil, err
		}
	default:
		return nil, err
	}
	if err := db.Where("plugin = ? AND platform = ?", plugin, req.Platform).First(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// DeletePluginMapping forgets a mapping (platform "" or a key); ErrNotFound when there is none.
func DeletePluginMapping(db *gorm.DB, plugin, platform string) error {
	res := db.Where("plugin = ? AND platform = ?", strings.ToLower(plugin), platform).Delete(&models.NetworkPluginMapping{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
