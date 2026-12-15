package automations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
)

// Step type keys. They are stored in automations, so never rename them.
const (
	StepCommand       = "command"
	StepBroadcast     = "broadcast"
	StepWait          = "wait"
	StepWaitUntil     = "waitUntil"
	StepPower         = "power"
	StepBackup        = "backup"
	StepRunAutomation = "runAutomation"
	StepCondition     = "condition"
)

// On error policies.
const (
	OnErrorAbort    = "abort"
	OnErrorContinue = "continue"
	OnErrorAbortRun = "abortRun"
)

const (
	maxStepDuration   = 24 * time.Hour
	maxCommands       = 20
	maxCommandLength  = 1000
	maxMessageLength  = 500
	maxNestingDepth   = 5
	maxVariables      = 50
	defaultPollPeriod = 5 * time.Second
	minPollPeriod     = time.Second
)

// StepOutcome lets a step change the flow of its target's pipeline.
type StepOutcome struct {
	// SkipRemaining skips every later step of this target (they are marked skipped, the target succeeds).
	SkipRemaining bool
	// SkipNext skips this many following steps.
	SkipNext int
}

// StepContext is what a step gets to do its work.
type StepContext struct {
	Ctx    context.Context
	Engine *Engine
	Target *Target
	Step   *models.AutomationStep
	Vars   map[string]string

	run      *runState
	deadline time.Time
	logf     func(format string, args ...interface{})
}

// Logf adds a line to the step's log.
func (sc *StepContext) Logf(format string, args ...interface{}) {
	if sc.logf != nil {
		sc.logf(format, args...)
	}
}

// Sleep waits on the engine clock, never past the step's timeout (then it returns ErrStepTimeout).
func (sc *StepContext) Sleep(d time.Duration) error {
	clock := sc.Engine.clock
	if !sc.deadline.IsZero() {
		remaining := sc.deadline.Sub(clock.Now())
		if remaining <= 0 {
			return ErrStepTimeout
		}
		if d >= remaining {
			if err := clock.Sleep(sc.Ctx, remaining); err != nil {
				return err
			}
			return ErrStepTimeout
		}
	}
	return clock.Sleep(sc.Ctx, d)
}

// StepType describes a kind of step: its parameters (as JSON schema for form builders), the per-server scopes
// it needs and how it runs.
type StepType struct {
	Key            string                 `json:"type"`
	Name           string                 `json:"name"`
	Description    string                 `json:"description"`
	Category       string                 `json:"category"`
	DefaultTimeout string                 `json:"defaultTimeout"`
	Schema         map[string]interface{} `json:"schema"`
	// Scopes lists the per-server scopes the step can need (some depend on the parameters, e.g. the power action).
	Scopes []string `json:"scopes"`

	defaultTimeout time.Duration
	validate       func(raw json.RawMessage) error
	scopes         func(raw json.RawMessage) []*scopes.Scope
	execute        func(sc *StepContext, raw json.RawMessage) (StepOutcome, error)
}

var stepTypes []*StepType
var stepTypesByKey = map[string]*StepType{}

func registerStepType(t *StepType) {
	t.DefaultTimeout = t.defaultTimeout.String()
	if t.defaultTimeout == 0 {
		t.DefaultTimeout = ""
	}
	if t.Scopes == nil {
		t.Scopes = []string{}
	}
	stepTypes = append(stepTypes, t)
	stepTypesByKey[t.Key] = t
}

// StepTypes returns every step type in a stable order.
func StepTypes() []*StepType {
	return stepTypes
}

// GetStepType returns a step type by key, nil if unknown.
func GetStepType(key string) *StepType {
	return stepTypesByKey[key]
}

// decodeParams decodes step parameters strictly: unknown parameters are an error, so typos are caught on save.
func decodeParams(raw json.RawMessage, target interface{}) error {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		raw = json.RawMessage("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return ErrInvalid("params", err.Error())
	}
	return nil
}

