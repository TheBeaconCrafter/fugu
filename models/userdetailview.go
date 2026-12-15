package models

import (
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
)

// UserDetailView is the extended, admin-facing view of a user. It is only returned by Fugu endpoints; the upstream
// UserView (/api/users, /api/self) is unchanged.
type UserDetailView struct {
	Id                     uint       `json:"id"`
	Username               string     `json:"username"`
	Email                  string     `json:"email"`
	OtpActive              bool       `json:"otpActive"`
	AllowPasswordlessLogin bool       `json:"allowPasswordlessLogin"`
	PasskeyCount           int64      `json:"passkeyCount"`
	Status                 string     `json:"status"`
	StatusReason           string     `json:"statusReason"`
	StatusChangedAt        *time.Time `json:"statusChangedAt"`
	LockedUntil            *time.Time `json:"lockedUntil"`
	PasswordResetRequired  bool       `json:"passwordResetRequired"`
	FailedLoginCount       int        `json:"failedLoginCount"`
	LastLoginAt            *time.Time `json:"lastLoginAt"`
	LastLoginIp            string     `json:"lastLoginIp"`
	CreatedAt              time.Time  `json:"createdAt"`
	UpdatedAt              time.Time  `json:"updatedAt"`
	Admin                  bool       `json:"admin"`
	Roles                  []*RoleRef `json:"roles"`
	// Avatar says which picture to show (Fugu addition, optional).
	Avatar *AvatarRef `json:"avatar,omitempty"`
} //@name UserDetails

type UserDetailSearchResponse struct {
	Users []*UserDetailView `json:"users"`
	*pufferpanel.Metadata
} //@name UserDetailSearchResponse

// UserDetailSearch holds the query parameters of GET /api/users/details.
type UserDetailSearch struct {
	Query           string `form:"q"`
	Username        string `form:"username"`
	Email           string `form:"email"`
	Status          string `form:"status"`
	RoleId          uint   `form:"role"`
	Admin           string `form:"admin"`
	LastLoginAfter  string `form:"lastLoginAfter"`
	LastLoginBefore string `form:"lastLoginBefore"`
	NeverLoggedIn   string `form:"neverLoggedIn"`
	Sort            string `form:"sort"`
	Order           string `form:"order"`
	PageLimit       uint   `form:"limit"`
	Page            uint   `form:"page"`
} //@name UserDetailSearch

func NewUserDetailView(user *User, sec *UserSecurity, now time.Time) *UserDetailView {
	v := &UserDetailView{
		Id:                     user.ID,
		Username:               user.Username,
		Email:                  user.Email,
		OtpActive:              user.OtpActive,
		AllowPasswordlessLogin: user.AllowPasswordlessLogin,
		Status:                 UserStatusActive,
		CreatedAt:              user.CreatedAt,
		UpdatedAt:              user.UpdatedAt,
		Roles:                  []*RoleRef{},
	}
	if sec != nil {
		v.Status = sec.EffectiveStatus(now)
		if v.Status != UserStatusActive {
			v.StatusReason = sec.StatusReason
			v.LockedUntil = sec.LockedUntil
		}
		v.StatusChangedAt = sec.StatusChangedAt
		v.PasswordResetRequired = sec.PasswordResetRequired
		v.FailedLoginCount = sec.FailedLoginCount
		v.LastLoginAt = sec.LastLoginAt
		v.LastLoginIp = sec.LastLoginIp
	}
	return v
}

// UserStatusRequest changes a user's status.
type UserStatusRequest struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
} //@name UserStatusRequest

// UserRolesRequest applies roles to a user. Mode is "merge" (default, adds the roles' scopes) or "replace" (the
// user's global scopes become exactly the union of the roles' scopes).
type UserRolesRequest struct {
	RoleIds []uint `json:"roleIds"`
	Mode    string `json:"mode"`
} //@name UserRolesRequest

// TwoFactorResetRequest selects which second factors to remove. With no body, both are removed.
type TwoFactorResetRequest struct {
	Otp      *bool `json:"otp"`
	Passkeys *bool `json:"passkeys"`
} //@name TwoFactorResetRequest

// UserEmailActionRequest is the body of the invite and password reset email endpoints.
type UserEmailActionRequest struct {
	// ReturnLink also returns the link in the response, so it can be shared manually (e.g. without email setup).
	ReturnLink bool `json:"returnLink"`
} //@name UserEmailActionRequest

type UserEmailActionResponse struct {
	Sent      bool      `json:"sent"`
	ExpiresAt time.Time `json:"expiresAt"`
	Link      string    `json:"link,omitempty"`
	Error     string    `json:"error,omitempty"`
} //@name UserEmailActionResponse

type PasswordResetRequiredRequest struct {
	Required bool `json:"required"`
} //@name PasswordResetRequiredRequest

// BulkUserRequest runs one action on several users. Action is one of suspend, activate, lock, delete,
// assignRoles, addScopes, removeScopes, revokeSessions, requirePasswordReset.
type BulkUserRequest struct {
	Action  string   `json:"action"`
	UserIds []uint   `json:"userIds"`
	Reason  string   `json:"reason"`
	RoleIds []uint   `json:"roleIds"`
	Mode    string   `json:"mode"`
	Scopes  []string `json:"scopes"`
	// TransferTo, for delete: move each user's server access to this user first (needs users.perms.edit).
	TransferTo uint `json:"transferTo,omitempty"`
} //@name BulkUserRequest

type BulkUserResult struct {
	Id    uint               `json:"id"`
	Ok    bool               `json:"ok"`
	Error *pufferpanel.Error `json:"error,omitempty"`
} //@name BulkUserResult

type BulkUserResponse struct {
	Results   []*BulkUserResult `json:"results"`
	Succeeded int               `json:"succeeded"`
	Failed    int               `json:"failed"`
} //@name BulkUserResponse

// ServerAccessView describes one server a user has explicit permissions on.
type ServerAccessView struct {
	ServerId   string          `json:"serverId"`
	ServerName string          `json:"serverName"`
	NodeId     uint            `json:"nodeId"`
	NodeName   string          `json:"nodeName"`
	Scopes     []*scopes.Scope `json:"scopes"`
} //@name ServerAccess

type UserServerAccessResponse struct {
	// Admin is true for holders of the global admin scope, who can access every server.
	Admin bool `json:"admin"`
	// AllServers is true when global scopes grant access to every server (admin or global server.admin).
	AllServers   bool                `json:"allServers"`
	GlobalScopes []*scopes.Scope     `json:"globalScopes"`
	Servers      []*ServerAccessView `json:"servers"`
} //@name UserServerAccess

// PasswordResetRequest completes a reset or invite with the emailed token.
type PasswordResetRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
} //@name PasswordResetRequest

type PasswordResetTokenInfo struct {
	Valid     bool       `json:"valid"`
	Purpose   string     `json:"purpose,omitempty"`
	Email     string     `json:"email,omitempty"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
} //@name PasswordResetTokenInfo
