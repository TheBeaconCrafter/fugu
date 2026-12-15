package services

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newUsersDb(tb testing.TB) *gorm.DB {
	tb.Helper()
	dsn := "file:" + filepath.Join(tb.TempDir(), "users.db") + "?_foreign_keys=1&_journal_mode=WAL&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:                                   logger.Default.LogMode(logger.Silent),
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	require.NoError(tb, err)
	sqlDb, err := db.DB()
	require.NoError(tb, err)
	sqlDb.SetMaxOpenConns(1)
	tb.Cleanup(func() { _ = sqlDb.Close() })
	require.NoError(tb, db.AutoMigrate(
		&models.Node{}, &models.Server{}, &models.User{}, &models.Permissions{}, &models.Client{}, &models.Session{},
		&models.WebauthnCredential{}, &models.UserSetting{}, &models.UserAvatar{},
		&models.UserSecurity{}, &models.SessionInfo{}, &models.Role{}, &models.UserRole{}, &models.UserToken{}, &models.AuditLog{},
	))
	return db
}

func createTestUser(tb testing.TB, db *gorm.DB, name string, s ...*scopes.Scope) *models.User {
	tb.Helper()
	u := &models.User{Username: name, Email: name + "@example.com", HashedPassword: "x"}
	require.NoError(tb, db.Create(u).Error)
	if len(s) > 0 {
		require.NoError(tb, db.Create(&models.Permissions{UserId: &u.ID, Scopes: s}).Error)
	}
	return u
}

func withNow(t *testing.T, ts time.Time) {
	t.Helper()
	old := now
	now = func() time.Time { return ts }
	t.Cleanup(func() { now = old })
}