func parseDuration(field, value string, min, max time.Duration) (time.Duration, error) {
	d, err := time.ParseDuration(strings.TrimSpace(value))
	if err != nil {
		return 0, ErrInvalid(field, "must be a duration like 30s, 5m or 1h30m")
	}
	if d < min || d > max {
		return 0, ErrInvalid(field, fmt.Sprintf("must be between %s and %s", min, max))
	}
	return d, nil
}

func validateText(field, value string, maxLen int, required bool) error {
	if required && strings.TrimSpace(value) == "" {
		return ErrInvalid(field, "is required")
	}
	if len(value) > maxLen {
		return ErrInvalid(field, fmt.Sprintf("must be at most %d characters", maxLen))
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return ErrInvalid(field, "must not contain line breaks or control characters")
		}
	}
	return nil
}

func validateVars(field string, vars map[string]string) error {
	if len(vars) > maxVariables {
		return ErrInvalid(field, fmt.Sprintf("at most %d variables are allowed", maxVariables))
	}
	for k, v := range vars {
		if !variableNamePattern.MatchString(k) || reservedVariables[k] {
			return ErrInvalid(field+"."+k, "invalid or reserved variable name")
		}
		if err := validateText(field+"."+k, v, maxMessageLength, false); err != nil {
			return err
		}
	}
	return nil
}

// schema helpers

type schemaMap = map[string]interface{}

func objectSchema(required []string, props schemaMap) schemaMap {
	s := schemaMap{"type": "object", "additionalProperties": false, "properties": props}
	if len(required) > 0 {
		s["required"] = required
	} else {
		s["required"] = []string{}
	}
	return s
}

func stringSchema(title, description string, extra ...schemaMap) schemaMap {
	s := schemaMap{"type": "string", "title": title, "description": description}
	for _, e := range extra {
		for k, v := range e {
			s[k] = v
		}
	}
	return s
}

const durationPattern = `^([0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h))+$`

func durationSchema(title, description string, def string) schemaMap {
	s := stringSchema(title, description, schemaMap{"format": "duration", "pattern": durationPattern})
	if def != "" {
		s["default"] = def
	}
	return s
}

func enumSchema(title, description string, values []string, def string) schemaMap {
	s := stringSchema(title, description, schemaMap{"enum": values})
	if def != "" {
		s["default"] = def
	}
	return s
}

var varsSchema = schemaMap{
	"type":                 "object",
	"title":                "Variables",
	"description":          "Extra variables for this step, usable as {{name}}",
	"additionalProperties": schemaMap{"type": "string", "maxLength": maxMessageLength},
}

// CommonStepSchema is the JSON schema of the fields every step has; "params" is described by the step type.
var CommonStepSchema = objectSchema([]string{"type"}, schemaMap{
	"id":      stringSchema("ID", "Optional client side identifier", schemaMap{"maxLength": 64}),
	"type":    enumSchema("Type", "Step type", nil, ""),
	"name":    stringSchema("Name", "Optional display name", schemaMap{"maxLength": 100}),
	"timeout": durationSchema("Timeout", "Maximum time for the step, the step type's default when empty", ""),
	"onError": enumSchema("On error", "abort: stop this server's remaining steps; continue: go on with the next step; abortRun: cancel the whole run", []string{OnErrorAbort, OnErrorContinue, OnErrorAbortRun}, OnErrorAbort),
	"params":  schemaMap{"type": "object", "title": "Parameters"},
})

func init() {
	types := make([]string, 0)
	defer func() {
		CommonStepSchema["properties"].(schemaMap)["type"].(schemaMap)["enum"] = types
	}()

	registerStepType(commandStep())
	registerStepType(broadcastStep())
	registerStepType(waitStep())
	registerStepType(waitUntilStep())
	registerStepType(powerStep())
	registerStepType(backupStep())
	registerStepType(conditionStep())
	registerStepType(runAutomationStep())

	for _, t := range stepTypes {
		types = append(types, t.Key)
	}
}

