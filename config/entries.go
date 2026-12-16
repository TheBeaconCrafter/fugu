package config

import (
	"github.com/spf13/cast"
	"github.com/spf13/viper"
	"path/filepath"
)

var LogsFolder = asString("logs", "logs")
var WebHost = asString("web.host", "0.0.0.0:8080")

var PanelEnabled = asBool("panel.enable", true)
var DatabaseDialect = asString("panel.database.dialect", "sqlite3")
var DatabaseUrl = asString("panel.database.url", "")
var DatabaseLoggingEnabled = asBool("panel.database.log", false)

var WebRoot = asString("panel.web.files", "www")

var PanelWebCookiesSecure = asBool("panel.web.cookies.secure", false)
var PanelWebCookiesHttpOnly = asBool("panel.web.cookies.httpOnly", true)
var PanelWebCookiesDomain = asString("panel.web.cookies.domain", "")
var PanelWebCookiesAge = asInt("panel.web.cookies.age", 86400*30)
var PanelWebCookiesSameSite = asString("panel.web.cookies.sameSite", "Strict")
var PanelWebCookiesPath = asString("panel.web.cookies.path", "/")

var EmailTemplateFolder = asString("panel.email.templateFolder", "")
var EmailProvider = asString("panel.email.provider", "")
var EmailFrom = asString("panel.email.from", "")
var EmailDomain = asString("panel.email.domain", "")
var EmailHost = asString("panel.email.host", "")
var EmailKey = asString("panel.email.key", "")
var EmailUsername = asString("panel.email.username", "")
var EmailPassword = asString("panel.email.password", "")
var CompanyName = asString("panel.settings.companyName", "Fugu")

// DefaultTheme stays "PufferPanel": it is the identifier of the bundled client theme, not branding.
var DefaultTheme = asString("panel.settings.defaultTheme", "PufferPanel")
var ThemeSettings = asString("panel.settings.themeSettings", "{}")
var MasterUrl = asString("panel.settings.masterUrl", "http://localhost:8080")

// Fugu Minecraft network screen (docs/features/network.md). Off by default.
var NetworkEnabled = asBool("panel.network.enable", false)
var NetworkPortRange = asString("panel.network.portRange", "25600-25799")
var NetworkArtifactCacheMB = asInt("panel.network.artifactCacheMB", 2048)
var NetworkJobConcurrency = asInt("panel.network.jobConcurrency", 4)

// NetworkPluginAutoUpdateHours is how often the network updates the tracked plugins of blueprint servers
// (0: never).
var NetworkPluginAutoUpdateHours = asInt("panel.network.pluginAutoUpdateHours", 24)

// NetworkGitHubToken is an optional GitHub token the network catalog sends to the GitHub API (release lookups
// for GitHub-sourced plugins). Without one GitHub allows 60 requests an hour per IP address. Secret.
var NetworkGitHubToken = asString("panel.network.githubToken", "")

// NetworkArtifactsFolder is the panel's jar cache for network upgrades (downloads and uploads).
var NetworkArtifactsFolder = asDataFolder("panel.network.artifactsFolder", "network-artifacts")

// LocalNodeNickname is the nickname of the panel's own node (Fugu addition). That node is not stored in the
// database, so its nickname lives here; empty means no nickname.
var LocalNodeNickname = asString("panel.localNode.nickname", "")
var SessionKey = asString("panel.sessionKey", "")
var RegistrationEnabled = asBool("panel.registrationEnabled", true)
var PrivateKey = asString("panel.token", "")

// PanelImagesFolder holds custom server banners and icons uploaded through the panel (Fugu addition).
// Relative paths resolve against daemon.data.root like the other data folders.
var PanelImagesFolder = asDataFolder("panel.data.images", "images")

// Fugu automations (global workflow engine), see docs/features/automations.md.
var AutomationsEnabled = asBool("panel.automations.enable", true)
var AutomationsMaxConcurrentRuns = asInt("panel.automations.maxConcurrentRuns", 4)
var AutomationsRunRetention = asInt("panel.automations.runRetention", 50)
var AutomationsStatusPollSeconds = asInt("panel.automations.statusPollSeconds", 30)

