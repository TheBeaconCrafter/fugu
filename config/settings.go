package config

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cast"
)

// Setting types reported by the settings schema.
const (
	SettingTypeString      = "string"
	SettingTypeBool        = "bool"
	SettingTypeInt         = "int"
	SettingTypeStringArray = "stringArray"
)

// Setting groups, in the order the settings UI shows them as tabs.
const (
	SettingGroupGeneral    = "general"
	SettingGroupSecurity   = "security"
	SettingGroupEmail      = "email"
	SettingGroupServers    = "servers"
	SettingGroupBackups    = "backups"
	SettingGroupAppearance = "appearance"
	SettingGroupNetwork    = "network"
)

// Password complexity levels for PasswordComplexity.
const (
	PasswordComplexityNone   = "none"
	PasswordComplexityMixed  = "mixed"
	PasswordComplexityStrong = "strong"
)

// PasswordMaxLength is the longest password bcrypt can hash.
const PasswordMaxLength = 72

// SettingGroup describes one tab of the settings UI.
type SettingGroup struct {
	Key         string `json:"key"`
	Description string `json:"description"`
}

// SettingDefinition describes one panel setting that can be edited through /api/settings.
type SettingDefinition struct {
	Key         string
	Group       string
	Type        string
	Description string
	Secret      bool
	Options     []string
	Min         *int
	Max         *int

	// legacy marks settings upstream PufferPanel already lets clients edit. They keep the upstream
	// behaviour of casting whatever value is sent instead of rejecting it.
	legacy   bool
	validate func(interface{}) error
	get      func() interface{}
	set      func(interface{}, bool) error
}

// SettingError is returned when a value is not valid for a setting.
type SettingError struct {
	Key    string
	Reason string
}

func (e *SettingError) Error() string {
	return fmt.Sprintf("invalid value for %s: %s", e.Key, e.Reason)
}

var settingGroups = []SettingGroup{
	{Key: SettingGroupGeneral, Description: "Panel name, address, theme, registration and default language"},
	{Key: SettingGroupSecurity, Description: "Password policy, sessions, two-factor enforcement, login rate limiting, lockouts and audit log retention"},
	{Key: SettingGroupEmail, Description: "Outgoing email provider"},
	{Key: SettingGroupServers, Description: "Rules for creating servers"},
	{Key: SettingGroupBackups, Description: "Server backup limits"},
	{Key: SettingGroupAppearance, Description: "Look and feel options for users"},
	{Key: SettingGroupNetwork, Description: "Minecraft network screen: proxies, groups, blueprints, upgrades and config across servers"},
}

var localePattern = regexp.MustCompile(`^[a-z]{2,3}(_([A-Z]{2}|[0-9]{3}))?$`)
var serverTypePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

