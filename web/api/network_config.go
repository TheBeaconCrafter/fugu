package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/response"
)

// Network config: config sets, blueprints, key files, secrets and the declarative file (docs/features/network.md).

// netConfigError maps the config errors to status codes, then falls back to netError.
func netConfigError(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	var perr *pufferpanel.Error
	if errors.As(err, &perr) {
		switch perr.Code {
		case network.ErrConfigSetNotFound.Code, network.ErrBlueprintNotFound.Code, network.ErrSecretNotFound.Code,
			network.ErrBlueprintTemplateNotFound.Code:
			response.HandleError(c, err, http.StatusNotFound)
			return true
		}
	}
	return netError(c, err)
}

// bindNetBody binds a JSON body of at most limit bytes.
func bindNetBody(c *gin.Context, v any, limit int64) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	if err := c.ShouldBindJSON(v); err != nil {
		response.HandleError(c, pufferpanel.ErrFieldInvalid("body", err.Error()), http.StatusBadRequest)
		return false
	}
	return true
}

// maxNetConfigBody caps config set, blueprint and declarative request bodies.
const maxNetConfigBody = 48 << 20

func netIDParam(c *gin.Context, notFound error) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		netConfigError(c, notFound)
		return 0, false
	}
	return uint(id), true
}

// netServer checks that the server of :serverId exists and returns its id.
func netServer(c *gin.Context) (string, bool) {
	id := c.Param("serverId")
	if _, err := netEnv(c).Servers.Get(c.Request.Context(), id); err != nil {
		if errors.Is(err, pufferpanel.ErrServerNotFound) {
			response.HandleError(c, pufferpanel.ErrServerNotFound, http.StatusNotFound)
			return "", false
		}
		netError(c, err)
		return "", false
	}
	return id, true
}

// @Summary List config sets
// @Description Fugu addition.
// @Success 200 {object} []network.ConfigSetView
// @Router /api/network/configsets [get]
// @Security OAuth2Application[network.view]
func netListConfigSets(c *gin.Context) {
	list, err := network.ListConfigSets(netEnv(c).DB)
	if netConfigError(c, err) {
		return
	}
	c.JSON(http.StatusOK, list)
}

// @Summary Create a config set
// @Description Fugu addition. Files are patches for a known format, a template or raw content.
// @Success 201 {object} network.ConfigSetView
// @Param body body network.ConfigSetView true "Config set"
// @Router /api/network/configsets [post]
// @Security OAuth2Application[network.edit]
func netCreateConfigSet(c *gin.Context) {
	v := &network.ConfigSetView{}
	if !bindNetBody(c, v, maxNetConfigBody) {
		return
	}
	v.ID = 0
	if netConfigError(c, network.SaveConfigSet(netEnv(c).DB, v)) {
		return
	}
	c.JSON(http.StatusCreated, v)
}

// @Summary Get a config set
// @Description Fugu addition. By id or name.
// @Success 200 {object} network.ConfigSetView
// @Param id path string true "Config set id or name"
// @Router /api/network/configsets/{id} [get]
// @Security OAuth2Application[network.view]
func netGetConfigSet(c *gin.Context) {
	v, err := network.GetConfigSet(netEnv(c).DB, c.Param("id"))
	if netConfigError(c, err) {
		return
	}
	c.JSON(http.StatusOK, v)
}

// @Summary Update a config set
// @Description Fugu addition.
// @Success 200 {object} network.ConfigSetView
// @Param id path int true "Config set id"
// @Param body body network.ConfigSetView true "Config set"
// @Router /api/network/configsets/{id} [put]
// @Security OAuth2Application[network.edit]
func netPutConfigSet(c *gin.Context) {
	id, ok := netIDParam(c, network.ErrConfigSetNotFound)
	if !ok {
		return
	}
	v := &network.ConfigSetView{}
	if !bindNetBody(c, v, maxNetConfigBody) {
		return
	}
	v.ID = id
	if netConfigError(c, network.SaveConfigSet(netEnv(c).DB, v)) {
		return
	}
	c.JSON(http.StatusOK, v)
}

// @Summary Delete a config set
// @Description Fugu addition. Files already written stay as they are.
// @Success 204 {object} nil
// @Param id path int true "Config set id"
// @Router /api/network/configsets/{id} [delete]
// @Security OAuth2Application[network.edit]
func netDeleteConfigSet(c *gin.Context) {
	id, ok := netIDParam(c, network.ErrConfigSetNotFound)
	if !ok {
		return
	}
	if netConfigError(c, network.DeleteConfigSet(netEnv(c).DB, id)) {
		return
	}
	c.Status(http.StatusNoContent)
}

// NetworkConfigPreviewRequest limits a preview to servers, or previews unsaved changes (spec).
type NetworkConfigPreviewRequest struct {
	Servers []string               `json:"servers,omitempty"`
	Spec    *network.ConfigSetSpec `json:"spec,omitempty"`
}

