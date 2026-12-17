package models

import (
	"time"

	"github.com/pufferpanel/pufferpanel/v3/scopes"
)

type PermissionView struct {
	ServerIdentifier string `json:"serverIdentifier,omitempty"`

	Scopes []*scopes.Scope `json:"scopes"`

	//Fugu: time-limited access (docs/features/server-access.md). When editing a server user, ExpiresAt makes the
	//access end at that time and Permanent removes the end; without either the end stays as it is. GET
	///api/servers/{id}?perms returns when the caller's own access ends in ExpiresAt.
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	Permanent bool       `json:"permanent,omitempty"`
} //@name Permissions

func FromPermission(p *Permissions) *PermissionView {
	model := &PermissionView{
		Scopes: p.Scopes,
	}

	if model.Scopes == nil {
		model.Scopes = make([]*scopes.Scope, 0)
	}

	return model
}

type UserPermissionsView struct {
	Username string          `json:"username,omitempty"`
	Email    string          `json:"email"`
	Scopes   []*scopes.Scope `json:"scopes"`
	// Avatar says which picture to show (Fugu addition, optional).
	Avatar *AvatarRef `json:"avatar,omitempty"`
	// ExpiresAt is when the user's access to the server ends (Fugu addition, absent for permanent access).
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}
