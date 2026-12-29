package services

import (
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWebAuthnRelyingParty(t *testing.T) {
	old := config.MasterUrl.Value()
	t.Cleanup(func() { _ = config.MasterUrl.Set(old, false) })

	cases := []struct {
		url, want string
		wantErr   bool
	}{
		{url: "https://panel.example.com", want: "panel.example.com"},
		{url: "https://panel.example.com/", want: "panel.example.com"},
		{url: "https://panel.example.com:8443", want: "panel.example.com"},
		{url: "http://localhost:8080", want: "localhost"},
		{url: "panel.example.com", wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.url, func(t *testing.T) {
			require.NoError(t, config.MasterUrl.Set(c.url, false))
			w, err := (&User{}).webAuthn()
			if c.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.want, w.Config.RPID)
		})
	}
}

func TestDeletePasskey_ReportsDatabaseErrors(t *testing.T) {
	db := newUsersDb(t)
	require.NoError(t, db.Migrator().DropTable(&models.WebauthnCredential{}))
	assert.Error(t, (&User{DB: db}).DeletePasskey(1, "key1"))
}
