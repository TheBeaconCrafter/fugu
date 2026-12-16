package network_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// useInventory replaces BuildInventory with a fixed inventory for the test.
func useInventory(t *testing.T, inv *network.Inventory) {
	t.Helper()
	prev := network.BuildInventory
	network.BuildInventory = func(context.Context, *network.Env) (*network.Inventory, error) { return inv, nil }
	t.Cleanup(func() { network.BuildInventory = prev })
}

func withSecretKey(t *testing.T) {
	t.Helper()
	prev := config.BackupSecretKey.Value()
	require.NoError(t, config.BackupSecretKey.Set("00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff", false))
	t.Cleanup(func() { _ = config.BackupSecretKey.Set(prev, false) })
}

func testInventory() *network.Inventory {
	return &network.Inventory{
		Members: []network.MemberView{
			{ServerID: "lobby001", Name: "Lobby", NodeName: "nc1", NodeID: 1, IP: "10.0.0.1", Port: 30066, Role: network.RoleBackend, ProxyName: "lobby", Software: "paper", Groups: []string{"hub"}},
			{ServerID: "surv0001", Name: "Survival", NodeName: "nc2", NodeID: 2, IP: "10.0.0.2", Port: 30067, Role: network.RoleBackend, ProxyName: "survival", Software: "paper", Groups: []string{"games", "hub"}},
			{ServerID: "proxy001", Name: "Proxy NA", NodeName: "nc1", NodeID: 1, IP: "10.0.0.1", Port: 25565, Role: network.RoleProxy, ProxyName: "", Software: "velocity"},
		},
		Groups: []network.GroupView{
			{Name: "hub", Servers: []string{"lobby001", "surv0001"}, Vars: map[string]string{"motd": "Hub", "color": "a"}, Members: []string{"lobby001", "surv0001"}},
			{Name: "games", Servers: []string{"surv0001"}, Vars: map[string]string{"motd": "Games"}, Members: []string{"surv0001"}},
		},
	}
}

func TestTemplateRendering(t *testing.T) {
	inv := testInventory()
	m := &inv.Members[1]
	data := network.NewTemplateData(m, inv.Groups, map[string]string{"motd": "base", "only": "set"}, map[string]string{"color": "b"})
	assert.Equal(t, "Hub", data.Vars["motd"], "groups override set vars, in group name order (games, then hub)")
	secrets := func(name string) (string, error) {
		if name == "fwd" {
			return "s3cr3t-value", nil
		}
		return "", network.ErrSecretNotFound
	}
	r := network.NewRenderer(data, secrets)
	cases := []struct {
		in, want, err string
	}{
		{in: "plain text", want: "plain text"},
		{in: "{{ .Server.Name }}:{{ .Server.Port }}@{{ .Server.Node }}/{{ .Server.ID }} {{ .Server.IP }}", want: "Survival:30067@nc2/surv0001 10.0.0.2"},
		{in: "{{ .Member.ProxyName }} {{ .Member.Role }} {{ .Server.ProxyName }}", want: "survival backend survival"},
		{in: "{{ .Group.Vars.color }} {{ .Vars.only }} {{ join \",\" .Group.Names }}", want: "b set games,hub"},
		{in: "{{ upper .Member.ProxyName }} {{ default \"x\" .Vars.only }}", want: "SURVIVAL set"},
		{in: `{{ secret "fwd" }}`, want: "s3cr3t-value"},
		{in: "{{ .Vars.missing }}", err: "missing"},
		{in: "{{ .Nope }}", err: "Nope"},
		{in: `{{ secret "nope" }}`, err: "secret not found"},
		{in: "{{ .Server.Name ", err: "template"},
		{in: `{{ exec "ls" }}`, err: "exec"},
	}
	for _, c := range cases {
		out, err := r.Render("t", c.in)
		if c.err != "" {
			require.Error(t, err, c.in)
			assert.Contains(t, err.Error(), c.err, c.in)
			continue
		}
		require.NoError(t, err, c.in)
		assert.Equal(t, c.want, out, c.in)
	}
	assert.Equal(t, []string{"fwd"}, r.UsedSecrets())
	assert.Equal(t, "secret=<secret:fwd>", r.Redact("secret=s3cr3t-value"))
	v, err := r.RenderValue("t", map[string]any{"a": []any{"{{ .Server.Name }}", int64(1)}})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"a": []any{"Survival", int64(1)}}, v)
}