var settingDefinitions = []*SettingDefinition{
	stringSetting(CompanyName, SettingGroupGeneral, "Name of the panel shown in the UI, emails and the web app manifest", legacy()),
	stringSetting(MasterUrl, SettingGroupGeneral, "Public URL of the panel, used in links and by nodes", legacy()),
	stringSetting(DefaultTheme, SettingGroupGeneral, "Theme used when a user has not picked one", legacy()),
	stringSetting(ThemeSettings, SettingGroupGeneral, "JSON settings of the default theme", legacy()),
	boolSetting(RegistrationEnabled, SettingGroupGeneral, "Allow visitors to create their own account", legacy()),
	stringSetting(DefaultLocale, SettingGroupGeneral, "Language used when a user has not picked one, like en_US (empty: use the browser language)", validateWith(validateLocale)),

	intSetting(PasswordMinLength, SettingGroupSecurity, "Minimum password length for registration, password changes and the CLI", between(8, PasswordMaxLength)),
	stringSetting(PasswordComplexity, SettingGroupSecurity, "Character classes a new password needs: none, mixed (upper and lower case letters and a digit) or strong (mixed and a symbol)", options(PasswordComplexityNone, PasswordComplexityMixed, PasswordComplexityStrong)),
	intSetting(SessionLifetimeMinutes, SettingGroupSecurity, "Minutes a browser login session stays valid", between(15, 43200)),
	boolSetting(EnforceAdminTwoFactor, SettingGroupSecurity, "Users with the admin scope must enable an authenticator app or a passkey before they can use anything but their own account settings"),
	intSetting(LoginRateLimit, SettingGroupSecurity, "Maximum login, second factor and registration attempts per client IP per minute (0: unlimited)", between(0, 1000)),
	intSetting(LockoutAttempts, SettingGroupSecurity, "Failed logins in a row that lock an account (0: no automatic lockout)", between(0, 1000)),
	intSetting(LockoutMinutes, SettingGroupSecurity, "Minutes an automatic lockout lasts", between(1, 525600)),
	intSetting(AuditRetentionDays, SettingGroupSecurity, "Days audit log entries are kept (0: forever)", between(0, 36500)),

	stringSetting(EmailProvider, SettingGroupEmail, "Email provider", legacy()),
	stringSetting(EmailFrom, SettingGroupEmail, "Sender address", legacy()),
	stringSetting(EmailDomain, SettingGroupEmail, "Mail domain (Mailgun)", legacy()),
	stringSetting(EmailHost, SettingGroupEmail, "SMTP host and port", legacy()),
	stringSetting(EmailUsername, SettingGroupEmail, "SMTP username", legacy()),
	stringSetting(EmailPassword, SettingGroupEmail, "SMTP password", legacy(), secret()),
	stringSetting(EmailKey, SettingGroupEmail, "API key of the email provider", legacy(), secret()),

	stringArraySetting(AllowedServerTypes, SettingGroupServers, "Server types (the type of a template, like minecraft-java) that new servers may use (empty: all)", validateWith(validateServerTypes)),

	intSetting(MaxBackupsPerServer, SettingGroupBackups, "Maximum number of backups kept per server; creating more is refused until one is deleted (0: unlimited)", between(0, 1000)),

	boolSetting(AllowUserAvatars, SettingGroupAppearance, "Let users upload a profile picture; when off, everyone gets the Gravatar fallback"),

	boolSetting(NetworkEnabled, SettingGroupNetwork, "Show the Minecraft network screen in the sidebar"),
	stringSetting(NetworkPortRange, SettingGroupNetwork, "Ports new network servers may use, like 25600-25799", validateWith(validatePortRange)),
	intSetting(NetworkArtifactCacheMB, SettingGroupNetwork, "Disk space in MB the panel may use to cache downloaded server and plugin jars", between(64, 1048576)),
	intSetting(NetworkJobConcurrency, SettingGroupNetwork, "Servers a network job (upgrades, config, backups) works on at the same time", between(1, 64)),
	intSetting(NetworkPluginAutoUpdateHours, SettingGroupNetwork, "Hours between automatic updates of the plugins blueprints track (0: off)", between(0, 8760)),
	stringSetting(NetworkGitHubToken, SettingGroupNetwork, "GitHub token for release lookups of GitHub-sourced plugins (optional; raises the API rate limit)", secret()),
}

// SettingGroups returns the groups of the settings schema, in display order.
func SettingGroups() []SettingGroup {
	return append([]SettingGroup{}, settingGroups...)
}

// Settings returns every editable panel setting, in display order.
func Settings() []*SettingDefinition {
	return append([]*SettingDefinition{}, settingDefinitions...)
}

// LookupSetting returns the editable setting with the given key, or nil.
func LookupSetting(key string) *SettingDefinition {
	for _, v := range settingDefinitions {
		if v.Key == key {
			return v
		}
	}
	return nil
}

// Value returns the current value of the setting.
func (d *SettingDefinition) Value() interface{} {
	return d.get()
}

// Default returns the default value of the setting.
func (d *SettingDefinition) Default() interface{} {
	return defaults[d.Key]
}