func scopeList(s ...*scopes.Scope) func(json.RawMessage) []*scopes.Scope {
	return func(json.RawMessage) []*scopes.Scope {
		return s
	}
}

func scopeNames(s ...*scopes.Scope) []string {
	res := make([]string, len(s))
	for i, v := range s {
		res[i] = v.Value
	}
	return res
}

// command

type commandParams struct {
	Commands []string          `json:"commands"`
	Interval string            `json:"interval,omitempty"`
	Vars     map[string]string `json:"vars,omitempty"`
}

func (p *commandParams) check() (time.Duration, error) {
	if len(p.Commands) == 0 {
		return 0, ErrInvalid("params.commands", "at least one command is required")
	}
	if len(p.Commands) > maxCommands {
		return 0, ErrInvalid("params.commands", fmt.Sprintf("at most %d commands are allowed", maxCommands))
	}
	for i, c := range p.Commands {
		if err := validateText(fmt.Sprintf("params.commands[%d]", i), c, maxCommandLength, true); err != nil {
			return 0, err
		}
	}
	if err := validateVars("params.vars", p.Vars); err != nil {
		return 0, err
	}
	if p.Interval == "" {
		return 0, nil
	}
	return parseDuration("params.interval", p.Interval, 0, time.Hour)
}

func commandStep() *StepType {
	return &StepType{
		Key:            StepCommand,
		Name:           "Send console commands",
		Description:    "Sends one or more commands to the server console. Supports variables like {{server.name}}.",
		Category:       "console",
		defaultTimeout: time.Minute,
		Scopes:         scopeNames(scopes.ScopeServerSendCommand),
		Schema: objectSchema([]string{"commands"}, schemaMap{
			"commands": schemaMap{"type": "array", "title": "Commands", "minItems": 1, "maxItems": maxCommands,
				"items": stringSchema("Command", "Console command, without line breaks", schemaMap{"minLength": 1, "maxLength": maxCommandLength})},
			"interval": durationSchema("Interval", "Pause between two commands", ""),
			"vars":     varsSchema,
		}),
		validate: func(raw json.RawMessage) error {
			p := &commandParams{}
			if err := decodeParams(raw, p); err != nil {
				return err
			}
			_, err := p.check()
			return err
		},
		scopes: scopeList(scopes.ScopeServerSendCommand),
		execute: func(sc *StepContext, raw json.RawMessage) (StepOutcome, error) {
			p := &commandParams{}
			if err := decodeParams(raw, p); err != nil {
				return StepOutcome{}, err
			}
			interval, err := p.check()
			if err != nil {
				return StepOutcome{}, err
			}
			vars := stepVariables(sc.Vars, p.Vars)
			for i, c := range p.Commands {
				cmd := Render(c, vars)
				sc.Logf("> %s", cmd)
				if err = sc.Engine.ctrl.SendCommand(sc.Ctx, sc.Target, cmd); err != nil {
					return StepOutcome{}, err
				}
				if interval > 0 && i < len(p.Commands)-1 {
					if err = sc.Sleep(interval); err != nil {
						return StepOutcome{}, err
					}
				}
			}
			return StepOutcome{}, nil
		},
	}
}

// stepVariables renders step level variables with the run's variables and merges them on top.
func stepVariables(base, step map[string]string) map[string]string {
	if len(step) == 0 {
		return base
	}
	rendered := make(map[string]string, len(step))
	for k, v := range step {
		rendered[k] = Render(v, base)
	}
	return mergeVariables(base, rendered)
}

// broadcast

type broadcastParams struct {
	Message string            `json:"message"`
	Format  string            `json:"format,omitempty"`
	Vars    map[string]string `json:"vars,omitempty"`
}

