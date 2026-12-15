package services

import (
	"strings"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"gorm.io/gorm"
)

// UserFilter selects and orders users for the extended user list.
type UserFilter struct {
	Query           string
	Username        string
	Email           string
	Status          string
	RoleId          uint
	Admin           *bool
	LastLoginAfter  *time.Time
	LastLoginBefore *time.Time
	NeverLoggedIn   *bool
	Sort            string
	Desc            bool
	Page            uint
	PageSize        uint
}

var userSortColumns = map[string]string{
	"":          "users.id",
	"id":        "users.id",
	"username":  "users.username",
	"email":     "users.email",
	"createdAt": "users.created_at",
	"lastLogin": "user_security.last_login_at",
	"status":    "user_security.status",
}

// IsValidUserSort reports whether sort is accepted by SearchDetails.
func IsValidUserSort(sort string) bool {
	_, ok := userSortColumns[sort]
	return ok
}

// likeEscape escapes LIKE wildcards with "!" (use ESCAPE '!'). A backslash would need different quoting on MySQL
// than on SQLite and PostgreSQL, "!" is portable.
func likeEscape(s string) string {
	r := strings.NewReplacer(`!`, `!!`, `%`, `!%`, `_`, `!_`)
	return r.Replace(s)
}

// SearchDetails lists users with their Fugu details, filtered, sorted and paged.
func (us *User) SearchDetails(f UserFilter) ([]*models.UserDetailView, int64, error) {
	column, ok := userSortColumns[f.Sort]
	if !ok {
		return nil, 0, pufferpanel.ErrInvalidField("sort")
	}
	if f.Status != "" && !models.IsValidUserStatus(f.Status) {
		return nil, 0, pufferpanel.ErrInvalidField("status")
	}
	if f.Page == 0 {
		f.Page = 1
	}

	t := now()
	query := us.DB.Model(&models.User{}).Joins("LEFT JOIN user_security ON user_security.user_id = users.id")

	if q := strings.TrimSpace(f.Query); q != "" {
		pattern := "%" + likeEscape(q) + "%"
		query = query.Where("(users.username LIKE ? ESCAPE '!' OR users.email LIKE ? ESCAPE '!')", pattern, pattern)
	}
	if u := strings.ReplaceAll(f.Username, "*", "%"); u != "" && u != "%" {
		query = query.Where("users.username LIKE ?", u)
	}
	if e := strings.ReplaceAll(f.Email, "*", "%"); e != "" && e != "%" {
		query = query.Where("users.email LIKE ?", e)
	}

	switch f.Status {
	case models.UserStatusActive:
		query = query.Where("(user_security.status IS NULL OR user_security.status = ? OR (user_security.status = ? AND user_security.locked_until IS NOT NULL AND user_security.locked_until <= ?))",
			models.UserStatusActive, models.UserStatusLocked, t)
	case models.UserStatusSuspended:
		query = query.Where("user_security.status = ?", models.UserStatusSuspended)
	case models.UserStatusLocked:
		query = query.Where("user_security.status = ? AND (user_security.locked_until IS NULL OR user_security.locked_until > ?)", models.UserStatusLocked, t)
	}

	if f.RoleId != 0 {
		query = query.Where("users.id IN (?)", us.DB.Model(&models.UserRole{}).Select("user_id").Where("role_id = ?", f.RoleId))
	}

	var adminSet map[uint]bool
	adminIds, err := AdminIds(us.DB)
	if err != nil {
		return nil, 0, err
	}
	adminSet = make(map[uint]bool, len(adminIds))
	for _, id := range adminIds {
		adminSet[id] = true
	}
	if f.Admin != nil {
		if *f.Admin {
			if len(adminIds) == 0 {
				query = query.Where("1 = 0")
			} else {
				query = query.Where("users.id IN ?", adminIds)
			}
		} else if len(adminIds) > 0 {
			query = query.Where("users.id NOT IN ?", adminIds)
		}
	}

	if f.LastLoginAfter != nil {
		query = query.Where("user_security.last_login_at >= ?", *f.LastLoginAfter)
	}
	if f.LastLoginBefore != nil {
		query = query.Where("user_security.last_login_at <= ?", *f.LastLoginBefore)
	}
	if f.NeverLoggedIn != nil {
		if *f.NeverLoggedIn {
			query = query.Where("user_security.last_login_at IS NULL")
		} else {
			query = query.Where("user_security.last_login_at IS NOT NULL")
		}
	}

	var total int64
	if err = query.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	direction := " ASC"
	if f.Desc {
		direction = " DESC"
	}
	order := column + direction
	if column != "users.id" {
		order += ", users.id ASC"
	}

	var users []*models.User
	err = query.Select("users.*").Order(order).
		Offset(int((f.Page - 1) * f.PageSize)).Limit(int(f.PageSize)).
		Find(&users).Error
	if err != nil {
		return nil, 0, err
	}

	views, err := us.detailViews(users, adminSet, t)
	return views, total, err
}