func TestSecrets(t *testing.T) {
	withSecretKey(t)
	env := networktest.NewEnv(t)
	require.NoError(t, network.PutSecret(env.DB, "fwd", "value-1"))
	require.NoError(t, network.PutSecret(env.DB, "fwd", "value-2"))
	require.NoError(t, network.PutSecret(env.DB, "other.key", "x"))
	assert.Error(t, network.PutSecret(env.DB, "bad name", "x"))
	assert.Error(t, network.PutSecret(env.DB, "empty", ""))
	list, err := network.ListSecrets(env.DB)
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "fwd", list[0].Name)
	v, err := network.GetSecret(env.DB, "fwd")
	require.NoError(t, err)
	assert.Equal(t, "value-2", v)
	var stored string
	require.NoError(t, env.DB.Raw("SELECT value FROM network_secrets WHERE name = ?", "fwd").Scan(&stored).Error)
	assert.NotContains(t, stored, "value-2", "encrypted at rest")
	require.NoError(t, network.DeleteSecret(env.DB, "fwd"))
	assert.ErrorIs(t, network.DeleteSecret(env.DB, "fwd"), network.ErrSecretNotFound)
	_, err = network.GetSecret(env.DB, "fwd")
	assert.ErrorIs(t, err, network.ErrSecretNotFound)
}

func TestConfigSetCRUD(t *testing.T) {
	env := networktest.NewEnv(t)
	cs := &network.ConfigSetView{Name: "paper-proxy", ConfigSetSpec: network.ConfigSetSpec{
		Selector: network.Selector{Groups: []string{"hub"}},
		Files:    []network.ConfigFileSpec{{Path: "./server.properties", Patches: []network.Patch{{Op: "set", Path: "motd", Value: "{{ .Vars.motd }}"}}}},
	}}
	require.NoError(t, network.SaveConfigSet(env.DB, cs))
	assert.NotZero(t, cs.ID)
	assert.Equal(t, "server.properties", cs.Files[0].Path)
	got, err := network.GetConfigSet(env.DB, "paper-proxy")
	require.NoError(t, err)
	assert.Equal(t, cs.ID, got.ID)
	got.Description = "d"
	require.NoError(t, network.SaveConfigSet(env.DB, got))
	byID, err := network.GetConfigSet(env.DB, "1")
	require.NoError(t, err)
	assert.Equal(t, "d", byID.Description)
	dup := &network.ConfigSetView{Name: "paper-proxy", ConfigSetSpec: cs.ConfigSetSpec}
	assert.Error(t, network.SaveConfigSet(env.DB, dup))

	bad := []network.ConfigSetView{
		{Name: "", ConfigSetSpec: cs.ConfigSetSpec},
		{Name: "x", ConfigSetSpec: network.ConfigSetSpec{}},
		{Name: "x", ConfigSetSpec: network.ConfigSetSpec{Files: []network.ConfigFileSpec{{Path: "../etc/passwd", Raw: "x"}}}},
		{Name: "x", ConfigSetSpec: network.ConfigSetSpec{Files: []network.ConfigFileSpec{{Path: "a.txt", Patches: []network.Patch{{Op: "set", Path: "a"}}}}}},
		{Name: "x", ConfigSetSpec: network.ConfigSetSpec{Files: []network.ConfigFileSpec{{Path: "a.yml", Patches: []network.Patch{{Op: "zap", Path: "a"}}}}}},
		{Name: "x", ConfigSetSpec: network.ConfigSetSpec{Files: []network.ConfigFileSpec{{Path: "a.yml", Template: "{{ .X "}}}},
		{Name: "x", ConfigSetSpec: network.ConfigSetSpec{Files: []network.ConfigFileSpec{{Path: "a.yml"}}}},
		{Name: "x", ConfigSetSpec: network.ConfigSetSpec{Files: []network.ConfigFileSpec{{Path: "a.yml", Raw: "a"}, {Path: "a.yml", Raw: "b"}}}},
	}
	for i := range bad {
		assert.Error(t, network.SaveConfigSet(env.DB, &bad[i]), "case %d", i)
	}
	list, err := network.ListConfigSets(env.DB)
	require.NoError(t, err)
	assert.Len(t, list, 1)
	require.NoError(t, network.DeleteConfigSet(env.DB, cs.ID))
	assert.ErrorIs(t, network.DeleteConfigSet(env.DB, cs.ID), network.ErrConfigSetNotFound)
	_, err = network.GetConfigSet(env.DB, "paper-proxy")
	assert.ErrorIs(t, err, network.ErrConfigSetNotFound)
}

