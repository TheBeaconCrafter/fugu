package models

import (
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

// Automation is a Fugu addition: a global, multi-step workflow that runs against a set of servers.
// The structured parts (triggers, targets, steps, options and variables) are stored as JSON text columns,
// the same way templates keep their definition, so the schema never has to change when a step type gains
// a parameter.
type Automation struct {
	ID          uint   `gorm:"column:id;primaryKey;autoIncrement"`
	Name        string `gorm:"column:name;not null;size:100"`
	Description string `gorm:"column:description;not null;size:1000;default:''"`
	Enabled     bool   `gorm:"column:enabled;not null;default:false"`

	// OwnerID is the user who last saved the automation. Scheduled and event runs act with their permissions.
	OwnerID uint `gorm:"column:owner_id;not null;default:0"`

	RawTriggers  string `gorm:"column:triggers;not null;size:65536;default:''"`
	RawTargets   string `gorm:"column:targets;not null;size:65536;default:''"`
	RawSteps     string `gorm:"column:steps;not null;size:65536;default:''"`
	RawOptions   string `gorm:"column:options;not null;size:65536;default:''"`
	RawVariables string `gorm:"column:variables;not null;size:65536;default:''"`

	Triggers  []AutomationTrigger `gorm:"-"`
	Targets   AutomationTargets   `gorm:"-"`
	Steps     []AutomationStep    `gorm:"-"`
	Options   AutomationOptions   `gorm:"-"`
	Variables map[string]string   `gorm:"-"`

	CreatedAt time.Time
	UpdatedAt time.Time
}

func (*Automation) TableName() string {
	return "automations"
}

// AutomationTrigger starts an automation. Manual runs through the API are always possible and need no trigger.
type AutomationTrigger struct {
	// Type is "cron" or "event".
	Type string `json:"type"`
	// Cron is a standard 5 field cron expression (Type "cron").
	Cron string `json:"cron,omitempty"`
	// Timezone is an IANA zone name for Cron, the panel's local zone when empty.
	Timezone string `json:"timezone,omitempty"`
	// Event is the event name (Type "event"), e.g. "panel.startup" or "server.stopped".
	Event string `json:"event,omitempty"`
}

// AutomationTargets selects the servers an automation runs against. The selectors are combined (union).
type AutomationTargets struct {
	Servers []string `json:"servers,omitempty"`
	// Nodes selects every server on these nodes, 0 is the panel's local node.
	Nodes []uint `json:"nodes,omitempty"`
	// Types selects servers by template type (the server's "type", e.g. "minecraft-java").
	Types []string `json:"types,omitempty"`
	// All selects every server the owner of the automation can access.
	All bool `json:"all,omitempty"`
}

// AutomationStep is one step of an automation, run once per target server.
type AutomationStep struct {
	// ID is an optional, client chosen identifier (e.g. for drag and drop in a form builder).
	ID   string `json:"id,omitempty"`
	Type string `json:"type"`
	Name string `json:"name,omitempty"`
	// Timeout is a Go duration ("30s", "5m"), the step type's default when empty.
	Timeout string `json:"timeout,omitempty"`
	// OnError is "abort" (default, stop this target), "continue" or "abortRun" (cancel every target).
	OnError string          `json:"onError,omitempty"`
	Params  json.RawMessage `json:"params,omitempty" swaggertype:"object"`
}

// AutomationOptions controls how a run executes.
type AutomationOptions struct {
	// TargetMode is "sequential" (default, one server after another) or "parallel".
	TargetMode string `json:"targetMode,omitempty"`
	// MaxParallel limits concurrent targets in parallel mode, 0 means no limit.
	MaxParallel int `json:"maxParallel,omitempty"`
	// AllowOverlap lets a new run start while another run of the same automation is still active.
	AllowOverlap bool `json:"allowOverlap,omitempty"`
}

func (a *Automation) BeforeSave(*gorm.DB) error {
	return a.Encode()
}

func (a *Automation) AfterFind(*gorm.DB) error {
	return a.Decode()
}

// Encode writes the structured fields into their raw columns.
func (a *Automation) Encode() error {
	for _, v := range []struct {
		src interface{}
		dst *string
	}{
		{a.Triggers, &a.RawTriggers},
		{a.Targets, &a.RawTargets},
		{a.Steps, &a.RawSteps},
		{a.Options, &a.RawOptions},
		{a.Variables, &a.RawVariables},
	} {
		data, err := json.Marshal(v.src)
		if err != nil {
			return err
		}
		*v.dst = string(data)
	}
	return nil
}

// Decode reads the raw columns into the structured fields.
func (a *Automation) Decode() error {
	a.Triggers = []AutomationTrigger{}
	a.Targets = AutomationTargets{}
	a.Steps = []AutomationStep{}
	a.Options = AutomationOptions{}
	a.Variables = map[string]string{}
	for _, v := range []struct {
		src string
		dst interface{}
	}{
		{a.RawTriggers, &a.Triggers},
		{a.RawTargets, &a.Targets},
		{a.RawSteps, &a.Steps},
		{a.RawOptions, &a.Options},
		{a.RawVariables, &a.Variables},
	} {
		if v.src == "" || v.src == "null" {
			continue
		}
		if err := json.Unmarshal([]byte(v.src), v.dst); err != nil {
			return err
		}
	}
	if a.Triggers == nil {
		a.Triggers = []AutomationTrigger{}
	}
	if a.Steps == nil {
		a.Steps = []AutomationStep{}
	}
	if a.Variables == nil {
		a.Variables = map[string]string{}
	}
	return nil
}

// Run and step states.
const (
	AutomationStatusQueued      = "queued"
	AutomationStatusPending     = "pending"
	AutomationStatusRunning     = "running"
	AutomationStatusSucceeded   = "succeeded"
	AutomationStatusFailed      = "failed"
	AutomationStatusSkipped     = "skipped"
	AutomationStatusCancelled   = "cancelled"
	AutomationStatusInterrupted = "interrupted"
)

// AutomationRun is the durable record of one execution of an automation.
type AutomationRun struct {
	ID             string     `gorm:"column:id;primaryKey;size:36"`
	AutomationID   uint       `gorm:"column:automation_id;not null;index:idx_automation_runs_automation_id"`
	AutomationName string     `gorm:"column:automation_name;not null;size:100;default:''"`
	Trigger        string     `gorm:"column:trigger_source;not null;size:100;default:''"`
	TriggeredBy    *uint      `gorm:"column:triggered_by"`
	ParentRunID    *string    `gorm:"column:parent_run_id;size:36"`
	Status         string     `gorm:"column:status;not null;size:20;index:idx_automation_runs_status"`
	Error          string     `gorm:"column:error;not null;size:1000;default:''"`
	CreatedAt      time.Time  `gorm:"column:created_at"`
	StartedAt      *time.Time `gorm:"column:started_at"`
	FinishedAt     *time.Time `gorm:"column:finished_at"`
}

func (*AutomationRun) TableName() string {
	return "automation_runs"
}

// AutomationRunStep is the state of one step on one target server within a run.
type AutomationRunStep struct {
	ID         uint   `gorm:"column:id;primaryKey;autoIncrement"`
	RunID      string `gorm:"column:run_id;not null;size:36;index:idx_automation_run_steps_run_id"`
	ServerID   string `gorm:"column:server_id;not null;size:20;default:''"`
	ServerName string `gorm:"column:server_name;not null;size:100;default:''"`
	StepIndex  int    `gorm:"column:step_index;not null;default:0"`
	StepType   string `gorm:"column:step_type;not null;size:50;default:''"`
	StepName   string `gorm:"column:step_name;not null;size:100;default:''"`
	Status     string `gorm:"column:status;not null;size:20"`
	Error      string `gorm:"column:error;not null;size:1000;default:''"`
	// Continued is set when the step failed but its onError policy let the target continue.
	Continued  bool       `gorm:"column:continued;not null;default:false"`
	Logs       string     `gorm:"column:logs;not null;size:65536;default:''"`
	StartedAt  *time.Time `gorm:"column:started_at"`
	FinishedAt *time.Time `gorm:"column:finished_at"`
}

func (*AutomationRunStep) TableName() string {
	return "automation_run_steps"
}
