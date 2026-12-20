package services

import (
	"errors"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"golang.org/x/crypto/ssh"
	"gorm.io/gorm"
	"strings"
)

type DatabaseSFTPAuthorization struct {
}

func (s *DatabaseSFTPAuthorization) Validate(username, password string) (perms *ssh.Permissions, err error) {
	parts := strings.Split(username, "#")
	if len(parts) != 2 {
		return nil, errors.New("incorrect username or password")
	}

	email := parts[0]
	serverId := parts[1]

	db, err := database.GetConnection()
	if err != nil {
		return nil, pufferpanel.ErrDatabaseNotAvailable
	}

	us := &User{DB: db}
	user, err := us.GetByEmail(email)
	if user == nil || err != nil || !us.IsValidCredentials(user, password) {
		return nil, errors.New("incorrect username or password")
	}

	if (&UserSecurity{DB: db}).CheckLogin(user.ID) != nil {
		return nil, errors.New("incorrect username or password")
	}

	// Fugu: no file changes while the server is moved, and no access to the copy a move left on this node
	// (docs/features/server-move.md)
	if IsServerMoving(serverId) || isOldCopyHere(db, serverId) {
		return nil, errors.New("incorrect username or password")
	}

	ss := &Permission{DB: db}
	allowed, err := ss.HasPermission(user.ID, serverId, scopes.ScopeServerSftp)
	if err != nil || !allowed {
		return nil, errors.New("incorrect username or password")
	}

	perms = &ssh.Permissions{}
	perms.Extensions = make(map[string]string)
	perms.Extensions["server_id"] = serverId
	return perms, nil
}

// isOldCopyHere reports whether the panel's own node only holds the copy a move left behind: the server runs from
// another node now.
func isOldCopyHere(db *gorm.DB, serverId string) bool {
	old, err := (&ServerMoves{DB: db}).OldCopyOn(serverId, models.LocalNode.ID)
	if err != nil || old == nil {
		return err != nil
	}
	server, err := (&Server{DB: db}).Get(serverId)
	return err != nil || NodeIDOf(server) != models.LocalNode.ID
}
