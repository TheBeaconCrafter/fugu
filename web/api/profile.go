package api

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/audit"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/spf13/cast"
	"gorm.io/gorm"
)

// avatarFormField is the multipart field the picture is uploaded in.
const avatarFormField = "avatar"

// avatarRequestLimit leaves room for the multipart headers around a picture of the maximum size.
const avatarRequestLimit = services.AvatarMaxUploadBytes + 64<<10

func registerProfile(g *gin.RouterGroup) {
	g.Handle("GET", "/profile", middleware.RequiresPermission(scopes.ScopeLogin), getSelfProfile)
	g.Handle("PUT", "/profile", middleware.RequiresPermission(scopes.ScopeSelfEdit), audit.Middleware(audit.Spec{Action: "self.profile.update", Self: true}), updateSelfProfile)
	g.Handle("OPTIONS", "/profile", response.CreateOptions("GET", "PUT"))

	g.Handle("POST", "/avatar", middleware.RequiresPermission(scopes.ScopeSelfEdit), audit.Middleware(audit.Spec{Action: "self.avatar.change", Self: true}), uploadSelfAvatar)
	g.Handle("DELETE", "/avatar", middleware.RequiresPermission(scopes.ScopeSelfEdit), audit.Middleware(audit.Spec{Action: "self.avatar.remove", Self: true}), deleteSelfAvatar)
	g.Handle("OPTIONS", "/avatar", response.CreateOptions("POST", "DELETE"))
}

func registerUserProfile(g *gin.RouterGroup) {
	g.Handle("GET", "/:id/profile", middleware.RequiresPermission(scopes.ScopeUserInfoView), getUserProfile)
	g.Handle("OPTIONS", "/:id/profile", response.CreateOptions("GET"))

	g.Handle("GET", "/:id/avatar", middleware.RequiresPermission(scopes.ScopeLogin), getUserAvatar)
	//Fugu: admins change or remove other users' pictures; POST and PUT are the same
	g.Handle("POST", "/:id/avatar", middleware.RequiresPermission(scopes.ScopeUserInfoEdit), uploadUserAvatar)
	g.Handle("PUT", "/:id/avatar", middleware.RequiresPermission(scopes.ScopeUserInfoEdit), uploadUserAvatar)
	g.Handle("DELETE", "/:id/avatar", middleware.RequiresPermission(scopes.ScopeUserInfoEdit), deleteUserAvatar)
	g.Handle("OPTIONS", "/:id/avatar", response.CreateOptions("GET", "POST", "PUT", "DELETE"))
}

// @Summary Get your profile
// @Description Gets the personal profile and preferences of the current user (Fugu addition)
// @Success 200 {object} models.UserProfile
// @Failure 500 {object} pufferpanel.ErrorResponse
// @Router /api/self/profile [get]
// @Security OAuth2Application[login]
func getSelfProfile(c *gin.Context) {
	user := c.MustGet("user").(*models.User)
	ps := &services.Profile{DB: middleware.GetDatabase(c)}

	profile, err := ps.Get(user)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, profile)
}

// @Summary Update your profile
// @Description Updates the given profile fields of the current user; fields left out keep their value. Returns the updated profile. (Fugu addition)
// @Success 200 {object} models.UserProfile
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 500 {object} pufferpanel.ErrorResponse
// @Param profile body models.UserProfileUpdate true "Profile fields to change"
// @Router /api/self/profile [put]
// @Security OAuth2Application[self.edit]
func updateSelfProfile(c *gin.Context) {
	user := c.MustGet("user").(*models.User)
	ps := &services.Profile{DB: middleware.GetDatabase(c)}

	update := &models.UserProfileUpdate{}
	if err := c.ShouldBindJSON(update); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	err := ps.Update(user, update)
	var pe *pufferpanel.Error
	if errors.As(err, &pe) {
		response.HandleError(c, err, http.StatusBadRequest)
		return
	}
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	profile, err := ps.Get(user)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, profile)
}

// @Summary Upload your profile picture
// @Description Uploads a PNG, JPEG, GIF or WebP picture of at most 2 MB in the multipart field "avatar". It is cropped to a square, scaled to at most 256x256 and re-encoded. Returns the new avatar info. (Fugu addition)
// @Accept multipart/form-data
// @Success 200 {object} models.AvatarInfo
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Failure 500 {object} pufferpanel.ErrorResponse
// @Param avatar formData file true "The picture"
// @Router /api/self/avatar [post]
// @Security OAuth2Application[self.edit]
func uploadSelfAvatar(c *gin.Context) {
	user := c.MustGet("user").(*models.User)
	ps := &services.Profile{DB: middleware.GetDatabase(c)}

	if !config.AllowUserAvatars.Value() {
		response.HandleError(c, pufferpanel.ErrAvatarsDisabled, http.StatusForbidden)
		return
	}

	data, err := readAvatarUpload(c)
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	processed, contentType, err := services.ProcessAvatar(data)
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	avatar, err := ps.SaveAvatar(user.ID, processed, contentType)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	c.JSON(http.StatusOK, services.AvatarFor(user, avatar))
}

func readAvatarUpload(c *gin.Context) ([]byte, error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, avatarRequestLimit)

	tooLarge := pufferpanel.ErrAvatarInvalid("larger than 2 MB")
	if err := c.Request.ParseMultipartForm(avatarRequestLimit); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, tooLarge
		}
		return nil, pufferpanel.ErrAvatarInvalid("expected a multipart upload with an \"avatar\" file")
	}
	defer func() {
		_ = c.Request.MultipartForm.RemoveAll()
	}()

	file, _, err := c.Request.FormFile(avatarFormField)
	if err != nil {
		return nil, pufferpanel.ErrAvatarInvalid("expected a multipart upload with an \"avatar\" file")
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, services.AvatarMaxUploadBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > services.AvatarMaxUploadBytes {
		return nil, tooLarge
	}
	return data, nil
}

