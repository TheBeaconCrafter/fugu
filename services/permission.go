package services

import (
	"errors"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Permission struct {
	DB *gorm.DB
}

// GetForUser returns every permission set (global and per server) of a user.
// The User, Client and Server associations are not loaded, callers only need the scopes and identifiers.
func (ps *Permission) GetForUser(id uint) ([]*models.Permissions, error) {
	var allPerms []*models.Permissions
	permissions := &models.Permissions{
		UserId: &id,
	}

	err := ps.DB.Where(permissions).Find(&allPerms).Error

	return allPerms, err
}

func (ps *Permission) GetForServer(serverId string) ([]*models.Permissions, error) {
	var allPerms []*models.Permissions
	permissions := &models.Permissions{
		ServerIdentifier: &serverId,
	}

	err := ps.DB.Preload(clause.Associations).Where(permissions).Find(&allPerms).Error

	return allPerms, err
}

func (ps *Permission) GetForUserAndServer(userId uint, serverId string) (*models.Permissions, error) {
	var id *string

	if serverId != "" {
		id = &serverId
	}

	permissions := &models.Permissions{
		UserId:           &userId,
		ServerIdentifier: id,
	}

	//no associations are preloaded: every caller only needs the scopes (this runs on every authorized request)
	err := ps.DB.Where(map[string]interface{}{
		"user_id":           userId,
		"server_identifier": id,
	}).First(permissions).Error

	if err != nil && errors.Is(err, gorm.ErrRecordNotFound) {
		return permissions, nil
	}

	return permissions, err
}

func (ps *Permission) HasPermission(userId uint, serverId string, permission *scopes.Scope) (bool, error) {
	var query *gorm.DB

	if serverId != "" {
		query = ps.DB.Where(map[string]interface{}{
			"user_id":           userId,
			"server_identifier": serverId,
		}).Or(map[string]interface{}{
			"user_id":           userId,
			"server_identifier": nil,
		})
	} else {
		query = ps.DB.Where(map[string]interface{}{
			"user_id":           userId,
			"server_identifier": nil,
		})
	}

	var perms []*models.Permissions

	err := query.Find(&perms).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}

	for _, perm := range perms {
		if scopes.ContainsScope(perm.Scopes, permission) {
			return true, nil
		}
	}

	return false, nil
}

// HasAnyPermission loads the user's permission set for serverId and the global set in one query and reports
// whether either holds at least one of the required scopes. It also returns the global set (nil if the user
// has none), which callers such as the admin two-factor check need.
func (ps *Permission) HasAnyPermission(userId uint, serverId string, required ...*scopes.Scope) (bool, *models.Permissions, error) {
	var query *gorm.DB
	if serverId != "" {
		query = ps.DB.Where(map[string]interface{}{
			"user_id":           userId,
			"server_identifier": serverId,
		}).Or(map[string]interface{}{
			"user_id":           userId,
			"server_identifier": nil,
		})
	} else {
		query = ps.DB.Where(map[string]interface{}{
			"user_id":           userId,
			"server_identifier": nil,
		})
	}

	var perms []*models.Permissions
	if err := query.Find(&perms).Error; err != nil {
		return false, nil, err
	}

	allowed := false
	var global *models.Permissions
	for _, perm := range perms {
		if perm.ServerIdentifier == nil {
			global = perm
		}
		for _, s := range required {
			if scopes.ContainsScope(perm.Scopes, s) {
				allowed = true
			}
		}
	}
	return allowed, global, nil
}

func (ps *Permission) GetForClient(id uint) ([]*models.Permissions, error) {
	var allPerms []*models.Permissions
	permissions := &models.Permissions{
		ClientId: &id,
	}

	err := ps.DB.Preload(clause.Associations).Where(permissions).Find(&allPerms).Error

	return allPerms, err
}

func (ps *Permission) GetForClientAndServer(id uint, serverId *string) (*models.Permissions, error) {
	permissions := &models.Permissions{
		ClientId:         &id,
		ServerIdentifier: serverId,
	}

	err := ps.DB.Preload(clause.Associations).Where(permissions).FirstOrCreate(permissions).Error

	return permissions, err
}

func (ps *Permission) UpdatePermissions(perms *models.Permissions) error {
	//update oauth2 with new information
	//TODO: THIS NUKES STUFF IF YOU REMOVE GLOBAL PERMS........
	/*if perms.ShouldDelete() {
		return ps.Remove(perms)
	} else {
		return ps.DB.Save(perms).Error
	}*/

	return ps.DB.Omit(clause.Associations).Save(perms).Error
}

func (ps *Permission) Remove(perms *models.Permissions) error {
	//update oauth2 with new information

	return ps.DB.Omit(clause.Associations).Delete(perms).Error
}
