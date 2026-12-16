package network_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetAccess(t *testing.T) {
	f := newFakeNet(t)
	f.Files.Put("proxyeu1", "plugins/beaconlabsvelocity/servers.yml", "default-action: BLOCK\nalways-allowed: []\npermissions:\n  survival: beaconlabs.server.survival\n")
	view, err := network.GetAccess(context.Background(), f.Env.Env)
	require.NoError(t, err)
	require.Len(t, view.Proxies, 2)
	assert.True(t, view.Proxies[0].BeaconLabs)
	assert.Equal(t, "BLOCK", view.Proxies[0].GuardDefault)
	assert.Equal(t, "yaml", view.Proxies[0].LuckPerms)
	assert.True(t, view.Proxies[0].LuckPermsReadable)

	byName := map[string]network.AccessEntry{}
	for _, e := range view.Entries {
		byName[e.Name] = e
	}
	lobby := byName["lobby"]
	assert.Equal(t, network.AccessAlways, lobby.Rule)
	assert.Equal(t, "lobby001", lobby.ServerID)
	assert.ElementsMatch(t, []string{"proxyna1", "proxyeu1"}, lobby.Proxies)
	assert.Equal(t, map[string]string{"proxyna1": network.AccessAlways, "proxyeu1": network.AccessDefault}, lobby.Rules, "proxies disagree")

	surv := byName["survival"]
	assert.Equal(t, network.AccessPermission, surv.Rule)
	assert.Equal(t, "beaconlabs.server.survival", surv.Permission)
	assert.Equal(t, "permission", surv.Effective)
	assert.True(t, surv.GroupsKnown)
	assert.Equal(t, []string{"default"}, surv.Groups, "staff has it set to false")
	assert.Empty(t, surv.Proxies)
}

func TestGetAccessDatabaseLuckPerms(t *testing.T) {
	f := newFakeNet(t)
	network.SetLuckPermsSQL(t, func(network.LuckPermsSQLSource) (*sql.DB, error) {
		return nil, errors.New("dial tcp [::1]:3306: connect: connection refused")
	})
	for _, id := range []string{"proxyna1", "proxyeu1"} {
		f.Files.Put(id, "plugins/luckperms/config.yml", "storage-method: MySQL\n")
	}
	view, err := network.GetAccess(context.Background(), f.Env.Env)
	require.NoError(t, err)
	for _, e := range view.Entries {
		if e.Name == "survival" {
			assert.False(t, e.GroupsKnown)
			assert.Empty(t, e.Groups)
		}
	}
	assert.False(t, view.Proxies[0].LuckPermsReadable)
	assert.Contains(t, view.Notes[0], "could not read LuckPerms groups from MySQL database minecraft on localhost:3306")
}