func (p *broadcastParams) check() error {
	if err := validateText("params.message", p.Message, maxMessageLength, true); err != nil {
		return err
	}
	if p.Format != "" {
		if err := validateText("params.format", p.Format, maxCommandLength, true); err != nil {
			return err
		}
		if !placeholderPattern.MatchString(p.Format) || !strings.Contains(strings.ReplaceAll(p.Format, " ", ""), "{{message}}") {
			return ErrInvalid("params.format", "must contain {{message}}")
		}
	}
	return validateVars("params.vars", p.Vars)
}

func broadcastStep() *StepType {
	return &StepType{
		Key:            StepBroadcast,
		Name:           "Broadcast message",
		Description:    "Sends a chat message to every player, using the broadcast command of the server's type (\"say\" by default).",
		Category:       "console",
		defaultTimeout: time.Minute,
		Scopes:         scopeNames(scopes.ScopeServerSendCommand),
		Schema: objectSchema([]string{"message"}, schemaMap{
			"message": stringSchema("Message", "Message to broadcast, supports variables", schemaMap{"minLength": 1, "maxLength": maxMessageLength}),
			"format":  stringSchema("Command format", "Overrides the broadcast command, must contain {{message}}, e.g. \"broadcast {{message}}\"", schemaMap{"maxLength": maxCommandLength}),
			"vars":    varsSchema,
		}),
		validate: func(raw json.RawMessage) error {
			p := &broadcastParams{}
			if err := decodeParams(raw, p); err != nil {
				return err
			}
			return p.check()
		},
		scopes: scopeList(scopes.ScopeServerSendCommand),
		execute: func(sc *StepContext, raw json.RawMessage) (StepOutcome, error) {
			p := &broadcastParams{}
			if err := decodeParams(raw, p); err != nil {
				return StepOutcome{}, err
			}
			if err := p.check(); err != nil {
				return StepOutcome{}, err
			}
			vars := stepVariables(sc.Vars, p.Vars)
			format := p.Format
			if format == "" {
				format = BroadcastFormat(sc.Target.Type)
			}
			msg := Render(p.Message, vars)
			cmd := Render(format, mergeVariables(vars, map[string]string{"message": msg}))
			sc.Logf("> %s", cmd)
			return StepOutcome{}, sc.Engine.ctrl.SendCommand(sc.Ctx, sc.Target, cmd)
		},
	}
}

// wait

type waitParams struct {
	Duration string `json:"duration"`
}

func waitStep() *StepType {
	check := func(raw json.RawMessage) (time.Duration, error) {
		p := &waitParams{}
		if err := decodeParams(raw, p); err != nil {
			return 0, err
		}
		if p.Duration == "" {
			return 0, ErrInvalid("params.duration", "is required")
		}
		return parseDuration("params.duration", p.Duration, 0, maxStepDuration)
	}
	return &StepType{
		Key:         StepWait,
		Name:        "Wait",
		Description: "Waits for a fixed time. A step timeout shorter than the duration makes the step fail.",
		Category:    "flow",
		Schema: objectSchema([]string{"duration"}, schemaMap{
			"duration": durationSchema("Duration", "How long to wait, e.g. 30s, 4m, 1h", ""),
		}),
		validate: func(raw json.RawMessage) error {
			_, err := check(raw)
			return err
		},
		scopes: scopeList(),
		execute: func(sc *StepContext, raw json.RawMessage) (StepOutcome, error) {
			d, err := check(raw)
			if err != nil {
				return StepOutcome{}, err
			}
			sc.Logf("waiting %s", d)
			return StepOutcome{}, sc.Sleep(d)
		},
	}
}

// waitUntil

type waitUntilParams struct {
	State        string `json:"state"`
	Timeout      string `json:"timeout,omitempty"`
	PollInterval string `json:"pollInterval,omitempty"`
}

