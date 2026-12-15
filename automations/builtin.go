package automations

import (
	"encoding/json"

	"github.com/pufferpanel/pufferpanel/v3/models"
)

// Template is a built-in automation the UI offers as a starting point.
type Template struct {
	Key         string                 `json:"key"`
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	Automation  models.AutomationInput `json:"automation"`
} //@name AutomationTemplate

func params(v interface{}) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}

// Templates returns the built-in automation templates. Every call returns fresh copies.
func Templates() []*Template {
	return []*Template{
		{
			Key:         "restart-with-warning",
			Name:        "Restart with warning",
			Description: "Warns players 5 minutes and 1 minute ahead, stops the server, waits until it is offline and starts it again. Servers that are offline are left alone.",
			Automation: models.AutomationInput{
				Name:        "Restart with warning",
				Description: "Warns players, then restarts the server.",
				Triggers:    []models.AutomationTrigger{},
				Targets:     models.AutomationTargets{},
				Options:     models.AutomationOptions{TargetMode: "parallel"},
				Variables:   map[string]string{},
				Steps: []models.AutomationStep{
					{Type: StepCondition, Name: "Only if online", Params: params(map[string]interface{}{"check": "online", "onFalse": "skipRemaining"})},
					{Type: StepBroadcast, Name: "Warn 5 minutes", OnError: OnErrorContinue, Params: params(map[string]interface{}{"message": "Server restarting in 5 minutes"})},
					{Type: StepWait, Params: params(map[string]interface{}{"duration": "4m"})},
					{Type: StepBroadcast, Name: "Warn 1 minute", OnError: OnErrorContinue, Params: params(map[string]interface{}{"message": "Server restarting in 1 minute"})},
					{Type: StepWait, Params: params(map[string]interface{}{"duration": "1m"})},
					{Type: StepPower, Name: "Stop", Params: params(map[string]interface{}{"action": "stop"})},
					{Type: StepWaitUntil, Name: "Wait until offline", Params: params(map[string]interface{}{"state": "offline", "timeout": "5m"})},
					{Type: StepPower, Name: "Start", Params: params(map[string]interface{}{"action": "start"})},
				},
			},
		},
		{
			Key:         "backup-with-downtime",
			Name:        "Backup with downtime",
			Description: "Warns players, stops the server, creates a backup and starts the server again (only servers that were online).",
			Automation: models.AutomationInput{
				Name:        "Backup with downtime",
				Description: "Stops the server for a consistent backup.",
				Triggers:    []models.AutomationTrigger{{Type: TriggerCron, Cron: "0 4 * * *"}},
				Targets:     models.AutomationTargets{},
				Options:     models.AutomationOptions{TargetMode: "sequential"},
				Variables:   map[string]string{},
				Steps: []models.AutomationStep{
					{Type: StepCondition, Name: "Only if online", Params: params(map[string]interface{}{"check": "online", "onFalse": "skipRemaining"})},
					{Type: StepBroadcast, OnError: OnErrorContinue, Params: params(map[string]interface{}{"message": "Server going down for a backup in 1 minute"})},
					{Type: StepWait, Params: params(map[string]interface{}{"duration": "1m"})},
					{Type: StepPower, Params: params(map[string]interface{}{"action": "stop"})},
					{Type: StepWaitUntil, Params: params(map[string]interface{}{"state": "offline", "timeout": "5m"})},
					{Type: StepBackup, OnError: OnErrorContinue, Params: params(map[string]interface{}{"name": "{{server.name}} {{datetime}}"})},
					{Type: StepPower, Params: params(map[string]interface{}{"action": "start"})},
				},
			},
		},
		{
			Key:         "restart-when-empty",
			Name:        "Restart when empty",
			Description: "Restarts the server only when no players are online (needs a game query, e.g. Minecraft).",
			Automation: models.AutomationInput{
				Name:        "Restart when empty",
				Description: "Restarts servers without players.",
				Triggers:    []models.AutomationTrigger{},
				Targets:     models.AutomationTargets{},
				Options:     models.AutomationOptions{TargetMode: "parallel"},
				Variables:   map[string]string{},
				Steps: []models.AutomationStep{
					{Type: StepCondition, Name: "No players online", Params: params(map[string]interface{}{"check": "players", "operator": "eq", "value": 0, "onFalse": "skipRemaining"})},
					{Type: StepPower, Params: params(map[string]interface{}{"action": "restart"})},
				},
			},
		},
	}
}

// GetTemplate returns a built-in template by key, nil if unknown.
func GetTemplate(key string) *Template {
	for _, t := range Templates() {
		if t.Key == key {
			return t
		}
	}
	return nil
}