func TestConfigApplyPlanRunUndo(t *testing.T) {
	withSecretKey(t)
	env := networktest.NewEnv(t)
	useInventory(t, testInventory())
	require.NoError(t, network.PutSecret(env.DB, "fwd", "forwarding-secret-123"))
	env.Files.Put("lobby001", "server.properties", "#c\nmotd=old\nonline-mode=true\n")
	env.Files.Put("lobby001", "config/paper-global.yml", "# paper\nproxies:\n  velocity:\n    enabled: false\n    secret: ''\n")
	env.Files.Put("surv0001", "server.properties", "#c\nmotd=Hub\nonline-mode=false\n")
	env.Files.Put("surv0001", "config/paper-global.yml", "proxies:\n  velocity:\n    enabled: true\n    secret: 'forwarding-secret-123'\n")
	env.Servers.SetRunning("lobby001", true, 0)

	cs := &network.ConfigSetView{Name: "velocity-forwarding", ConfigSetSpec: network.ConfigSetSpec{
		Selector: network.Selector{Groups: []string{"hub"}},
		Files: []network.ConfigFileSpec{
			{Path: "server.properties", Patches: []network.Patch{{Op: "set", Path: "motd", Value: "{{ .Vars.motd }}"}, {Op: "set", Path: "online-mode", Value: false}}},
			{Path: "config/paper-global.yml", Patches: []network.Patch{{Op: "set", Path: "proxies.velocity.enabled", Value: true}, {Op: "set", Path: "proxies.velocity.secret", Value: `{{ secret "fwd" }}`}}},
			{Path: "plugins/Fugu/info.txt", Template: "server={{ .Server.Name }}\n"},
		},
	}}
	require.NoError(t, network.SaveConfigSet(env.DB, cs))

	// preview
	pv, err := network.PreviewConfigSet(context.Background(), env.Env, cs.ConfigSetSpec, nil)
	require.NoError(t, err)
	require.Len(t, pv.Servers, 2)
	assert.Equal(t, "lobby001", pv.Servers[0].ServerID)
	assert.True(t, pv.Servers[0].Files[0].Changed)
	assert.Contains(t, pv.Servers[0].Files[0].After, "motd=Hub")
	assert.Contains(t, pv.Servers[0].Files[1].After, "secret: '<secret:fwd>'", "secrets are redacted")
	assert.NotContains(t, pv.Servers[0].Files[1].After, "forwarding-secret-123")
	assert.False(t, pv.Servers[0].Files[2].Exists)
	assert.Equal(t, 0, env.Files.Writes["lobby001:server.properties"], "preview writes nothing")

	req := json.RawMessage(`{"configSet":"velocity-forwarding","restart":"restart"}`)
	plan, err := network.PlanFor(context.Background(), env.Env, network.ActionConfigApply, req)
	require.NoError(t, err)
	require.Len(t, plan.Steps, 2)
	lobby, surv := plan.Steps[0], plan.Steps[1]
	assert.False(t, lobby.Skip)
	assert.Len(t, lobby.Changes, 3)
	assert.Equal(t, "create plugins/Fugu/info.txt", lobby.Changes[2].Summary)
	// survival only needs the new file
	assert.False(t, surv.Skip)
	require.Len(t, surv.Changes, 1)
	assert.Equal(t, "plugins/Fugu/info.txt", surv.Changes[0].Path)
	assert.NotContains(t, mustJSON(t, plan), "forwarding-secret-123", "no secret in the plan")

	runner := network.NewRunner(env.Env, func() int { return 2 })
	job, err := runner.Start(context.Background(), network.ActionConfigApply, req, plan.Hash, 1, "")
	require.NoError(t, err)
	runner.Wait()
	v, err := runner.View(job.ID, true)
	require.NoError(t, err)
	require.Equal(t, network.StatusSuccess, v.Status, "%+v", v.Steps)

	props, _ := env.Files.Get("lobby001", "server.properties")
	assert.Equal(t, "#c\nmotd=Hub\nonline-mode=false\n", props)
	paper, _ := env.Files.Get("lobby001", "config/paper-global.yml")
	assert.Equal(t, "# paper\nproxies:\n  velocity:\n    enabled: true\n    secret: 'forwarding-secret-123'\n", paper)
	info, _ := env.Files.Get("surv0001", "plugins/Fugu/info.txt")
	assert.Equal(t, "server=Survival\n", info)
	assert.Contains(t, env.Servers.PowerLog, "lobby001:restart")
	assert.NotContains(t, env.Servers.PowerLog, "surv0001:restart", "stopped servers are not started")
	var backup string
	for _, p := range env.Files.Paths("lobby001") {
		if strings.HasPrefix(p, ".fugu/previous/") && strings.HasSuffix(p, "/server.properties") {
			backup = p
		}
	}
	require.NotEmpty(t, backup)
	old, _ := env.Files.Get("lobby001", backup)
	assert.Equal(t, "#c\nmotd=old\nonline-mode=true\n", old)

	// planning again: nothing left to do
	again, err := network.PlanFor(context.Background(), env.Env, network.ActionConfigApply, req)
	require.NoError(t, err)
	for _, s := range again.Steps {
		assert.True(t, s.Skip, s.Name)
	}

	// undo restores the old files and removes the created one
	_, err = runner.Rollback(context.Background(), job.ID, nil)
	require.NoError(t, err)
	props, _ = env.Files.Get("lobby001", "server.properties")
	assert.Equal(t, "#c\nmotd=old\nonline-mode=true\n", props)
	_, exists := env.Files.Get("surv0001", "plugins/Fugu/info.txt")
	assert.False(t, exists)
}