func (p *waitUntilParams) check() (timeout, poll time.Duration, err error) {
	if p.State != "online" && p.State != "offline" {
		return 0, 0, ErrInvalid("params.state", "must be online or offline")
	}
	timeout = 5 * time.Minute
	if p.Timeout != "" {
		if timeout, err = parseDuration("params.timeout", p.Timeout, time.Second, maxStepDuration); err != nil {
			return
		}
	}
	poll = defaultPollPeriod
	if p.PollInterval != "" {
		if poll, err = parseDuration("params.pollInterval", p.PollInterval, minPollPeriod, 10*time.Minute); err != nil {
			return
		}
	}
	return
}

func waitUntilStep() *StepType {
	return &StepType{
		Key:         StepWaitUntil,
		Name:        "Wait until online/offline",
		Description: "Polls the server status until it is online or offline, and fails after the timeout.",
		Category:    "flow",
		Scopes:      scopeNames(scopes.ScopeServerStatus),
		Schema: objectSchema([]string{"state"}, schemaMap{
			"state":        enumSchema("State", "State to wait for", []string{"online", "offline"}, "offline"),
			"timeout":      durationSchema("Timeout", "Give up after this time", "5m"),
			"pollInterval": durationSchema("Poll interval", "How often to check the status (at least 1s)", "5s"),
		}),
		validate: func(raw json.RawMessage) error {
			p := &waitUntilParams{}
			if err := decodeParams(raw, p); err != nil {
				return err
			}
			_, _, err := p.check()
			return err
		},
		scopes: scopeList(scopes.ScopeServerStatus),
		execute: func(sc *StepContext, raw json.RawMessage) (StepOutcome, error) {
			p := &waitUntilParams{}
			if err := decodeParams(raw, p); err != nil {
				return StepOutcome{}, err
			}
			timeout, poll, err := p.check()
			if err != nil {
				return StepOutcome{}, err
			}
			own := sc.Engine.clock.Now().Add(timeout)
			if sc.deadline.IsZero() || own.Before(sc.deadline) {
				sc.deadline = own
			}
			sc.Logf("waiting until the server is %s (timeout %s)", p.State, timeout)
			for {
				status, err := sc.Engine.ctrl.Status(sc.Ctx, sc.Target)
				if err != nil {
					if sc.Ctx.Err() != nil {
						return StepOutcome{}, context.Cause(sc.Ctx)
					}
					sc.Logf("status check failed: %s", err)
				} else if !status.Installing && status.Running == (p.State == "online") {
					sc.Logf("server is %s", p.State)
					return StepOutcome{}, nil
				}
				if err = sc.Sleep(poll); err != nil {
					if errors.Is(err, ErrStepTimeout) {
						return StepOutcome{}, fmt.Errorf("server did not become %s within %s: %w", p.State, timeout, ErrStepTimeout)
					}
					return StepOutcome{}, err
				}
			}
		},
	}
}

// power

type powerParams struct {
	Action string `json:"action"`
}

var powerScopes = map[string][]*scopes.Scope{
	"start":   {scopes.ScopeServerStart},
	"stop":    {scopes.ScopeServerStop},
	"restart": {scopes.ScopeServerStart, scopes.ScopeServerStop},
	"kill":    {scopes.ScopeServerKill},
}

