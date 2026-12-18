package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServerUserBackupLimits(t *testing.T) {
	f := newAccessFixture(t)
	view := []string{"server.view", "server.backup.view", "server.backup.create"}

	// an admin invites the guest with a limit of 2 backups and 500 MB
	w := f.call(t, f.admin, http.MethodPut, f.guest.Email, map[string]any{"scopes": view, "maxBackups": 2, "maxBackupStorageMb": 500}, editServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	u := f.users(t)
	assert.Equal(t, 2, u[f.guest.Email].MaxBackups)
	assert.Equal(t, int64(500), u[f.guest.Email].MaxBackupStorageMb)
	assert.Zero(t, u[f.owner.Email].MaxBackups, "users without limits have none")

	// changing scopes keeps the limits; the server's owner may change them
	w = f.call(t, f.owner, http.MethodPut, f.guest.Email, map[string]any{"scopes": view}, editServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.Equal(t, 2, f.users(t)[f.guest.Email].MaxBackups)
	w = f.call(t, f.owner, http.MethodPut, f.guest.Email, map[string]any{"scopes": view, "maxBackups": 3}, editServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	u = f.users(t)
	assert.Equal(t, 3, u[f.guest.Email].MaxBackups)
	assert.Equal(t, int64(500), u[f.guest.Email].MaxBackupStorageMb, "a field left out keeps its limit")

	// 0 removes a limit, negative limits are refused
	w = f.call(t, f.owner, http.MethodPut, f.guest.Email, map[string]any{"scopes": view, "maxBackupStorageMb": 0}, editServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.Zero(t, f.users(t)[f.guest.Email].MaxBackupStorageMb)
	w = f.call(t, f.owner, http.MethodPut, f.guest.Email, map[string]any{"scopes": view, "maxBackups": -1}, editServerUser)
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

	// nobody but an admin changes their own limits
	w = f.call(t, f.owner, http.MethodPut, f.owner.Email, map[string]any{"scopes": view, "maxBackups": 0}, editServerUser)
	assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())

	// removing the user removes the limits
	w = f.call(t, f.owner, http.MethodDelete, f.guest.Email, nil, removeServerUser)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	l, err := (&services.ServerLimits{DB: f.db}).Limit("S1", f.guest.ID)
	require.NoError(t, err)
	assert.Zero(t, l.MaxBackups)
}

func TestBackupRefusedAtTheUserLimit(t *testing.T) {
	f := newAccessFixture(t)
	sl := &services.ServerLimits{DB: f.db}
	max := 1
	require.NoError(t, sl.SetLimits("S1", f.guest.ID, &max, nil))
	b := &models.Backup{Name: "mine", FileName: "a.tar.gz", ServerID: "S1"}
	require.NoError(t, f.db.Create(b).Error)
	require.NoError(t, sl.RecordBackupOwner(b, f.guest.ID))

	w := f.call(t, f.guest, http.MethodPost, "", nil, runServerBackup)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), w.Body.String())
	assert.Equal(t, "ErrBackupUserLimitReached", body.Error.Code)

	// the legacy create route checks before calling the node
	c := f.call(t, f.guest, http.MethodPost, "", nil, func(c *gin.Context) {
		c.Request.URL.RawQuery = "name=x"
		createBackup(c)
	})
	assert.Equal(t, http.StatusBadRequest, c.Code, c.Body.String())
	assert.Contains(t, c.Body.String(), "ErrBackupUserLimitReached")
}
