package services

import (
	"context"
	"errors"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// Fugu: access to a server shared for a limited time (docs/features/server-access.md). The permission set stays
// the usual upstream row; a fugu_server_access_expiries row next to it says when the panel removes it.

// ErrAccessExpiryInPast is returned when an expiry is not in the future.
var ErrAccessExpiryInPast = errors.New("the access must end in the future")

// ErrAccessExpiryTooLong is returned when an expiry is further away than MaxAccessDuration.
var ErrAccessExpiryTooLong = errors.New("time-limited access can last at most a year")

// MaxAccessDuration is the longest time-limited access; longer access is permanent access.
const MaxAccessDuration = 366 * 24 * time.Hour

// ServerAccess reads and changes when users lose their access to servers.
type ServerAccess struct {
	DB *gorm.DB
}

// SetExpiry makes the access of userId to serverId end at expiresAt, shared by createdBy. A nil expiresAt makes
// the access permanent again.
func (sa *ServerAccess) SetExpiry(serverId string, userId uint, expiresAt *time.Time, createdBy uint) error {
	if expiresAt == nil {
		return sa.ClearExpiry(serverId, userId)
	}
	now := time.Now()
	if !expiresAt.After(now) {
		return ErrAccessExpiryInPast
	}
	if expiresAt.Sub(now) > MaxAccessDuration {
		return ErrAccessExpiryTooLong
	}
	row := &models.ServerAccessExpiry{}
	err := sa.DB.Where("server_id = ? AND user_id = ?", serverId, userId).Limit(1).Find(row).Error
	if err != nil {
		return err
	}
	if row.ServerID == "" {
		row = &models.ServerAccessExpiry{ServerID: serverId, UserID: userId, CreatedBy: createdBy}
	}
	row.ExpiresAt = expiresAt.UTC()
	return sa.DB.Save(row).Error
}

// ClearExpiry makes the access of userId to serverId permanent (or forgets the expiry of removed access).
func (sa *ServerAccess) ClearExpiry(serverId string, userId uint) error {
	return sa.DB.Where("server_id = ? AND user_id = ?", serverId, userId).Delete(&models.ServerAccessExpiry{}).Error
}

// Expiries returns when each user's access to serverId ends, by user ID. Users with permanent access are absent.
func (sa *ServerAccess) Expiries(serverId string) (map[uint]time.Time, error) {
	var rows []models.ServerAccessExpiry
	if err := sa.DB.Where("server_id = ?", serverId).Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make(map[uint]time.Time, len(rows))
	for _, r := range rows {
		result[r.UserID] = r.ExpiresAt
	}
	return result, nil
}

// Expiry returns when the access of userId to serverId ends, or nil for permanent access.
func (sa *ServerAccess) Expiry(serverId string, userId uint) (*time.Time, error) {
	row := &models.ServerAccessExpiry{}
	if err := sa.DB.Where("server_id = ? AND user_id = ?", serverId, userId).Limit(1).Find(row).Error; err != nil {
		return nil, err
	}
	if row.ServerID == "" {
		return nil, nil
	}
	return &row.ExpiresAt, nil
}

// ExpiredAccess is one access the panel removed because its time was up.
type ExpiredAccess struct {
	ServerID   string
	ServerName string
	UserID     uint
	Email      string
	Username   string
}

// Expire removes every access whose time is up at now: the user's permission set for the server and the expiry
// row. Expiry rows whose permission set is already gone (access removed, server or user deleted, perhaps by an
// upstream panel) are dropped without a result. OAuth2 clients the user created for the server go too.
func (sa *ServerAccess) Expire(now time.Time) ([]ExpiredAccess, error) {
	var rows []models.ServerAccessExpiry
	if err := sa.DB.Where("expires_at <= ?", now.UTC()).Find(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]ExpiredAccess, 0, len(rows))
	for _, r := range rows {
		var removed int64
		err := sa.DB.Transaction(func(tx *gorm.DB) error {
			res := tx.Where("user_id = ? AND server_identifier = ?", r.UserID, r.ServerID).Delete(&models.Permissions{})
			if res.Error != nil {
				return res.Error
			}
			removed = res.RowsAffected
			// OAuth2 clients the user made for the server would otherwise keep working after the access ended
			clients := tx.Model(&models.Client{}).Select("id").Where("user_id = ? AND server_id = ?", r.UserID, r.ServerID)
			if err := tx.Where("client_id IN (?)", clients).Delete(&models.Permissions{}).Error; err != nil {
				return err
			}
			if err := tx.Where("user_id = ? AND server_id = ?", r.UserID, r.ServerID).Delete(&models.Client{}).Error; err != nil {
				return err
			}
			if err := tx.Where("server_id = ? AND user_id = ?", r.ServerID, r.UserID).Delete(&models.ServerUserLimit{}).Error; err != nil {
				return err
			}
			return tx.Where("server_id = ? AND user_id = ?", r.ServerID, r.UserID).Delete(&models.ServerAccessExpiry{}).Error
		})
		if err != nil {
			return result, err
		}
		if removed == 0 {
			continue
		}
		e := ExpiredAccess{ServerID: r.ServerID, UserID: r.UserID}
		user := &models.User{}
		if sa.DB.Where("id = ?", r.UserID).Limit(1).Find(user).Error == nil {
			e.Email, e.Username = user.Email, user.Username
		}
		server := &models.Server{}
		if sa.DB.Where("identifier = ?", r.ServerID).Limit(1).Find(server).Error == nil {
			e.ServerName = server.Name
		}
		result = append(result, e)
	}
	return result, nil
}

// AccessExpiryInterval is how often StartAccessExpiry looks for access whose time is up.
const AccessExpiryInterval = 30 * time.Second

// StartAccessExpiry removes access whose time is up every AccessExpiryInterval until ctx is done. onExpired is
// called for each removed access (audit log, email); it may be nil.
func StartAccessExpiry(ctx context.Context, db *gorm.DB, onExpired func(ExpiredAccess)) {
	go func() {
		ticker := time.NewTicker(AccessExpiryInterval)
		defer ticker.Stop()
		for {
			expired, err := (&ServerAccess{DB: db}).Expire(time.Now())
			if err != nil {
				logging.Error.Printf("removing expired server access: %s", err)
			}
			for _, e := range expired {
				logging.Info.Printf("access of %s to server %s ended", e.Email, e.ServerID)
				if onExpired != nil {
					onExpired(e)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
