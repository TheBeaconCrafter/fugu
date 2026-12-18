package api

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/servers"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// Fugu: per-user backup limits on a server (docs/features/server-access.md).

// backupSizeTimeout bounds asking a node for the size of one backup archive.
const backupSizeTimeout = 15 * time.Second

// applyBackupLimits stores the backup limits of a server user asked for in perms. Users can't change their own
// limits unless they are admins. It reports false after writing an error response.
func applyBackupLimits(c *gin.Context, sl *services.ServerLimits, serverId string, userId, actorId uint, perms *models.PermissionView, isAdmin bool) bool {
	if perms.MaxBackups == nil && perms.MaxBackupStorageMb == nil {
		return true
	}
	if userId == actorId && !isAdmin {
		response.HandleError(c, pufferpanel.ErrNoPermission, http.StatusForbidden)
		return false
	}
	err := sl.SetLimits(serverId, userId, perms.MaxBackups, perms.MaxBackupStorageMb)
	if errors.Is(err, services.ErrLimitNegative) {
		response.HandleError(c, pufferpanel.ErrFieldNotValid("maxBackups"), http.StatusBadRequest)
		return false
	}
	return !response.HandleError(c, err, http.StatusInternalServerError)
}

// backupActor is the user a backup request counts against: the signed-in user, or the owner of the API client.
func backupActor(c *gin.Context) *uint {
	if id := currentUserId(c); id != nil {
		return id
	}
	if v, ok := c.Get("client"); ok {
		if client, ok := v.(*models.Client); ok && client != nil && client.UserId != 0 {
			id := client.UserId
			return &id
		}
	}
	return nil
}

// checkBackupLimits writes an error response and reports false when the caller may not start another backup of
// the server under their backup limits.
func checkBackupLimits(c *gin.Context, db *gorm.DB, server *models.Server) bool {
	actor := backupActor(c)
	if actor == nil {
		return true
	}
	err := (&services.ServerLimits{DB: db}).CheckBackupAllowed(c.Request.Context(), server.Identifier, *actor, nodeBackupSize(db, server))
	var perr *pufferpanel.Error
	if errors.As(err, &perr) && (perr.Code == "ErrBackupUserLimitReached" || perr.Code == "ErrBackupStorageLimitReached") {
		response.HandleError(c, err, http.StatusBadRequest)
		return false
	}
	return !response.HandleError(c, err, http.StatusInternalServerError)
}

// recordBackupOwner records the caller as the maker of a backup (logged, not fatal: the backup exists).
func recordBackupOwner(c *gin.Context, db *gorm.DB, backup *models.Backup) {
	if actor := backupActor(c); actor != nil {
		_ = (&services.ServerLimits{DB: db}).RecordBackupOwner(backup, *actor)
	}
}

// nodeBackupSize asks the server's node how big a backup archive is, from the Content-Length of its download,
// without reading it. Archives the node no longer has count as 0.
func nodeBackupSize(db *gorm.DB, server *models.Server) services.BackupSize {
	ns := &services.Node{DB: db}
	return func(ctx context.Context, backup *models.Backup) (int64, error) {
		if server.Node.IsLocal() {
			// the local daemon answers in-process into a buffer: read the file's size instead of its download
			return localBackupSize(server.Identifier, backup.FileName)
		}
		ctx, cancel := context.WithTimeout(ctx, backupSizeTimeout)
		defer cancel()
		path := "/daemon/server/" + url.PathEscape(server.Identifier) + "/backup/download?fileName=" + url.QueryEscape(backup.FileName)
		res, err := ns.CallNodeContext(ctx, &server.Node, http.MethodGet, path, nil, nil)
		if err != nil {
			return 0, err
		}
		// cancel before closing: the body is never read, so the transfer stops here
		cancel()
		_ = res.Body.Close()
		if res.StatusCode != http.StatusOK || res.ContentLength < 0 {
			return 0, nil
		}
		return res.ContentLength, nil
	}
}

// localBackupSize is the size of a backup archive of a server on this panel's own daemon.
func localBackupSize(serverId, fileName string) (int64, error) {
	s := servers.GetFromCache(serverId)
	if s == nil {
		return 0, nil
	}
	data, err := s.GetBackupFile(fileName)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	_ = data.Contents.Close()
	return data.ContentLength, nil
}
