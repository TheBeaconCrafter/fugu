package network_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func memberIDs(inv *network.Inventory) []string {
	var out []string
	for _, m := range inv.Members {
		out = append(out, m.ServerID)
	}
	return out
}

func warningsMention(inv *network.Inventory, id string) []string {
	var out []string
	for _, w := range inv.Warnings {
		for _, s := range w.Servers {
			if s == id {
				out = append(out, w.Kind)
			}
		}
	}
	return out
}

func TestExcludedBackendDisappears(t *testing.T) {
	env := networkFixture(t)
	ctx := context.Background()
	spec, _ := json.Marshal(network.GroupSpec{Servers: []string{"surv0001"}, Match: &network.Match{Software: []string{"paper"}}})
	require.NoError(t, env.DB.Create(&models.NetworkGroup{Name: "paper", RawSpec: string(spec)}).Error)
	require.NoError(t, env.DB.Create(&models.NetworkMember{ServerID: "surv0001", Notes: "keep me", ProxyName: "survival"}).Error)

	inv, err := network.BuildInventory(ctx, env.Env)
	require.NoError(t, err)
	require.Contains(t, memberIDs(inv), "surv0001")
	require.Contains(t, warningsMention(inv, "surv0001"), "plugin-drift", "LuckPerms 5.4.100 vs 5.4.102")

	require.NoError(t, network.SetExcluded(ctx, env.Env, "surv0001", true))
	inv, err = network.BuildInventory(ctx, env.Env)
	require.NoError(t, err)

	assert.NotContains(t, memberIDs(inv), "surv0001")
	assert.Empty(t, warningsMention(inv, "surv0001"))
	assert.Nil(t, inv.Detections["surv0001"], "excluded servers are not detected")
	assert.True(t, inv.Excluded["surv0001"])
	assert.NotNil(t, inv.Servers["surv0001"], "the server record stays for port checks")
	for _, g := range inv.Groups {
		assert.NotContains(t, g.Members, "surv0001", g.Name)
	}
	for _, e := range inv.Externals {
		assert.NotEqual(t, "survival", e.Name, "an excluded backend is no external server")
	}
	require.Len(t, inv.Proxies, 1)
	for _, e := range inv.Proxies[0].Servers {
		if e.Name == "survival" {
			assert.Equal(t, "surv0001", e.ServerID)
			assert.True(t, e.Excluded)
		} else {
			assert.False(t, e.Excluded, e.Name)
		}
	}

	ids, missing := network.Selector{Servers: []string{"surv0001"}}.Resolve(inv.Members, inv.GroupSpecs)
	assert.Empty(t, ids)
	assert.Equal(t, []string{"surv0001"}, missing, "actions refuse excluded servers")
	ids, _ = network.Selector{Match: &network.Match{Software: []string{"paper"}}}.Resolve(inv.Members, inv.GroupSpecs)
	assert.NotContains(t, ids, "surv0001")

	_, err = network.PlanFor(ctx, env.Env, "plugin-remove", json.RawMessage(`{"selector":{"servers":["surv0001"]},"plugin":"luckperms"}`))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown servers")

	list, err := network.ListExcluded(ctx, env.Env)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, network.ExcludedServer{ServerID: "surv0001", Name: "Survival", NodeID: 2, NodeName: "EU", Type: "minecraft-java", Notes: "keep me"}, list[0])

	// including it again restores everything, member settings included
	require.NoError(t, network.SetExcluded(ctx, env.Env, "surv0001", false))
	inv, err = network.BuildInventory(ctx, env.Env)
	require.NoError(t, err)
	m := inv.Member("surv0001")
	require.NotNil(t, m)
	assert.Equal(t, "keep me", m.Notes)
	assert.Contains(t, m.Groups, "paper")
	list, err = network.ListExcluded(ctx, env.Env)
	require.NoError(t, err)
	assert.Empty(t, list)
}

func TestExcludedProxyIsIgnored(t *testing.T) {
	env := networkFixture(t)
	ctx := context.Background()
	require.NoError(t, network.SetExcluded(ctx, env.Env, "proxy001", true))
	inv, err := network.BuildInventory(ctx, env.Env)
	require.NoError(t, err)

	assert.Empty(t, inv.Proxies)
	assert.Empty(t, inv.Externals, "the excluded proxy's server list is not read")
	assert.Empty(t, inv.Guards)
	assert.NotContains(t, memberIDs(inv), "proxy001")
	lobby := inv.Member("lobby001")
	require.NotNil(t, lobby)
	assert.Empty(t, lobby.OnProxies)
	assert.Equal(t, network.RoleStandalone, lobby.Role)
	for _, w := range inv.Warnings {
		assert.NotEqual(t, "not-on-proxy", w.Kind, "no proxy is left, so nothing is reported as missing from one")
		assert.NotEqual(t, "proxy-error", w.Kind)
	}
}

func TestExcludedServerPortsStayTaken(t *testing.T) {
	env := networkFixture(t)
	ctx := context.Background()
	require.NoError(t, config.NetworkPortRange.Set("25601-25603", false))
	t.Cleanup(func() { _ = config.NetworkPortRange.Set("25600-25799", false) })
	require.NoError(t, network.SetExcluded(ctx, env.Env, "surv0001", true))
	inv, err := network.BuildInventory(ctx, env.Env)
	require.NoError(t, err)
	v, err := network.FreePorts(ctx, env.Env, inv, nodeEU.ID, 10)
	require.NoError(t, err)
	assert.NotContains(t, v.Ports, 25602, "the excluded server still uses its port")
	assert.Equal(t, []int{25603}, v.Ports, "25601 is in a proxy list")
}

func TestSetExcludedUnknownServer(t *testing.T) {
	env := networkFixture(t)
	err := network.SetExcluded(context.Background(), env.Env, "nope0000", true)
	require.ErrorIs(t, err, pufferpanel.ErrServerNotFound)
	// including a server without a member row changes nothing
	require.NoError(t, network.SetExcluded(context.Background(), env.Env, "lobby001", false))
	var n int64
	env.DB.Model(&models.NetworkMember{}).Count(&n)
	assert.Zero(t, n)
}

func TestExcludedServersStayOutOfTheDeclarativeFile(t *testing.T) {
	env := networkFixture(t)
	ctx := context.Background()
	spec, _ := json.Marshal(network.GroupSpec{Servers: []string{"surv0001", "lobby001"}})
	require.NoError(t, env.DB.Create(&models.NetworkGroup{Name: "hub", RawSpec: string(spec)}).Error)
	require.NoError(t, env.DB.Create(&models.NetworkMember{ServerID: "surv0001", Notes: "hidden"}).Error)
	require.NoError(t, network.SetExcluded(ctx, env.Env, "surv0001", true))

	out, err := network.ExportDeclarative(ctx, env.Env)
	require.NoError(t, err)
	assert.NotContains(t, string(out), "surv0001")
	assert.NotContains(t, string(out), "hidden")

	// applying the export changes nothing: the excluded server keeps its group and settings
	plan, err := network.PlanDeclarative(ctx, env.Env, out)
	require.NoError(t, err)
	assert.True(t, plan.NoOp, "%+v", plan.Changes)

	// a file that names the excluded server ignores it with a warning
	file := strings.Replace(string(out), "servers:", "servers:\n  survival:\n    server: surv0001\n    role: backend", 1)
	plan, err = network.PlanDeclarative(ctx, env.Env, []byte(file))
	require.NoError(t, err)
	assert.True(t, plan.NoOp, "%+v", plan.Changes)
	assert.Contains(t, strings.Join(plan.Warnings, "\n"), "excluded")
}
