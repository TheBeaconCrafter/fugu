package tests

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/pufferpanel/pufferpanel/v3/web/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// noDNS answers every lookup with "no such host".
type noDNS struct{}

func (noDNS) LookupHost(context.Context, string) ([]string, error) { return nil, &netError{} }

type netError struct{}

func (*netError) Error() string { return "no such host" }

// TestNetworkNodeAddressesAPI covers GET /api/network/nodes and PUT /api/network/nodes/:id/addresses.
func TestNetworkNodeAddressesAPI(t *testing.T) {
	admin, err := createSessionAdmin()
	require.NoError(t, err)
	db, err := database.GetConnection()
	require.NoError(t, err)
	user, err := createSession(db, loginNoAdminWithServersUser)
	require.NoError(t, err)

	fakes := networktest.NewEnv(t)
	runner := network.NewRunner(&network.Env{DB: db, Files: fakes.Files, Servers: fakes.Servers}, func() int { return 1 })
	prevRunner, prevInv, prevLocal, prevRes := api.NetworkRunner, network.BuildInventory, network.LocalAddresses, network.HostResolver
	api.NetworkRunner = func(*gorm.DB) *network.Runner { return runner }
	network.BuildInventory = func(context.Context, *network.Env) (*network.Inventory, error) { return &network.Inventory{}, nil }
	network.LocalAddresses = func() []string { return []string{"198.51.100.1", "10.66.66.1"} }
	network.HostResolver = noDNS{}
	network.InvalidateInventory()
	_ = config.NetworkEnabled.Set(true, false)
	t.Cleanup(func() {
		runner.Stop()
		api.NetworkRunner, network.BuildInventory, network.LocalAddresses, network.HostResolver = prevRunner, prevInv, prevLocal, prevRes
		_ = config.NetworkEnabled.Set(false, false)
		db.Where("1 = 1").Delete(&models.NetworkNodeAddress{})
		network.InvalidateInventory()
	})

	t.Run("NeedsScopes", func(t *testing.T) {
		assert.Equal(t, http.StatusForbidden, CallAPI("GET", "/api/network/nodes", nil, user).Code)
		assert.Equal(t, http.StatusForbidden, CallAPI("PUT", "/api/network/nodes/0/addresses", map[string]any{"addresses": []string{}}, user).Code)
	})

	t.Run("PutAndList", func(t *testing.T) {
		res := CallAPI("PUT", "/api/network/nodes/0/addresses", map[string]any{"addresses": []string{" WG.example.org ", "10.66.66.1", "wg.example.org"}}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var v network.NodeAddressView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &v))
		assert.Equal(t, uint(0), v.NodeID)
		assert.True(t, v.Local)
		assert.Equal(t, []string{"wg.example.org", "10.66.66.1"}, v.Addresses)

		res = CallAPI("GET", "/api/network/nodes", nil, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var list []network.NodeAddressView
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &list))
		var local *network.NodeAddressView
		for i := range list {
			if list[i].NodeID == 0 {
				local = &list[i]
			}
		}
		require.NotNil(t, local)
		assert.Equal(t, []string{"wg.example.org", "10.66.66.1"}, local.Addresses)
		assert.Contains(t, local.Known, network.KnownAddress{Address: "198.51.100.1", Source: network.AddrSourceInterface})
		assert.Contains(t, local.Known, network.KnownAddress{Address: "wg.example.org", Source: network.AddrSourceExtra})
		assert.NotNil(t, local.Routes)

		res = CallAPI("PUT", "/api/network/nodes/0/addresses", map[string]any{"addresses": []string{}}, admin)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var count int64
		db.Model(&models.NetworkNodeAddress{}).Count(&count)
		assert.Zero(t, count)
	})

	t.Run("Invalid", func(t *testing.T) {
		for _, body := range []map[string]any{
			{"addresses": []string{"10.0.0.1:25565"}},
			{"addresses": []string{"127.0.0.1"}},
			{"addresses": "x"},
		} {
			res := CallAPI("PUT", "/api/network/nodes/0/addresses", body, admin)
			assert.Equal(t, http.StatusBadRequest, res.Code, res.Body.String())
		}
		assert.Equal(t, http.StatusBadRequest, CallAPI("PUT", "/api/network/nodes/x/addresses", map[string]any{"addresses": []string{}}, admin).Code)
		assert.Equal(t, http.StatusNotFound, CallAPI("PUT", "/api/network/nodes/999/addresses", map[string]any{"addresses": []string{}}, admin).Code)
	})
}