func TestCheckAdminRemoval_Table(t *testing.T) {
	cases := []struct {
		name    string
		active  []uint
		removed []uint
		wantErr bool
	}{
		{"no admins at all", nil, []uint{1}, false},
		{"only admin removed", []uint{1}, []uint{1}, true},
		{"one of two removed", []uint{1, 2}, []uint{1}, false},
		{"both removed", []uint{1, 2}, []uint{1, 2}, true},
		{"non admin removed", []uint{1}, []uint{5}, false},
		{"non admin and last admin removed", []uint{1}, []uint{5, 1}, true},
		{"nothing removed", []uint{1}, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkAdminRemoval(c.active, c.removed)
			if c.wantErr {
				assert.ErrorIs(t, err, pufferpanel.ErrLastAdmin)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestCheckAdminRemoval_IgnoresBlockedAdmins(t *testing.T) {
	db := newUsersDb(t)
	a := createTestUser(t, db, "admin-a", scopes.ScopeAdmin)
	b := createTestUser(t, db, "admin-b", scopes.ScopeLogin, scopes.ScopeAdmin)
	createTestUser(t, db, "plain", scopes.ScopeLogin)

	ids, err := AdminIds(db)
	require.NoError(t, err)
	assert.ElementsMatch(t, []uint{a.ID, b.ID}, ids)

	assert.NoError(t, CheckAdminRemoval(db, a.ID))

	//once b is suspended, a is the last active admin
	require.NoError(t, (&UserSecurity{DB: db}).SetStatus(b.ID, models.UserStatusSuspended, "", nil))
	assert.ErrorIs(t, CheckAdminRemoval(db, a.ID), pufferpanel.ErrLastAdmin)
	assert.NoError(t, CheckAdminRemoval(db, b.ID), "b is not active, removing it changes nothing")
}

func TestUserSecurity_StatusRules(t *testing.T) {
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	future := base.Add(time.Hour)
	past := base.Add(-time.Hour)
	cases := []struct {
		name          string
		sec           *models.UserSecurity
		wantStatus    string
		wantLoginErr  error
		blockSessions bool
	}{
		{"nil row", nil, models.UserStatusActive, nil, false},
		{"active", &models.UserSecurity{Status: models.UserStatusActive}, models.UserStatusActive, nil, false},
		{"suspended", &models.UserSecurity{Status: models.UserStatusSuspended}, models.UserStatusSuspended, pufferpanel.ErrAccountSuspended, true},
		{"manual lock", &models.UserSecurity{Status: models.UserStatusLocked}, models.UserStatusLocked, pufferpanel.ErrAccountLocked, true},
		{"auto lock running", &models.UserSecurity{Status: models.UserStatusLocked, LockedUntil: &future}, models.UserStatusLocked, pufferpanel.ErrAccountLocked, false},
		{"auto lock expired", &models.UserSecurity{Status: models.UserStatusLocked, LockedUntil: &past}, models.UserStatusActive, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.wantStatus, c.sec.EffectiveStatus(base))
			if c.sec == nil {
				return
			}
			err := LoginError(c.sec, base)
			if c.wantLoginErr == nil {
				assert.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, c.wantLoginErr)
			}
			assert.Equal(t, c.blockSessions, BlocksSessions(c.sec, base))
		})
	}
}

func TestUserSecurity_SuspendRevokesSessions(t *testing.T) {
	db := newUsersDb(t)
	u := createTestUser(t, db, "victim", scopes.ScopeLogin)
	ss := &Session{DB: db}
	_, err := ss.CreateForUserWithOrigin(u, SessionOrigin{Ip: "192.0.2.1", UserAgent: "test"})
	require.NoError(t, err)
	_, err = ss.CreateForUser(u)
	require.NoError(t, err)

	list, err := ss.ListForUser(u.ID, "")
	require.NoError(t, err)
	assert.Len(t, list, 2)

	secs := &UserSecurity{DB: db}
	require.NoError(t, secs.SetStatus(u.ID, models.UserStatusSuspended, "abuse", nil))
	assert.ErrorIs(t, secs.CheckLogin(u.ID), pufferpanel.ErrAccountSuspended)

	list, err = ss.ListForUser(u.ID, "")
	require.NoError(t, err)
	assert.Empty(t, list)

	sec, err := secs.Get(u.ID)
	require.NoError(t, err)
	assert.Equal(t, "abuse", sec.StatusReason)

	require.NoError(t, secs.SetStatus(u.ID, models.UserStatusActive, "ignored", nil))
	assert.NoError(t, secs.CheckLogin(u.ID))
	sec, err = secs.Get(u.ID)
	require.NoError(t, err)
	assert.Empty(t, sec.StatusReason)

	assert.ErrorIs(t, secs.SetStatus(u.ID, "bogus", "", nil), pufferpanel.ErrInvalidUserStatus)
}

func TestUserSecurity_AutomaticLockout(t *testing.T) {
	db := newUsersDb(t)
	u := createTestUser(t, db, "guessed", scopes.ScopeLogin)
	secs := &UserSecurity{DB: db}

	require.NoError(t, config.LockoutAttempts.Set(3, false))
	require.NoError(t, config.LockoutMinutes.Set(10, false))
	t.Cleanup(func() { _ = config.LockoutAttempts.Set(0, false) })

	start := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	withNow(t, start)

	for i := 1; i <= 2; i++ {
		locked, err := secs.RecordLoginFailure(u.ID)
		require.NoError(t, err)
		assert.False(t, locked, "attempt %d", i)
	}
	locked, err := secs.RecordLoginFailure(u.ID)
	require.NoError(t, err)
	assert.True(t, locked)
	assert.ErrorIs(t, secs.CheckLogin(u.ID), pufferpanel.ErrAccountLocked)

	sec, err := secs.Get(u.ID)
	require.NoError(t, err)
	assert.False(t, BlocksSessions(sec, start), "automatic lockouts keep existing sessions")

	//after the lockout the user can log in again, and a success clears the lock
	withNow(t, start.Add(11*time.Minute))
	assert.NoError(t, secs.CheckLogin(u.ID))
	require.NoError(t, secs.RecordLoginSuccess(u.ID, "198.51.100.7"))
	sec, err = secs.Get(u.ID)
	require.NoError(t, err)
	assert.Equal(t, models.UserStatusActive, sec.Status)
	assert.Nil(t, sec.LockedUntil)
	assert.Equal(t, "198.51.100.7", sec.LastLoginIp)
	require.NotNil(t, sec.LastLoginAt)
	assert.Equal(t, 0, sec.FailedLoginCount)
}

func TestUserSecurity_LockoutDisabledByDefault(t *testing.T) {
	db := newUsersDb(t)
	u := createTestUser(t, db, "relaxed", scopes.ScopeLogin)
	secs := &UserSecurity{DB: db}
	require.NoError(t, config.LockoutAttempts.Set(0, false))
	for i := 0; i < 20; i++ {
		locked, err := secs.RecordLoginFailure(u.ID)
		require.NoError(t, err)
		assert.False(t, locked)
	}
	assert.NoError(t, secs.CheckLogin(u.ID))
}

func TestParseScopes(t *testing.T) {
	cases := []struct {
		name    string
		in      []string
		want    []string
		wantErr bool
	}{
		{"empty", nil, []string{}, false},
		{"typo", []string{"login", "servers.create"}, nil, true},
		{"valid", []string{"login", " server.create ", "login"}, []string{"login", "server.create"}, false},
		{"unknown", []string{"login", "root"}, nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ParseScopes(c.in)
			if c.wantErr {
				var perr *pufferpanel.Error
				assert.True(t, errors.As(err, &perr))
				assert.Equal(t, "ErrUnknownScope", perr.Code)
				return
			}
			require.NoError(t, err)
			names := make([]string, len(got))
			for k, v := range got {
				names[k] = v.Value
			}
			assert.Equal(t, c.want, names)
		})
	}
}