// Fugu: scheduled server and panel backups (docs/features/backups.md).
// BackupSecretKey encrypts backup target secrets (e.g. WebDAV passwords) in the database; it is
// generated on first panel start. PanelBackupsFolder is the default target of panel backups.
var BackupSecretKey = asString("panel.backups.secretKey", "")
var PanelBackupsFolder = asDataFolder("panel.backups.folder", "panel-backups")
var BackupSchedulerEnabled = asBool("panel.backups.scheduler", true)
// Fugu panel settings. They are additive config keys with defaults that keep upstream behaviour; the
// settings schema (settings.go) describes them for the settings UI.
var DefaultLocale = asString("panel.settings.defaultLocale", "")
var PasswordMinLength = asInt("panel.security.passwordMinLength", 8)
var PasswordComplexity = asString("panel.security.passwordComplexity", PasswordComplexityNone)
var SessionLifetimeMinutes = asInt("panel.security.sessionLifetime", 60)
var EnforceAdminTwoFactor = asBool("panel.security.enforceAdminTwoFactor", false)
var LoginRateLimit = asInt("panel.security.loginRateLimit", 0)
var AllowedServerTypes = asStringArray("panel.servers.allowedTypes", []string{})
var MaxBackupsPerServer = asInt("panel.backups.maxPerServer", 0)
var AllowUserAvatars = asBool("panel.appearance.allowUserAvatars", true)

var DaemonEnabled = asBool("daemon.enable", true)
var ConsoleBuffer = asInt("daemon.console.buffer", 50)
var ConsoleForward = asBool("daemon.console.forward", false)
var SftpHost = asString("daemon.sftp.host", "0.0.0.0:5657")
var SftpKey = asDataFolder("daemon.sftp.key", "sftp.key")
var SftpDebugLog = asBool("daemon.sftp.log", false)
var AuthUrl = asString("daemon.auth.url", "http://localhost:8080")
var ClientId = asString("daemon.auth.clientId", "")
var ClientSecret = asString("daemon.auth.clientSecret", "")
var CacheFolder = asDataFolder("daemon.data.cache", "cache")
var ServersFolder = asDataFolder("daemon.data.servers", "servers")
var BackupsFolder = asDataFolder("daemon.data.backups.folder", "backups")
var BinariesFolder = asDataFolder("daemon.data.binaries", "binaries")
var CrashLimit = asInt("daemon.data.crashLimit", 3)
var CurseForgeKey = asString("daemon.curseforge.key", curseforgeKey)
var DataRootFolder = asString("daemon.data.root", "")
var DepotDownloaderVersion = asString("daemon.depotDownloader.version", "latest")
var DepotDownloaderDisableLancache = asBool("daemon.depotDownloader.disableLancache", false)

var TokenPublicUrl = asString("token.public", "")

var SecurityForceOpenat = asBool("security.forceOpenat", false)
var SecurityTrustedProxies = asStringArray("security.trustedProxies", []string{})
var SecurityTrustedProxyHeader = asString("security.trustedProxyHeader", "")
var SecurityDisableUnshare = asBool("security.disableUnshare", false)

var DockerRootPath = asString("docker.root", "")
var DockerDisallowHost = asBool("docker.disallowHost", false)

type entry[T ValueType] struct {
	key string
}

type StringEntry struct {
	entry[string]
}
type BoolEntry struct {
	entry[bool]
}
type IntEntry struct {
	entry[int]
}
type StringArrayEntry struct {
	entry[[]string]
}
type DataFolder struct {
	StringEntry
}

type ValueType interface {
	int | int64 | bool | string | []string
}

func (se StringEntry) Value() string {
	return cast.ToString(se.get())
}

func (se DataFolder) Value() string {
	p := cast.ToString(se.get())
	if filepath.IsAbs(p) {
		return p
	}

	return filepath.Join(DataRootFolder.Value(), p)
}

func (se BoolEntry) Value() bool {
	return cast.ToBool(se.get())
}
func (se IntEntry) Value() int {
	return cast.ToInt(se.get())
}
func (se StringArrayEntry) Value() []string {
	return cast.ToStringSlice(se.get())
}

func (se entry[T]) Key() string {
	return se.key
}

func (se entry[T]) Set(value T, save bool) error {
	viper.Set(se.Key(), value)

	if save {
		return viper.WriteConfig()
	}
	return nil
}

func asDataFolder(key string, def string) DataFolder {
	return DataFolder{StringEntry{entry: as[string](key, def)}}
}
func asString(key string, def string) StringEntry {
	return StringEntry{entry: as[string](key, def)}
}
func asBool(key string, def bool) BoolEntry {
	return BoolEntry{entry: as[bool](key, def)}
}
func asInt(key string, def int) IntEntry {
	return IntEntry{entry: as[int](key, def)}
}
func asStringArray(key string, def []string) StringArrayEntry {
	return StringArrayEntry{entry: as[[]string](key, def)}
}

func as[T ValueType](key string, def T) entry[T] {
	//We are not using viper for this, because it writes a giant config with the defaults,
	//and we cannot do that to allow for changes in the future

	//viper.SetDefault(key, def)
	defaults[key] = def
	return entry[T]{key: key}
}

func (se entry[T]) get() interface{} {
	val := viper.Get(se.Key())
	if val == nil {
		val = defaults[se.Key()]
	}

	return val
}

var defaults = make(map[string]interface{})
