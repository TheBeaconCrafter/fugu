package services

import (
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ServerPermissionsOf returns the per-server permission sets of a user (not the global one).
func ServerPermissionsOf(db *gorm.DB, userId uint) ([]*models.Permissions, error) {
	var perms []*models.Permissions
	err := db.Where("user_id = ? AND server_identifier IS NOT NULL AND server_identifier <> ''", userId).
		Order("server_identifier").Find(&perms).Error
	return perms, err
}

// TransferServerAccess moves every per-server permission set of user from to user to. Where to already has
// access to a server, the scopes are merged. Global scopes, OAuth2 clients and their permissions stay with from.
// Returns the identifiers of the servers that were transferred. Run it inside a transaction.
func TransferServerAccess(tx *gorm.DB, from, to uint) ([]string, error) {
	perms, err := ServerPermissionsOf(tx, from)
	if err != nil {
		return nil, err
	}
	servers := make([]string, 0, len(perms))
	for _, p := range perms {
		serverId := *p.ServerIdentifier
		var existing []*models.Permissions
		if err = tx.Where("user_id = ? AND server_identifier = ?", to, serverId).Limit(1).Find(&existing).Error; err != nil {
			return nil, err
		}
		if len(existing) > 0 {
			target := existing[0]
			for _, s := range p.Scopes {
				target.Scopes = scopes.AddScope(target.Scopes, s)
			}
			if err = tx.Omit(clause.Associations).Save(target).Error; err != nil {
				return nil, err
			}
			if err = tx.Omit(clause.Associations).Delete(p).Error; err != nil {
				return nil, err
			}
		} else {
			p.UserId = &to
			if err = tx.Omit(clause.Associations).Save(p).Error; err != nil {
				return nil, err
			}
		}
		servers = append(servers, serverId)
	}
	return servers, nil
}

// DeleteUserWithTransfer moves the user's server access to user to and deletes the user with all their data, in
// one transaction: either everything happens or nothing does. Returns the transferred server identifiers.
func DeleteUserWithTransfer(db *gorm.DB, user *models.User, to uint) ([]string, error) {
	var servers []string
	err := db.Transaction(func(tx *gorm.DB) error {
		var err error
		if servers, err = TransferServerAccess(tx, user.ID, to); err != nil {
			return err
		}
		if err = (&User{DB: tx}).Delete(user); err != nil {
			return err
		}
		return DeleteUserData(tx, user.ID)
	})
	return servers, err
}
