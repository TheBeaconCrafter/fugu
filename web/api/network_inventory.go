package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"gorm.io/gorm"
)

// Network inventory: overview, members, groups, plugin matrix, catalog and artifacts (docs/features/network.md).

func netEnv(c *gin.Context) *network.Env {
	return NetworkRunner(middleware.GetDatabase(c)).Env
}

func netInventory(c *gin.Context) (*network.Inventory, bool) {
	snap, ok := netSnapshot(c)
	return snap.Inventory, ok
}

// netSnapshot is the shared, recent inventory (network.CachedInventory): reading every node on each page
// load made the network pages slow.
func netSnapshot(c *gin.Context) (network.InventorySnapshot, bool) {
	snap, err := network.CachedInventory(c.Request.Context(), netEnv(c))
	if netError(c, err) {
		return snap, false
	}
	return snap, true
}

func bindNetJSON(c *gin.Context, v any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	if err := c.ShouldBindJSON(v); err != nil {
		response.HandleError(c, pufferpanel.ErrFieldInvalid("body", err.Error()), http.StatusBadRequest)
		return false
	}
	return true
}

// @Summary Network overview
// @Description Fugu addition. Proxies, members, groups, external servers, warnings and active jobs. Every
// @Description server is detected with per-call timeouts; errors of unreachable nodes appear in the warnings.
// @Success 200 {object} network.Overview
// @Router /api/network [get]
// @Security OAuth2Application[network.view]
func netOverview(c *gin.Context) {
	snap, ok := netSnapshot(c)
	if !ok {
		return
	}
	jobs, err := NetworkRunner(middleware.GetDatabase(c)).List(50, true)
	if netError(c, err) {
		return
	}
	o := overviewOf(snap.Inventory, jobs)
	// teardown changes and empty counters show at once, without a new detection
	o.Members = network.OverlayTemporary(netEnv(c), o.Members)
	builtAt := snap.BuiltAt.UTC()
	o.DetectedAt = &builtAt
	o.Refreshing = snap.Refreshing
	c.JSON(http.StatusOK, o)
}

func overviewOf(inv *network.Inventory, jobs []network.JobView) network.Overview {
	return network.Overview{Enabled: true, Proxies: inv.Proxies, Members: inv.Members, Groups: inv.Groups, Externals: inv.Externals,
		Warnings: inv.Warnings, Jobs: jobs}
}

// @Summary Get a network member
// @Description Fugu addition. The member with its detection (plugins, mods), the proxy entries pointing at it
// @Description and, for proxies, the proxy view. The id may also be a slug, proxy name or server name.
// @Success 200 {object} network.MemberDetail
// @Param serverId path string true "Server ID"
// @Router /api/network/members/{serverId} [get]
// @Security OAuth2Application[network.view]
func netGetMember(c *gin.Context) {
	inv, ok := netInventory(c)
	if !ok {
		return
	}
	d := network.MemberDetailOf(inv, c.Param("serverId"))
	if d == nil {
		response.HandleError(c, pufferpanel.ErrServerNotFound, http.StatusNotFound)
		return
	}
	d.Member = network.OverlayTemporary(netEnv(c), []network.MemberView{d.Member})[0]
	c.JSON(http.StatusOK, d)
}

// NetworkMemberUpdate changes what the network stores about a server. Omitted fields stay as they are; an empty
// role, proxyName or software goes back to the detected value.
type NetworkMemberUpdate struct {
	Role      *string `json:"role,omitempty"`
	ProxyName *string `json:"proxyName,omitempty"`
	Software  *string `json:"software,omitempty"`
	Notes     *string `json:"notes,omitempty"`
	// Groups replaces the groups that list the server explicitly (dynamic group matches are unaffected).
	Groups *[]string `json:"groups,omitempty"`
	// BlueprintID links the server to a blueprint (its plugin auto-update then applies); 0 unlinks it.
	BlueprintID *uint `json:"blueprintId,omitempty"`
}

var (
	reProxyName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
	reGroupName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	reVarName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
)

var knownSoftware = []string{network.SoftwareVelocity, network.SoftwareBungeeCord, network.SoftwareWaterfall, network.SoftwarePaper,
	network.SoftwarePurpur, network.SoftwareFolia, network.SoftwareSpigot, network.SoftwareVanilla, network.SoftwareFabric,
	network.SoftwareForge, network.SoftwareNeoForge, network.SoftwareNanoLimbo, network.SoftwareUnknown}