func TestRole_CRUDAndAssignments(t *testing.T) {
	db := newUsersDb(t)
	rs := &Role{DB: db}
	u := createTestUser(t, db, "member", scopes.ScopeLogin)

	ops, err := rs.Create(&models.RoleRequest{Name: "Operators", Scopes: []string{"login", "nodes.view", "server.create"}})
	require.NoError(t, err)
	viewers, err := rs.Create(&models.RoleRequest{Name: "Viewers", Scopes: []string{"login", "nodes.view"}})
	require.NoError(t, err)

	_, err = rs.Create(&models.RoleRequest{Name: " Operators "})
	assert.ErrorIs(t, err, pufferpanel.ErrRoleExists)
	_, err = rs.Create(&models.RoleRequest{Name: ""})
	assert.Error(t, err)
	_, err = rs.Create(&models.RoleRequest{Name: "bad", Scopes: []string{"nope"}})
	assert.Error(t, err)

	got, err := rs.Get(ops.ID)
	require.NoError(t, err)
	assert.Len(t, got.Scopes, 3)

	roles, err := rs.GetMany([]uint{ops.ID, viewers.ID, ops.ID})
	require.NoError(t, err)
	assert.Len(t, roles, 2)
	_, err = rs.GetMany([]uint{ops.ID, 9999})
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

	expanded := ExpandScopes(roles)
	assert.Len(t, expanded, 3)

	require.NoError(t, rs.SetAssignments(u.ID, []uint{ops.ID, viewers.ID}, false))
	require.NoError(t, rs.SetAssignments(u.ID, []uint{ops.ID}, false), "assigning twice is a no-op")

	list, err := rs.List()
	require.NoError(t, err)
	require.Len(t, list, 2)
	for _, v := range list {
		assert.EqualValues(t, 1, v.UserCount, v.Name)
	}

	byUser, err := rs.RolesForUsers([]uint{u.ID})
	require.NoError(t, err)
	assert.Len(t, byUser[u.ID], 2)

	//only server.create is exclusive to Operators; login and nodes.view also come from Viewers
	exclusive, err := rs.RemoveAssignment(u.ID, ops.ID)
	require.NoError(t, err)
	require.Len(t, exclusive, 1)
	assert.Equal(t, "server.create", exclusive[0].Value)

	_, err = rs.RemoveAssignment(u.ID, ops.ID)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

	require.NoError(t, rs.Delete(viewers.ID))
	assert.ErrorIs(t, rs.Delete(viewers.ID), gorm.ErrRecordNotFound)
	byUser, err = rs.RolesForUsers([]uint{u.ID})
	require.NoError(t, err)
	assert.Empty(t, byUser[u.ID])
}

