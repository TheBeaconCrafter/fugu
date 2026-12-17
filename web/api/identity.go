package api

import (
	"errors"
	"github.com/pufferpanel/pufferpanel/v3/audit"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/identity"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// multipartOverhead is what a multipart body may carry on top of the file itself (boundaries, headers).
const multipartOverhead = 64 << 10

// identityImages is where server images are stored; tests may replace it.
var identityImages = identity.DefaultImages

// editIdentity is the permission to change a server's slug and images. server.name.edit is accepted too, so users
// that may rename a server keep being able to manage its identity without new grants.
var editIdentity = middleware.RequiresAnyPermission(scopes.ScopeServerEditIdentity, scopes.ScopeServerEditName)

func registerServerIdentity(g *gin.RouterGroup) {
	g.GET("/by-slug/:slug", getServerBySlug)
	g.OPTIONS("/by-slug/:slug", response.CreateOptions("GET"))

	g.PUT("/:serverId/slug", editIdentity, audit.Middleware(audit.Spec{Action: "server.slug.change", TargetType: audit.TargetServer, TargetParam: "serverId", Body: audit.BodyFields("slug")}), middleware.ResolveServerPanel, setServerSlug)
	g.DELETE("/:serverId/slug", editIdentity, audit.OnSuccess("server.slug.remove", audit.TargetServer, "serverId"), middleware.ResolveServerPanel, deleteServerSlug)
	g.OPTIONS("/:serverId/slug", response.CreateOptions("PUT", "DELETE"))

	for _, kind := range []identity.ImageKind{identity.ImageBanner, identity.ImageIcon} {
		k := kind
		g.GET("/:serverId/"+string(k), middleware.RequiresPermission(scopes.ScopeServerView), middleware.ResolveServerPanel, serverImageHandler(k, getServerImage))
		g.POST("/:serverId/"+string(k), editIdentity, audit.OnSuccess("server."+string(k)+".change", audit.TargetServer, "serverId"), middleware.ResolveServerPanel, serverImageHandler(k, uploadServerImage))
		g.DELETE("/:serverId/"+string(k), editIdentity, audit.OnSuccess("server."+string(k)+".remove", audit.TargetServer, "serverId"), middleware.ResolveServerPanel, serverImageHandler(k, deleteServerImage))
		g.OPTIONS("/:serverId/"+string(k), response.CreateOptions("GET", "POST", "DELETE"))
	}
}

// serverImageHandler binds an image handler to the banner or icon slot.
func serverImageHandler(kind identity.ImageKind, handler func(*gin.Context, identity.ImageKind)) gin.HandlerFunc {
	return func(c *gin.Context) {
		handler(c, kind)
	}
}

// @Summary Get a server by slug
// @Description Gets a server by its slug (Fugu addition). Answers 404 both for unknown slugs and for servers the caller may not view.
// @Success 200 {object} models.GetServerResponse
// @Failure 404 {object} nil
// @Param slug path string true "Server slug"
// @Router /api/servers/by-slug/{slug} [get]
// @Security OAuth2Application[server.view]
func getServerBySlug(c *gin.Context) {
	db := middleware.GetDatabase(c)
	ss := &services.Server{DB: db}

	server, err := ss.GetBySlug(c.Param("slug"))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	} else if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	allowed, err := userHasServerScope(c, server.Identifier, scopes.ScopeServerView)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	if !allowed {
		//do not reveal that the slug exists
		c.AbortWithStatus(http.StatusNotFound)
		return
	}

	c.Set("server", server)
	getServer(c)
}