func powerStep() *StepType {
	check := func(raw json.RawMessage) (string, error) {
		p := &powerParams{}
		if err := decodeParams(raw, p); err != nil {
			return "", err
		}
		if _, ok := powerScopes[p.Action]; !ok {
			return "", ErrInvalid("params.action", "must be start, stop, restart or kill")
		}
		return p.Action, nil
	}
	return &StepType{
		Key:            StepPower,
		Name:           "Power action",
		Description:    "Starts, stops, restarts or kills the server. Stop returns once the stop was requested, use \"Wait until offline\" to wait for it.",
		Category:       "power",
		defaultTimeout: 2 * time.Minute,
		Scopes:         scopeNames(scopes.ScopeServerStart, scopes.ScopeServerStop, scopes.ScopeServerKill),
		Schema: objectSchema([]string{"action"}, schemaMap{
			"action": enumSchema("Action", "Power action", []string{"start", "stop", "restart", "kill"}, "restart"),
		}),
		validate: func(raw json.RawMessage) error {
			_, err := check(raw)
			return err
		},
		scopes: func(raw json.RawMessage) []*scopes.Scope {
			a, err := check(raw)
			if err != nil {
				//unknown action: require everything, validation rejects it anyway
				return []*scopes.Scope{scopes.ScopeServerStart, scopes.ScopeServerStop, scopes.ScopeServerKill}
			}
			return powerScopes[a]
		},
		execute: func(sc *StepContext, raw json.RawMessage) (StepOutcome, error) {
			a, err := check(raw)
			if err != nil {
				return StepOutcome{}, err
			}
			sc.Logf("power action: %s", a)
			return StepOutcome{}, sc.Engine.ctrl.Power(sc.Ctx, sc.Target, a)
		},
	}
}

// backup

type backupParams struct {
	Name string `json:"name,omitempty"`
}

const defaultBackupName = "{{automation.name}} {{datetime}}"

func backupStep() *StepType {
	check := func(raw json.RawMessage) (*backupParams, error) {
		p := &backupParams{}
		if err := decodeParams(raw, p); err != nil {
			return nil, err
		}
		if err := validateText("params.name", p.Name, 100, false); err != nil {
			return nil, err
		}
		if p.Name == "" {
			p.Name = defaultBackupName
		}
		return p, nil
	}
	return &StepType{
		Key:            StepBackup,
		Name:           "Create backup",
		Description:    "Creates a backup of the server. The daemon refuses backups of running servers, so stop the server first.",
		Category:       "data",
		defaultTimeout: 2 * time.Hour,
		Scopes:         scopeNames(scopes.ScopeServerBackupCreate),
		Schema: objectSchema(nil, schemaMap{
			"name": stringSchema("Name", "Backup name, supports variables", schemaMap{"maxLength": 100, "default": defaultBackupName}),
		}),
		validate: func(raw json.RawMessage) error {
			_, err := check(raw)
			return err
		},
		scopes: scopeList(scopes.ScopeServerBackupCreate),
		execute: func(sc *StepContext, raw json.RawMessage) (StepOutcome, error) {
			p, err := check(raw)
			if err != nil {
				return StepOutcome{}, err
			}
			if sc.Engine.backups == nil {
				return StepOutcome{}, errors.New("no backup provider configured")
			}
			name := backupName(Render(p.Name, sc.Vars))
			sc.Logf("creating backup %q", name)
			id, err := sc.Engine.backups.CreateBackup(sc.Ctx, sc.Target, name)
			if err != nil {
				return StepOutcome{}, err
			}
			sc.Logf("backup created: %s", id)
			return StepOutcome{}, nil
		},
	}
}

// backupName makes a rendered name fit the backup model (printable ascii, at most 100 characters).
func backupName(s string) string {
	b := strings.Builder{}
	for _, r := range s {
		if r < 0x20 || r > 0x7e {
			b.WriteRune('_')
		} else {
			b.WriteRune(r)
		}
	}
	res := strings.TrimSpace(b.String())
	if len(res) > 100 {
		res = res[:100]
	}
	if res == "" {
		res = "automation"
	}
	return res
}

// condition

type conditionParams struct {
	Check       string `json:"check"`
	Operator    string `json:"operator,omitempty"`
	Value       int    `json:"value,omitempty"`
	OnFalse     string `json:"onFalse,omitempty"`
	SkipCount   int    `json:"skipCount,omitempty"`
	WhenUnknown string `json:"whenUnknown,omitempty"`
}

var conditionOperators = []string{"eq", "ne", "lt", "lte", "gt", "gte"}