func TestUserToken_IssueConsume(t *testing.T) {
	db := newUsersDb(t)
	u := createTestUser(t, db, "forgetful")
	ts := &UserToken{DB: db}

	first, _, err := ts.Issue(u.ID, models.UserTokenPurposeReset, time.Hour, nil)
	require.NoError(t, err)
	second, tok, err := ts.Issue(u.ID, models.UserTokenPurposeReset, time.Hour, nil)
	require.NoError(t, err)
	assert.NotEqual(t, first, second)

	var stored models.UserToken
	require.NoError(t, db.First(&stored, tok.ID).Error)
	assert.NotEqual(t, second, stored.TokenHash, "only the hash is stored")

	_, err = ts.Peek(first)
	assert.ErrorIs(t, err, pufferpanel.ErrTokenInvalid, "issuing a new token invalidates older ones")

	peeked, err := ts.Peek(second)
	require.NoError(t, err)
	assert.Equal(t, u.ID, peeked.UserId)

	_, err = ts.Consume(second)
	require.NoError(t, err)
	_, err = ts.Consume(second)
	assert.ErrorIs(t, err, pufferpanel.ErrTokenInvalid, "tokens are single use")

	for _, bad := range []string{"", "nope", string(make([]byte, 200))} {
		_, err = ts.Peek(bad)
		assert.ErrorIs(t, err, pufferpanel.ErrTokenInvalid)
	}

	expiring, _, err := ts.Issue(u.ID, models.UserTokenPurposeInvite, time.Minute, nil)
	require.NoError(t, err)
	withNow(t, time.Now().Add(2*time.Minute))
	_, err = ts.Consume(expiring)
	assert.ErrorIs(t, err, pufferpanel.ErrTokenInvalid)

	require.NoError(t, ts.PruneExpired())
	var count int64
	require.NoError(t, db.Model(&models.UserToken{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestSession_ListAndRevoke(t *testing.T) {
	db := newUsersDb(t)
	u := createTestUser(t, db, "multi", scopes.ScopeLogin)
	other := createTestUser(t, db, "other", scopes.ScopeLogin)
	ss := &Session{DB: db}

	current, err := ss.CreateForUserWithOrigin(u, SessionOrigin{Ip: "192.0.2.10", UserAgent: "browser"})
	require.NoError(t, err)
	_, err = ss.CreateForUserWithOrigin(u, SessionOrigin{Ip: "192.0.2.11", UserAgent: "phone"})
	require.NoError(t, err)
	client := &models.Client{ClientId: "c1", Name: "ci", UserId: u.ID}
	require.NoError(t, db.Create(client).Error)
	_, err = ss.CreateForClientWithOrigin(client, SessionOrigin{Ip: "192.0.2.12"})
	require.NoError(t, err)
	_, err = ss.CreateForUser(other)
	require.NoError(t, err)

	list, err := ss.ListForUser(u.ID, current)
	require.NoError(t, err)
	require.Len(t, list, 3)
	currentCount := 0
	for _, v := range list {
		if v.Current {
			currentCount++
			assert.Equal(t, "192.0.2.10", v.Ip)
		}
		if v.ClientId != "" {
			assert.Equal(t, "ci", v.ClientName)
		}
	}
	assert.Equal(t, 1, currentCount)

	otherList, err := ss.ListForUser(other.ID, "")
	require.NoError(t, err)
	require.Len(t, otherList, 1)
	assert.ErrorIs(t, ss.RevokeForUser(u.ID, otherList[0].Id), gorm.ErrRecordNotFound, "cannot revoke another user's session")

	n, err := ss.RevokeAllForUser(u.ID, current)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)
	list, err = ss.ListForUser(u.ID, current)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.True(t, list[0].Current)

	require.NoError(t, DeleteClient(db, client))
	var count int64
	require.NoError(t, db.Model(&models.Client{}).Where("id = ?", client.ID).Count(&count).Error)
	assert.Zero(t, count)
}

func TestSearchDetails_FiltersAndSort(t *testing.T) {
	db := newUsersDb(t)
	admin := createTestUser(t, db, "zed_admin", scopes.ScopeAdmin)
	alice := createTestUser(t, db, "alice", scopes.ScopeLogin)
	bob := createTestUser(t, db, "bob%under", scopes.ScopeLogin)
	secs := &UserSecurity{DB: db}
	require.NoError(t, secs.SetStatus(bob.ID, models.UserStatusSuspended, "", nil))
	require.NoError(t, secs.RecordLoginSuccess(alice.ID, "192.0.2.1"))

	role, err := (&Role{DB: db}).Create(&models.RoleRequest{Name: "r", Scopes: []string{"login"}})
	require.NoError(t, err)
	require.NoError(t, (&Role{DB: db}).SetAssignments(alice.ID, []uint{role.ID}, false))

	yes, no := true, false
	cases := []struct {
		name string
		f    UserFilter
		want []uint
	}{
		{"all by id", UserFilter{}, []uint{admin.ID, alice.ID, bob.ID}},
		{"username desc", UserFilter{Sort: "username", Desc: true}, []uint{admin.ID, bob.ID, alice.ID}},
		{"query is literal", UserFilter{Query: "%"}, []uint{bob.ID}},
		{"query underscore is literal", UserFilter{Query: "d_a"}, []uint{admin.ID}},
		{"suspended", UserFilter{Status: models.UserStatusSuspended}, []uint{bob.ID}},
		{"active", UserFilter{Status: models.UserStatusActive}, []uint{admin.ID, alice.ID}},
		{"admins", UserFilter{Admin: &yes}, []uint{admin.ID}},
		{"non admins", UserFilter{Admin: &no}, []uint{alice.ID, bob.ID}},
		{"role", UserFilter{RoleId: role.ID}, []uint{alice.ID}},
		{"never logged in", UserFilter{NeverLoggedIn: &yes}, []uint{admin.ID, bob.ID}},
		{"logged in", UserFilter{NeverLoggedIn: &no}, []uint{alice.ID}},
	}
	us := &User{DB: db}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.f.PageSize = 50
			users, total, err := us.SearchDetails(c.f)
			require.NoError(t, err)
			ids := make([]uint, len(users))
			for k, v := range users {
				ids[k] = v.Id
			}
			assert.Equal(t, c.want, ids)
			assert.EqualValues(t, len(c.want), total)
		})
	}

	users, total, err := us.SearchDetails(UserFilter{Page: 2, PageSize: 2})
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	require.Len(t, users, 1)
	assert.Equal(t, bob.ID, users[0].Id)

	_, _, err = us.SearchDetails(UserFilter{Sort: "password"})
	assert.Error(t, err)

	details, err := us.GetDetails(alice)
	require.NoError(t, err)
	assert.Equal(t, "192.0.2.1", details.LastLoginIp)
	require.Len(t, details.Roles, 1)
	assert.Equal(t, "r", details.Roles[0].Name)
	assert.False(t, details.Admin)
}