// userHasServerScope applies the same rules as middleware.RequiresPermission for a server that was not part of
// the route: the server's permission set and the global one are both considered.
func userHasServerScope(c *gin.Context, serverId string, scope *scopes.Scope) (bool, error) {
	u, exists := c.Get("user")
	if !exists {
		return false, nil
	}
	user, ok := u.(*models.User)
	if !ok || user == nil {
		return false, nil
	}
	ps := &services.Permission{DB: middleware.GetDatabase(c)}
	for _, id := range []string{serverId, ""} {
		p, err := ps.GetForUserAndServer(user.ID, id)
		if err != nil {
			return false, err
		}
		if p != nil && scopes.ContainsScope(p.Scopes, scope) {
			return true, nil
		}
	}
	return false, nil
}

// @Summary Set server slug
// @Description Sets the slug of a server (Fugu addition). The slug is trimmed and lowercased, must be 3-48 characters of a-z, 0-9 and single hyphens, may not be reserved or look like a server ID, and must be unique. An empty slug removes it.
// @Success 200 {object} models.ServerIdentityView
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 409 {object} pufferpanel.ErrorResponse
// @Param id path string true "Server ID"
// @Param body body models.ServerSlugRequest true "Slug"
// @Router /api/servers/{id}/slug [put]
// @Security OAuth2Application[server.identity.edit]
func setServerSlug(c *gin.Context) {
	server := getServerFromGin(c)
	ss := &services.Server{DB: middleware.GetDatabase(c)}

	body := &models.ServerSlugRequest{}
	if err := c.ShouldBindJSON(body); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	err := ss.SetSlug(server, body.Slug)
	switch {
	case errors.Is(err, identity.ErrSlugTaken):
		response.HandleError(c, err, http.StatusConflict)
		return
	case errors.Is(err, identity.ErrSlugInvalid), errors.Is(err, identity.ErrSlugReserved):
		response.HandleError(c, err, http.StatusBadRequest)
		return
	case response.HandleError(c, err, http.StatusInternalServerError):
		return
	}

	c.JSON(http.StatusOK, models.FromServerIdentity(server))
}

// @Summary Remove server slug
// @Description Removes the slug of a server (Fugu addition)
// @Success 200 {object} models.ServerIdentityView
// @Param id path string true "Server ID"
// @Router /api/servers/{id}/slug [delete]
// @Security OAuth2Application[server.identity.edit]
func deleteServerSlug(c *gin.Context) {
	server := getServerFromGin(c)
	ss := &services.Server{DB: middleware.GetDatabase(c)}

	if err := ss.SetSlug(server, ""); response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, models.FromServerIdentity(server))
}

func storedImage(server *models.Server, kind identity.ImageKind) string {
	if kind == identity.ImageIcon {
		return server.IconImage
	}
	return server.BannerImage
}

// @Summary Get a custom server image
// @Description Serves the custom banner or icon of a server (Fugu addition). Use the bannerUrl / iconUrl of the server view: with a matching v parameter the response may be cached for a year. 404 when the server has no custom image.
// @Success 200 {file} binary
// @Failure 404 {object} nil
// @Param id path string true "Server ID"
// @Param v query string false "Content hash from bannerUrl / iconUrl"
// @Router /api/servers/{id}/banner [get]
// @Router /api/servers/{id}/icon [get]
// @Security OAuth2Application[server.view]
func getServerImage(c *gin.Context, kind identity.ImageKind) {
	server := getServerFromGin(c)
	name := storedImage(server, kind)
	if name == "" || !identity.ValidStoredName(name) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}

	file, err := identityImages().Open(server.Identifier, name)
	if errors.Is(err, identity.ErrImageNotFound) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	} else if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	defer file.Close()

	info, err := file.Stat()
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	version := identity.StoredNameVersion(name)
	ext := identity.StoredNameExt(name)
	h := c.Writer.Header()
	h.Set("Content-Type", identity.ContentTypes[ext])
	h.Set("Content-Disposition", "inline; filename=\""+string(kind)+"."+ext+"\"")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("ETag", "\""+version+"\"")
	if c.Query("v") == version {
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "private, no-cache")
	}
	http.ServeContent(c.Writer, c.Request, "", info.ModTime(), file)
}

