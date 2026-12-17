package api

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// applyAccessExpiry stores the end of a server user's access asked for in perms (Fugu, docs/features/server-access.md).
// Someone whose own access to the server ends can't give access that outlasts theirs: new access ends with theirs
// at the latest, and asking for permanent access is refused. Admins have no such limit. It reports false after
// writing an error response.
func applyAccessExpiry(c *gin.Context, sa *services.ServerAccess, serverId string, userId, actorId uint, perms *models.PermissionView, firstTimeAccess, isAdmin bool) bool {
	expiresAt := perms.ExpiresAt
	if !isAdmin {
		own, err := sa.Expiry(serverId, actorId)
		if response.HandleError(c, err, http.StatusInternalServerError) {
			return false
		}
		if own != nil {
			if perms.Permanent {
				response.HandleError(c, pufferpanel.ErrNoPermission, http.StatusForbidden)
				return false
			}
			if (expiresAt == nil && firstTimeAccess) || (expiresAt != nil && expiresAt.After(*own)) {
				expiresAt = own
			}
		}
	}

	var err error
	switch {
	case perms.Permanent:
		err = sa.ClearExpiry(serverId, userId)
	case expiresAt != nil:
		err = sa.SetExpiry(serverId, userId, expiresAt, actorId)
	case firstTimeAccess:
		//a stale end left by an upstream panel removing the access must not end the new access
		err = sa.ClearExpiry(serverId, userId)
	}
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, services.ErrAccessExpiryInPast) || errors.Is(err, services.ErrAccessExpiryTooLong) {
			status = http.StatusBadRequest
		}
		response.HandleError(c, err, status)
		return false
	}
	return true
}

// addTemporaryViews sets Temporary on the servers the Minecraft network screen tears down automatically, with
// one query for the whole list. Nothing is marked while the network screen is disabled, since its ticker then
// tears nothing down. A failing query leaves the servers unmarked rather than failing the request.
func addTemporaryViews(db *gorm.DB, servers []*models.ServerView) {
	if db == nil || len(servers) == 0 || !config.NetworkEnabled.Value() {
		return
	}
	ids := make([]string, 0, len(servers))
	for _, s := range servers {
		if s != nil {
			ids = append(ids, s.Identifier)
		}
	}
	var rows []models.NetworkMember
	err := db.Where("server_id IN ? AND created_by_network = ? AND (temporary_until IS NOT NULL OR teardown_when_empty_minutes > 0)", ids, true).
		Find(&rows).Error
	if err != nil {
		logging.Error.Printf("marking temporary servers: %s", err)
		return
	}
	byId := make(map[string]*models.ServerTemporaryView, len(rows))
	for _, r := range rows {
		byId[r.ServerID] = &models.ServerTemporaryView{ExpiresAt: r.TemporaryUntil, EmptyMinutes: r.TeardownWhenEmptyMinutes, Paused: r.TeardownPaused}
	}
	for _, s := range servers {
		if s != nil {
			s.Temporary = byId[s.Identifier]
		}
	}
}