// HasValue reports whether the setting differs from its zero value; it is what the schema shows for secrets.
func (d *SettingDefinition) HasValue() bool {
	switch v := d.get().(type) {
	case string:
		return v != ""
	case []string:
		return len(v) > 0
	default:
		return v != nil
	}
}

// Normalize converts a value sent by a client to the type of the setting and validates it.
func (d *SettingDefinition) Normalize(value interface{}) (interface{}, error) {
	var result interface{}
	var err error

	switch d.Type {
	case SettingTypeString:
		if d.legacy {
			return cast.ToString(value), nil
		}
		result, err = toStrictString(value)
	case SettingTypeBool:
		if d.legacy {
			return cast.ToBool(value), nil
		}
		result, err = cast.ToBoolE(value)
	case SettingTypeInt:
		if d.legacy {
			return cast.ToInt(value), nil
		}
		result, err = toStrictInt(value)
	case SettingTypeStringArray:
		result, err = toStringArray(value)
	default:
		err = fmt.Errorf("unknown setting type %s", d.Type)
	}
	if err != nil {
		return nil, &SettingError{Key: d.Key, Reason: "expected " + d.Type}
	}

	if len(d.Options) > 0 {
		s := result.(string)
		found := false
		for _, o := range d.Options {
			if o == s {
				found = true
				break
			}
		}
		if !found {
			return nil, &SettingError{Key: d.Key, Reason: "must be one of " + strings.Join(d.Options, ", ")}
		}
	}

	if i, ok := result.(int); ok {
		if d.Min != nil && i < *d.Min {
			return nil, &SettingError{Key: d.Key, Reason: fmt.Sprintf("must be at least %d", *d.Min)}
		}
		if d.Max != nil && i > *d.Max {
			return nil, &SettingError{Key: d.Key, Reason: fmt.Sprintf("must be at most %d", *d.Max)}
		}
	}

	if d.validate != nil {
		if err = d.validate(result); err != nil {
			return nil, &SettingError{Key: d.Key, Reason: err.Error()}
		}
	}

	return result, nil
}

// Set validates the value and stores it. With save the config file is written.
func (d *SettingDefinition) Set(value interface{}, save bool) error {
	v, err := d.Normalize(value)
	if err != nil {
		return err
	}
	return d.set(v, save)
}

// ApplySettings validates every known key first and only stores the values if all of them are valid, so a
// bad value never leaves the settings half updated. Unknown keys are ignored, as upstream does.
func ApplySettings(values map[string]interface{}, save bool) error {
	type pending struct {
		def   *SettingDefinition
		value interface{}
	}
	var changes []pending
	for key, value := range values {
		def := LookupSetting(key)
		if def == nil {
			continue
		}
		v, err := def.Normalize(value)
		if err != nil {
			return err
		}
		changes = append(changes, pending{def: def, value: v})
	}

	for i, c := range changes {
		//only write the file once, after the last value
		if err := c.def.set(c.value, save && i == len(changes)-1); err != nil {
			return err
		}
	}
	return nil
}

type settingOption func(*SettingDefinition)

func legacy() settingOption {
	return func(d *SettingDefinition) { d.legacy = true }
}

func secret() settingOption {
	return func(d *SettingDefinition) { d.Secret = true }
}

func options(values ...string) settingOption {
	return func(d *SettingDefinition) { d.Options = values }
}

func between(min, max int) settingOption {
	return func(d *SettingDefinition) {
		d.Min = &min
		d.Max = &max
	}
}

func validateWith(fn func(interface{}) error) settingOption {
	return func(d *SettingDefinition) { d.validate = fn }
}

func newSetting(key, group, typ, description string, opts []settingOption) *SettingDefinition {
	d := &SettingDefinition{Key: key, Group: group, Type: typ, Description: description}
	for _, o := range opts {
		o(d)
	}
	return d
}

func stringSetting(e StringEntry, group, description string, opts ...settingOption) *SettingDefinition {
	d := newSetting(e.Key(), group, SettingTypeString, description, opts)
	d.get = func() interface{} { return e.Value() }
	d.set = func(v interface{}, save bool) error { return e.Set(v.(string), save) }
	return d
}