func (p *conditionParams) check() error {
	switch p.Check {
	case "online", "offline":
	case "players":
		if p.Operator == "" {
			p.Operator = "eq"
		}
		ok := false
		for _, o := range conditionOperators {
			ok = ok || o == p.Operator
		}
		if !ok {
			return ErrInvalid("params.operator", "must be one of "+strings.Join(conditionOperators, ", "))
		}
		if p.Value < 0 || p.Value > 100000 {
			return ErrInvalid("params.value", "must be between 0 and 100000")
		}
	default:
		return ErrInvalid("params.check", "must be online, offline or players")
	}
	switch p.OnFalse {
	case "":
		p.OnFalse = "skipRemaining"
	case "skipRemaining", "fail":
	case "skipNext":
		if p.SkipCount == 0 {
			p.SkipCount = 1
		}
		if p.SkipCount < 1 || p.SkipCount > 50 {
			return ErrInvalid("params.skipCount", "must be between 1 and 50")
		}
	default:
		return ErrInvalid("params.onFalse", "must be skipRemaining, skipNext or fail")
	}
	switch p.WhenUnknown {
	case "":
		p.WhenUnknown = "false"
	case "true", "false":
	default:
		return ErrInvalid("params.whenUnknown", "must be true or false")
	}
	return nil
}

func compareInt(a int, op string, b int) bool {
	switch op {
	case "ne":
		return a != b
	case "lt":
		return a < b
	case "lte":
		return a <= b
	case "gt":
		return a > b
	case "gte":
		return a >= b
	default:
		return a == b
	}
}

func conditionStep() *StepType {
	return &StepType{
		Key:            StepCondition,
		Name:           "Condition",
		Description:    "Checks the server (online, offline or player count via game query) and skips the remaining steps, skips the next steps or fails when the check is false.",
		Category:       "flow",
		defaultTimeout: 30 * time.Second,
		Scopes:         scopeNames(scopes.ScopeServerStatus, scopes.ScopeServerStats),
		Schema: objectSchema([]string{"check"}, schemaMap{
			"check":       enumSchema("Check", "online/offline use the server status, players uses the game query (only servers with a query, e.g. Minecraft)", []string{"online", "offline", "players"}, "online"),
			"operator":    enumSchema("Operator", "Comparison for players", conditionOperators, "eq"),
			"value":       schemaMap{"type": "integer", "title": "Value", "description": "Player count to compare with", "minimum": 0, "maximum": 100000, "default": 0},
			"onFalse":     enumSchema("When false", "skipRemaining: skip the rest of this server's steps (success); skipNext: skip the next skipCount steps; fail: fail the step", []string{"skipRemaining", "skipNext", "fail"}, "skipRemaining"),
			"skipCount":   schemaMap{"type": "integer", "title": "Steps to skip", "minimum": 1, "maximum": 50, "default": 1},
			"whenUnknown": enumSchema("When unknown", "Result when the player count cannot be queried", []string{"true", "false"}, "false"),
		}),
		validate: func(raw json.RawMessage) error {
			p := &conditionParams{}
			if err := decodeParams(raw, p); err != nil {
				return err
			}
			return p.check()
		},
		scopes: func(raw json.RawMessage) []*scopes.Scope {
			p := &conditionParams{}
			if decodeParams(raw, p) == nil && p.Check == "players" {
				return []*scopes.Scope{scopes.ScopeServerStats}
			}
			return []*scopes.Scope{scopes.ScopeServerStatus}
		},
		execute: func(sc *StepContext, raw json.RawMessage) (StepOutcome, error) {
			p := &conditionParams{}
			if err := decodeParams(raw, p); err != nil {
				return StepOutcome{}, err
			}
			if err := p.check(); err != nil {
				return StepOutcome{}, err
			}
			result, err := evaluateCondition(sc, p)
			if err != nil {
				return StepOutcome{}, err
			}
			if result {
				sc.Logf("condition is true")
				return StepOutcome{}, nil
			}
			switch p.OnFalse {
			case "fail":
				return StepOutcome{}, errors.New("condition is false")
			case "skipNext":
				sc.Logf("condition is false, skipping the next %d step(s)", p.SkipCount)
				return StepOutcome{SkipNext: p.SkipCount}, nil
			default:
				sc.Logf("condition is false, skipping the remaining steps")
				return StepOutcome{SkipRemaining: true}, nil
			}
		},
	}
}

