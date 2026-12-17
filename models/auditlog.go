package models

import (
	"encoding/json"
	"time"
)

const (
	AuditActorUser      = "user"
	AuditActorClient    = "client"
	AuditActorSystem    = "system"
	AuditActorAnonymous = "anonymous"
)

// AuditLog is one recorded security-relevant or administrative action.
type AuditLog struct {
	ID            uint      `gorm:"column:id;primaryKey;autoIncrement" json:"-"`
	CreatedAt     time.Time `gorm:"column:created_at;index" json:"-"`
	ActorType     string    `gorm:"column:actor_type;not null;size:20;default:''" json:"-"`
	ActorId       *uint     `gorm:"column:actor_id;index" json:"-"`
	ActorName     string    `gorm:"column:actor_name;not null;size:255;default:''" json:"-"`
	ActorClientId string    `gorm:"column:actor_client_id;not null;size:100;default:''" json:"-"`
	Action        string    `gorm:"column:action;not null;size:100;index" json:"-"`
	TargetType    string    `gorm:"column:target_type;not null;size:50;default:'';index" json:"-"`
	TargetId      string    `gorm:"column:target_id;not null;size:255;default:'';index" json:"-"`
	TargetName    string    `gorm:"column:target_name;not null;size:255;default:''" json:"-"`
	Ip            string    `gorm:"column:ip;not null;size:64;default:''" json:"-"`
	UserAgent     string    `gorm:"column:user_agent;not null;size:255;default:''" json:"-"`
	Success       bool      `gorm:"column:success;not null;default:false" json:"-"`
	Details       string    `gorm:"column:details;type:text" json:"-"`
}

func (*AuditLog) TableName() string {
	return "audit_logs"
}

type AuditLogView struct {
	Id            uint                   `json:"id"`
	CreatedAt     time.Time              `json:"createdAt"`
	ActorType     string                 `json:"actorType"`
	ActorId       *uint                  `json:"actorId"`
	ActorName     string                 `json:"actorName"`
	ActorClientId string                 `json:"actorClientId,omitempty"`
	Action        string                 `json:"action"`
	TargetType    string                 `json:"targetType"`
	TargetId      string                 `json:"targetId"`
	TargetName    string                 `json:"targetName"`
	Ip            string                 `json:"ip"`
	UserAgent     string                 `json:"userAgent"`
	Success       bool                   `json:"success"`
	Details       map[string]interface{} `json:"details"`
	// ActorAvatar says which picture to show for a user actor that still exists (Fugu addition, optional).
	ActorAvatar *AvatarRef `json:"actorAvatar,omitempty"`
} //@name AuditLogEntry

func FromAuditLog(a *AuditLog) *AuditLogView {
	details := map[string]interface{}{}
	if a.Details != "" {
		_ = json.Unmarshal([]byte(a.Details), &details)
	}
	return &AuditLogView{
		Id:            a.ID,
		CreatedAt:     a.CreatedAt,
		ActorType:     a.ActorType,
		ActorId:       a.ActorId,
		ActorName:     a.ActorName,
		ActorClientId: a.ActorClientId,
		Action:        a.Action,
		TargetType:    a.TargetType,
		TargetId:      a.TargetId,
		TargetName:    a.TargetName,
		Ip:            a.Ip,
		UserAgent:     a.UserAgent,
		Success:       a.Success,
		Details:       details,
	}
}

// AuditActorView is someone who appears in the audit log (Fugu addition, GET /api/audit/actors).
type AuditActorView struct {
	Type     string `json:"type"`
	Id       *uint  `json:"id,omitempty"`
	ClientId string `json:"clientId,omitempty"`
	Name     string `json:"name"`
} //@name AuditActor

// AuditTargetView is something the audit log has entries about (Fugu addition, GET /api/audit/targets).
type AuditTargetView struct {
	Type string `json:"type"`
	Id   string `json:"id"`
	Name string `json:"name"`
} //@name AuditTarget