func boolSetting(e BoolEntry, group, description string, opts ...settingOption) *SettingDefinition {
	d := newSetting(e.Key(), group, SettingTypeBool, description, opts)
	d.get = func() interface{} { return e.Value() }
	d.set = func(v interface{}, save bool) error { return e.Set(v.(bool), save) }
	return d
}

func intSetting(e IntEntry, group, description string, opts ...settingOption) *SettingDefinition {
	d := newSetting(e.Key(), group, SettingTypeInt, description, opts)
	d.get = func() interface{} { return e.Value() }
	d.set = func(v interface{}, save bool) error { return e.Set(v.(int), save) }
	return d
}

func stringArraySetting(e StringArrayEntry, group, description string, opts ...settingOption) *SettingDefinition {
	d := newSetting(e.Key(), group, SettingTypeStringArray, description, opts)
	d.get = func() interface{} {
		v := e.Value()
		if v == nil {
			v = []string{}
		}
		return v
	}
	d.set = func(v interface{}, save bool) error { return e.Set(v.([]string), save) }
	return d
}

func toStrictString(value interface{}) (string, error) {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v), nil
	case nil:
		return "", nil
	default:
		return "", errors.New("not a string")
	}
}

func toStrictInt(value interface{}) (int, error) {
	switch v := value.(type) {
	case float64:
		if v != math.Trunc(v) || math.IsInf(v, 0) || math.IsNaN(v) {
			return 0, errors.New("not an integer")
		}
		if v > math.MaxInt32 || v < math.MinInt32 {
			return 0, errors.New("out of range")
		}
		return int(v), nil
	case bool, nil:
		return 0, errors.New("not an integer")
	default:
		return cast.ToIntE(v)
	}
}

func toStringArray(value interface{}) ([]string, error) {
	var items []string
	switch v := value.(type) {
	case nil:
		return []string{}, nil
	case []string:
		items = v
	case []interface{}:
		for _, z := range v {
			s, ok := z.(string)
			if !ok {
				return nil, errors.New("not a string")
			}
			items = append(items, s)
		}
	default:
		return nil, errors.New("not an array")
	}

	result := make([]string, 0, len(items))
	seen := map[string]bool{}
	for _, s := range items {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		result = append(result, s)
	}
	return result, nil
}

// ValidLocale reports whether s looks like a locale of the UI, like en_US or es_419.
func ValidLocale(s string) bool {
	return localePattern.MatchString(s)
}

func validateLocale(v interface{}) error {
	s := v.(string)
	if s != "" && !ValidLocale(s) {
		return errors.New("must be a locale like en_US")
	}
	return nil
}

func validateServerTypes(v interface{}) error {
	types := v.([]string)
	if len(types) > 100 {
		return errors.New("at most 100 entries")
	}
	for _, s := range types {
		if !serverTypePattern.MatchString(s) {
			return fmt.Errorf("%q is not a valid server type", s)
		}
	}
	return nil
}

// ParsePortRange parses a "low-high" port range (inclusive), like panel.network.portRange.
func ParsePortRange(s string) (low, high int, err error) {
	a, b, ok := strings.Cut(strings.TrimSpace(s), "-")
	if !ok {
		return 0, 0, errors.New("use the form low-high, like 25600-25799")
	}
	low, err1 := strconv.Atoi(strings.TrimSpace(a))
	high, err2 := strconv.Atoi(strings.TrimSpace(b))
	if err1 != nil || err2 != nil {
		return 0, 0, errors.New("both ends must be numbers")
	}
	if low < 1024 || high > 65535 || low > high {
		return 0, 0, errors.New("ports must be between 1024 and 65535 and low must not be above high")
	}
	return low, high, nil
}

func validatePortRange(v interface{}) error {
	_, _, err := ParsePortRange(v.(string))
	return err
}
