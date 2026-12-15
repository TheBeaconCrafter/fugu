package services

import (
	"errors"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"gorm.io/gorm"
)

// Role manages permission roles (named sets of global scopes).
type Role struct {
	DB *gorm.DB
}

// ParseScopes converts scope names into registered scopes. Unknown names and duplicates are rejected / dropped.
func ParseScopes(names []string) ([]*scopes.Scope, error) {
	result := make([]*scopes.Scope, 0, len(names))
	for _, n := range names {
		s, ok := scopes.Lookup(strings.TrimSpace(n))
		if !ok {
			return nil, pufferpanel.ErrUnknownScope(n)
		}
		result = scopes.AddScope(result, s)
	}
	return result, nil
}

func (rs *Role) List() ([]*models.RoleView, error) {
	var roles []*models.Role
	if err := rs.DB.Order("name").Find(&roles).Error; err != nil {
		return nil, err
	}
	counts, err := rs.userCounts()
	if err != nil {
		return nil, err
	}
	result := make([]*models.RoleView, len(roles))
	for k, v := range roles {
		result[k] = models.FromRole(v, counts[v.ID])
	}
	return result, nil
}

func (rs *Role) userCounts() (map[uint]int64, error) {
	type row struct {
		RoleId uint
		Count  int64
	}
	var rows []row
	err := rs.DB.Model(&models.UserRole{}).Select("role_id, count(*) as count").Group("role_id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	result := map[uint]int64{}
	for _, v := range rows {
		result[v.RoleId] = v.Count
	}
	return result, nil
}

func (rs *Role) Get(id uint) (*models.Role, error) {
	role := &models.Role{}
	err := rs.DB.Where("id = ?", id).First(role).Error
	return role, err
}

func (rs *Role) View(role *models.Role) (*models.RoleView, error) {
	var count int64
	if err := rs.DB.Model(&models.UserRole{}).Where("role_id = ?", role.ID).Count(&count).Error; err != nil {
		return nil, err
	}
	return models.FromRole(role, count), nil
}

func (rs *Role) apply(role *models.Role, req *models.RoleRequest) error {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return pufferpanel.ErrFieldRequired("name")
	}
	if len(name) > 100 {
		return pufferpanel.ErrFieldLength("name", 1, 100)
	}
	if len(req.Description) > 1000 {
		return pufferpanel.ErrFieldLength("description", 0, 1000)
	}
	parsed, err := ParseScopes(req.Scopes)
	if err != nil {
		return err
	}

	var existing int64
	query := rs.DB.Model(&models.Role{}).Where("name = ?", name)
	if role.ID != 0 {
		query = query.Where("id <> ?", role.ID)
	}
	if err = query.Count(&existing).Error; err != nil {
		return err
	}
	if existing > 0 {
		return pufferpanel.ErrRoleExists
	}

	role.Name = name
	role.Description = req.Description
	role.Scopes = parsed
	return nil
}

func (rs *Role) Create(req *models.RoleRequest) (*models.Role, error) {
	role := &models.Role{}
	if err := rs.apply(role, req); err != nil {
		return nil, err
	}
	return role, rs.DB.Create(role).Error
}

func (rs *Role) Update(role *models.Role, req *models.RoleRequest) error {
	if err := rs.apply(role, req); err != nil {
		return err
	}
	return rs.DB.Save(role).Error
}

// Delete removes a role and its assignments. Scopes already copied to users stay.
func (rs *Role) Delete(id uint) error {
	return rs.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("role_id = ?", id).Delete(&models.UserRole{}).Error; err != nil {
			return err
		}
		res := tx.Where("id = ?", id).Delete(&models.Role{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
}

// GetMany loads roles by ID; any missing ID yields gorm.ErrRecordNotFound.
func (rs *Role) GetMany(ids []uint) ([]*models.Role, error) {
	unique := make([]uint, 0, len(ids))
	seen := map[uint]bool{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	var roles []*models.Role
	if len(unique) == 0 {
		return roles, nil
	}
	if err := rs.DB.Where("id IN ?", unique).Find(&roles).Error; err != nil {
		return nil, err
	}
	if len(roles) != len(unique) {
		return nil, gorm.ErrRecordNotFound
	}
	return roles, nil
}

// ExpandScopes returns the union of the roles' scopes.
func ExpandScopes(roles []*models.Role) []*scopes.Scope {
	result := make([]*scopes.Scope, 0)
	for _, r := range roles {
		for _, s := range r.Scopes {
			result = scopes.AddScope(result, s)
		}
	}
	return result
}

// RolesForUsers returns the assigned roles of each user.
func (rs *Role) RolesForUsers(userIds []uint) (map[uint][]*models.RoleRef, error) {
	result := map[uint][]*models.RoleRef{}
	if len(userIds) == 0 {
		return result, nil
	}
	type row struct {
		UserId uint
		RoleId uint
		Name   string
	}
	var rows []row
	err := rs.DB.Table("user_roles").
		Select("user_roles.user_id, user_roles.role_id, roles.name").
		Joins("JOIN roles ON roles.id = user_roles.role_id").
		Where("user_roles.user_id IN ?", userIds).
		Order("roles.name").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, v := range rows {
		result[v.UserId] = append(result[v.UserId], &models.RoleRef{Id: v.RoleId, Name: v.Name})
	}
	return result, nil
}

// SetAssignments records that the user holds the roles. With replace, other assignments are dropped.
func (rs *Role) SetAssignments(userId uint, roleIds []uint, replace bool) error {
	return rs.DB.Transaction(func(tx *gorm.DB) error {
		if replace {
			if err := tx.Where("user_id = ?", userId).Delete(&models.UserRole{}).Error; err != nil {
				return err
			}
		}
		for _, id := range roleIds {
			var count int64
			if err := tx.Model(&models.UserRole{}).Where("user_id = ? AND role_id = ?", userId, id).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				continue
			}
			if err := tx.Create(&models.UserRole{UserId: userId, RoleId: id}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// RemoveAssignment drops one role assignment and returns the scopes that only this role granted among the
// user's assigned roles (callers remove them from the user's permissions).
func (rs *Role) RemoveAssignment(userId, roleId uint) ([]*scopes.Scope, error) {
	var assigned []uint
	if err := rs.DB.Model(&models.UserRole{}).Where("user_id = ?", userId).Pluck("role_id", &assigned).Error; err != nil {
		return nil, err
	}
	found := false
	others := make([]uint, 0)
	for _, id := range assigned {
		if id == roleId {
			found = true
		} else {
			others = append(others, id)
		}
	}
	if !found {
		return nil, gorm.ErrRecordNotFound
	}
	role, err := rs.Get(roleId)
	if err != nil {
		return nil, err
	}
	otherRoles, err := rs.GetMany(others)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	kept := ExpandScopes(otherRoles)
	exclusive := make([]*scopes.Scope, 0)
	for _, s := range role.Scopes {
		inOther := false
		for _, k := range kept {
			if k.Is(s) {
				inOther = true
				break
			}
		}
		if !inOther {
			exclusive = append(exclusive, s)
		}
	}
	if err = rs.DB.Where("user_id = ? AND role_id = ?", userId, roleId).Delete(&models.UserRole{}).Error; err != nil {
		return nil, err
	}
	return exclusive, nil
}
