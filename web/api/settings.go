package api

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/audit"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"sort"
)

func registerSettings(g *gin.RouterGroup) {
	g.Handle("GET", "", middleware.RequiresPermission(scopes.ScopeSettingsEdit), getSettingsSchema)
	g.Handle("POST", "", middleware.RequiresPermission(scopes.ScopeSettingsEdit), setSettings)
	g.Handle("OPTIONS", "", response.CreateOptions("GET", "POST"))

	g.Handle("GET", "/:key", middleware.RequiresPermission(scopes.ScopeSettingsEdit), getSetting)
	g.Handle("PUT", "/:key", middleware.RequiresPermission(scopes.ScopeSettingsEdit), setSetting)
	g.Handle("OPTIONS", "/:key", response.CreateOptions("GET", "PUT"))

	g.Handle("POST", "/test/email", middleware.RequiresPermission(scopes.ScopeSettingsEdit), sendTestEmail)
	g.Handle("OPTIONS", "/test/email", response.CreateOptions("POST"))
}

// @Summary Panel settings schema
// @Description Lists every editable panel setting with its group, type, default, description and current value. Secret values are never returned; hasValue says whether one is set. (Fugu addition)
// @Success 200 {object} models.SettingsSchema
// @Router /api/settings [get]
// @Security OAuth2Application[settings.edit]
func getSettingsSchema(c *gin.Context) {
	c.JSON(http.StatusOK, buildSettingsSchema())
}

func buildSettingsSchema() *models.SettingsSchema {
	result := &models.SettingsSchema{
		Groups:   make([]*models.SettingGroup, 0),
		Settings: make([]*models.SettingInfo, 0),
	}
	for _, g := range config.SettingGroups() {
		result.Groups = append(result.Groups, &models.SettingGroup{Key: g.Key, Description: g.Description})
	}
	for _, d := range config.Settings() {
		info := &models.SettingInfo{
			Key:         d.Key,
			Group:       d.Group,
			Type:        d.Type,
			Description: d.Description,
			Default:     d.Default(),
			Secret:      d.Secret,
			Options:     d.Options,
			Min:         d.Min,
			Max:         d.Max,
			HasValue:    d.HasValue(),
		}
		if d.Secret {
			info.Default = nil
		} else {
			info.Value = d.Value()
		}
		result.Settings = append(result.Settings, info)
	}
	return result
}

// @Summary Value a panel setting
// @Description Gets the value currently being used for the specified config key
// @Success 200 {object} models.Setting
// @Param key path string true "The config key"
// @Router /api/settings/{key} [get]
// @Security OAuth2Application[settings.edit]
func getSetting(c *gin.Context) {
	def := config.LookupSetting(c.Param("key"))
	//upstream returns the email secrets here too; Fugu keeps that for compatibility, only the schema hides them
	if def == nil {
		c.Status(http.StatusNoContent)
		return
	}
	c.JSON(http.StatusOK, models.Setting{Value: def.Value()})
}

// @Summary Update a panel setting
// @Description Updates the value of a panel setting
// @Success 204 {object} nil
// @Failure 400 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Param key path string true "The config key"
// @Param value body models.Setting true "The new value for the setting"
// @Router /api/settings/{key} [put]
// @Security OAuth2Application[settings.edit]
func setSetting(c *gin.Context) {
	key := c.Param("key")

	var model models.Setting
	if err := c.BindJSON(&model); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	if handleSettingError(c, config.ApplySettings(map[string]interface{}{key: model.Value}, true)) {
		return
	}

	services.SyncNodeToConfig()

	//only the keys are recorded: values may be secrets (e.g. the email password)
	audit.Record(c, audit.Entry{Action: "settings.update", TargetType: audit.TargetSettings, TargetId: key, Details: map[string]interface{}{"keys": []string{key}}})

	c.Status(http.StatusNoContent)
}

// @Summary Update multiple panel setting
// @Description Updates multiple panel settings at once. Fugu validates every value first and changes nothing if one is invalid.
// @Success 204 {object} nil
// @Failure 400 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Param data body models.ChangeMultipleSettings true "Config data to apply"
// @Router /api/settings [post]
// @Security OAuth2Application[settings.edit]
func setSettings(c *gin.Context) {
	var settings *models.ChangeMultipleSettings
	if err := c.BindJSON(&settings); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	if settings == nil {
		settings = &models.ChangeMultipleSettings{}
	}

	if handleSettingError(c, config.ApplySettings(*settings, true)) {
		return
	}

	services.SyncNodeToConfig()

	keys := make([]string, 0, len(*settings))
	for key := range *settings {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	audit.Record(c, audit.Entry{Action: "settings.update", TargetType: audit.TargetSettings, Details: map[string]interface{}{"keys": keys}})

	c.Status(http.StatusNoContent)
}

func handleSettingError(c *gin.Context, err error) bool {
	var se *config.SettingError
	if errors.As(err, &se) {
		return response.HandleError(c, pufferpanel.ErrSettingInvalid(se.Key, se.Reason), http.StatusBadRequest)
	}
	return response.HandleError(c, err, http.StatusInternalServerError)
}

// @Summary Email test
// @Description Tests email settings by sending an email
// @Success 204 {object} nil
// @Router /api/settings/test/email [post]
// @Security OAuth2Application[settings.edit]
func sendTestEmail(c *gin.Context) {
	user := c.MustGet("user").(*models.User)

	es := services.GetEmailService()
	err := es.SendEmail(user.Email, "test", nil, false)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.Status(http.StatusNoContent)
}