var knownRoles = []string{network.RoleProxy, network.RoleBackend, network.RoleLimbo, network.RoleStandalone}

func oneOf(v string, list []string) bool {
	for _, x := range list {
		if v == x {
			return true
		}
	}
	return false
}

func (u *NetworkMemberUpdate) validate() error {
	if u.Role != nil && *u.Role != "" && !oneOf(*u.Role, knownRoles) {
		return network.Invalid("role must be one of %s", strings.Join(knownRoles, ", "))
	}
	if u.Software != nil && *u.Software != "" && !oneOf(*u.Software, knownSoftware) {
		return network.Invalid("software must be one of %s", strings.Join(knownSoftware, ", "))
	}
	if u.ProxyName != nil && *u.ProxyName != "" && !reProxyName.MatchString(*u.ProxyName) {
		return network.Invalid("proxyName may only contain letters, digits, '_', '.' and '-' (at most 100)")
	}
	if u.Notes != nil && len(*u.Notes) > 1000 {
		return network.Invalid("notes are limited to 1000 characters")
	}
	return nil
}

// @Summary Update a network member
// @Description Fugu addition. Sets role, proxy name, software, notes, explicit group membership and the blueprint.
// @Success 200 {object} network.MemberDetail
// @Param serverId path string true "Server ID"
// @Param body body NetworkMemberUpdate true "Changes"
// @Router /api/network/members/{serverId} [put]
// @Security OAuth2Application[network.edit]
func netPutMember(c *gin.Context) {
	var req NetworkMemberUpdate
	if !bindNetJSON(c, &req) {
		return
	}
	if netError(c, req.validate()) {
		return
	}
	env := netEnv(c)
	server, err := env.Servers.Get(c.Request.Context(), c.Param("serverId"))
	if netError(c, err) {
		return
	}
	id := server.Identifier
	err = env.DB.Transaction(func(tx *gorm.DB) error {
		if req.Groups != nil {
			var groups []models.NetworkGroup
			if err := tx.Find(&groups).Error; err != nil {
				return err
			}
			byName := map[string]*models.NetworkGroup{}
			for i := range groups {
				byName[groups[i].Name] = &groups[i]
			}
			want := map[string]bool{}
			for _, g := range *req.Groups {
				if byName[g] == nil {
					return network.Invalid("group %q does not exist", g)
				}
				want[g] = true
			}
			for _, g := range groups {
				spec := network.ParseGroupSpec(g.RawSpec)
				has := oneOf(id, spec.Servers)
				switch {
				case want[g.Name] && !has:
					spec.Servers = append(spec.Servers, id)
				case !want[g.Name] && has:
					kept := spec.Servers[:0]
					for _, s := range spec.Servers {
						if s != id {
							kept = append(kept, s)
						}
					}
					spec.Servers = kept
				default:
					continue
				}
				raw, _ := json.Marshal(spec)
				if err := tx.Model(&models.NetworkGroup{}).Where("id = ?", g.ID).Update("spec", string(raw)).Error; err != nil {
					return err
				}
			}
		}
		var row models.NetworkMember
		if err := tx.Where("server_id = ?", id).Limit(1).Find(&row).Error; err != nil {
			return err
		}
		exists := row.ServerID != ""
		row.ServerID = id
		if req.Role != nil {
			row.Role = *req.Role
		}
		if req.ProxyName != nil {
			row.ProxyName = *req.ProxyName
		}
		if req.Software != nil {
			row.Software = *req.Software
		}
		if req.Notes != nil {
			row.Notes = *req.Notes
		}
		updates := map[string]any{"role": row.Role, "proxy_name": row.ProxyName, "software": row.Software, "notes": row.Notes}
		if req.BlueprintID != nil {
			if *req.BlueprintID == 0 {
				row.BlueprintID = nil
			} else {
				var n int64
				if err := tx.Model(&models.NetworkBlueprint{}).Where("id = ?", *req.BlueprintID).Count(&n).Error; err != nil {
					return err
				}
				if n == 0 {
					return network.Invalid("blueprint %d does not exist", *req.BlueprintID)
				}
				bp := *req.BlueprintID
				row.BlueprintID = &bp
			}
			if row.BlueprintID == nil {
				updates["blueprint_id"] = gorm.Expr("NULL")
			} else {
				updates["blueprint_id"] = *row.BlueprintID
			}
		}
		if exists {
			return tx.Model(&models.NetworkMember{}).Where("server_id = ?", id).Updates(updates).Error
		}
		return tx.Create(&row).Error
	})
	if netError(c, err) {
		return
	}
	network.InvalidateInventory()
	inv, ok := netInventory(c)
	if !ok {
		return
	}
	d := network.MemberDetailOf(inv, id)
	if d == nil {
		response.HandleError(c, pufferpanel.ErrServerNotFound, http.StatusNotFound)
		return
	}
	c.JSON(http.StatusOK, d)
}

