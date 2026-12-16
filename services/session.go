package services

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	uuid "github.com/gofrs/uuid/v5"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
	"strings"
	"time"
)

type Session struct {
	DB *gorm.DB
}

func (ss *Session) CreateForUser(user *models.User) (string, error) {
	token, err := uuid.NewV4()
	if err != nil {
		return "", err
	}

	sessionToken := token.String()

	res, err := HashToken(sessionToken)
	if err != nil {
		return "", err
	}

	session := &models.Session{
		Token:          res,
		ExpirationTime: time.Now().Add(UserSessionLifetime()),
		UserId:         &user.ID,
	}

	err = ss.DB.Create(session).Error
	return sessionToken, err
}

// UserSessionLifetime is how long a browser login session stays valid (panel.security.sessionLifetime,
// in minutes, default 60 like upstream). Out of range values from a hand-edited config are clamped.
func UserSessionLifetime() time.Duration {
	minutes := config.SessionLifetimeMinutes.Value()
	if minutes < 15 {
		minutes = 15
	}
	if minutes > 43200 {
		minutes = 43200
	}
	return time.Duration(minutes) * time.Minute
}

func (ss *Session) CreateForClient(client *models.Client) (string, error) {
	token, err := uuid.NewV4()
	if err != nil {
		return "", err
	}

	sessionToken := token.String()

	res, err := HashToken(sessionToken)
	if err != nil {
		return "", err
	}

	session := &models.Session{
		Token:          res,
		ExpirationTime: time.Now().Add(time.Hour),
		ClientId:       &client.ID,
		UserId:         &client.UserId,
	}

	err = ss.DB.Create(session).Error
	return sessionToken, err
}

func (ss *Session) Validate(token string) (*models.Session, error) {
	hashed, err := HashToken(token)
	if err != nil {
		return nil, err
	}

	session := &models.Session{Token: hashed}
	query := ss.DB.Where("expiration_time > ?", time.Now())
	query = query.Where("user_id IS NOT NULL OR client_id IS NOT NULL")
	query = query.Where(session)

	//token is unique, so no ORDER BY is needed (First would add one)
	err = query.Take(session).Error
	if err != nil {
		return session, err
	}

	//This runs on every authenticated request. The associations are loaded by primary key, and only the ones
	//that are set, instead of through Preload, which is a lot more expensive for single rows. Like Preload, a
	//missing associated row leaves the association empty and is not an error.
	if session.UserId != nil {
		if err = ignoreNotFound(ss.DB.Where("id = ?", *session.UserId).Take(&session.User).Error); err != nil {
			return session, err
		}
	}
	if session.ClientId != nil {
		if err = ignoreNotFound(ss.DB.Where("id = ?", *session.ClientId).Take(&session.Client).Error); err != nil {
			return session, err
		}
	}
	if session.ServerIdentifier != nil {
		if err = ignoreNotFound(ss.DB.Where("identifier = ?", *session.ServerIdentifier).Take(&session.Server).Error); err != nil {
			return session, err
		}
	}

	return session, nil
}

func ignoreNotFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	return err
}

func (ss *Session) ValidateNode(token string) (*models.Node, error) {
	if token == "" {
		return nil, gorm.ErrRecordNotFound
	}
	if models.LocalNode != nil && models.LocalNode.Secret != "" &&
		subtle.ConstantTimeCompare([]byte(models.LocalNode.Secret), []byte(token)) == 1 {
		return models.LocalNode, nil
	}

	node := &models.Node{}
	err := ss.DB.Where("secret = ?", token).First(node).Error
	if err != nil {
		return nil, err
	}
	return node, nil
}

func (ss *Session) Expire(token string) error {
	hashed, err := HashToken(token)
	if err != nil {
		return err
	}

	session := &models.Session{Token: hashed}
	err = ss.DB.Where(session).Delete(session).Error
	if err == nil || errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	return err
}

func HashToken(source string) (result string, err error) {
	h := sha256.New()
	_, err = h.Write([]byte(source))
	if err != nil {
		return
	}
	bs := h.Sum(nil)
	builder := &strings.Builder{}
	_, err = hex.NewEncoder(builder).Write(bs)
	result = builder.String()
	return
}