func TestConfigApplyRefusesChangedFiles(t *testing.T) {
	env := networktest.NewEnv(t)
	useInventory(t, testInventory())
	env.Files.Put("lobby001", "server.properties", "motd=a\n")
	req := json.RawMessage(`{"spec":{"selector":{"servers":["lobby"]},"files":[{"path":"server.properties","patches":[{"op":"set","path":"motd","value":"b"}]}]}}`)
	plan, err := network.PlanFor(context.Background(), env.Env, network.ActionConfigApply, req)
	require.NoError(t, err)
	require.Len(t, plan.Steps, 1)

	// a file changed between plan and run: the job refuses the plan hash
	env.Files.Put("lobby001", "server.properties", "motd=c\n")
	runner := network.NewRunner(env.Env, func() int { return 1 })
	_, err = runner.Start(context.Background(), network.ActionConfigApply, req, plan.Hash, 1, "")
	assert.ErrorIs(t, err, network.ErrPlanChanged)

	// a failing write fails the step and leaves the file alone
	env.Files.Fail["lobby001:server.properties"] = errors.New("daemon down")
	_, err = network.PlanFor(context.Background(), env.Env, network.ActionConfigApply, req)
	require.NoError(t, err)
	delete(env.Files.Fail, "lobby001:server.properties")

	// template errors make the step skip with a note
	bad := json.RawMessage(`{"spec":{"selector":{"servers":["lobby"]},"files":[{"path":"server.properties","patches":[{"op":"set","path":"motd","value":"{{ .Vars.nope }}"}]}]}}`)
	plan, err = network.PlanFor(context.Background(), env.Env, network.ActionConfigApply, bad)
	require.NoError(t, err)
	assert.True(t, plan.Steps[0].Skip)
	assert.NotEmpty(t, plan.Warnings)

	_, err = network.PlanFor(context.Background(), env.Env, network.ActionConfigApply, json.RawMessage(`{}`))
	assert.Error(t, err)
	_, err = network.PlanFor(context.Background(), env.Env, network.ActionConfigApply, json.RawMessage(`{"configSet":"nope"}`))
	assert.ErrorIs(t, err, network.ErrConfigSetNotFound)
	_, err = network.PlanFor(context.Background(), env.Env, network.ActionConfigApply, json.RawMessage(`{"configSet":"x","restart":"later"}`))
	assert.Error(t, err)
}