// NetworkRefreshRequest picks the servers to detect again (all when empty).
type NetworkRefreshRequest struct {
	Servers []string `json:"servers,omitempty"`
}

// @Summary Detect network members again
// @Description Fugu addition. Synchronous: drops the cached detections and jar descriptors of the servers (all
// @Description when none are given), detects everything again and answers the fresh overview.
// @Success 200 {object} network.Overview
// @Param body body NetworkRefreshRequest false "Servers"
// @Router /api/network/members/refresh [post]
// @Security OAuth2Application[network.edit]
func netRefreshMembers(c *gin.Context) {
	var req NetworkRefreshRequest
	if c.Request.ContentLength != 0 && !bindNetJSON(c, &req) {
		return
	}
	env := netEnv(c)
	if netError(c, network.Refresh(c.Request.Context(), env, req.Servers)) {
		return
	}
	netOverview(c)
}

// NetworkGroupRequest creates or changes a group.
type NetworkGroupRequest struct {
	// Name is the group's identifier: lowercase letters, digits and '-' (ignored by PUT).
	Name        string            `json:"name"`
	Display     string            `json:"display"`
	Description string            `json:"description"`
	Color       string            `json:"color"`
	Servers     []string          `json:"servers"`
	Match       *network.Match    `json:"match,omitempty"`
	Vars        map[string]string `json:"vars,omitempty"`
}

// spec validates the request against the members and returns the stored spec (server refs become ids).
func (r *NetworkGroupRequest) spec(inv *network.Inventory) (network.GroupSpec, error) {
	if len(r.Display) > 100 || len(r.Description) > 1000 || len(r.Color) > 20 {
		return network.GroupSpec{}, network.Invalid("display (100), description (1000) or color (20) is too long")
	}
	spec := network.GroupSpec{Servers: []string{}, Match: r.Match, Vars: r.Vars}
	for _, ref := range r.Servers {
		m := inv.Member(ref)
		if m == nil {
			return spec, network.Invalid("server %q is not a network member", ref)
		}
		if !oneOf(m.ServerID, spec.Servers) {
			spec.Servers = append(spec.Servers, m.ServerID)
		}
	}
	if err := r.Match.Validate(); err != nil {
		return spec, err
	}
	if r.Match != nil {
		for _, s := range r.Match.Software {
			if !oneOf(s, knownSoftware) {
				return spec, network.Invalid("match.software: unknown software %q", s)
			}
		}
		for _, s := range r.Match.Role {
			if !oneOf(s, knownRoles) {
				return spec, network.Invalid("match.role: unknown role %q", s)
			}
		}
		if r.Match.IsEmpty() {
			spec.Match = nil
		}
	}
	for k := range r.Vars {
		if !reVarName.MatchString(k) {
			return spec, network.Invalid("variable name %q must be a letter or '_' followed by letters, digits or '_'", k)
		}
	}
	return spec, nil
}

// @Summary List network groups
// @Description Fugu addition. Groups with their resolved members.
// @Success 200 {object} []network.GroupView
// @Router /api/network/groups [get]
// @Security OAuth2Application[network.view]
func netListGroups(c *gin.Context) {
	inv, ok := netInventory(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, inv.Groups)
}

func findGroupView(inv *network.Inventory, name string) *network.GroupView {
	for i := range inv.Groups {
		if inv.Groups[i].Name == name {
			return &inv.Groups[i]
		}
	}
	return nil
}

// @Summary Get a network group
// @Description Fugu addition.
// @Success 200 {object} network.GroupView
// @Param name path string true "Group name"
// @Router /api/network/groups/{name} [get]
// @Security OAuth2Application[network.view]
func netGetGroup(c *gin.Context) {
	inv, ok := netInventory(c)
	if !ok {
		return
	}
	g := findGroupView(inv, c.Param("name"))
	if g == nil {
		netError(c, network.ErrGroupNotFound)
		return
	}
	c.JSON(http.StatusOK, g)
}