// @Summary Preview a config set
// @Description Fugu addition. Renders the files per server (before and after, secrets redacted) without
// @Description writing anything. With spec, previews that spec instead of the stored one.
// @Success 200 {object} network.ConfigPreview
// @Param id path string true "Config set id or name"
// @Param body body NetworkConfigPreviewRequest false "Servers and unsaved spec"
// @Router /api/network/configsets/{id}/preview [post]
// @Security OAuth2Application[network.view]
func netPreviewConfigSet(c *gin.Context) {
	req := &NetworkConfigPreviewRequest{}
	if c.Request.ContentLength != 0 && !bindNetBody(c, req, maxNetConfigBody) {
		return
	}
	env := netEnv(c)
	var spec network.ConfigSetSpec
	if req.Spec != nil {
		spec = *req.Spec
		if netConfigError(c, network.ValidateConfigFiles(spec.Files)) {
			return
		}
	} else {
		v, err := network.GetConfigSet(env.DB, c.Param("id"))
		if netConfigError(c, err) {
			return
		}
		spec = v.ConfigSetSpec
	}
	pv, err := network.PreviewConfigSet(c.Request.Context(), env, spec, req.Servers)
	if netConfigError(c, err) {
		return
	}
	c.JSON(http.StatusOK, pv)
}

// @Summary List blueprints
// @Description Fugu addition. Files are listed without content.
// @Success 200 {object} []network.BlueprintView
// @Router /api/network/blueprints [get]
// @Security OAuth2Application[network.view]
func netListBlueprints(c *gin.Context) {
	list, err := network.ListBlueprints(netEnv(c).DB)
	if netConfigError(c, err) {
		return
	}
	c.JSON(http.StatusOK, list)
}

// @Summary Create a blueprint
// @Description Fugu addition.
// @Success 201 {object} network.BlueprintView
// @Param body body network.BlueprintView true "Blueprint"
// @Router /api/network/blueprints [post]
// @Security OAuth2Application[network.edit]
func netCreateBlueprint(c *gin.Context) {
	v := &network.BlueprintView{}
	if !bindNetBody(c, v, maxNetConfigBody) {
		return
	}
	v.ID = 0
	if v.Files == nil {
		v.Files = []network.BlueprintFileView{}
	}
	db := netEnv(c).DB
	if netConfigError(c, network.SaveBlueprint(db, v)) {
		return
	}
	out, err := network.GetBlueprint(db, strconv.FormatUint(uint64(v.ID), 10))
	if netConfigError(c, err) {
		return
	}
	c.JSON(http.StatusCreated, out)
}

// @Summary Get a blueprint
// @Description Fugu addition. By id or name, with file contents (binary files base64 encoded).
// @Success 200 {object} network.BlueprintView
// @Param id path string true "Blueprint id or name"
// @Router /api/network/blueprints/{id} [get]
// @Security OAuth2Application[network.view]
func netGetBlueprint(c *gin.Context) {
	v, err := network.GetBlueprint(netEnv(c).DB, c.Param("id"))
	if netConfigError(c, err) {
		return
	}
	c.JSON(http.StatusOK, v)
}

// @Summary Update a blueprint
// @Description Fugu addition. Files replace the stored files when given; without files they are kept.
// @Success 200 {object} network.BlueprintView
// @Param id path int true "Blueprint id"
// @Param body body network.BlueprintView true "Blueprint"
// @Router /api/network/blueprints/{id} [put]
// @Security OAuth2Application[network.edit]
func netPutBlueprint(c *gin.Context) {
	id, ok := netIDParam(c, network.ErrBlueprintNotFound)
	if !ok {
		return
	}
	v := &network.BlueprintView{}
	if !bindNetBody(c, v, maxNetConfigBody) {
		return
	}
	v.ID = id
	db := netEnv(c).DB
	if netConfigError(c, network.SaveBlueprint(db, v)) {
		return
	}
	out, err := network.GetBlueprint(db, strconv.FormatUint(uint64(id), 10))
	if netConfigError(c, err) {
		return
	}
	c.JSON(http.StatusOK, out)
}

// @Summary Delete a blueprint
// @Description Fugu addition. Servers spun up from it are not touched.
// @Success 204 {object} nil
// @Param id path int true "Blueprint id"
// @Router /api/network/blueprints/{id} [delete]
// @Security OAuth2Application[network.edit]
func netDeleteBlueprint(c *gin.Context) {
	id, ok := netIDParam(c, network.ErrBlueprintNotFound)
	if !ok {
		return
	}
	if netConfigError(c, network.DeleteBlueprint(netEnv(c).DB, id)) {
		return
	}
	c.Status(http.StatusNoContent)
}

