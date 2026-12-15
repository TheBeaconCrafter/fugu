package services

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newProfileDb(tb testing.TB) (*gorm.DB, *models.User) {
	tb.Helper()
	dsn := "file:" + filepath.Join(tb.TempDir(), "profile.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	require.NoError(tb, err)
	sqlDb, err := db.DB()
	require.NoError(tb, err)
	sqlDb.SetMaxOpenConns(1)
	tb.Cleanup(func() { _ = sqlDb.Close() })

	require.NoError(tb, db.AutoMigrate(&models.User{}, &models.UserSetting{}, &models.UserAvatar{}, &models.WebauthnCredential{}, &models.Permissions{}))
	user := &models.User{Username: "profileuser", Email: "Profile@Example.com", HashedPassword: "x"}
	require.NoError(tb, db.Create(user).Error)
	return db, user
}

func TestValidateUserSetting(t *testing.T) {
	tests := []struct {
		key, value string
		want       string
		wantErr    bool
	}{
		{key: "someUpstreamKey", value: "anything \x00 goes", want: "anything \x00 goes"},
		{key: ProfileKeyTheme, value: "My Theme", want: "My Theme"},
		{key: ProfileKeySidebarMode, value: "classic", want: "classic"},
		{key: ProfileKeySidebarMode, value: "floating", wantErr: true},
		{key: ProfileKeySidebarMode, value: "", want: "contextual"},
		{key: ProfileKeyConsoleFontSize, value: " 16 ", want: "16"},
		{key: ProfileKeyConsoleFontSize, value: "7", wantErr: true},
		{key: ProfileKeyConsoleFontSize, value: "33", wantErr: true},
		{key: ProfileKeyConsoleFontSize, value: "big", wantErr: true},
		{key: ProfileKeyNotifyServerCrash, value: "1", want: "true"},
		{key: ProfileKeyNotifyServerCrash, value: "yes", wantErr: true},
		{key: ProfileKeyTimezone, value: "Europe/Berlin", want: "Europe/Berlin"},
		{key: ProfileKeyTimezone, value: "Mars/Olympus", wantErr: true},
		{key: ProfileKeyTimezone, value: "Local", wantErr: true},
		{key: ProfileKeyTimezone, value: "", want: ""},
		{key: ProfileKeyLocale, value: "pt_BR", want: "pt_BR"},
		{key: ProfileKeyLocale, value: "portuguese", wantErr: true},
		{key: ProfileKeyDateFormat, value: "DD.MM.YYYY", want: "DD.MM.YYYY"},
		{key: ProfileKeyDateFormat, value: "%Y", wantErr: true},
		{key: ProfileKeyTimeFormat, value: "12h", want: "12h"},
		{key: ProfileKeyDisplayName, value: "  Jane Doe ", want: "Jane Doe"},
		{key: ProfileKeyDisplayName, value: "Jane\nDoe", wantErr: true},
		{key: ProfileKeyDisplayName, value: strings.Repeat("a", 65), wantErr: true},
		{key: KnownLoginIpsKey, value: "[]", wantErr: true},
		{key: "fugu.internal.anything", value: "x", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.key+"="+tt.value, func(t *testing.T) {
			got, err := ValidateUserSetting(tt.key, tt.value)
			if tt.wantErr {
				require.Error(t, err)
				assert.Equal(t, "ErrFieldInvalid", pufferpanel.FromError(err).Code)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestBuildProfileDefaultsAndFallbacks(t *testing.T) {
	t.Cleanup(func() {
		_ = config.DefaultLocale.Set("", false)
		_ = config.AllowUserAvatars.Set(true, false)
	})
	_ = config.DefaultLocale.Set("de_DE", false)
	user := &models.User{ID: 3, Username: "jane.doe", Email: "Jane@Example.com"}

	p := BuildProfile(user, map[string]string{}, nil)
	assert.Equal(t, "", p.DisplayName)
	assert.Equal(t, "auto", p.DateFormat)
	assert.Equal(t, "auto", p.TimeFormat)
	assert.Equal(t, SidebarModeContextual, p.SidebarMode)
	assert.Equal(t, ConsoleFontSizeDefault, p.Console.FontSize)
	assert.False(t, p.Console.Timestamps)
	assert.Equal(t, models.NotificationPreferences{}, p.Notifications)
	assert.Equal(t, "JD", p.Initials)
	assert.Equal(t, "de_DE", p.Effective.Locale)
	assert.Equal(t, config.DefaultTheme.Value(), p.Effective.Theme)
	assert.Equal(t, AvatarSourceGravatar, p.Avatar.Source)
	assert.Equal(t, GravatarUrl("jane@example.com"), p.Avatar.Url)

	p = BuildProfile(user, map[string]string{
		ProfileKeyDisplayName:       "Zoe",
		ProfileKeyLocale:            "fr_FR",
		ProfileKeyTheme:             "Dark",
		ProfileKeySidebarMode:       "classic",
		ProfileKeyConsoleFontSize:   "999", //broken value written by an old client
		ProfileKeyConsoleTimestamps: "true",
		ProfileKeyNotifyLoginNewIp:  "true",
		ProfileKeyDateFormat:        "garbage",
	}, &models.UserAvatar{Hash: "0123456789abcdef0123"})
	assert.Equal(t, "Zoe", p.DisplayName)
	assert.Equal(t, "Z", p.Initials)
	assert.Equal(t, "fr_FR", p.Effective.Locale)
	assert.Equal(t, "Dark", p.Effective.Theme)
	assert.Equal(t, SidebarModeClassic, p.SidebarMode)
	assert.Equal(t, ConsoleFontSizeDefault, p.Console.FontSize)
	assert.True(t, p.Console.Timestamps)
	assert.True(t, p.Notifications.LoginNewIp)
	assert.Equal(t, "auto", p.DateFormat)
	assert.Equal(t, AvatarSourceUpload, p.Avatar.Source)
	assert.Equal(t, "/api/users/3/avatar?v=0123456789abcdef", p.Avatar.Url)

	_ = config.AllowUserAvatars.Set(false, false)
	p = BuildProfile(user, nil, &models.UserAvatar{Hash: "abc"})
	assert.Equal(t, AvatarSourceGravatar, p.Avatar.Source, "disabled avatars fall back to Gravatar")
}

func TestGravatarUrl(t *testing.T) {
	//md5("test@example.com")
	assert.Equal(t, "https://www.gravatar.com/avatar/55502f40dc8b7c769880b10874abc9d0?d=mp", GravatarUrl("  Test@Example.COM "))
}

func TestInitials(t *testing.T) {
	tests := map[string]string{
		"":                "?",
		"   ":             "?",
		"jane":            "J",
		"jane doe":        "JD",
		"Jane Middle Doe": "JD",
		"jane_doe":        "JD",
		"jane-doe":        "JD",
		"élodie durand":   "ÉD",
		"jane@example":    "JE",
	}
	for in, want := range tests {
		assert.Equal(t, want, Initials(in), in)
	}
}

func TestProfileUpdateAndGet(t *testing.T) {
	db, user := newProfileDb(t)
	ps := &Profile{DB: db}

	name := "Jane Doe"
	size := 18
	stamps := true
	crash := true
	require.NoError(t, ps.Update(user, &models.UserProfileUpdate{
		DisplayName:   &name,
		Console:       &models.ConsolePreferencesUpdate{FontSize: &size, Timestamps: &stamps},
		Notifications: &models.NotificationPreferencesUpdate{ServerCrash: &crash},
	}))

	p, err := ps.Get(user)
	require.NoError(t, err)
	assert.Equal(t, "Jane Doe", p.DisplayName)
	assert.Equal(t, 18, p.Console.FontSize)
	assert.True(t, p.Console.Timestamps)
	assert.True(t, p.Notifications.ServerCrash)
	assert.False(t, p.TwoFactor.Enabled)
	assert.False(t, p.TwoFactor.Required)

	//an invalid field rejects the whole update
	other := "Other"
	bad := 100
	err = ps.Update(user, &models.UserProfileUpdate{DisplayName: &other, Console: &models.ConsolePreferencesUpdate{FontSize: &bad}})
	require.Error(t, err)
	assert.Equal(t, "ErrFieldInvalid", pufferpanel.FromError(err).Code)
	assert.Equal(t, "console.fontSize", pufferpanel.FromError(err).Meta["field"])
	p, err = ps.Get(user)
	require.NoError(t, err)
	assert.Equal(t, "Jane Doe", p.DisplayName)

	//empty string resets
	empty := ""
	require.NoError(t, ps.Update(user, &models.UserProfileUpdate{DisplayName: &empty}))
	p, err = ps.Get(user)
	require.NoError(t, err)
	assert.Equal(t, "", p.DisplayName)
	assert.Equal(t, "P", p.Initials)
}

func TestProfileTwoFactorStatus(t *testing.T) {
	t.Cleanup(func() { _ = config.EnforceAdminTwoFactor.Set(false, false) })
	db, user := newProfileDb(t)
	ps := &Profile{DB: db}
	require.NoError(t, db.Create(&models.Permissions{UserId: &user.ID, Scopes: []*scopes.Scope{scopes.ScopeAdmin}}).Error)

	p, err := ps.Get(user)
	require.NoError(t, err)
	assert.False(t, p.TwoFactor.Required, "not required while enforcement is off")

	_ = config.EnforceAdminTwoFactor.Set(true, false)
	p, err = ps.Get(user)
	require.NoError(t, err)
	assert.True(t, p.TwoFactor.Required)
	assert.False(t, p.TwoFactor.Enabled)

	user.OtpActive = true
	p, err = ps.Get(user)
	require.NoError(t, err)
	assert.True(t, p.TwoFactor.Enabled)
}

func TestHasSecondFactor(t *testing.T) {
	db, user := newProfileDb(t)
	us := &User{DB: db}

	has, err := us.HasSecondFactor(user)
	require.NoError(t, err)
	assert.False(t, has)

	require.NoError(t, db.Create(&models.WebauthnCredential{ID: []byte("cred"), Name: "key", UserId: user.ID}).Error)
	has, err = us.HasSecondFactor(user)
	require.NoError(t, err)
	assert.True(t, has)

	has, err = us.HasSecondFactor(&models.User{ID: 999, OtpActive: true})
	require.NoError(t, err)
	assert.True(t, has)
}
