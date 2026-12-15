package api

import (
	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"net/http"
	"os"
	"strings"
)

// @Summary Get config
// @Description Gets the editable config entries for the panel
// @Success 200 {object} EditableConfig
// @Router /api/config [get]
// @Security OAuth2Application[none]
func panelConfig(c *gin.Context) {
	themes := make([]string, 0)
	files, err := os.ReadDir(config.WebRoot.Value() + "/theme")
	if err == nil {
		for _, f := range files {
			if !f.IsDir() && strings.HasSuffix(f.Name(), ".tar") {
				themes = append(themes, f.Name()[:len(f.Name())-4])
			}
		}
	}

	c.JSON(http.StatusOK, EditableConfig{
		Themes: ThemeConfig{
			Active:    config.DefaultTheme.Value(),
			Settings:  config.ThemeSettings.Value(),
			Available: themes,
		},
		Branding: BrandingConfig{
			Name: config.CompanyName.Value(),
		},
		RegistrationEnabled: config.RegistrationEnabled.Value(),
		DefaultLocale:       config.DefaultLocale.Value(),
		AllowUserAvatars:    config.AllowUserAvatars.Value(),
		PasswordPolicy: PasswordPolicyConfig{
			MinLength:  config.PasswordMinLength.Value(),
			Complexity: config.PasswordComplexity.Value(),
		},
	})
}

type EditableConfig struct {
	Themes              ThemeConfig    `json:"themes"`
	Branding            BrandingConfig `json:"branding"`
	RegistrationEnabled bool           `json:"registrationEnabled"`

	//Fugu additions, public so the login and registration pages can use them
	DefaultLocale    string               `json:"defaultLocale"`
	AllowUserAvatars bool                 `json:"allowUserAvatars"`
	PasswordPolicy   PasswordPolicyConfig `json:"passwordPolicy"`
} //@name EditableConfigSettings

type PasswordPolicyConfig struct {
	MinLength  int    `json:"minLength" example:"8"`
	Complexity string `json:"complexity" example:"none" enums:"none,mixed,strong"`
} //@name PasswordPolicyConfig

type ThemeConfig struct {
	Active    string   `json:"active" example:"default"`
	Settings  string   `json:"settings" example:"{}"`
	Available []string `json:"available" example:"alternativeTheme"`
} //@name ThemeConfig

type BrandingConfig struct {
	Name string `json:"name" example:"Fugu"`
} //@name BrandingConfig
