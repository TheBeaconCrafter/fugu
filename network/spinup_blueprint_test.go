package network_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var blueprintSeq int

func saveSpinBlueprint(t *testing.T, f *fakeNet, spec network.BlueprintSpec, files []network.BlueprintFileView) uint {
	t.Helper()
	blueprintSeq++
	v := &network.BlueprintView{Name: fmt.Sprintf("minigame-%d", blueprintSeq), Spec: spec, Files: files}
	require.NoError(t, network.SaveBlueprint(f.Env.DB, v))
	return v.ID
}

func filesStepData(t *testing.T, plan *network.Plan) (files []network.SpinUpFile, patches []network.SpinUpPatch, plugins []network.SpinUpPlugin) {
	t.Helper()
	for _, s := range plan.Steps {
		if s.Name != "write plugins and files" {
			continue
		}
		raw, _ := json.Marshal(s.Data)
		var d struct {
			Plugins []network.SpinUpPlugin `json:"plugins"`
			Files   []network.SpinUpFile   `json:"files"`
			Patches []network.SpinUpPatch  `json:"patches"`
		}
		require.NoError(t, json.Unmarshal(raw, &d))
		// the step data may nest the payload; fall back to a generic search
		if d.Files == nil && d.Patches == nil && d.Plugins == nil {
			var generic map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(raw, &generic))
			for _, v := range generic {
				_ = json.Unmarshal(v, &d)
			}
		}
		return d.Files, d.Patches, d.Plugins
	}
	t.Fatal("no files step in the plan")
	return
}

func TestSpinUpFromStoredBlueprint(t *testing.T) {
	f := newFakeNet(t)
	sha := strings.Repeat("a", 64)
	id := saveSpinBlueprint(t, f, network.BlueprintSpec{
		Software: network.BlueprintSoftware{Type: "paper", Version: "1.21.4"},
		Memory:   3072,
		Plugins:  []network.BlueprintPlugin{{Source: network.PluginSourceArtifact, ID: "luckperms", Name: "LuckPerms", Version: "5.4", SHA256: sha}},
		Config: []network.ConfigFileSpec{
			{Path: "server.properties", Patches: []network.Patch{{Op: "set", Path: "motd", Value: "{{ .Vars.motd }} on {{ .Server.ProxyName }}"}}},
			{Path: "config/raw.yml", Raw: "a: 1\n"},
		},
		Access:    network.BlueprintAccess{Mode: network.AccessPermission, Groups: []string{"staff"}},
		Groups:    []string{"minigames"},
		Temporary: network.BlueprintTemporary{Enabled: true, Duration: "90m", TeardownWhenEmptyMinutes: 10},
		Proxy:     network.BlueprintProxy{Try: true},
		Vars:      map[string]string{"motd": "Bedwars"},
	}, []network.BlueprintFileView{
		{Path: "plugins/Game/config.yml", Template: true, Content: ptr("name: {{ .Server.Name }}\nport: {{ .Server.Port }}\nnode: {{ .Server.Node }}\n")},
		{Path: "static.txt", Content: ptr("{{ not rendered }}")},
	})

	plan, err := network.PlanFor(context.Background(), f.Env.Env, "spinup", spinReq(func(r *network.SpinUpRequest) {
		r.Spec = nil
		r.BlueprintID = &id
	}))
	require.NoError(t, err)
	assert.Contains(t, plan.Steps[0].Changes[0].Summary, "paper 1.21.4")
	assert.Contains(t, plan.Steps[0].Changes[0].Summary, "3072 MB")
	assert.Equal(t, "add to groups minigames", plan.Steps[len(plan.Steps)-1].Name)

	files, patches, plugins := filesStepData(t, plan)
	byPath := map[string]network.SpinUpFile{}
	for _, f := range files {
		byPath[f.Path] = f
	}
	assert.Equal(t, "name: mg-1\nport: 25600\nnode: LocalNode\n", byPath["plugins/Game/config.yml"].Content, "templates get the new server's data")
	assert.False(t, byPath["plugins/Game/config.yml"].Template)
	assert.Equal(t, "{{ not rendered }}", byPath["static.txt"].Content, "plain files are written as they are")
	assert.Equal(t, "a: 1\n", byPath["config/raw.yml"].Content)
	require.Len(t, patches, 1)
	assert.Equal(t, "Bedwars on mg-1", patches[0].Patches[0].Value)
	require.Len(t, plugins, 1)
	assert.Equal(t, sha, plugins[0].SHA256)
	assert.Equal(t, "LuckPerms-5.4.jar", plugins[0].File)

	// blueprint defaults reach the request: temporary (90 minutes), try, permission access
	raw, _ := json.Marshal(plan)
	assert.Contains(t, string(raw), `"minutes":90`)
	assert.Contains(t, string(raw), `"teardownWhenEmptyMinutes":10`)
	var access, try bool
	for _, s := range plan.Steps {
		access = access || s.Name == "LuckPerms on Proxy NA"
		for _, c := range s.Changes {
			try = try || strings.Contains(c.After, "try = [") && strings.Contains(c.After, `"mg-1"`)
		}
	}
	assert.True(t, access, "the permission rule of the blueprint is applied")
	assert.True(t, try, "the server joins the try list")

	// the request overrides the blueprint
	plan, err = network.PlanFor(context.Background(), f.Env.Env, "spinup", spinReq(func(r *network.SpinUpRequest) {
		r.Spec = &network.SpinUpSpec{Memory: 4096, Vars: map[string]string{"motd": "Skywars"}}
		r.BlueprintID = &id
	}))
	require.NoError(t, err)
	assert.Contains(t, plan.Steps[0].Changes[0].Summary, "4096 MB")
	_, patches, _ = filesStepData(t, plan)
	assert.Equal(t, "Skywars on mg-1", patches[0].Patches[0].Value)
}

