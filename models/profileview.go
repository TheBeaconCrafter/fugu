package models

// UserProfile is the personal profile of a user (Fugu addition), stored in the user settings table except
// for the avatar. GET /api/self/profile and GET /api/users/{id}/profile return it.
type UserProfile struct {
	DisplayName   string                  `json:"displayName"`
	Timezone      string                  `json:"timezone"`
	Locale        string                  `json:"locale"`
	DateFormat    string                  `json:"dateFormat"`
	TimeFormat    string                  `json:"timeFormat"`
	Theme         string                  `json:"theme"`
	SidebarMode   string                  `json:"sidebarMode"`
	Console       ConsolePreferences      `json:"console"`
	Notifications NotificationPreferences `json:"notifications"`
	Avatar        AvatarInfo              `json:"avatar"`
	Initials      string                  `json:"initials"`
	Effective     EffectiveProfile        `json:"effective"`
	TwoFactor     TwoFactorStatus         `json:"twoFactor"`
} //@name UserProfile

type ConsolePreferences struct {
	FontSize   int  `json:"fontSize"`
	Timestamps bool `json:"timestamps"`
} //@name ConsolePreferences

type NotificationPreferences struct {
	LoginNewIp    bool `json:"loginNewIp"`
	ServerCrash   bool `json:"serverCrash"`
	BackupFailure bool `json:"backupFailure"`
} //@name NotificationPreferences

// AvatarInfo says which picture to show. Url is the uploaded picture when Source is "upload", otherwise the
// Gravatar URL; GravatarUrl is always set so a client can fall back if the image fails to load.
type AvatarInfo struct {
	Source      string `json:"source" enums:"upload,gravatar"`
	Url         string `json:"url"`
	GravatarUrl string `json:"gravatarUrl"`
} //@name AvatarInfo

// EffectiveProfile holds the values to apply after falling back to the panel defaults.
type EffectiveProfile struct {
	Locale string `json:"locale"`
	Theme  string `json:"theme"`
} //@name EffectiveProfile

type TwoFactorStatus struct {
	Enabled  bool `json:"enabled"`
	Required bool `json:"required"`
} //@name TwoFactorStatus

// UserProfileUpdate is the body of PUT /api/self/profile. Fields left out (null) keep their value; an empty
// string resets a text field to its default.
type UserProfileUpdate struct {
	DisplayName   *string                        `json:"displayName,omitempty"`
	Timezone      *string                        `json:"timezone,omitempty"`
	Locale        *string                        `json:"locale,omitempty"`
	DateFormat    *string                        `json:"dateFormat,omitempty"`
	TimeFormat    *string                        `json:"timeFormat,omitempty"`
	Theme         *string                        `json:"theme,omitempty"`
	SidebarMode   *string                        `json:"sidebarMode,omitempty"`
	Console       *ConsolePreferencesUpdate      `json:"console,omitempty"`
	Notifications *NotificationPreferencesUpdate `json:"notifications,omitempty"`
} //@name UserProfileUpdate

type ConsolePreferencesUpdate struct {
	FontSize   *int  `json:"fontSize,omitempty"`
	Timestamps *bool `json:"timestamps,omitempty"`
} //@name ConsolePreferencesUpdate

type NotificationPreferencesUpdate struct {
	LoginNewIp    *bool `json:"loginNewIp,omitempty"`
	ServerCrash   *bool `json:"serverCrash,omitempty"`
	BackupFailure *bool `json:"backupFailure,omitempty"`
} //@name NotificationPreferencesUpdate