// @Summary Import into a blueprint
// @Description Fugu addition. Copies config files of an existing server into the blueprint and adds its
// @Description plugins (stored in the artifact cache, or referenced on the server by sha256).
// @Success 200 {object} network.BlueprintImportResult
// @Param id path string true "Blueprint id or name"
// @Param body body network.BlueprintImportRequest true "Server, files and plugins"
// @Router /api/network/blueprints/{id}/import [post]
// @Security OAuth2Application[network.edit]
func netImportBlueprint(c *gin.Context) {
	req := network.BlueprintImportRequest{}
	if !bindNetBody(c, &req, 1<<20) {
		return
	}
	res, err := network.ImportBlueprint(c.Request.Context(), netEnv(c), c.Param("id"), req)
	if netConfigError(c, err) {
		return
	}
	c.JSON(http.StatusOK, res)
}

// @Summary List key files of a server
// @Description Fugu addition. The known config files (server.properties, velocity.toml, paper-global.yml, ...)
// @Description that exist on the server.
// @Success 200 {object} []network.KeyFileEntry
// @Param serverId path string true "Server ID"
// @Router /api/network/keyfiles/{serverId} [get]
// @Security OAuth2Application[network.edit]
func netListKeyFiles(c *gin.Context) {
	id, ok := netServer(c)
	if !ok {
		return
	}
	list, err := network.ListKeyFiles(c.Request.Context(), netEnv(c), id)
	if netConfigError(c, err) {
		return
	}
	c.JSON(http.StatusOK, list)
}

// @Summary Read a config file of a server
// @Description Fugu addition. The raw text, the parsed tree and the simple editor fields of known files.
// @Success 200 {object} network.KeyFileView
// @Param serverId path string true "Server ID"
// @Param path query string true "File path in the server folder"
// @Router /api/network/files/{serverId} [get]
// @Security OAuth2Application[network.edit]
func netGetKeyFile(c *gin.Context) {
	id, ok := netServer(c)
	if !ok {
		return
	}
	v, err := network.ReadKeyFile(c.Request.Context(), netEnv(c), id, c.Query("path"))
	if netConfigError(c, err) {
		return
	}
	c.JSON(http.StatusOK, v)
}

// @Summary Write a config file of a server
// @Description Fugu addition. Raw content (must parse for known formats) or patches; the replaced version is
// @Description kept under .fugu/previous/.
// @Success 200 {object} network.KeyFileView
// @Param serverId path string true "Server ID"
// @Param path query string true "File path in the server folder"
// @Param body body network.KeyFileWrite true "Raw content or patches"
// @Router /api/network/files/{serverId} [put]
// @Security OAuth2Application[network.edit]
func netPutKeyFile(c *gin.Context) {
	id, ok := netServer(c)
	if !ok {
		return
	}
	w := network.KeyFileWrite{}
	if !bindNetBody(c, &w, network.MaxTextFile+(64<<10)) {
		return
	}
	v, err := network.WriteKeyFile(c.Request.Context(), netEnv(c), id, c.Query("path"), w)
	if netConfigError(c, err) {
		return
	}
	// the file may be what detection or the proxy view reads
	network.InvalidateDetection(id)
	c.JSON(http.StatusOK, v)
}

// @Summary List secrets
// @Description Fugu addition. Names only; values are never returned.
// @Success 200 {object} []network.SecretView
// @Router /api/network/secrets [get]
// @Security OAuth2Application[network.view]
func netListSecrets(c *gin.Context) {
	list, err := network.ListSecrets(netEnv(c).DB)
	if netConfigError(c, err) {
		return
	}
	c.JSON(http.StatusOK, list)
}

// NetworkSecretRequest sets a secret's value.
type NetworkSecretRequest struct {
	Value string `json:"value"`
}

// @Summary Set a secret
// @Description Fugu addition. Stored encrypted; used in templates as {{ secret "name" }}.
// @Success 204 {object} nil
// @Param name path string true "Secret name"
// @Param body body NetworkSecretRequest true "Value"
// @Router /api/network/secrets/{name} [put]
// @Security OAuth2Application[network.edit]
func netPutSecret(c *gin.Context) {
	req := NetworkSecretRequest{}
	if !bindNetBody(c, &req, 64<<10) {
		return
	}
	if netConfigError(c, network.PutSecret(netEnv(c).DB, c.Param("name"), req.Value)) {
		return
	}
	c.Status(http.StatusNoContent)
}

// @Summary Delete a secret
// @Description Fugu addition.
// @Success 204 {object} nil
// @Param name path string true "Secret name"
// @Router /api/network/secrets/{name} [delete]
// @Security OAuth2Application[network.edit]
func netDeleteSecret(c *gin.Context) {
	if netConfigError(c, network.DeleteSecret(netEnv(c).DB, c.Param("name"))) {
		return
	}
	c.Status(http.StatusNoContent)
}

