package network

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// MaxTextFile is the largest text file (config) the network reads or writes in one piece.
const MaxTextFile = 4 * 1024 * 1024

// ErrNotFound is returned by Files for a missing file or folder.
var ErrNotFound = pufferpanel.CreateError("file not found", "ErrNetworkNotFound")

// ErrNotImplemented is returned by API endpoints and actions that are not built yet.
var ErrNotImplemented = pufferpanel.CreateError("not implemented yet", "ErrNetworkNotImplemented")

// Files reaches the files of a server through its node (local or remote), with upstream daemon endpoints.
// Paths are relative to the server root and use forward slashes.
type Files interface {
	// ReadFile reads a whole file of at most max bytes (ErrFileTooLarge beyond).
	ReadFile(ctx context.Context, serverID, path string, max int64) ([]byte, error)
	// Open streams a file; the caller closes it. size is -1 when unknown.
	Open(ctx context.Context, serverID, path string) (r io.ReadCloser, size int64, err error)
	// WriteFile replaces a file with the content of r (size bytes, -1 when unknown), creating folders.
	WriteFile(ctx context.Context, serverID, path string, r io.Reader, size int64) error
	// List lists a folder.
	List(ctx context.Context, serverID, dir string) ([]pufferpanel.FileDesc, error)
	// Stat returns the entry of path from its parent folder listing (ErrNotFound when missing).
	Stat(ctx context.Context, serverID, path string) (*pufferpanel.FileDesc, error)
	// Delete deletes a file (folders must be empty).
	Delete(ctx context.Context, serverID, path string) error
	// Move renames a file within the server (copy and delete when the daemon has no move endpoint).
	Move(ctx context.Context, serverID, from, to string) error
	// Mkdir creates a folder and its parents.
	Mkdir(ctx context.Context, serverID, path string) error
}

// ErrFileTooLarge is returned by ReadFile for files above the limit.
var ErrFileTooLarge = pufferpanel.CreateError("file is too large", "ErrNetworkFileTooLarge")

// QueryResult is a Minecraft query answer.
type QueryResult struct {
	Online     bool `json:"online"`
	Players    int  `json:"players"`
	MaxPlayers int  `json:"maxPlayers"`
}

// Servers controls servers through their nodes and the panel database.
type Servers interface {
	// List returns every server of the panel with its node.
	List(ctx context.Context) ([]*models.Server, error)
	// Get returns one server with its node.
	Get(ctx context.Context, serverID string) (*models.Server, error)
	// Definition returns the server definition from the node.
	Definition(ctx context.Context, serverID string) (*pufferpanel.Server, error)
	// SetVariables changes variables of the server definition (data) on the node.
	SetVariables(ctx context.Context, serverID string, values map[string]any) error
	// SendCommand writes a line to the server console.
	SendCommand(ctx context.Context, serverID, command string) error
	// Console returns console output newer than epoch and the new epoch.
	Console(ctx context.Context, serverID string, epoch int64) ([]byte, int64, error)
	// Power runs start, stop, restart or kill.
	Power(ctx context.Context, serverID, action string) error
	// Running reports whether the server process runs.
	Running(ctx context.Context, serverID string) (bool, error)
	// Query asks the game server for players (Online false when it does not answer).
	Query(ctx context.Context, serverID string) (QueryResult, error)
	// Create creates a server on a node from a definition and returns its id. The caller installs it.
	Create(ctx context.Context, req CreateServerRequest) (string, error)
	// Install runs the install operations and waits until they finished.
	Install(ctx context.Context, serverID string) error
	// Delete deletes the server from its node and the panel.
	Delete(ctx context.Context, serverID string) error
}

// CreateServerRequest creates a server owned by OwnerID on NodeID.
type CreateServerRequest struct {
	Name       string
	NodeID     uint
	OwnerID    uint
	Definition pufferpanel.Server
}

// Clock is time.Now, replaceable in tests.
type Clock func() time.Time

// Env is what actions and the inventory work with. Tests use fakes (networktest).
type Env struct {
	DB      *gorm.DB
	Files   Files
	Servers Servers
	Now     Clock
	// Logf logs to the panel log.
	Logf func(format string, args ...any)
	// Scope, when set, limits plans to one server (the server Software tab, server_scope.go): they build a
	// single-server inventory instead of reading the whole network, and selectors may name only this server.
	Scope string
}

func (e *Env) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Env) logf(format string, args ...any) {
	if e.Logf != nil {
		e.Logf(format, args...)
	}
}

// IsNotFound reports whether err means a missing file.
func IsNotFound(err error) bool {
	var perr *pufferpanel.Error
	if errors.As(err, &perr) {
		return perr.Code == ErrNotFound.Code
	}
	return false
}

// ErrInvalidRequest is the code of request validation errors (HTTP 400).
var ErrInvalidRequest = pufferpanel.CreateError("invalid request", "ErrNetworkInvalidRequest")

// Invalid returns a validation error with a message for the user.
func Invalid(format string, args ...any) error {
	return pufferpanel.CreateError(fmt.Sprintf(format, args...), ErrInvalidRequest.Code)
}
