package automations

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/robfig/cron/v3"
)

const (
	maxSteps    = 50
	maxTriggers = 20
	maxServers  = 500
)

// Trigger types and events.
const (
	TriggerCron  = "cron"
	TriggerEvent = "event"

	EventPanelStartup  = "panel.startup"
	EventServerStarted = "server.started"
	EventServerStopped = "server.stopped"
)

// EventInfo describes an event trigger for the UI.
type EventInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Events lists the supported events.
var Events = []EventInfo{
	{Name: EventPanelStartup, Description: "The panel started. Runs once per start against every target."},
	{Name: EventServerStarted, Description: "A target server went from offline to online. Runs against that server only. Detected by polling the status (panel.automations.statusPollSeconds)."},
	{Name: EventServerStopped, Description: "A target server went from online to offline (stopped or crashed). Runs against that server only. Detected by polling the status."},
}

func isEvent(name string) bool {
	for _, e := range Events {
		if e.Name == name {
			return true
		}
	}
	return false
}

var serverIdPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,20}$`)
var stepIdPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{0,64}$`)

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// parseCron parses a 5 field cron expression (or a descriptor like @daily) in a timezone.
func parseCron(spec, timezone string) (cron.Schedule, error) {
	spec = strings.TrimSpace(spec)
	if strings.HasPrefix(spec, "TZ=") || strings.HasPrefix(spec, "CRON_TZ=") {
		return nil, fmt.Errorf("use the timezone field instead of a TZ= prefix")
	}
	if timezone != "" {
		if _, err := time.LoadLocation(timezone); err != nil {
			return nil, fmt.Errorf("unknown timezone %q", timezone)
		}
		spec = "CRON_TZ=" + timezone + " " + spec
	}
	return cronParser.Parse(spec)
}

// Validate checks an automation and normalizes defaults. It does not check permissions.
func Validate(a *models.Automation) error {
	if err := validateText("name", a.Name, 100, true); err != nil {
		return err
	}
	if len(a.Description) > 1000 {
		return ErrInvalid("description", "must be at most 1000 characters")
	}

	if len(a.Triggers) > maxTriggers {
		return ErrInvalid("triggers", fmt.Sprintf("at most %d triggers are allowed", maxTriggers))
	}
	for i := range a.Triggers {
		t := &a.Triggers[i]
		field := fmt.Sprintf("triggers[%d]", i)
		switch t.Type {
		case TriggerCron:
			if t.Cron == "" {
				return ErrInvalid(field+".cron", "is required")
			}
			if _, err := parseCron(t.Cron, t.Timezone); err != nil {
				return ErrInvalid(field+".cron", err.Error())
			}
			t.Event = ""
		case TriggerEvent:
			if !isEvent(t.Event) {
				return ErrInvalid(field+".event", "unknown event")
			}
			t.Cron = ""
			t.Timezone = ""
		default:
			return ErrInvalid(field+".type", "must be cron or event")
		}
	}

	tg := &a.Targets
	if len(tg.Servers) > maxServers || len(tg.Nodes) > maxServers || len(tg.Types) > maxServers {
		return ErrInvalid("targets", fmt.Sprintf("at most %d entries per selector are allowed", maxServers))
	}
	for i, s := range tg.Servers {
		if !serverIdPattern.MatchString(s) {
			return ErrInvalid(fmt.Sprintf("targets.servers[%d]", i), "is not a valid server id")
		}
	}
	for i, s := range tg.Types {
		if err := validateText(fmt.Sprintf("targets.types[%d]", i), s, 100, true); err != nil {
			return err
		}
	}

	if len(a.Steps) == 0 {
		return ErrInvalid("steps", "at least one step is required")
	}
	if len(a.Steps) > maxSteps {
		return ErrInvalid("steps", fmt.Sprintf("at most %d steps are allowed", maxSteps))
	}
	for i := range a.Steps {
		s := &a.Steps[i]
		field := fmt.Sprintf("steps[%d]", i)
		t := GetStepType(s.Type)
		if t == nil {
			return ErrInvalid(field+".type", "unknown step type")
		}
		if !stepIdPattern.MatchString(s.ID) {
			return ErrInvalid(field+".id", "may only contain letters, digits and _ . : - (at most 64)")
		}
		if err := validateText(field+".name", s.Name, 100, false); err != nil {
			return err
		}
		if s.Timeout != "" {
			if _, err := parseDuration(field+".timeout", s.Timeout, time.Second, maxStepDuration); err != nil {
				return err
			}
		}
		switch s.OnError {
		case "":
			s.OnError = OnErrorAbort
		case OnErrorAbort, OnErrorContinue, OnErrorAbortRun:
		default:
			return ErrInvalid(field+".onError", "must be abort, continue or abortRun")
		}
		if len(s.Params) == 0 || string(s.Params) == "null" {
			s.Params = json.RawMessage("{}")
		}
		if err := t.validate(s.Params); err != nil {
			var pe *pufferpanel.Error
			if errors.As(err, &pe) && pe.Meta != nil {
				if f, ok := pe.Meta["field"].(string); ok {
					return ErrInvalid(field+"."+f, fmt.Sprint(pe.Meta["reason"]))
				}
			}
			return ErrInvalid(field, err.Error())
		}
		if s.Type == StepRunAutomation && a.ID != 0 {
			p := &runAutomationParams{}
			if decodeParams(s.Params, p) == nil && p.AutomationID == a.ID {
				return ErrInvalid(field+".params.automationId", "an automation cannot run itself")
			}
		}
	}

	switch a.Options.TargetMode {
	case "":
		a.Options.TargetMode = "sequential"
	case "sequential", "parallel":
	default:
		return ErrInvalid("options.targetMode", "must be sequential or parallel")
	}
	if a.Options.MaxParallel < 0 || a.Options.MaxParallel > 100 {
		return ErrInvalid("options.maxParallel", "must be between 0 and 100")
	}

	return validateVars("variables", a.Variables)
}

// stepTimeout returns the configured timeout of a step, or the step type's default (0 means none).
func stepTimeout(s *models.AutomationStep) time.Duration {
	if s.Timeout != "" {
		if d, err := time.ParseDuration(s.Timeout); err == nil && d > 0 {
			return d
		}
	}
	if t := GetStepType(s.Type); t != nil {
		return t.defaultTimeout
	}
	return 0
}

// NextRun returns the next time one of the automation's cron triggers fires after now, nil if none.
func NextRun(a *models.Automation, now time.Time) *time.Time {
	if !a.Enabled {
		return nil
	}
	var next *time.Time
	for _, t := range a.Triggers {
		if t.Type != TriggerCron {
			continue
		}
		s, err := parseCron(t.Cron, t.Timezone)
		if err != nil {
			continue
		}
		n := s.Next(now)
		if n.IsZero() {
			continue
		}
		if next == nil || n.Before(*next) {
			next = &n
		}
	}
	return next
}
