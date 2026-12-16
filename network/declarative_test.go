package network_test

import (
	"context"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const declFile = `apiVersion: fugu.network/v1
kind: Network
groups:
  hub:
    display: Hub
    vars: { motd: "Welcome" }
  games:
    match: { software: [paper] }
    servers: [proxy001]
servers:
  lobby:
    server: lobby001
    role: backend
    proxyName: lobby
    groups: [hub]
  survival:
    server: Survival
    notes: main world
    groups: [hub, games]
blueprints:
  minigame:
    software: { type: paper, version: "26.3" }
    memory: 2048
    plugins:
      - { source: modrinth, id: luckperms }
    proxy: { register: [na] }
    access: { mode: permission, groups: [staff] }
    files:
      - path: plugins/X/config.yml
        template: true
        content: "name: {{ .Server.Name }}\n"
configSets:
  motd:
    selector: { groups: [hub] }
    files:
      - path: server.properties
        patches:
          - { op: set, path: motd, value: "{{ .Vars.motd }}" }
          - { op: set, path: max-players, value: 50 }
secrets: [forwarding]
`

func TestDeclarative(t *testing.T) {
	withSecretKey(t)
	env := networktest.NewEnv(t, &models.Server{})
	inv := testInventory()
	// the fake inventory shows the groups the file creates (the real one reads them from the database)
	inv.Groups[0].Vars = map[string]string{"motd": "Welcome"}
	useInventory(t, inv)
	env.Files.Put("lobby001", "server.properties", "motd=old\nmax-players=20\n")
	env.Files.Put("surv0001", "server.properties", "motd=Welcome\nmax-players=50\n")
	ctx := context.Background()
	runner := network.NewRunner(env.Env, func() int { return 2 })

	plan, err := network.PlanDeclarative(ctx, env.Env, []byte(declFile))
	require.NoError(t, err)
	assert.False(t, plan.NoOp)
	kinds := map[string]int{}
	for _, c := range plan.Changes {
		kinds[c.Kind+":"+c.Op]++
	}
	assert.Equal(t, map[string]int{"group:create": 2, "member:create": 2, "blueprint:create": 1, "configSet:create": 1, "secret:missing": 1}, kinds)
	for _, c := range plan.Changes {
		if c.Kind == "secret" {
			assert.Equal(t, "secret "+c.Name+" is not set", c.Summary)
		} else if c.Kind == "group" {
			assert.Equal(t, "create group "+c.Name, c.Summary)
			assert.Empty(t, c.Before)
			assert.NotEmpty(t, c.After)
		}
	}
	require.Len(t, plan.ConfigApply, 1)
	steps := plan.ConfigApply[0].Plan.Steps
	require.Len(t, steps, 2)
	assert.False(t, steps[0].Skip, "lobby needs the new motd")
	assert.True(t, steps[1].Skip, "survival is up to date")
	assert.Contains(t, steps[0].Changes[0].After, "motd=Welcome\n")

	// a stale hash is refused, a fresh one applies
	_, err = network.ApplyDeclarative(ctx, runner, []byte(declFile), "stale", 1, false)
	assert.ErrorIs(t, err, network.ErrPlanChanged)
	res, err := network.ApplyDeclarative(ctx, runner, []byte(declFile), plan.Hash, 1, false)
	require.NoError(t, err)
	require.Len(t, res.Jobs, 1)
	runner.Wait()
	props, _ := env.Files.Get("lobby001", "server.properties")
	assert.Equal(t, "motd=Welcome\nmax-players=50\n", props)

	var g models.NetworkGroup
	require.NoError(t, env.DB.Where("name = ?", "games").First(&g).Error)
	assert.Contains(t, g.RawSpec, `"servers":["proxy001","surv0001"]`)
	var m models.NetworkMember
	require.NoError(t, env.DB.Where("server_id = ?", "surv0001").First(&m).Error)
	assert.Equal(t, "main world", m.Notes)

	// applying the same file again is a no-op (the secret is still missing, which changes nothing)
	again, err := network.PlanDeclarative(ctx, env.Env, []byte(declFile))
	require.NoError(t, err)
	assert.True(t, again.NoOp, "%+v", again.Changes)

	// export, then plan the export: no-op
	require.NoError(t, network.PutSecret(env.DB, "forwarding", "x"))
	out, err := network.ExportDeclarative(ctx, env.Env)
	require.NoError(t, err)
	text := string(out)
	assert.Contains(t, text, "apiVersion: fugu.network/v1")
	assert.Contains(t, text, "- forwarding")
	assert.NotContains(t, text, "\"x\"")
	exported, err := network.PlanDeclarative(ctx, env.Env, out)
	require.NoError(t, err)
	assert.True(t, exported.NoOp, "%s\n%+v", text, exported.Changes)
	assert.Empty(t, exported.Changes)

	// removing a section entry deletes it; an absent section is left alone
	trimmed := strings.Replace(text, "configSets:\n  motd:", "configSets:\n  motd-renamed:", 1)
	p2, err := network.PlanDeclarative(ctx, env.Env, []byte(trimmed))
	require.NoError(t, err)
	ops := map[string]string{}
	for _, c := range p2.Changes {
		ops[c.Kind+":"+c.Name] = c.Op
	}
	assert.Equal(t, map[string]string{"configSet:motd": "delete", "configSet:motd-renamed": "create"}, ops)

	minimal := "apiVersion: fugu.network/v1\nkind: Network\n"
	p3, err := network.PlanDeclarative(ctx, env.Env, []byte(minimal))
	require.NoError(t, err)
	assert.True(t, p3.NoOp)

	// clearing the servers section clears member settings
	p4, err := network.PlanDeclarative(ctx, env.Env, []byte(minimal+"servers: {}\n"))
	require.NoError(t, err)
	require.Len(t, p4.Changes, 2)
	assert.Equal(t, "update", p4.Changes[0].Op)
	assert.Equal(t, "update member "+p4.Changes[0].Name, p4.Changes[0].Summary)
	assert.Contains(t, p4.Changes[0].Before, "role: ", "before and after are YAML text for the diff")
	assert.Contains(t, p4.Changes[0].After, "role: ")
	_, err = network.ApplyDeclarative(ctx, runner, []byte(minimal+"servers: {}\n"), p4.Hash, 1, true)
	require.NoError(t, err)
	require.NoError(t, env.DB.Where("server_id = ?", "surv0001").First(&m).Error)
	assert.Equal(t, "", m.Notes)
}

func TestDeclarativeStrict(t *testing.T) {
	env := networktest.NewEnv(t, &models.Server{})
	useInventory(t, testInventory())
	cases := map[string]string{
		"apiVersion: fugu.network/v2\nkind: Network\n":                                                    "apiVersion",
		"apiVersion: fugu.network/v1\nkind: Nope\n":                                                       "kind",
		"apiVersion: fugu.network/v1\nkind: Network\nfoo: 1\n":                                            "line 3: field foo not found",
		"apiVersion: fugu.network/v1\nkind: Network\ngroups:\n  a:\n    colour: red\n":                    "line 5: field colour not found",
		"apiVersion: fugu.network/v1\nkind: Network\nservers:\n  a: { role: x }\n":                        "server is required",
		"apiVersion: fugu.network/v1\nkind: Network\nservers:\n  a: { server: s, groups: [g] }\n":         "groups need the groups section",
		"apiVersion: fugu.network/v1\nkind: Network\nblueprints:\n  b: { software: { type: bedrock } }\n": "unknown software",
		"apiVersion: fugu.network/v1\nkind: Network\nconfigSets:\n  c: { files: [] }\n":                   "at least one file",
		"":       "empty",
		"a: [\n": "did not find",
		"apiVersion: fugu.network/v1\nkind: Network\n---\na: 1\n": "more than one",
	}
	for in, want := range cases {
		_, err := network.PlanDeclarative(context.Background(), env.Env, []byte(in))
		require.Error(t, err, in)
		assert.Contains(t, err.Error(), want, in)
	}
}
