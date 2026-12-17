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
