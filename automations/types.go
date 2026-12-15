// Package automations is Fugu's global, multi-step automation engine.
//
// An automation is a list of steps (console commands, broadcasts, waits, power actions, backups, conditions,
// nested automations) that runs against a set of target servers, either manually through the API, on a cron
// schedule or when an event happens. The engine runs on the panel and talks to daemons only through the
// upstream daemon API (console, start, stop, kill, restart, status, query, backup), so remote upstream
// PufferPanel daemons keep working without any change.
//
// The per-server schedules of the daemon (servers/scheduler.go) are not touched; automations reuse the same
// cron library (gocron) for their cron triggers.
package automations

import (
	"context"
	"errors"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
)

// Target is a server an automation runs against.
type Target struct {
	ID       string
	Name     string
	Type     string
	NodeID   uint
	NodeName string
	// Server is the panel record, used by the node controller to reach the daemon. May be nil in tests.
	Server *models.Server
}

// ServerStatus is the state reported by the daemon.
type ServerStatus struct {
	Running    bool
	Installing bool
}

// QueryResult is the result of a game query. Available is false when the server or its daemon cannot be queried.
type QueryResult struct {
	Available  bool
	Players    int
	MaxPlayers int
}

// ServerController performs actions on servers. The default implementation calls the daemon API of the
// server's node; tests use a fake.
type ServerController interface {
	SendCommand(ctx context.Context, t *Target, command string) error
	// Power runs "start", "stop", "restart" or "kill".
	Power(ctx context.Context, t *Target, action string) error
	Status(ctx context.Context, t *Target) (ServerStatus, error)
	Query(ctx context.Context, t *Target) (QueryResult, error)
}

// BackupProvider creates a backup of a server and returns an identifier (e.g. the backup file name). It is the
// integration point for backup features: the default creates a regular daemon backup and records it like the
// "create backup" API does.
type BackupProvider interface {
	CreateBackup(ctx context.Context, t *Target, name string) (string, error)
}

// PermissionChecker reports if a user holds a scope for a server (global scopes included).
type PermissionChecker interface {
	HasServerScope(userId uint, serverId string, scope *scopes.Scope) (bool, error)
}

// TargetResolver turns target selectors into servers.
type TargetResolver interface {
	Resolve(targets models.AutomationTargets) ([]*Target, error)
}

// Clock abstracts time so runs can be tested without waiting.
type Clock interface {
	Now() time.Time
	// Sleep waits for d or until ctx is done, in which case it returns context.Cause(ctx).
	Sleep(ctx context.Context, d time.Duration) error
}

type realClock struct{}

// RealClock is the wall clock.
func RealClock() Clock {
	return realClock{}
}

func (realClock) Now() time.Time {
	return time.Now()
}

func (realClock) Sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-t.C:
		return nil
	}
}

var (
	ErrAutomationRunning = pufferpanel.CreateError("automation is already running", "ErrAutomationRunning")
	ErrRunNotActive      = pufferpanel.CreateError("run is not active", "ErrRunNotActive")
	ErrEngineUnavailable = pufferpanel.CreateError("automation engine is not running", "ErrAutomationEngineUnavailable")
	ErrStepTimeout       = errors.New("step timed out")

	errCancelled = errors.New("cancelled")
	errShutdown  = errors.New("interrupted by panel shutdown")
	errAbortRun  = errors.New("aborted: a step failed with onError=abortRun")
)

// ErrInvalid describes an invalid automation field.
func ErrInvalid(field, reason string) *pufferpanel.Error {
	return pufferpanel.CreateError("${field}: ${reason}", "ErrAutomationInvalid").Metadata(map[string]interface{}{"field": field, "reason": reason})
}

// ErrTargetPermission is returned when a user saves an automation with an explicit target server they may not act on.
func ErrTargetPermission(serverId, scope string) *pufferpanel.Error {
	return pufferpanel.CreateError("missing ${scope} on server ${server}", "ErrAutomationTargetPermission").Metadata(map[string]interface{}{"server": serverId, "scope": scope})
}