func TestSpinUpBlueprintRefusals(t *testing.T) {
	f := newFakeNet(t)
	plan := func(spec network.BlueprintSpec, files []network.BlueprintFileView) error {
		id := saveSpinBlueprint(t, f, spec, files)
		t.Cleanup(func() { _ = network.DeleteBlueprint(f.Env.DB, id) })
		_, err := network.PlanFor(context.Background(), f.Env.Env, "spinup", spinReq(func(r *network.SpinUpRequest) {
			r.Spec = nil
			r.BlueprintID = &id
		}))
		return err
	}
	paper := network.BlueprintSoftware{Type: "paper", Version: "1.21.4"}

	err := plan(network.BlueprintSpec{Software: paper}, []network.BlueprintFileView{{Path: "a.yml", Template: true, Content: ptr(`pw: {{ secret "db" }}`)}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `secret "db" is not set`)

	err = plan(network.BlueprintSpec{Software: network.BlueprintSoftware{Type: "paper", Artifact: strings.Repeat("b", 64)}}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "uploaded jar")

	err = plan(network.BlueprintSpec{Software: paper}, []network.BlueprintFileView{{Path: "a.yml", Template: true, Content: ptr("{{ .Vars.missing }}")}})
	require.Error(t, err, "missing variables are an error, not an empty value")

	_, err = network.PlanFor(context.Background(), f.Env.Env, "spinup", spinReq(func(r *network.SpinUpRequest) {
		r.Spec = nil
		id := uint(999)
		r.BlueprintID = &id
	}))
	assert.ErrorIs(t, err, network.ErrBlueprintNotFound)
}

func TestSpinUpBlueprintSecretsStayOutOfThePlan(t *testing.T) {
	f := newFakeNet(t)
	const value = "s3cr3t-forwarding-value"
	require.NoError(t, network.PutSecret(f.Env.DB, "velocity-forwarding-secret", value))
	id := saveSpinBlueprint(t, f, network.BlueprintSpec{
		Software: network.BlueprintSoftware{Type: "paper", Version: "1.21.4"},
		Config: []network.ConfigFileSpec{{Path: "config/paper-global.yml", Patches: []network.Patch{
			{Op: "set", Path: "proxies.velocity.enabled", Value: true},
			{Op: "set", Path: "proxies.velocity.secret", Value: `{{ secret "velocity-forwarding-secret" }}`},
		}}},
	}, []network.BlueprintFileView{{Path: "plugins/Foo/db.yml", Template: true, Content: ptr("password: {{ secret \"velocity-forwarding-secret\" }}\nname: {{ .Server.Name }}\n")}})
	req := spinReq(func(r *network.SpinUpRequest) {
		r.Spec = nil
		r.BlueprintID = &id
		r.Register = new(bool)
	})
	plan, err := network.PlanFor(context.Background(), f.Env.Env, "spinup", req)
	require.NoError(t, err)
	raw, _ := json.Marshal(plan)
	assert.NotContains(t, string(raw), value, "the plan never holds the secret")
	assert.Contains(t, string(raw), "${fugu-secret:velocity-forwarding-secret}")

	v := runNetJob(t, f, "spinup", req)
	require.Equal(t, network.StatusSuccess, v.Status, "%+v", v.Steps)
	for _, s := range v.Steps {
		assert.NotContains(t, s.Log, value)
	}
	db, ok := f.Files.Get("new00001", "plugins/Foo/db.yml")
	require.True(t, ok)
	assert.Equal(t, "password: "+value+"\nname: mg-1\n", db)
	global, ok := f.Files.Get("new00001", "config/paper-global.yml")
	require.True(t, ok)
	assert.Contains(t, global, "secret: "+value)
	assert.Contains(t, global, "enabled: true")
}