func saveGroup(c *gin.Context, create bool) {
	var req NetworkGroupRequest
	if !bindNetJSON(c, &req) {
		return
	}
	if !create {
		req.Name = c.Param("name")
	}
	if !reGroupName.MatchString(req.Name) {
		netError(c, network.Invalid("name must be 1-63 lowercase letters, digits or '-', starting with a letter or digit"))
		return
	}
	inv, ok := netInventory(c)
	if !ok {
		return
	}
	spec, err := req.spec(inv)
	if netError(c, err) {
		return
	}
	raw, _ := json.Marshal(spec)
	db := netEnv(c).DB
	var existing models.NetworkGroup
	if netError(c, db.Where("name = ?", req.Name).Limit(1).Find(&existing).Error) {
		return
	}
	status := http.StatusOK
	if create {
		if existing.ID != 0 {
			netError(c, network.ErrGroupExists)
			return
		}
		row := models.NetworkGroup{Name: req.Name, Display: req.Display, Description: req.Description, Color: req.Color, RawSpec: string(raw)}
		if netError(c, db.Create(&row).Error) {
			return
		}
		status = http.StatusCreated
	} else {
		if existing.ID == 0 {
			netError(c, network.ErrGroupNotFound)
			return
		}
		if netError(c, db.Model(&existing).Updates(map[string]any{"display": req.Display, "description": req.Description,
			"color": req.Color, "spec": string(raw)}).Error) {
			return
		}
	}
	network.InvalidateInventory()
	var row models.NetworkGroup
	if netError(c, db.Where("name = ?", req.Name).First(&row).Error) {
		return
	}
	c.JSON(status, network.GroupViewOf(row, network.ParseGroupSpec(row.RawSpec), inv.Members))
}

// @Summary Create a network group
// @Description Fugu addition. Servers may be given by id, slug, proxy name or name; they are stored by id.
// @Success 201 {object} network.GroupView
// @Param body body NetworkGroupRequest true "Group"
// @Router /api/network/groups [post]
// @Security OAuth2Application[network.edit]
func netCreateGroup(c *gin.Context) { saveGroup(c, true) }

// @Summary Update a network group
// @Description Fugu addition. Replaces display, description, color, servers, match and vars (the name stays).
// @Success 200 {object} network.GroupView
// @Param name path string true "Group name"
// @Param body body NetworkGroupRequest true "Group"
// @Router /api/network/groups/{name} [put]
// @Security OAuth2Application[network.edit]
func netPutGroup(c *gin.Context) { saveGroup(c, false) }

// @Summary Delete a network group
// @Description Fugu addition. The servers are not touched.
// @Success 204 {object} nil
// @Param name path string true "Group name"
// @Router /api/network/groups/{name} [delete]
// @Security OAuth2Application[network.edit]
func netDeleteGroup(c *gin.Context) {
	res := netEnv(c).DB.Where("name = ?", c.Param("name")).Delete(&models.NetworkGroup{})
	if netError(c, res.Error) {
		return
	}
	if res.RowsAffected == 0 {
		netError(c, network.ErrGroupNotFound)
		return
	}
	network.InvalidateInventory()
	c.Status(http.StatusNoContent)
}

// @Summary Network plugin matrix
// @Description Fugu addition. Every plugin and mod by id with the servers that have it, the versions and drift.
// @Success 200 {object} network.PluginMatrix
// @Param servers query string false "Comma separated server ids to include (default: all members)"
// @Router /api/network/plugins [get]
// @Security OAuth2Application[network.view]
func netPluginMatrix(c *gin.Context) {
	inv, ok := netInventory(c)
	if !ok {
		return
	}
	var ids []string
	if s := strings.TrimSpace(c.Query("servers")); s != "" {
		ids = strings.Split(s, ",")
	}
	c.JSON(http.StatusOK, network.BuildPluginMatrix(inv, ids))
}

func netCatalog(c *gin.Context) *network.Catalog {
	return network.CatalogFor(netEnv(c))
}

// @Summary Software versions
// @Description Fugu addition. Versions of paper, folia, velocity, waterfall, purpur, fabric, vanilla or
// @Description nanolimbo, newest first.
// @Success 200 {object} []network.CatalogVersion
// @Param type path string true "Software type"
// @Router /api/network/catalog/software/{type} [get]
// @Security OAuth2Application[network.view]
func netCatalogVersions(c *gin.Context) {
	out, err := netCatalog(c).VersionsWithLatest(c.Request.Context(), c.Param("type"))
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, out)
}