func evaluateCondition(sc *StepContext, p *conditionParams) (bool, error) {
	ctrl := sc.Engine.ctrl
	switch p.Check {
	case "online", "offline":
		status, err := ctrl.Status(sc.Ctx, sc.Target)
		if err != nil {
			return false, err
		}
		online := status.Running && !status.Installing
		sc.Logf("server is %s", map[bool]string{true: "online", false: "offline"}[online])
		return online == (p.Check == "online"), nil
	default:
		q, err := ctrl.Query(sc.Ctx, sc.Target)
		if err != nil || !q.Available {
			if sc.Ctx.Err() != nil {
				return false, context.Cause(sc.Ctx)
			}
			sc.Logf("player count unknown (query not available), treating the condition as %s", p.WhenUnknown)
			return p.WhenUnknown == "true", nil
		}
		sc.Logf("players online: %d", q.Players)
		return compareInt(q.Players, p.Operator, p.Value), nil
	}
}

// runAutomation

type runAutomationParams struct {
	AutomationID uint   `json:"automationId"`
	Target       string `json:"target,omitempty"`
}

func runAutomationStep() *StepType {
	check := func(raw json.RawMessage) (*runAutomationParams, error) {
		p := &runAutomationParams{}
		if err := decodeParams(raw, p); err != nil {
			return nil, err
		}
		if p.AutomationID == 0 {
			return nil, ErrInvalid("params.automationId", "is required")
		}
		switch p.Target {
		case "":
			p.Target = "current"
		case "current", "own":
		default:
			return nil, ErrInvalid("params.target", "must be current or own")
		}
		return p, nil
	}
	return &StepType{
		Key:         StepRunAutomation,
		Name:        "Run automation",
		Description: "Runs another automation and waits for it. target=current runs it on the current server only, target=own on the other automation's own targets (once per server of this automation, so prefer it in single-target automations). Nesting is limited to 5 levels and cycles are rejected.",
		Category:    "flow",
		Schema: objectSchema([]string{"automationId"}, schemaMap{
			"automationId": schemaMap{"type": "integer", "title": "Automation", "description": "ID of the automation to run", "minimum": 1},
			"target":       enumSchema("Target", "Servers the other automation runs on", []string{"current", "own"}, "current"),
		}),
		validate: func(raw json.RawMessage) error {
			_, err := check(raw)
			return err
		},
		scopes: scopeList(),
		execute: func(sc *StepContext, raw json.RawMessage) (StepOutcome, error) {
			p, err := check(raw)
			if err != nil {
				return StepOutcome{}, err
			}
			return StepOutcome{}, sc.Engine.runNested(sc, p.AutomationID, p.Target == "current")
		},
	}
}

// RequiredScopes returns the per-server scopes the steps need, server.view always included.
func RequiredScopes(steps []models.AutomationStep) []*scopes.Scope {
	res := []*scopes.Scope{scopes.ScopeServerView}
	for _, s := range steps {
		t := GetStepType(s.Type)
		if t == nil || t.scopes == nil {
			continue
		}
		for _, sc := range t.scopes(s.Params) {
			res = scopes.AddScope(res, sc)
		}
	}
	return res
}

// NestedAutomationIDs returns, per step, the automation a "run automation" step runs (0 for other steps).
func NestedAutomationIDs(steps []models.AutomationStep) []uint {
	res := make([]uint, len(steps))
	for i, s := range steps {
		if s.Type != StepRunAutomation {
			continue
		}
		p := &runAutomationParams{}
		if decodeParams(s.Params, p) == nil {
			res[i] = p.AutomationID
		}
	}
	return res
}
