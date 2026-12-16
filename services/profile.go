package services

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" //timezone validation must not depend on the host having tzdata installed
	"unicode"
	"unicode/utf8"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"gorm.io/gorm"
)

// User setting keys of the profile. Everything but "theme" (which the upstream UI already stores) is
// prefixed with "fugu." so it cannot clash with keys upstream may add later.
const (
	ProfileKeyDisplayName         = "fugu.displayName"
	ProfileKeyTimezone            = "fugu.timezone"
	ProfileKeyLocale              = "fugu.locale"
	ProfileKeyDateFormat          = "fugu.dateFormat"
	ProfileKeyTimeFormat          = "fugu.timeFormat"
	ProfileKeyTheme               = "theme"
	ProfileKeySidebarMode         = "fugu.sidebarMode"
	ProfileKeyConsoleFontSize     = "fugu.console.fontSize"
	ProfileKeyConsoleTimestamps   = "fugu.console.timestamps"
	ProfileKeyNotifyLoginNewIp    = "fugu.notify.loginNewIp"
	ProfileKeyNotifyServerCrash   = "fugu.notify.serverCrash"
	ProfileKeyNotifyBackupFailure = "fugu.notify.backupFailure"

	// internalSettingPrefix marks user settings only the panel itself writes.
	internalSettingPrefix = "fugu.internal."
)

const (
	SidebarModeContextual = "contextual"
	SidebarModeClassic    = "classic"

	AvatarSourceUpload   = "upload"
	AvatarSourceGravatar = "gravatar"
)

var DateFormats = []string{"auto", "YYYY-MM-DD", "DD.MM.YYYY", "DD/MM/YYYY", "MM/DD/YYYY"}
var TimeFormats = []string{"auto", "24h", "12h"}
var SidebarModes = []string{SidebarModeContextual, SidebarModeClassic}

const (
	ConsoleFontSizeMin     = 8
	ConsoleFontSizeMax     = 32
	ConsoleFontSizeDefault = 14
)

type profileField struct {
	key string
	def string
	//upstream fields are already written by the upstream UI and are not validated on the generic endpoint
	upstream  bool
	normalize func(string) (string, error)
}

var profileFields = map[string]*profileField{}

func init() {
	for _, f := range []*profileField{
		{key: ProfileKeyDisplayName, normalize: normalizeText(64)},
		{key: ProfileKeyTimezone, normalize: normalizeTimezone},
		{key: ProfileKeyLocale, normalize: normalizeLocale},
		{key: ProfileKeyDateFormat, def: DateFormats[0], normalize: normalizeChoice(DateFormats)},
		{key: ProfileKeyTimeFormat, def: TimeFormats[0], normalize: normalizeChoice(TimeFormats)},
		{key: ProfileKeyTheme, upstream: true, normalize: normalizeText(100)},
		{key: ProfileKeySidebarMode, def: SidebarModeContextual, normalize: normalizeChoice(SidebarModes)},
		{key: ProfileKeyConsoleFontSize, def: strconv.Itoa(ConsoleFontSizeDefault), normalize: normalizeIntRange(ConsoleFontSizeMin, ConsoleFontSizeMax)},
		{key: ProfileKeyConsoleTimestamps, def: "false", normalize: normalizeBool},
		{key: ProfileKeyNotifyLoginNewIp, def: "false", normalize: normalizeBool},
		{key: ProfileKeyNotifyServerCrash, def: "false", normalize: normalizeBool},
		{key: ProfileKeyNotifyBackupFailure, def: "false", normalize: normalizeBool},
	} {
		profileFields[f.key] = f
	}
}

// ValidateUserSetting checks a value written through PUT /api/userSettings/{key}. Keys the profile owns
// must hold valid values, internal keys cannot be written at all, and every other key is stored as is,
// like upstream does.
func ValidateUserSetting(key, value string) (string, error) {
	if strings.HasPrefix(key, internalSettingPrefix) {
		return "", pufferpanel.ErrFieldInvalid(key, "reserved for the panel")
	}
	if key == PrefKeyAvatar {
		if value != "" && DecodeAvatarDataUrl(value) == nil {
			return "", pufferpanel.ErrFieldInvalid(key, "must be a small PNG, JPEG, GIF or WebP data URL")
		}
		return value, nil
	}
	f, ok := profileFields[key]
	if !ok || f.upstream {
		return value, nil
	}
	v, err := f.normalize(value)
	if err != nil {
		return "", pufferpanel.ErrFieldInvalid(key, err.Error())
	}
	return v, nil
}

type Profile struct {
	DB *gorm.DB
}