// GetDetails returns the detail view of one user.
func (us *User) GetDetails(user *models.User) (*models.UserDetailView, error) {
	adminIds, err := AdminIds(us.DB)
	if err != nil {
		return nil, err
	}
	adminSet := map[uint]bool{}
	for _, id := range adminIds {
		adminSet[id] = true
	}
	views, err := us.detailViews([]*models.User{user}, adminSet, now())
	if err != nil {
		return nil, err
	}
	return views[0], nil
}

func (us *User) detailViews(users []*models.User, adminSet map[uint]bool, t time.Time) ([]*models.UserDetailView, error) {
	ids := make([]uint, len(users))
	for k, v := range users {
		ids[k] = v.ID
	}

	secs, err := (&UserSecurity{DB: us.DB}).GetMany(ids)
	if err != nil {
		return nil, err
	}
	roles, err := (&Role{DB: us.DB}).RolesForUsers(ids)
	if err != nil {
		return nil, err
	}

	passkeys := map[uint]int64{}
	if len(ids) > 0 {
		type row struct {
			UserId uint
			Count  int64
		}
		var rows []row
		err = us.DB.Model(&models.WebauthnCredential{}).Select("user_id, count(*) as count").
			Where("user_id IN ?", ids).Group("user_id").Scan(&rows).Error
		if err != nil {
			return nil, err
		}
		for _, v := range rows {
			passkeys[v.UserId] = v.Count
		}
	}

	emails := make(map[uint]string, len(users))
	for _, u := range users {
		emails[u.ID] = u.Email
	}
	avatars, err := AvatarRefs(us.DB, emails)
	if err != nil {
		return nil, err
	}

	result := make([]*models.UserDetailView, len(users))
	for k, u := range users {
		v := models.NewUserDetailView(u, secs[u.ID], t)
		v.Admin = adminSet[u.ID]
		v.PasskeyCount = passkeys[u.ID]
		v.Avatar = avatars[u.ID]
		if r, ok := roles[u.ID]; ok {
			v.Roles = r
		}
		result[k] = v
	}
	return result, nil
}

// DeleteAllPasskeys removes every passkey of a user.
func (us *User) DeleteAllPasskeys(userId uint) error {
	return us.DB.Where("user_id = ?", userId).Delete(&models.WebauthnCredential{}).Error
}

// ServerAccess lists the servers a user has explicit permissions on, plus their global scopes.
func (us *User) ServerAccess(userId uint) (*models.UserServerAccessResponse, error) {
	ps := &Permission{DB: us.DB}
	all, err := ps.GetForUser(userId)
	if err != nil {
		return nil, err
	}

	resp := &models.UserServerAccessResponse{
		GlobalScopes: []*scopes.Scope{},
		Servers:      []*models.ServerAccessView{},
	}

	serverIds := make([]string, 0)
	byServer := map[string]*models.Permissions{}
	for _, p := range all {
		if p.ServerIdentifier == nil || *p.ServerIdentifier == "" {
			if p.Scopes != nil {
				resp.GlobalScopes = p.Scopes
			}
			continue
		}
		serverIds = append(serverIds, *p.ServerIdentifier)
		byServer[*p.ServerIdentifier] = p
	}
	resp.Admin = hasExact(resp.GlobalScopes, scopes.ScopeAdmin)
	resp.AllServers = resp.Admin || hasExact(resp.GlobalScopes, scopes.ScopeServerAdmin)

	if len(serverIds) == 0 {
		return resp, nil
	}
	var servers []*models.Server
	if err = us.DB.Preload("Node").Where("identifier IN ?", serverIds).Order("name").Find(&servers).Error; err != nil {
		return nil, err
	}
	for _, s := range servers {
		view := &models.ServerAccessView{
			ServerId:   s.Identifier,
			ServerName: s.Name,
			Scopes:     byServer[s.Identifier].Scopes,
		}
		if view.Scopes == nil {
			view.Scopes = []*scopes.Scope{}
		}
		//servers on the local node have no node_id; AfterFind fills in the local node then
		view.NodeId = s.Node.ID
		view.NodeName = s.Node.Name
		resp.Servers = append(resp.Servers, view)
	}
	return resp, nil
}

// hasExact reports whether list contains exactly scope (without the implications ContainsScope applies).
func hasExact(list []*scopes.Scope, scope *scopes.Scope) bool {
	for _, v := range list {
		if v.Is(scope) {
			return true
		}
	}
	return false
}
