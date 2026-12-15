package models

import (
	"strings"
	"time"
)

// AutomationInput is the body of create and update requests for automations.
type AutomationInput struct {
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Enabled     bool                `json:"enabled"`
	Triggers    []AutomationTrigger `json:"triggers"`
	Targets     AutomationTargets   `json:"targets"`
	Steps       []AutomationStep    `json:"steps"`
	Options     AutomationOptions   `json:"options"`
	Variables   map[string]string   `json:"variables"`
} //@name AutomationInput

// AutomationView is how an automation is returned by the API.
type AutomationView struct {
	ID          uint                `json:"id"`
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Enabled     bool                `json:"enabled"`
	Triggers    []AutomationTrigger `json:"triggers"`
	Targets     AutomationTargets   `json:"targets"`
	Steps       []AutomationStep    `json:"steps"`
	Options     AutomationOptions   `json:"options"`
	Variables   map[string]string   `json:"variables"`
	OwnerID     uint                `json:"ownerId"`
	CreatedAt   time.Time           `json:"createdAt"`
	UpdatedAt   time.Time           `json:"updatedAt"`
	// NextRunAt is the next time a cron trigger fires, null when the automation is disabled or has no cron trigger.
	NextRunAt *time.Time `json:"nextRunAt"`
	// Running is true while at least one run of this automation is queued or running.
	Running bool `json:"running"`
} //@name Automation

// ApplyTo copies the input onto a stored automation.
func (in *AutomationInput) ApplyTo(a *Automation) {
	a.Name = strings.TrimSpace(in.Name)
	a.Description = strings.TrimSpace(in.Description)
	a.Enabled = in.Enabled
	a.Triggers = in.Triggers
	if a.Triggers == nil {
		a.Triggers = []AutomationTrigger{}
	}
	a.Targets = in.Targets
	a.Steps = in.Steps
	if a.Steps == nil {
		a.Steps = []AutomationStep{}
	}
	a.Options = in.Options
	a.Variables = in.Variables
	if a.Variables == nil {
		a.Variables = map[string]string{}
	}
}

func FromAutomation(a *Automation) *AutomationView {
	v := &AutomationView{
		ID:          a.ID,
		Name:        a.Name,
		Description: a.Description,
		Enabled:     a.Enabled,
		Triggers:    a.Triggers,
		Targets:     a.Targets,
		Steps:       a.Steps,
		Options:     a.Options,
		Variables:   a.Variables,
		OwnerID:     a.OwnerID,
		CreatedAt:   a.CreatedAt,
		UpdatedAt:   a.UpdatedAt,
	}
	if v.Triggers == nil {
		v.Triggers = []AutomationTrigger{}
	}
	if v.Steps == nil {
		v.Steps = []AutomationStep{}
	}
	if v.Variables == nil {
		v.Variables = map[string]string{}
	}
	return v
}

// AutomationRunView is the summary of a run, as listed.
type AutomationRunView struct {
	ID             string     `json:"id"`
	AutomationID   uint       `json:"automationId"`
	AutomationName string     `json:"automationName"`
	Trigger        string     `json:"trigger"`
	TriggeredBy    *uint      `json:"triggeredBy"`
	ParentRunID    *string    `json:"parentRunId"`
	Status         string     `json:"status"`
	Error          string     `json:"error"`
	CreatedAt      time.Time  `json:"createdAt"`
	StartedAt      *time.Time `json:"startedAt"`
	FinishedAt     *time.Time `json:"finishedAt"`
} //@name AutomationRun

func FromAutomationRun(r *AutomationRun) *AutomationRunView {
	return &AutomationRunView{
		ID:             r.ID,
		AutomationID:   r.AutomationID,
		AutomationName: r.AutomationName,
		Trigger:        r.Trigger,
		TriggeredBy:    r.TriggeredBy,
		ParentRunID:    r.ParentRunID,
		Status:         r.Status,
		Error:          r.Error,
		CreatedAt:      r.CreatedAt,
		StartedAt:      r.StartedAt,
		FinishedAt:     r.FinishedAt,
	}
}