// @Summary Export the network as YAML
// @Description Fugu addition. fugu-network.yaml (apiVersion fugu.network/v1): groups, member settings,
// @Description blueprints, config sets and secret names.
// @Produce application/yaml
// @Success 200 {string} string
// @Router /api/network/declarative [get]
// @Security OAuth2Application[network.view]
func netExportDeclarative(c *gin.Context) {
	out, err := network.ExportDeclarative(c.Request.Context(), netEnv(c))
	if netConfigError(c, err) {
		return
	}
	if c.Query("download") != "" {
		c.Header("Content-Disposition", `attachment; filename="fugu-network.yaml"`)
	}
	c.Data(http.StatusOK, "application/yaml; charset=utf-8", out)
}

// NetworkDeclarativeRequest is a declarative file to plan or apply.
type NetworkDeclarativeRequest struct {
	YAML string `json:"yaml"`
	// PlanHash, on apply, refuses the file when the plan changed since it was reviewed.
	PlanHash string `json:"planHash,omitempty"`
	// SkipFiles, on apply, changes only the database and starts no config-apply job.
	SkipFiles bool `json:"skipFiles,omitempty"`
}

// @Summary Plan a declarative file
// @Description Fugu addition. The database changes and the config-apply plans the file would cause.
// @Success 200 {object} network.DeclarativePlan
// @Param body body NetworkDeclarativeRequest true "YAML"
// @Router /api/network/declarative/plan [post]
// @Security OAuth2Application[network.edit]
func netPlanDeclarative(c *gin.Context) {
	req := NetworkDeclarativeRequest{}
	if !bindNetBody(c, &req, maxNetConfigBody) {
		return
	}
	plan, err := network.PlanDeclarative(c.Request.Context(), netEnv(c), []byte(req.YAML))
	if netConfigError(c, err) {
		return
	}
	c.JSON(http.StatusOK, plan)
}

// @Summary Apply a declarative file
// @Description Fugu addition. Applies the database changes in one transaction and starts a config-apply job
// @Description per config set with file changes. With planHash, answers 409 when the plan changed.
// @Success 200 {object} network.DeclarativeResult
// @Param body body NetworkDeclarativeRequest true "YAML and plan hash"
// @Router /api/network/declarative/apply [post]
// @Security OAuth2Application[network.edit]
func netApplyDeclarative(c *gin.Context) {
	req := NetworkDeclarativeRequest{}
	if !bindNetBody(c, &req, maxNetConfigBody) {
		return
	}
	runner := NetworkRunner(middleware.GetDatabase(c))
	res, err := network.ApplyDeclarative(context.WithoutCancel(c.Request.Context()), runner, []byte(req.YAML), req.PlanHash, netUser(c).ID, req.SkipFiles)
	if netConfigError(c, err) {
		return
	}
	c.JSON(http.StatusOK, res)
}

// @Summary Plugin auto-update status
// @Description Fugu addition. The interval, the blueprints with autoUpdate, and per server the result of the last
// @Description plugin-autoupdate job (updates, pending updates of running proxies, held major updates).
// @Success 200 {object} network.AutoUpdateStatus
// @Router /api/network/autoupdate [get]
// @Security OAuth2Application[network.view]
func netAutoUpdateStatus(c *gin.Context) {
	st, err := network.AutoUpdateStatusOf(NetworkRunner(middleware.GetDatabase(c)), time.Now())
	if netError(c, err) {
		return
	}
	c.JSON(http.StatusOK, st)
}

// @Summary List built-in blueprint templates
// @Description Fugu addition. Ready-made blueprints with the network secrets they reference.
// @Success 200 {object} []network.BlueprintTemplate
// @Router /api/network/blueprint-templates [get]
// @Security OAuth2Application[network.view]
func netListBlueprintTemplates(c *gin.Context) {
	list, err := network.BlueprintTemplates()
	if netConfigError(c, err) {
		return
	}
	c.JSON(http.StatusOK, list)
}

// @Summary Create a blueprint from a template
// @Description Fugu addition. Empty name and display take the template's. Answers the new blueprint.
// @Success 201 {object} network.BlueprintView
// @Param id path string true "Template id"
// @Param body body network.BlueprintFromTemplateRequest false "Name and display"
// @Router /api/network/blueprint-templates/{id} [post]
// @Security OAuth2Application[network.edit]
func netCreateBlueprintFromTemplate(c *gin.Context) {
	var req network.BlueprintFromTemplateRequest
	if c.Request.ContentLength != 0 && !bindNetBody(c, &req, 64*1024) {
		return
	}
	v, err := network.CreateBlueprintFromTemplate(netEnv(c).DB, c.Param("id"), req)
	if netConfigError(c, err) {
		return
	}
	c.JSON(http.StatusCreated, v)
}