func TestAccessApply(t *testing.T) {
	f := newFakeNet(t)
	runner := network.NewRunner(f.Env.Env, func() int { return 2 })
	origNA, _ := f.Files.Get("proxyna1", "plugins/beaconlabsvelocity/servers.yml")
	req, _ := json.Marshal(network.AccessApplyRequest{Entries: []network.AccessEntryRequest{
		{Name: "minigames", Mode: "permission", Groups: []string{"default", "staff"}},
		{Name: "lobby", Mode: "default"},
		{Name: "survival", Mode: "permission", Groups: []string{"default"}},
	}})
	plan, err := network.PlanFor(context.Background(), f.Env.Env, "access-apply", req)
	require.NoError(t, err)
	require.Len(t, plan.Steps, 3)
	assert.Equal(t, "server guard on Proxy NA", plan.Steps[0].Name)
	assert.Equal(t, []string{"serverguard reload"}, plan.Steps[0].Commands)
	assert.Contains(t, plan.Steps[0].Changes[0].After, "beaconlabs.server.minigames")
	assert.Equal(t, origNA, plan.Steps[0].Changes[0].Before)
	lp := plan.Steps[2]
	assert.Equal(t, "LuckPerms on Proxy NA", lp.Name)
	assert.Equal(t, []string{
		"lpv group default permission set beaconlabs.server.minigames true",
		"lpv group staff permission set beaconlabs.server.minigames true",
		"lpv networksync",
	}, lp.Commands, "default already has survival")

	job, err := runner.StartPlan(plan, req, 1, "")
	require.NoError(t, err)
	runner.Wait()
	v, err := runner.View(job.ID, true)
	require.NoError(t, err)
	require.Equal(t, network.StatusSuccess, v.Status, v.Steps)

	for _, id := range []string{"proxyna1", "proxyeu1"} {
		g := guardOf(t, f, id)
		assert.Equal(t, "beaconlabs.server.minigames", g["permissions"].(map[string]any)["minigames"])
		assert.Empty(t, g["always-allowed"])
		assert.Contains(t, f.Servers.Commands[id], "serverguard reload")
	}
	assert.Contains(t, f.Servers.Commands["proxyna1"], "lpv networksync")
	assert.NotContains(t, f.Servers.Commands["proxyeu1"], "lpv networksync")

	// undo restores servers.yml and unsets the permissions
	_, err = runner.Rollback(context.Background(), job.ID, nil)
	require.NoError(t, err)
	got, _ := f.Files.Get("proxyna1", "plugins/beaconlabsvelocity/servers.yml")
	assert.Equal(t, origNA, got)
	assert.Contains(t, f.Servers.Commands["proxyna1"], "lpv group staff permission unset beaconlabs.server.minigames")

	// running again with nothing to change skips
	req2, _ := json.Marshal(network.AccessApplyRequest{Entries: []network.AccessEntryRequest{{Name: "lobby", Mode: "open"}}})
	plan, err = network.PlanFor(context.Background(), f.Env.Env, "access-apply", req2)
	require.NoError(t, err)
	assert.True(t, plan.Steps[0].Skip)
}

func TestAccessApplyValidation(t *testing.T) {
	f := newFakeNet(t)
	for _, body := range []string{
		`{}`,
		`{"entries":[{"name":"x","mode":"maybe"}]}`,
		`{"entries":[{"name":"x","mode":"permission","permission":"bad perm"}]}`,
		`{"entries":[{"name":"x","mode":"permission","groups":["bad group"]}]}`,
		`{"entries":[{"name":"x","mode":"open"},{"name":"x","mode":"open"}]}`,
		`{"entries":[{"name":"x","mode":"open"}],"proxies":["nope"]}`,
	} {
		_, err := network.PlanFor(context.Background(), f.Env.Env, "access-apply", json.RawMessage(body))
		assert.Error(t, err, body)
	}
}

func TestAccessApplyIgnoresGroupsWithoutPermission(t *testing.T) {
	f := newFakeNet(t)
	plan, err := network.PlanFor(context.Background(), f.Env.Env, "access-apply",
		json.RawMessage(`{"entries":[{"name":"survival","mode":"open","groups":["default"]}]}`))
	require.NoError(t, err)
	assert.Contains(t, plan.Warnings, "survival is open: its LuckPerms groups are not changed")
	for _, s := range plan.Steps {
		assert.NotContains(t, s.Name, "LuckPerms")
	}
}

func TestAccessApplyReloadError(t *testing.T) {
	f := newFakeNet(t)
	f.Servers.OnCommand = func(id, cmd string) {
		if cmd == "serverguard reload" {
			f.Servers.AppendConsole(id, "[12:00:00 ERROR]: Unknown command. Type \"/help\" for help.")
		}
	}
	runner := network.NewRunner(f.Env.Env, func() int { return 1 })
	req, _ := json.Marshal(network.AccessApplyRequest{Entries: []network.AccessEntryRequest{{Name: "mg", Mode: "open"}}, Proxies: []string{"na"}})
	job, err := runner.Start(context.Background(), "access-apply", req, "", 1, "")
	require.NoError(t, err)
	runner.Wait()
	v, _ := runner.View(job.ID, true)
	assert.Equal(t, network.StatusFailed, v.Status)
	assert.Contains(t, v.Steps[0].Message, "Unknown command")
}