func TestServerAccess(t *testing.T) {
	db := newUsersDb(t)
	node := &models.Node{Name: "n1", PublicHost: "192.0.2.1", PrivateHost: "192.0.2.1", PublicPort: 8080, PrivatePort: 8080, SFTPPort: 5657, Secret: "node-secret"}
	require.NoError(t, db.Create(node).Error)
	srv := &models.Server{Identifier: "SRV00001", Name: "survival", Type: "generic", NodeID: node.ID, Node: *node}
	require.NoError(t, db.Create(srv).Error)
	u := createTestUser(t, db, "player", scopes.ScopeLogin)
	require.NoError(t, db.Create(&models.Permissions{UserId: &u.ID, ServerIdentifier: &srv.Identifier, Scopes: []*scopes.Scope{scopes.ScopeServerConsole}}).Error)

	access, err := (&User{DB: db}).ServerAccess(u.ID)
	require.NoError(t, err)
	assert.False(t, access.Admin)
	assert.False(t, access.AllServers)
	require.Len(t, access.Servers, 1)
	assert.Equal(t, "survival", access.Servers[0].ServerName)
	assert.Equal(t, "n1", access.Servers[0].NodeName)

	nobody := createTestUser(t, db, "nobody")
	access, err = (&User{DB: db}).ServerAccess(nobody.ID)
	require.NoError(t, err)
	assert.NotNil(t, access.GlobalScopes)
	assert.NotNil(t, access.Servers)

	admin := createTestUser(t, db, "bossman", scopes.ScopeAdmin)
	access, err = (&User{DB: db}).ServerAccess(admin.ID)
	require.NoError(t, err)
	assert.True(t, access.Admin)
	assert.True(t, access.AllServers)
}