// @Summary Software builds
// @Description Fugu addition. Builds of a software version, newest first, with download URL and checksums.
// @Success 200 {object} []network.CatalogBuild
// @Param type path string true "Software type"
// @Param version path string true "Version"
// @Router /api/network/catalog/software/{type}/{version} [get]
// @Security OAuth2Application[network.view]
func netCatalogBuilds(c *gin.Context) {
	out, err := netCatalog(c).Builds(c.Request.Context(), c.Param("type"), c.Param("version"))
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, out)
}

func pluginQuery(c *gin.Context) network.PluginQuery {
	return network.PluginQuery{Query: c.Query("q"), Platform: c.Query("platform"), MC: c.Query("mc"), Asset: c.Query("asset")}
}

// @Summary Search plugins
// @Description Fugu addition. Searches modrinth (default) or hangar.
// @Success 200 {object} []network.CatalogPlugin
// @Param q query string false "Search text"
// @Param source query string false "modrinth or hangar"
// @Param platform query string false "paper, velocity, fabric, ..."
// @Param mc query string false "Minecraft version"
// @Router /api/network/catalog/plugins/search [get]
// @Security OAuth2Application[network.view]
func netCatalogPluginSearch(c *gin.Context) {
	source := c.DefaultQuery("source", "modrinth")
	out, err := netCatalog(c).SearchPlugins(c.Request.Context(), source, pluginQuery(c))
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, out)
}

// @Summary Plugin versions
// @Description Fugu addition. Versions of a modrinth or hangar project, or a GitHub repository written owner:repo.
// @Success 200 {object} []network.CatalogPluginVersion
// @Param source path string true "modrinth, hangar or github"
// @Param id path string true "Project id or slug"
// @Param platform query string false "paper, velocity, fabric, ..."
// @Param mc query string false "Minecraft version"
// @Param asset query string false "GitHub asset name pattern"
// @Router /api/network/catalog/plugins/{source}/{id}/versions [get]
// @Security OAuth2Application[network.view]
func netCatalogPluginVersions(c *gin.Context) {
	out, err := netCatalog(c).PluginVersions(c.Request.Context(), c.Param("source"), c.Param("id"), pluginQuery(c))
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, out)
}

// @Summary List artifacts
// @Description Fugu addition. Jars in the panel's artifact cache, newest first.
// @Success 200 {object} []network.ArtifactView
// @Router /api/network/artifacts [get]
// @Security OAuth2Application[network.view]
func netListArtifacts(c *gin.Context) {
	rows, err := network.ArtifactsFor(netEnv(c)).List()
	if netError(c, err) {
		return
	}
	out := make([]network.ArtifactView, 0, len(rows))
	for i := range rows {
		out = append(out, network.ArtifactViewOf(&rows[i]))
	}
	c.JSON(http.StatusOK, out)
}

// @Summary Upload an artifact
// @Description Fugu addition. Multipart upload (field "file", optional "name" and "version"). The jar is
// @Description inspected: kind is software, plugin, mod or other. At most panel.network.artifactCacheMB.
// @Success 201 {object} network.ArtifactView
// @Accept multipart/form-data
// @Param file formData file true "Jar"
// @Router /api/network/artifacts [post]
// @Security OAuth2Application[network.edit]
func netUploadArtifact(c *gin.Context) {
	store := network.ArtifactsFor(netEnv(c))
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, store.MaxBytes+1<<20)
	fh, err := c.FormFile("file")
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			netError(c, network.ErrArtifactTooLarge)
			return
		}
		response.HandleError(c, pufferpanel.ErrFieldRequired("file"), http.StatusBadRequest)
		return
	}
	f, err := fh.Open()
	if netError(c, err) {
		return
	}
	defer f.Close()
	a, err := store.Put(f, network.ArtifactMeta{Name: c.PostForm("name"), Version: c.PostForm("version"), Source: "upload", FileName: fh.Filename},
		network.Checksums{SHA256: c.PostForm("sha256")})
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusCreated, network.ArtifactViewOf(a))
}

// @Summary Delete an artifact
// @Description Fugu addition. Removes a jar from the artifact cache.
// @Success 204 {object} nil
// @Param sha256 path string true "SHA-256 of the jar"
// @Router /api/network/artifacts/{sha256} [delete]
// @Security OAuth2Application[network.edit]
func netDeleteArtifact(c *gin.Context) {
	if netError(c, network.ArtifactsFor(netEnv(c)).Delete(c.Param("sha256"))) {
		return
	}
	c.Status(http.StatusNoContent)
}