func TestKeyFiles(t *testing.T) {
	env := networktest.NewEnv(t)
	ctx := context.Background()
	env.Files.Put("s1", "server.properties", "motd=Hi\nmax-players=20\nonline-mode=true\n")
	env.Files.Put("s1", "eula.txt", "eula=true\n")
	env.Files.Put("s1", "velocity.toml", "motd = \"x\"\n[servers]\nlobby = \"127.0.0.1:1\"\ntry = [\"lobby\"]\n")
	env.Files.Put("s1", "plugins/beaconlabsvelocity/servers.yml", "default-action: BLOCK\n")
	env.Files.Put("s1", "plugins/beaconlabsvelocity/messages.yml", "a: b\n")
	env.Files.Put("s1", "plugins/LuckPerms/config.yml", "server: global\n")
	env.Files.Put("s1", "random.yml", "a: 1\n")

	list, err := network.ListKeyFiles(ctx, env.Env, "s1")
	require.NoError(t, err)
	var paths []string
	for _, k := range list {
		paths = append(paths, k.Path)
	}
	assert.Equal(t, []string{"eula.txt", "plugins/LuckPerms/config.yml", "plugins/beaconlabsvelocity/messages.yml",
		"plugins/beaconlabsvelocity/servers.yml", "server.properties", "velocity.toml"}, paths)

	v, err := network.ReadKeyFile(ctx, env.Env, "s1", "velocity.toml")
	require.NoError(t, err)
	assert.Equal(t, network.FormatTOML, v.Format)
	fields := map[string]any{}
	for _, f := range v.Editor {
		fields[f.Key] = f.Value
	}
	assert.Equal(t, map[string]any{"lobby": "127.0.0.1:1"}, fields["servers"], "try is excluded from the servers map")
	assert.Equal(t, []any{"lobby"}, fields["servers.try"])

	v, err = network.ReadKeyFile(ctx, env.Env, "s1", "server.properties")
	require.NoError(t, err)
	assert.Equal(t, "Hi", v.Editor[0].Value)

	missing, err := network.ReadKeyFile(ctx, env.Env, "s1", "spigot.yml")
	require.NoError(t, err)
	assert.False(t, missing.Exists)

	_, err = network.ReadKeyFile(ctx, env.Env, "s1", "../x")
	assert.Error(t, err)

	w, err := network.WriteKeyFile(ctx, env.Env, "s1", "server.properties", network.KeyFileWrite{Patches: []network.Patch{{Op: "set", Path: "max-players", Value: 50.0}}})
	require.NoError(t, err)
	assert.NotEmpty(t, w.Backup)
	got, _ := env.Files.Get("s1", "server.properties")
	assert.Equal(t, "motd=Hi\nmax-players=50\nonline-mode=true\n", got)
	old, _ := env.Files.Get("s1", w.Backup)
	assert.Contains(t, old, "max-players=20")

	raw := "a: [\n"
	_, err = network.WriteKeyFile(ctx, env.Env, "s1", "random.yml", network.KeyFileWrite{Raw: &raw})
	assert.Error(t, err, "broken raw content is refused")
	raw = "a: 2\n"
	_, err = network.WriteKeyFile(ctx, env.Env, "s1", "random.yml", network.KeyFileWrite{Raw: &raw})
	require.NoError(t, err)
	got, _ = env.Files.Get("s1", "random.yml")
	assert.Equal(t, raw, got)
	_, err = network.WriteKeyFile(ctx, env.Env, "s1", "random.yml", network.KeyFileWrite{})
	assert.Error(t, err)
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}
