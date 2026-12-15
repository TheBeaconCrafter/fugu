package services

import (
	"errors"
	"time"

	uuid "github.com/gofrs/uuid/v5"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// SessionOrigin describes where a session is created from.
type SessionOrigin struct {
	Ip        string
	UserAgent string
}

func (o SessionOrigin) clean() SessionOrigin {
	if len(o.Ip) > 64 {
		o.Ip = o.Ip[:64]
	}
	if len(o.UserAgent) > 255 {
		o.UserAgent = o.UserAgent[:255]
	}
	return o
}

// CreateForUserWithOrigin is CreateForUser that also records where the session came from.
func (ss *Session) CreateForUserWithOrigin(user *models.User, origin SessionOrigin) (string, error) {
	return ss.createWithOrigin(&models.Session{UserId: &user.ID}, origin)
}

// CreateForClientWithOrigin is CreateForClient that also records where the session came from.
func (ss *Session) CreateForClientWithOrigin(client *models.Client, origin SessionOrigin) (string, error) {
	return ss.createWithOrigin(&models.Session{ClientId: &client.ID, UserId: &client.UserId}, origin)
}

func (ss *Session) createWithOrigin(session *models.Session, origin SessionOrigin) (string, error) {
	token, err := uuid.NewV4()
	if err != nil {
		return "", err
	}
	sessionToken := token.String()
	hashed, err := HashToken(sessionToken)
	if err != nil {
		return "", err
	}
	session.Token = hashed
	if session.ClientId == nil {
		session.ExpirationTime = time.Now().Add(UserSessionLifetime())
	} else {
		session.ExpirationTime = time.Now().Add(time.Hour)
	}
	origin = origin.clean()

	err = ss.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(session).Error; err != nil {
			return err
		}
		return tx.Create(&models.SessionInfo{
			SessionId: session.ID,
			UserId:    session.UserId,
			Ip:        origin.Ip,
			UserAgent: origin.UserAgent,
		}).Error
	})
	return sessionToken, err
}

// ListForUser returns the unexpired sessions of a user. currentToken (plain, may be empty) marks the caller's own.
func (ss *Session) ListForUser(userId uint, currentToken string) ([]*models.SessionView, error) {
	var sessions []*models.Session
	err := ss.DB.Where("user_id = ? AND expiration_time > ?", userId, time.Now()).Order("id desc").Find(&sessions).Error
	if err != nil {
		return nil, err
	}

	ids := make([]uint, 0, len(sessions))
	clientIds := make([]uint, 0)
	for _, v := range sessions {
		ids = append(ids, v.ID)
		if v.ClientId != nil {
			clientIds = append(clientIds, *v.ClientId)
		}
	}

	infos := map[uint]*models.SessionInfo{}
	if len(ids) > 0 {
		var rows []*models.SessionInfo
		if err = ss.DB.Where("session_id IN ?", ids).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, v := range rows {
			infos[v.SessionId] = v
		}
	}

	clients := map[uint]*models.Client{}
	if len(clientIds) > 0 {
		var rows []*models.Client
		if err = ss.DB.Where("id IN ?", clientIds).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, v := range rows {
			clients[v.ID] = v
		}
	}

	var currentHash string
	if currentToken != "" {
		currentHash, _ = HashToken(currentToken)
	}

	result := make([]*models.SessionView, 0, len(sessions))
	for _, v := range sessions {
		view := &models.SessionView{
			Id:        v.ID,
			ExpiresAt: v.ExpirationTime,
			Current:   currentHash != "" && v.Token == currentHash,
		}
		if info, ok := infos[v.ID]; ok {
			created := info.CreatedAt
			view.CreatedAt = &created
			view.Ip = info.Ip
			view.UserAgent = info.UserAgent
		}
		if v.ClientId != nil {
			if c, ok := clients[*v.ClientId]; ok {
				view.ClientId = c.ClientId
				view.ClientName = c.Name
			}
		}
		result = append(result, view)
	}
	return result, nil
}

// RevokeForUser deletes one session of a user. It returns gorm.ErrRecordNotFound if the user has no such session.
func (ss *Session) RevokeForUser(userId, sessionId uint) error {
	return ss.DB.Transaction(func(tx *gorm.DB) error {
		res := tx.Where("id = ? AND user_id = ?", sessionId, userId).Delete(&models.Session{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return tx.Where("session_id = ?", sessionId).Delete(&models.SessionInfo{}).Error
	})
}

// RevokeAllForUser deletes every session of a user except the one of exceptToken (plain, may be empty).
func (ss *Session) RevokeAllForUser(userId uint, exceptToken string) (int64, error) {
	var count int64
	err := ss.DB.Transaction(func(tx *gorm.DB) error {
		query := tx.Model(&models.Session{}).Where("user_id = ?", userId)
		if exceptToken != "" {
			hashed, err := HashToken(exceptToken)
			if err != nil {
				return err
			}
			query = query.Where("token <> ?", hashed)
		}
		var ids []uint
		if err := query.Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		res := tx.Where("id IN ?", ids).Delete(&models.Session{})
		if res.Error != nil {
			return res.Error
		}
		count = res.RowsAffected
		return tx.Where("session_id IN ?", ids).Delete(&models.SessionInfo{}).Error
	})
	return count, err
}

// RevokeForClient deletes every session issued to an OAuth2 client (by its database ID).
func (ss *Session) RevokeForClient(clientDbId uint) error {
	return ss.DB.Transaction(func(tx *gorm.DB) error {
		var ids []uint
		if err := tx.Model(&models.Session{}).Where("client_id = ?", clientDbId).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		if err := tx.Where("id IN ?", ids).Delete(&models.Session{}).Error; err != nil {
			return err
		}
		return tx.Where("session_id IN ?", ids).Delete(&models.SessionInfo{}).Error
	})
}

// PruneExpired deletes expired sessions and orphaned session details.
func (ss *Session) PruneExpired() error {
	if err := ss.DB.Where("expiration_time <= ?", time.Now()).Delete(&models.Session{}).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return ss.DB.Where("session_id NOT IN (?)", ss.DB.Model(&models.Session{}).Select("id")).Delete(&models.SessionInfo{}).Error
}

// DeleteClient removes an OAuth2 client together with its permissions and every token issued to it.
func DeleteClient(db *gorm.DB, client *models.Client) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := (&Session{DB: tx}).RevokeForClient(client.ID); err != nil {
			return err
		}
		if err := tx.Where("client_id = ?", client.ID).Delete(&models.Permissions{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", client.ID).Delete(&models.Client{}).Error
	})
}