// @Summary Upload a custom server image
// @Description Uploads a custom banner (max 5 MiB, 4096x4096) or icon (max 1 MiB, 1024x1024) for a server (Fugu addition). Send multipart/form-data with the image in the "file" field. PNG, JPEG, GIF and WebP are accepted, detected by content; PNG and JPEG are re-encoded, GIF and WebP are rebuilt without metadata.
// @Success 200 {object} models.ServerIdentityView
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 413 {object} pufferpanel.ErrorResponse
// @Failure 415 {object} pufferpanel.ErrorResponse
// @Param id path string true "Server ID"
// @Param file formData file true "Image"
// @Accept multipart/form-data
// @Router /api/servers/{id}/banner [post]
// @Router /api/servers/{id}/icon [post]
// @Security OAuth2Application[server.identity.edit]
func uploadServerImage(c *gin.Context, kind identity.ImageKind) {
	server := getServerFromGin(c)
	ss := &services.Server{DB: middleware.GetDatabase(c)}
	limit := kind.Limits().MaxBytes

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit+multipartOverhead)
	if err := c.Request.ParseMultipartForm(limit + multipartOverhead); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) || strings.Contains(err.Error(), "request body too large") {
			response.HandleError(c, identity.ErrImageTooLarge, http.StatusRequestEntityTooLarge)
		} else {
			response.HandleError(c, err, http.StatusBadRequest)
		}
		return
	}
	defer func() {
		if c.Request.MultipartForm != nil {
			_ = c.Request.MultipartForm.RemoveAll()
		}
	}()

	file, _, err := c.Request.FormFile("file")
	if err != nil {
		response.HandleError(c, identity.ErrImageMissingField, http.StatusBadRequest)
		return
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	clean, ext, err := identity.SanitizeImage(kind, data)
	switch {
	case errors.Is(err, identity.ErrImageTooLarge):
		response.HandleError(c, err, http.StatusRequestEntityTooLarge)
		return
	case errors.Is(err, identity.ErrImageType):
		response.HandleError(c, err, http.StatusUnsupportedMediaType)
		return
	case response.HandleError(c, err, http.StatusBadRequest):
		return
	}

	images := identityImages()
	name, err := images.Save(server.Identifier, kind, ext, clean)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	previous := storedImage(server, kind)
	if err = ss.SetImage(server, kind, name); err != nil {
		if name != previous {
			_ = images.Remove(server.Identifier, name)
		}
		response.HandleError(c, err, http.StatusInternalServerError)
		return
	}
	if previous != "" && previous != name {
		if err = images.Remove(server.Identifier, previous); err != nil {
			logging.Error.Printf("removing old %s of server %s: %s", kind, server.Identifier, err)
		}
	}

	c.JSON(http.StatusOK, models.FromServerIdentity(server))
}

// @Summary Reset a server image
// @Description Removes the custom banner or icon of a server so the default is used again (Fugu addition)
// @Success 200 {object} models.ServerIdentityView
// @Param id path string true "Server ID"
// @Router /api/servers/{id}/banner [delete]
// @Router /api/servers/{id}/icon [delete]
// @Security OAuth2Application[server.identity.edit]
func deleteServerImage(c *gin.Context, kind identity.ImageKind) {
	server := getServerFromGin(c)
	ss := &services.Server{DB: middleware.GetDatabase(c)}

	previous := storedImage(server, kind)
	if err := ss.SetImage(server, kind, ""); response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	if previous != "" {
		if err := identityImages().Remove(server.Identifier, previous); err != nil {
			logging.Error.Printf("removing %s of server %s: %s", kind, server.Identifier, err)
		}
	}
	c.JSON(http.StatusOK, models.FromServerIdentity(server))
}

// removeServerImages deletes the stored images of a deleted server.
func removeServerImages(serverId string) {
	if err := identityImages().RemoveServer(serverId); err != nil {
		logging.Error.Printf("removing images of server %s: %s", serverId, err)
	}
}
