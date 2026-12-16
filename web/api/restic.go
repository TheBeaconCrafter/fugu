package api

import (
	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
)

// Fugu: restic backups run by the nodes (docs/features/network.md, "Restic").
func registerRestic(g *gin.RouterGroup) {
	restic := middleware.RequiresPermission(scopes.ScopeBackupRestic)
	route := func(method, path string, handlers ...gin.HandlerFunc) {
		g.Handle(method, path, handlers...)
	}
	options := func(path string, methods ...string) {
		g.Handle("OPTIONS", path, response.CreateOptions(methods...))
	}

	route("GET", "/profiles", restic, resticListProfiles)
	route("POST", "/profiles", restic, resticCreateProfile)
	options("/profiles", "GET", "POST")
	route("GET", "/profiles/:id", restic, resticGetProfile)
	route("PUT", "/profiles/:id", restic, resticPutProfile)
	route("DELETE", "/profiles/:id", restic, resticDeleteProfile)
	options("/profiles/:id", "GET", "PUT", "DELETE")
	route("POST", "/profiles/:id/run", restic, resticRunProfile)
	options("/profiles/:id/run", "POST")
	route("GET", "/runs", restic, resticListRuns)
	options("/runs", "GET")
	route("GET", "/runs/:id", restic, resticGetRun)
	options("/runs/:id", "GET")
	route("POST", "/import-script", restic, resticImportScript)
	options("/import-script", "POST")
	route("GET", "/capabilities/:nodeId", restic, resticCapabilities)
	options("/capabilities/:nodeId", "GET")
}

// Every handler answers 501 until restic is built.

func resticListProfiles(c *gin.Context)  { netNotImplemented(c) }
func resticCreateProfile(c *gin.Context) { netNotImplemented(c) }
func resticGetProfile(c *gin.Context)    { netNotImplemented(c) }
func resticPutProfile(c *gin.Context)    { netNotImplemented(c) }
func resticDeleteProfile(c *gin.Context) { netNotImplemented(c) }
func resticRunProfile(c *gin.Context)    { netNotImplemented(c) }
func resticListRuns(c *gin.Context)      { netNotImplemented(c) }
func resticGetRun(c *gin.Context)        { netNotImplemented(c) }
func resticImportScript(c *gin.Context)  { netNotImplemented(c) }
func resticCapabilities(c *gin.Context)  { netNotImplemented(c) }
