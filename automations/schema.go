package automations

import (
	"fmt"
	"regexp"
)

// Schema describes everything a form builder needs to edit automations: the step types with the JSON schema
// of their parameters, the fields every step has, triggers, events, variables and broadcast formats.
type Schema struct {
	StepTypes              []*StepType           `json:"stepTypes"`
	CommonStepSchema       map[string]any        `json:"commonStepSchema"`
	TriggerTypes           []string              `json:"triggerTypes"`
	Events                 []EventInfo           `json:"events"`
	OnErrorPolicies        []string              `json:"onErrorPolicies"`
	TargetModes            []string              `json:"targetModes"`
	Variables              []VariableInfo        `json:"variables"`
	BroadcastFormats       []BroadcastFormatInfo `json:"broadcastFormats"`
	DefaultBroadcastFormat string                `json:"defaultBroadcastFormat"`
	Limits                 SchemaLimits          `json:"limits"`
} //@name AutomationSchema

// SchemaLimits are the validation limits, so the UI can enforce them before saving.
type SchemaLimits struct {
	MaxSteps        int    `json:"maxSteps"`
	MaxTriggers     int    `json:"maxTriggers"`
	MaxServers      int    `json:"maxServers"`
	MaxNestingDepth int    `json:"maxNestingDepth"`
	MaxStepDuration string `json:"maxStepDuration"`
	MaxVariables    int    `json:"maxVariables"`
} //@name AutomationSchemaLimits

// GetSchema returns the schema of automations.
func GetSchema() *Schema {
	return &Schema{
		StepTypes:              StepTypes(),
		CommonStepSchema:       CommonStepSchema,
		TriggerTypes:           []string{TriggerCron, TriggerEvent},
		Events:                 Events,
		OnErrorPolicies:        []string{OnErrorAbort, OnErrorContinue, OnErrorAbortRun},
		TargetModes:            []string{"sequential", "parallel"},
		Variables:              BuiltinVariables,
		BroadcastFormats:       broadcastFormats,
		DefaultBroadcastFormat: DefaultBroadcastFormat,
		Limits: SchemaLimits{
			MaxSteps:        maxSteps,
			MaxTriggers:     maxTriggers,
			MaxServers:      maxServers,
			MaxNestingDepth: maxNestingDepth,
			MaxStepDuration: maxStepDuration.String(),
			MaxVariables:    maxVariables,
		},
	}
}

// ValidateRunRequest checks the optional body of a manual run.
func ValidateRunRequest(servers []string, vars map[string]string) error {
	if len(servers) > maxServers {
		return ErrInvalid("servers", fmt.Sprintf("at most %d servers are allowed", maxServers))
	}
	for i, s := range servers {
		if !serverIdPattern.MatchString(s) {
			return ErrInvalid(fmt.Sprintf("servers[%d]", i), "is not a valid server id")
		}
	}
	return validateVars("variables", vars)
}

var runIdPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// IsRunID reports if s looks like a run id (a UUID).
func IsRunID(s string) bool {
	return runIdPattern.MatchString(s)
}
