package services

import "github.com/pufferpanel/pufferpanel/v3/scopes"

// DefaultServerUserScopes are the scopes a user gets on a server they were added to when it was created.
func DefaultServerUserScopes() []*scopes.Scope {
	return []*scopes.Scope{
		scopes.ScopeServerView,
		scopes.ScopeServerViewData,
		scopes.ScopeServerEditData,
		scopes.ScopeServerEditFlags,
		scopes.ScopeServerEditName,
		scopes.ScopeServerEditIdentity,
		scopes.ScopeServerViewData,
		scopes.ScopeServerClientView,
		scopes.ScopeServerClientEdit,
		scopes.ScopeServerClientCreate,
		scopes.ScopeServerClientDelete,
		scopes.ScopeServerUserView,
		scopes.ScopeServerUserCreate,
		scopes.ScopeServerUserEdit,
		scopes.ScopeServerUserDelete,
		scopes.ScopeServerTaskView,
		scopes.ScopeServerTaskRun,
		scopes.ScopeServerTaskCreate,
		scopes.ScopeServerTaskDelete,
		scopes.ScopeServerReload,
		scopes.ScopeServerStart,
		scopes.ScopeServerStop,
		scopes.ScopeServerKill,
		scopes.ScopeServerInstall,
		scopes.ScopeServerFileView,
		scopes.ScopeServerFileEdit,
		scopes.ScopeServerSftp,
		scopes.ScopeServerConsole,
		scopes.ScopeServerSendCommand,
		scopes.ScopeServerStats,
		scopes.ScopeServerStatus,
		// Fugu: the server Software tab (docs/features/server-software.md)
		scopes.ScopeServerSoftwareView,
		scopes.ScopeServerSoftwareEdit,
	}
}

// WithDefaultSoftwareScopes adds the Software tab scopes to the scopes of a user getting access to a server for
// the first time, unless the request already decides about them (either scope present).
func WithDefaultSoftwareScopes(requested []*scopes.Scope) []*scopes.Scope {
	if scopes.ContainsScope(requested, scopes.ScopeServerSoftwareView) || scopes.ContainsScope(requested, scopes.ScopeServerSoftwareEdit) {
		return requested
	}
	out := append([]*scopes.Scope{}, requested...)
	return append(out, scopes.ScopeServerSoftwareView, scopes.ScopeServerSoftwareEdit)
}
