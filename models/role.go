package models

import (
	"strings"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"gorm.io/gorm"
)

// Role is a named set of global scopes. Applying a role to a user copies its scopes into the user's global
// permissions, so the upstream permission model keeps working unchanged; UserRole only remembers the assignment.
type Role struct {
	ID          uint            `gorm:"column:id;primaryKey;autoIncrement" json:"-"`
	Name        string          `gorm:"column:name;not null;size:100;uniqueIndex" json:"-"`
	Description string          `gorm:"column:description;not null;size:1000;default:''" json:"-"`
	RawScopes   string          `gorm:"column:scopes;not null;size:4000;default:''" json:"-"`
	Scopes      []*scopes.Scope `gorm:"-" json:"-"`
	CreatedAt   time.Time       `json:"-"`
	UpdatedAt   time.Time       `json:"-"`
}

func (*Role) TableName() string {
	return "roles"
}

func (r *Role) BeforeSave(*gorm.DB) error {
	tmp := make([]string, len(r.Scopes))
	for k, v := range r.Scopes {
		tmp[k] = v.String()
	}
	r.RawScopes = strings.Join(tmp, ",")
	return nil
}

func (r *Role) AfterFind(*gorm.DB) error {
	r.Scopes = make([]*scopes.Scope, 0)
	if r.RawScopes != "" {
		for _, v := range strings.Split(r.RawScopes, ",") {
			r.Scopes = append(r.Scopes, scopes.GetScope(v))
		}
	}
	return nil
}

type UserRole struct {
	UserId    uint      `gorm:"column:user_id;primaryKey;autoIncrement:false" json:"-"`
	RoleId    uint      `gorm:"column:role_id;primaryKey;autoIncrement:false;index" json:"-"`
	CreatedAt time.Time `json:"-"`
}

func (*UserRole) TableName() string {
	return "user_roles"
}

type RoleView struct {
	Id          uint            `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Scopes      []*scopes.Scope `json:"scopes"`
	UserCount   int64           `json:"userCount"`
	CreatedAt   time.Time       `json:"createdAt"`
	UpdatedAt   time.Time       `json:"updatedAt"`
} //@name Role

type RoleRequest struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Scopes      []string `json:"scopes"`
} //@name RoleRequest

type RoleRef struct {
	Id   uint   `json:"id"`
	Name string `json:"name"`
} //@name RoleRef

func FromRole(r *Role, userCount int64) *RoleView {
	s := r.Scopes
	if s == nil {
		s = []*scopes.Scope{}
	}
	return &RoleView{
		Id:          r.ID,
		Name:        r.Name,
		Description: r.Description,
		Scopes:      s,
		UserCount:   userCount,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}
}