// Get returns the profile of the user.
func (ps *Profile) Get(user *models.User) (*models.UserProfile, error) {
	settings, err := ps.settings(user.ID)
	if err != nil {
		return nil, err
	}

	avatar, err := ps.avatarMeta(user.ID)
	if err != nil {
		return nil, err
	}

	us := &User{DB: ps.DB}
	twoFactor, err := us.HasSecondFactor(user)
	if err != nil {
		return nil, err
	}

	profile := BuildProfile(user, settings, avatar)
	profile.TwoFactor.Enabled = twoFactor
	if config.EnforceAdminTwoFactor.Value() {
		perms, err := (&Permission{DB: ps.DB}).GetForUserAndServer(user.ID, "")
		if err != nil {
			return nil, err
		}
		profile.TwoFactor.Required = hasAdminScope(perms)
	}
	return profile, nil
}

// Update validates every field of the update first and then stores them together.
func (ps *Profile) Update(user *models.User, update *models.UserProfileUpdate) error {
	values := map[string]string{}
	set := func(key string, v *string) {
		if v != nil {
			values[key] = *v
		}
	}
	setBool := func(key string, v *bool) {
		if v != nil {
			values[key] = strconv.FormatBool(*v)
		}
	}

	set(ProfileKeyDisplayName, update.DisplayName)
	set(ProfileKeyTimezone, update.Timezone)
	set(ProfileKeyLocale, update.Locale)
	set(ProfileKeyDateFormat, update.DateFormat)
	set(ProfileKeyTimeFormat, update.TimeFormat)
	set(ProfileKeyTheme, update.Theme)
	set(ProfileKeySidebarMode, update.SidebarMode)
	if update.Console != nil {
		if update.Console.FontSize != nil {
			values[ProfileKeyConsoleFontSize] = strconv.Itoa(*update.Console.FontSize)
		}
		setBool(ProfileKeyConsoleTimestamps, update.Console.Timestamps)
	}
	if update.Notifications != nil {
		setBool(ProfileKeyNotifyLoginNewIp, update.Notifications.LoginNewIp)
		setBool(ProfileKeyNotifyServerCrash, update.Notifications.ServerCrash)
		setBool(ProfileKeyNotifyBackupFailure, update.Notifications.BackupFailure)
	}

	normalized := map[string]string{}
	for key, value := range values {
		v, err := profileFields[key].normalize(value)
		if err != nil {
			return pufferpanel.ErrFieldInvalid(profileFieldName(key), err.Error())
		}
		normalized[key] = v
	}

	return ps.DB.Transaction(func(tx *gorm.DB) error {
		uss := &UserSettings{DB: tx}
		for key, value := range normalized {
			if err := uss.Update(&models.UserSetting{Key: key, UserID: user.ID, Value: value}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (ps *Profile) settings(userId uint) (map[string]string, error) {
	var records []*models.UserSetting
	err := ps.DB.Where(&models.UserSetting{UserID: userId}).Find(&records).Error
	if err != nil {
		return nil, err
	}
	result := make(map[string]string, len(records))
	for _, v := range records {
		result[v.Key] = v.Value
	}
	return result, nil
}

// BuildProfile turns stored user settings into a profile. Invalid stored values (for example written by an
// older client) fall back to their defaults instead of failing.
func BuildProfile(user *models.User, settings map[string]string, avatar *models.UserAvatar) *models.UserProfile {
	get := func(key string) string {
		f := profileFields[key]
		raw, ok := settings[key]
		if !ok {
			return f.def
		}
		v, err := f.normalize(raw)
		if err != nil || v == "" {
			return f.def
		}
		return v
	}
	getBool := func(key string) bool {
		return get(key) == "true"
	}

	fontSize, _ := strconv.Atoi(get(ProfileKeyConsoleFontSize))

	profile := &models.UserProfile{
		DisplayName: get(ProfileKeyDisplayName),
		Timezone:    get(ProfileKeyTimezone),
		Locale:      get(ProfileKeyLocale),
		DateFormat:  get(ProfileKeyDateFormat),
		TimeFormat:  get(ProfileKeyTimeFormat),
		Theme:       get(ProfileKeyTheme),
		SidebarMode: get(ProfileKeySidebarMode),
		Console: models.ConsolePreferences{
			FontSize:   fontSize,
			Timestamps: getBool(ProfileKeyConsoleTimestamps),
		},
		Notifications: models.NotificationPreferences{
			LoginNewIp:    getBool(ProfileKeyNotifyLoginNewIp),
			ServerCrash:   getBool(ProfileKeyNotifyServerCrash),
			BackupFailure: getBool(ProfileKeyNotifyBackupFailure),
		},
	}

	name := profile.DisplayName
	if name == "" {
		name = user.Username
	}
	profile.Initials = Initials(name)

	profile.Effective.Locale = profile.Locale
	if profile.Effective.Locale == "" {
		profile.Effective.Locale = config.DefaultLocale.Value()
	}
	profile.Effective.Theme = profile.Theme
	if profile.Effective.Theme == "" {
		profile.Effective.Theme = config.DefaultTheme.Value()
	}

	profile.Avatar = AvatarFor(user, avatar)
	return profile
}

// AvatarFor picks the uploaded picture when there is one and avatars are allowed, Gravatar otherwise.
func AvatarFor(user *models.User, avatar *models.UserAvatar) models.AvatarInfo {
	info := models.AvatarInfo{Source: AvatarSourceGravatar, GravatarUrl: GravatarUrl(user.Email)}
	info.Url = info.GravatarUrl
	if avatar != nil && avatar.Hash != "" && config.AllowUserAvatars.Value() {
		info.Source = AvatarSourceUpload
		info.Url = AvatarUrl(user.ID, avatar.Hash)
	}
	return info
}

// GravatarUrl is the Gravatar URL the UI has always used, with the "mystery person" fallback.
func GravatarUrl(email string) string {
	sum := md5.Sum([]byte(strings.ToLower(strings.TrimSpace(email))))
	return "https://www.gravatar.com/avatar/" + hex.EncodeToString(sum[:]) + "?d=mp"
}

// AvatarUrl is the URL of an uploaded picture. The hash in the query changes with the picture, so clients
// can cache it.
func AvatarUrl(userId uint, hash string) string {
	if len(hash) > 16 {
		hash = hash[:16]
	}
	return fmt.Sprintf("/api/users/%d/avatar?v=%s", userId, hash)
}

// Initials returns up to two upper case initials of a name, for a picture-less avatar.
func Initials(name string) string {
	words := strings.FieldsFunc(name, func(r rune) bool {
		return unicode.IsSpace(r) || r == '.' || r == '_' || r == '-' || r == '@'
	})
	if len(words) == 0 {
		return "?"
	}
	first, _ := utf8.DecodeRuneInString(words[0])
	result := string(unicode.ToUpper(first))
	if len(words) > 1 {
		last, _ := utf8.DecodeRuneInString(words[len(words)-1])
		result += string(unicode.ToUpper(last))
	}
	return result
}

func hasAdminScope(perms *models.Permissions) bool {
	return perms != nil && scopes.ContainsScope(perms.Scopes, scopes.ScopeAdmin)
}

// profileFieldName maps a setting key to the JSON field name of the profile, for error messages.
func profileFieldName(key string) string {
	switch key {
	case ProfileKeyConsoleFontSize:
		return "console.fontSize"
	case ProfileKeyConsoleTimestamps:
		return "console.timestamps"
	case ProfileKeyNotifyLoginNewIp:
		return "notifications.loginNewIp"
	case ProfileKeyNotifyServerCrash:
		return "notifications.serverCrash"
	case ProfileKeyNotifyBackupFailure:
		return "notifications.backupFailure"
	}
	return strings.TrimPrefix(key, "fugu.")
}

func normalizeText(max int) func(string) (string, error) {
	return func(s string) (string, error) {
		s = strings.TrimSpace(s)
		if !utf8.ValidString(s) {
			return "", errors.New("not valid UTF-8")
		}
		if utf8.RuneCountInString(s) > max {
			return "", fmt.Errorf("at most %d characters", max)
		}
		for _, r := range s {
			if unicode.IsControl(r) {
				return "", errors.New("contains control characters")
			}
		}
		return s, nil
	}
}

func normalizeTimezone(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if len(s) > 64 || s == "Local" {
		return "", errors.New("unknown timezone")
	}
	if _, err := time.LoadLocation(s); err != nil {
		return "", errors.New("unknown timezone")
	}
	return s, nil
}

func normalizeLocale(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s != "" && !config.ValidLocale(s) {
		return "", errors.New("must be a locale like en_US")
	}
	return s, nil
}

func normalizeChoice(options []string) func(string) (string, error) {
	return func(s string) (string, error) {
		s = strings.TrimSpace(s)
		if s == "" {
			return options[0], nil
		}
		for _, o := range options {
			if o == s {
				return s, nil
			}
		}
		return "", errors.New("must be one of " + strings.Join(options, ", "))
	}
}

func normalizeIntRange(min, max int) func(string) (string, error) {
	return func(s string) (string, error) {
		i, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			return "", errors.New("must be a whole number")
		}
		if i < min || i > max {
			return "", fmt.Errorf("must be between %d and %d", min, max)
		}
		return strconv.Itoa(i), nil
	}
}

func normalizeBool(s string) (string, error) {
	b, err := strconv.ParseBool(strings.TrimSpace(s))
	if err != nil {
		return "", errors.New("must be true or false")
	}
	return strconv.FormatBool(b), nil
}
