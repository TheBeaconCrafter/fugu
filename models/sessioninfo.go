package models

import "time"

// SessionInfo stores where a session was created from. Sessions themselves are an upstream table, so the extra
// details live next to them, keyed by the session ID. Sessions created by upstream code paths have no info row.
type SessionInfo struct {
	SessionId uint      `gorm:"column:session_id;primaryKey;autoIncrement:false" json:"-"`
	UserId    *uint     `gorm:"column:user_id;index" json:"-"`
	Ip        string    `gorm:"column:ip;not null;size:64;default:''" json:"-"`
	UserAgent string    `gorm:"column:user_agent;not null;size:255;default:''" json:"-"`
	CreatedAt time.Time `json:"-"`
}

func (*SessionInfo) TableName() string {
	return "session_infos"
}

// SessionView is how a session is shown to its owner or an administrator. The token is never exposed.
type SessionView struct {
	Id         uint       `json:"id"`
	CreatedAt  *time.Time `json:"createdAt,omitempty"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	Ip         string     `json:"ip,omitempty"`
	UserAgent  string     `json:"userAgent,omitempty"`
	ClientId   string     `json:"clientId,omitempty"`
	ClientName string     `json:"clientName,omitempty"`
	Current    bool       `json:"current"`
} //@name Session

// ClientView is an OAuth2 client as listed for a user. The secret is never part of it.
type ClientView struct {
	ClientId    string `json:"clientId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	ServerId    string `json:"serverId,omitempty"`
} //@name ClientSummary