func TestAudit_SearchAndPrune(t *testing.T) {
	db := newUsersDb(t)
	base := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	actor := uint(7)
	entries := []*models.AuditLog{
		{CreatedAt: base.Add(-100 * 24 * time.Hour), Action: "user.delete", TargetType: "user", TargetId: "1", Success: true},
		{CreatedAt: base.Add(-time.Hour), Action: "user.suspend", TargetType: "user", TargetId: "2", ActorId: &actor, Success: true, Ip: "192.0.2.1"},
		{CreatedAt: base, Action: "auth.login.failed", TargetType: "user", TargetId: "2", Success: false},
		{CreatedAt: base, Action: "user_x", TargetType: "role", TargetId: "3", Success: true},
	}
	require.NoError(t, db.Create(entries).Error)

	as := &Audit{DB: db}
	f := false
	since := base.Add(-2 * time.Hour)
	cases := []struct {
		name string
		f    AuditFilter
		want int
	}{
		{"all", AuditFilter{}, 4},
		{"prefix", AuditFilter{Action: "user.*"}, 2},
		{"prefix is literal", AuditFilter{Action: "user_*"}, 1},
		{"exact", AuditFilter{Action: "user.suspend"}, 1},
		{"actor", AuditFilter{ActorId: &actor}, 1},
		{"target", AuditFilter{TargetType: "user", TargetId: "2"}, 2},
		{"failed", AuditFilter{Success: &f}, 1},
		{"since", AuditFilter{Since: &since}, 3},
		{"ip", AuditFilter{Ip: "192.0.2.1"}, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.f.PageSize = 50
			list, total, err := as.Search(c.f)
			require.NoError(t, err)
			assert.Len(t, list, c.want)
			assert.EqualValues(t, c.want, total)
		})
	}

	list, _, err := as.Search(AuditFilter{Desc: true, PageSize: 1})
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "user_x", list[0].Action, "newest first")

	actions, err := as.Actions()
	require.NoError(t, err)
	assert.Equal(t, []string{"auth.login.failed", "user.delete", "user.suspend", "user_x"}, actions)

	withNow(t, base)
	n, err := as.Prune(0)
	require.NoError(t, err)
	assert.Zero(t, n, "0 keeps everything")
	n, err = as.Prune(90)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
}

func TestDeleteUserData(t *testing.T) {
	db := newUsersDb(t)
	u := createTestUser(t, db, "leaving", scopes.ScopeLogin)
	require.NoError(t, (&UserSecurity{DB: db}).SetPasswordResetRequired(u.ID, true))
	_, _, err := (&UserToken{DB: db}).Issue(u.ID, models.UserTokenPurposeInvite, time.Hour, nil)
	require.NoError(t, err)
	require.NoError(t, db.Create(&models.UserRole{UserId: u.ID, RoleId: 1}).Error)

	require.NoError(t, DeleteUserData(db, u.ID))
	for _, m := range []interface{}{&models.UserSecurity{}, &models.UserToken{}, &models.UserRole{}} {
		var count int64
		require.NoError(t, db.Model(m).Where("user_id = ?", u.ID).Count(&count).Error)
		assert.Zero(t, count)
	}
}

func TestSession_CreateForUserWithOriginUsesSessionLifetime(t *testing.T) {
	db := newUsersDb(t)
	u := createTestUser(t, db, "lifetime", scopes.ScopeLogin)
	require.NoError(t, config.SessionLifetimeMinutes.Set(240, false))
	t.Cleanup(func() { _ = config.SessionLifetimeMinutes.Set(60, false) })

	ss := &Session{DB: db}
	_, err := ss.CreateForUserWithOrigin(u, SessionOrigin{Ip: "192.0.2.5", UserAgent: "test"})
	require.NoError(t, err)

	var session models.Session
	require.NoError(t, db.Where("user_id = ?", u.ID).First(&session).Error)
	remaining := time.Until(session.ExpirationTime)
	assert.Greater(t, remaining, 239*time.Minute)
	assert.LessOrEqual(t, remaining, 240*time.Minute)
}