// @Summary Remove your profile picture
// @Description Removes the uploaded picture; the profile falls back to Gravatar (Fugu addition)
// @Success 200 {object} models.AvatarInfo
// @Failure 500 {object} pufferpanel.ErrorResponse
// @Router /api/self/avatar [delete]
// @Security OAuth2Application[self.edit]
func deleteSelfAvatar(c *gin.Context) {
	user := c.MustGet("user").(*models.User)
	ps := &services.Profile{DB: middleware.GetDatabase(c)}

	if response.HandleError(c, ps.DeleteAvatar(user.ID), http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, services.AvatarFor(user, nil))
}

// @Summary Get a user's profile
// @Description Gets the profile and preferences of a user, for admins (Fugu addition)
// @Success 200 {object} models.UserProfile
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Param id path uint true "User ID"
// @Router /api/users/{id}/profile [get]
// @Security OAuth2Application[users.info.view]
func getUserProfile(c *gin.Context) {
	db := middleware.GetDatabase(c)
	id, ok := userIdParam(c)
	if !ok {
		return
	}

	user, err := (&services.User{DB: db}).GetById(id)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	profile, err := (&services.Profile{DB: db}).Get(user)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, profile)
}

// @Summary Get a user's profile picture
// @Description Serves the uploaded picture of a user (PNG or JPEG) with cache headers: the one uploaded in the web UI (user setting fugu.avatar with fugu.avatarSource "upload"), else the one uploaded through POST /api/self/avatar. 404 when the user has none or pictures are disabled; use the Gravatar URL then. Any logged-in user may load pictures, like the user lists show them. (Fugu addition)
// @Produce png
// @Produce jpeg
// @Success 200 {file} binary
// @Success 304 {object} nil
// @Failure 404 {object} nil
// @Param id path uint true "User ID"
// @Router /api/users/{id}/avatar [get]
// @Security OAuth2Application[login]
func getUserAvatar(c *gin.Context) {
	id, ok := userIdParam(c)
	if !ok {
		return
	}
	if !config.AllowUserAvatars.Value() {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}

	avatar, err := services.ResolveAvatarImage(middleware.GetDatabase(c), id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	etag := `"` + avatar.Hash + `"`
	//replaces the no-store header every /api response gets
	c.Header("Cache-Control", "private, max-age=86400")
	c.Header("ETag", etag)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	if match := c.GetHeader("If-None-Match"); match != "" && etagMatches(match, etag) {
		c.Status(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, avatar.ContentType, avatar.Data)
}

// @Summary Change a user's profile picture
// @Description Admins upload a picture for another user, with the same rules as POST /api/self/avatar (PNG, JPEG, GIF or WebP of at most 2 MB in the multipart field "avatar", cropped and scaled to 256x256). The picture replaces the one the user uploaded and is shown instead of their Gravatar or initials. PUT does the same. Non-admins cannot change an admin's picture. (Fugu addition)
// @Accept multipart/form-data
// @Success 200 {object} models.AvatarInfo
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Param id path uint true "User ID"
// @Param avatar formData file true "The picture"
// @Router /api/users/{id}/avatar [post]
// @Security OAuth2Application[users.info.edit]
func uploadUserAvatar(c *gin.Context) {
	db := middleware.GetDatabase(c)
	user, ok := userFromParam(c)
	if !ok {
		return
	}
	if handleDoError(c, guardAdminTarget(db, currentUser(c), user)) {
		return
	}
	if !config.AllowUserAvatars.Value() {
		response.HandleError(c, pufferpanel.ErrAvatarsDisabled, http.StatusForbidden)
		return
	}

	data, err := readAvatarUpload(c)
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	processed, contentType, err := services.ProcessAvatar(data)
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	avatar, err := (&services.Profile{DB: db}).ReplaceAvatarAsAdmin(user.ID, processed, contentType)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	audit.Record(c, userEntry("user.avatar.change", user, nil))
	c.JSON(http.StatusOK, services.AvatarFor(user, avatar))
}

// @Summary Remove a user's profile picture
// @Description Admins remove the pictures another user uploaded (through the API or the web UI); the user falls back to Gravatar, or initials when they picked those. GET /api/users/{id}/avatar answers 404 afterwards. Non-admins cannot change an admin's picture. (Fugu addition)
// @Success 200 {object} models.AvatarInfo
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Param id path uint true "User ID"
// @Router /api/users/{id}/avatar [delete]
// @Security OAuth2Application[users.info.edit]
func deleteUserAvatar(c *gin.Context) {
	db := middleware.GetDatabase(c)
	user, ok := userFromParam(c)
	if !ok {
		return
	}
	if handleDoError(c, guardAdminTarget(db, currentUser(c), user)) {
		return
	}
	if response.HandleError(c, (&services.Profile{DB: db}).RemoveAvatarAsAdmin(user.ID), http.StatusInternalServerError) {
		return
	}
	audit.Record(c, userEntry("user.avatar.remove", user, nil))
	c.JSON(http.StatusOK, services.AvatarFor(user, nil))
}

func etagMatches(header, etag string) bool {
	for _, v := range strings.Split(header, ",") {
		v = strings.TrimPrefix(strings.TrimSpace(v), "W/")
		if v == etag || v == "*" {
			return true
		}
	}
	return false
}

func userIdParam(c *gin.Context) (uint, bool) {
	id, err := cast.ToUintE(c.Param("id"))
	if err != nil {
		response.HandleError(c, err, http.StatusBadRequest)
		return 0, false
	}
	if id == 0 {
		c.AbortWithStatus(http.StatusNotFound)
		return 0, false
	}
	return id, true
}
