package services

import (
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"gorm.io/gorm"
)

// AdminIds returns the IDs of every user holding the global "admin" scope.
func AdminIds(db *gorm.DB) ([]uint, error) {
	var perms []*models.Permissions
	err := db.Where("user_id IS NOT NULL AND server_identifier IS NULL AND scopes LIKE ?", "%admin%").Find(&perms).Error
	if err != nil {
		return nil, err
	}
	ids := make([]uint, 0)
	seen := map[uint]bool{}
	for _, p := range perms {
		if p.UserId == nil || seen[*p.UserId] {
			continue
		}
		for _, s := range p.Scopes {
			if s.Is(scopes.ScopeAdmin) {
				ids = append(ids, *p.UserId)
				seen[*p.UserId] = true
				break
			}
		}
	}
	return ids, nil
}

// ActiveAdminIds returns the admins whose account is usable (not suspended or manually locked).
func ActiveAdminIds(db *gorm.DB) ([]uint, error) {
	ids, err := AdminIds(db)
	if err != nil {
		return nil, err
	}
	secs, err := (&UserSecurity{DB: db}).GetMany(ids)
	if err != nil {
		return nil, err
	}
	t := now()
	result := make([]uint, 0, len(ids))
	for _, id := range ids {
		if sec, ok := secs[id]; ok && BlocksSessions(sec, t) {
			continue
		}
		result = append(result, id)
	}
	return result, nil
}

// CheckAdminRemoval returns ErrLastAdmin if disabling, deleting or demoting all users in removed would leave the
// panel without an active administrator.
func CheckAdminRemoval(db *gorm.DB, removed ...uint) error {
	active, err := ActiveAdminIds(db)
	if err != nil {
		return err
	}
	return checkAdminRemoval(active, removed)
}

func checkAdminRemoval(active []uint, removed []uint) error {
	if len(active) == 0 {
		//nothing to protect (e.g. a fresh database); refusing would only make recovery harder
		return nil
	}
	gone := map[uint]bool{}
	for _, id := range removed {
		gone[id] = true
	}
	remaining := 0
	affected := false
	for _, id := range active {
		if gone[id] {
			affected = true
		} else {
			remaining++
		}
	}
	if affected && remaining == 0 {
		return pufferpanel.ErrLastAdmin
	}
	return nil
}

// HasGlobalScope reports whether a user's global permissions contain scope (admin implies every scope).
func HasGlobalScope(db *gorm.DB, userId uint, scope *scopes.Scope) (bool, error) {
	perms, err := (&Permission{DB: db}).GetForUserAndServer(userId, "")
	if err != nil {
		return false, err
	}
	return scopes.ContainsScope(perms.Scopes, scope), nil
}