// AutomationRunDetailView is a run with the state of every step on every target.
type AutomationRunDetailView struct {
	*AutomationRunView
	Targets []*AutomationRunTargetView `json:"targets"`
} //@name AutomationRunDetail

type AutomationRunTargetView struct {
	ServerID   string                   `json:"serverId"`
	ServerName string                   `json:"serverName"`
	Status     string                   `json:"status"`
	Steps      []*AutomationRunStepView `json:"steps"`
} //@name AutomationRunTarget

type AutomationRunStepView struct {
	Index      int        `json:"index"`
	Type       string     `json:"type"`
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	Error      string     `json:"error"`
	Logs       []string   `json:"logs"`
	StartedAt  *time.Time `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	// ContinuedOnError is true when the step failed but the automation continued with the next step.
	ContinuedOnError bool `json:"continuedOnError"`
} //@name AutomationRunStep

// AutomationRunList is a page of runs.
type AutomationRunList struct {
	Runs   []*AutomationRunView `json:"runs"`
	Paging *AutomationPaging    `json:"paging"`
} //@name AutomationRunList

type AutomationPaging struct {
	Page  uint  `json:"page"`
	Size  uint  `json:"size"`
	Total int64 `json:"total"`
} //@name AutomationPaging

// FromAutomationRunDetail groups the step records of a run by target, in the order they were created.
func FromAutomationRunDetail(r *AutomationRun, steps []*AutomationRunStep) *AutomationRunDetailView {
	d := &AutomationRunDetailView{AutomationRunView: FromAutomationRun(r), Targets: []*AutomationRunTargetView{}}
	byServer := map[string]*AutomationRunTargetView{}
	for _, s := range steps {
		t, ok := byServer[s.ServerID]
		if !ok {
			t = &AutomationRunTargetView{ServerID: s.ServerID, ServerName: s.ServerName, Steps: []*AutomationRunStepView{}}
			byServer[s.ServerID] = t
			d.Targets = append(d.Targets, t)
		}
		logs := []string{}
		if s.Logs != "" {
			logs = strings.Split(strings.TrimSuffix(s.Logs, "\n"), "\n")
		}
		t.Steps = append(t.Steps, &AutomationRunStepView{
			Index:      s.StepIndex,
			Type:       s.StepType,
			Name:       s.StepName,
			Status:     s.Status,
			Error:      s.Error,
			Logs:       logs,
			StartedAt:  s.StartedAt,
			FinishedAt: s.FinishedAt,

			ContinuedOnError: s.Continued,
		})
	}
	for _, t := range d.Targets {
		t.Status = targetStatus(t.Steps)
	}
	return d
}

// targetStatus summarizes the steps of one target.
func targetStatus(steps []*AutomationRunStepView) string {
	has := map[string]bool{}
	for _, s := range steps {
		has[s.Status] = true
	}
	switch {
	case has[AutomationStatusRunning]:
		return AutomationStatusRunning
	case has[AutomationStatusInterrupted]:
		return AutomationStatusInterrupted
	case has[AutomationStatusCancelled]:
		return AutomationStatusCancelled
	case has[AutomationStatusPending] && !has[AutomationStatusSucceeded] && !has[AutomationStatusFailed]:
		return AutomationStatusPending
	case has[AutomationStatusPending]:
		return AutomationStatusRunning
	}
	for _, s := range steps {
		if s.Status == AutomationStatusFailed && !s.ContinuedOnError {
			return AutomationStatusFailed
		}
	}
	allSkipped := len(steps) > 0
	for _, s := range steps {
		if s.Status != AutomationStatusSkipped {
			allSkipped = false
		}
	}
	if allSkipped {
		return AutomationStatusSkipped
	}
	return AutomationStatusSucceeded
}
