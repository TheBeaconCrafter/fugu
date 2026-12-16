package services

import (
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type sessionFixture struct {
	*permissionFixture
	ss     *Session
	client *models.Client
}

func newSessionFixture(tb testing.TB) *sessionFixture {
	tb.Helper()
	f := &sessionFixture{permissionFixture: newPermissionFixture(tb)}
	require.NoError(tb, f.db.AutoMigrate(&models.Session{}))
	f.ss = &Session{DB: f.db}
	f.client = &models.Client{ClientId: "client", UserId: f.user.ID, HashedClientSecret: "x", Name: "a client"}
	require.NoError(tb, f.db.Create(f.client).Error)
	return f
}

// countQueries counts the SELECT statements run while fn executes.
func countQueries(tb testing.TB, db *gorm.DB, fn func()) int {
	tb.Helper()
	count := 0
	name := "test:count_queries"
	require.NoError(tb, db.Callback().Query().After("gorm:query").Register(name, func(*gorm.DB) { count++ }))
	defer func() { _ = db.Callback().Query().Remove(name) }()
	fn()
	return count
}

func TestSession_Validate(t *testing.T) {
	f := newSessionFixture(t)

	t.Run("user session", func(t *testing.T) {
		token, err := f.ss.CreateForUser(f.user)
		require.NoError(t, err)

		var sess *models.Session
		queries := countQueries(t, f.db, func() {
			sess, err = f.ss.Validate(token)
		})
		require.NoError(t, err)
		require.NotNil(t, sess.UserId)
		assert.Equal(t, f.user.ID, *sess.UserId)
		assert.Equal(t, f.user.ID, sess.User.ID)
		assert.Equal(t, f.user.Username, sess.User.Username)
		assert.Equal(t, f.user.Email, sess.User.Email)
		assert.Nil(t, sess.ClientId)
		assert.Zero(t, sess.Client.ID)
		assert.Equal(t, 2, queries, "session and user")
	})

	t.Run("client session", func(t *testing.T) {
		token, err := f.ss.CreateForClient(f.client)
		require.NoError(t, err)

		var sess *models.Session
		queries := countQueries(t, f.db, func() {
			sess, err = f.ss.Validate(token)
		})
		require.NoError(t, err)
		require.NotNil(t, sess.ClientId)
		assert.Equal(t, f.client.ID, sess.Client.ID)
		assert.Equal(t, "client", sess.Client.ClientId)
		assert.Equal(t, f.user.ID, sess.User.ID)
		assert.Equal(t, f.user.Username, sess.User.Username)
		assert.Equal(t, 3, queries, "session, client and user")
	})

	t.Run("server session", func(t *testing.T) {
		token := "server-token"
		hashed, err := HashToken(token)
		require.NoError(t, err)
		require.NoError(t, f.db.Create(&models.Session{Token: hashed, ExpirationTime: time.Now().Add(time.Hour), UserId: &f.user.ID, ServerIdentifier: &f.server.Identifier}).Error)

		sess, err := f.ss.Validate(token)
		require.NoError(t, err)
		assert.Equal(t, f.user.ID, sess.User.ID)
		assert.Equal(t, f.server.Identifier, sess.Server.Identifier)
		assert.Equal(t, f.server.Name, sess.Server.Name)
	})

	t.Run("session of a deleted user still validates", func(t *testing.T) {
		//same as the preloads did: a missing association is left empty, it is not an error
		token := "orphan-token"
		hashed, err := HashToken(token)
		require.NoError(t, err)
		missing := uint(9999)
		require.NoError(t, f.db.Create(&models.Session{Token: hashed, ExpirationTime: time.Now().Add(time.Hour), UserId: &missing}).Error)

		sess, err := f.ss.Validate(token)
		require.NoError(t, err)
		assert.Zero(t, sess.User.ID)
	})

	t.Run("expired session", func(t *testing.T) {
		token := "expired-token"
		hashed, err := HashToken(token)
		require.NoError(t, err)
		require.NoError(t, f.db.Create(&models.Session{Token: hashed, ExpirationTime: time.Now().Add(-time.Minute), UserId: &f.user.ID}).Error)

		_, err = f.ss.Validate(token)
		assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	})

	t.Run("session without owner", func(t *testing.T) {
		token := "ownerless-token"
		hashed, err := HashToken(token)
		require.NoError(t, err)
		require.NoError(t, f.db.Create(&models.Session{Token: hashed, ExpirationTime: time.Now().Add(time.Hour)}).Error)

		_, err = f.ss.Validate(token)
		assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	})

	t.Run("unknown token", func(t *testing.T) {
		_, err := f.ss.Validate("does-not-exist")
		assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	})

	t.Run("expired token", func(t *testing.T) {
		token, err := f.ss.CreateForUser(f.user)
		require.NoError(t, err)
		require.NoError(t, f.ss.Expire(token))
		_, err = f.ss.Validate(token)
		assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	})
}

func TestSession_ValidateNode(t *testing.T) {
	f := newSessionFixture(t)
	require.NoError(t, f.db.AutoMigrate(&models.Node{}))
	remote := &models.Node{Name: "remote1", PublicHost: "10.0.0.1", PrivateHost: "10.0.0.1", PublicPort: 8080, PrivatePort: 8080, SFTPPort: 5657, Secret: "super-secret-node-token"}
	require.NoError(t, f.db.Create(remote).Error)

	// Empty token must NEVER match any node (even with remote nodes in DB)
	_, err := f.ss.ValidateNode("")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

	// Wrong token rejected
	_, err = f.ss.ValidateNode("wrong")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

	// Valid remote token matches
	got, err := f.ss.ValidateNode("super-secret-node-token")
	require.NoError(t, err)
	assert.Equal(t, remote.ID, got.ID)
}

// BenchmarkSessionValidate is the session lookup the auth middleware runs on every authenticated request.
func BenchmarkSessionValidate(b *testing.B) {
	f := newSessionFixture(b)
	userToken, err := f.ss.CreateForUser(f.user)
	require.NoError(b, err)
	clientToken, err := f.ss.CreateForClient(f.client)
	require.NoError(b, err)

	for _, c := range []struct{ name, token string }{{"user", userToken}, {"client", clientToken}} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := f.ss.Validate(c.token); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
