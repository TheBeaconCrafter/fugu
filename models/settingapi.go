package models

type Setting struct {
	Value interface{} `json:"value"`
} //@name Setting

type ChangeMultipleSettings map[string]interface{} //@name ChangeMultipleSettings

// SettingsSchema is the response of GET /api/settings (Fugu addition): the setting groups in display order
// and every editable setting with its metadata and current value.
type SettingsSchema struct {
	Groups   []*SettingGroup `json:"groups"`
	Settings []*SettingInfo  `json:"settings"`
} //@name SettingsSchema

type SettingGroup struct {
	Key         string `json:"key"`
	Description string `json:"description"`
} //@name SettingGroup

// SettingInfo describes one editable panel setting. Value and Default are left out for secrets.
type SettingInfo struct {
	Key         string      `json:"key"`
	Group       string      `json:"group"`
	Type        string      `json:"type" enums:"string,bool,int,stringArray"`
	Description string      `json:"description"`
	Default     interface{} `json:"default"`
	Value       interface{} `json:"value"`
	Secret      bool        `json:"secret"`
	HasValue    bool        `json:"hasValue"`
	Options     []string    `json:"options,omitempty"`
	Min         *int        `json:"min,omitempty"`
	Max         *int        `json:"max,omitempty"`
} //@name SettingInfo
