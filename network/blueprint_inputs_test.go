package network_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func f64(v float64) *float64 { return &v }

func testInputs() []network.BlueprintInput {
	return []network.BlueprintInput{
		{Name: "paperVersion", Type: network.InputVersion, Default: "1.21.4", VersionOf: "software"},
		{Name: "coreVersion", Type: network.InputVersion},
		{Name: "difficulty", Type: network.InputSelect, Options: []string{"peaceful", "easy", "normal", "hard"}, Default: "easy"},
		{Name: "pvp", Type: network.InputBool, Default: true},
		{Name: "viewDistance", Type: network.InputNumber, Default: 10, Min: f64(2), Max: f64(32)},
		{Name: "motd", Type: network.InputString, Required: true},
	}
}

func TestResolveInputs(t *testing.T) {
	spec := network.BlueprintSpec{Software: network.BlueprintSoftware{Type: "paper"}, Inputs: testInputs()}
	require.NoError(t, spec.Validate())
	decl := spec.Inputs

	got, err := network.ResolveInputs(decl, map[string]any{"motd": "Hi", "difficulty": "hard", "viewDistance": float64(12), "pvp": "false"})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"paperVersion": "1.21.4", "coreVersion": "latest", "difficulty": "hard", "pvp": false,
		"viewDistance": float64(12), "motd": "Hi"}, got)

	for name, tc := range map[string]struct {
		given map[string]any
		want  string
	}{
		"unknown":        {map[string]any{"motd": "x", "nope": 1, "also": 2}, "unknown inputs: also, nope"},
		"required":       {map[string]any{}, "input motd is required"},
		"empty string":   {map[string]any{"motd": ""}, "input motd is required"},
		"bad select":     {map[string]any{"motd": "x", "difficulty": "insane"}, `"insane" is not one of peaceful, easy, normal, hard`},
		"bad bool":       {map[string]any{"motd": "x", "pvp": "maybe"}, "true or false"},
		"number range":   {map[string]any{"motd": "x", "viewDistance": float64(64)}, "at most 32"},
		"number type":    {map[string]any{"motd": "x", "viewDistance": "far"}, "must be a number"},
		"bad version":    {map[string]any{"motd": "x", "coreVersion": "1.0 && rm"}, "is not a version"},
		"secret smuggle": {map[string]any{"motd": "${fugu-secret:forwarding}"}, "must not contain"},
		"string type":    {map[string]any{"motd": 5}, "must be a string"},
	} {
		_, err := network.ResolveInputs(decl, tc.given)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), tc.want, name)
		assert.ErrorIs(t, err, network.ErrInvalidRequest, name)
	}

	// declarations are checked when the blueprint is saved
	for name, bad := range map[string][]network.BlueprintInput{
		"bad name":        {{Name: "1x", Type: "string"}},
		"duplicate":       {{Name: "a", Type: "string"}, {Name: "a", Type: "bool"}},
		"no options":      {{Name: "a", Type: "select"}},
		"options on text": {{Name: "a", Type: "string", Options: []string{"x"}}},
		"bad type":        {{Name: "a", Type: "date"}},
		"bad default":     {{Name: "a", Type: "select", Options: []string{"x"}, Default: "y"}},
		"min > max":       {{Name: "a", Type: "number", Min: f64(3), Max: f64(1)}},
	} {
		s := network.BlueprintSpec{Software: network.BlueprintSoftware{Type: "paper"}, Inputs: bad}
		assert.Error(t, s.Validate(), name)
	}
	bad := network.BlueprintSpec{Software: network.BlueprintSoftware{Type: "paper", Version: "{{ .Inputs.x "}}
	assert.Error(t, bad.Validate(), "a version template must parse")
}

func TestValidateVariables(t *testing.T) {
	require.NoError(t, network.ValidateVariables(map[string]string{"motd": "Hello {{ .Server.Name }}", "greeting": ""}))
	assert.Error(t, network.ValidateVariables(map[string]string{"bad-name": "x"}))
	assert.Error(t, network.ValidateVariables(map[string]string{"a": strings.Repeat("x", network.MaxVariableBytes+1)}))
	assert.Error(t, network.ValidateVariables(map[string]string{"a": "${fugu-secret:velocity-forwarding-secret}"}))
	many := map[string]string{}
	for i := 0; i <= network.MaxSpinUpVariables; i++ {
		many["v"+strings.Repeat("x", i%10)+string(rune('a'+i%26))+string(rune('a'+i/26))] = "x"
	}
	assert.Error(t, network.ValidateVariables(many))
}

// githubReleases is a recorded release list: tags newest first.
const githubCoreReleases = `[
 {"tag_name":"v2.0.0-beta1","name":"2.0 beta","prerelease":true,"published_at":"2026-12-12T00:00:00Z",
  "assets":[{"name":"Core-2.0.0-beta1.jar","browser_download_url":"BASE/dl/core-2.0.0-beta1.jar","size":10}]},
 {"tag_name":"v1.3.1","name":"1.3.1","published_at":"2026-12-10T00:00:00Z",
  "assets":[{"name":"Core-1.3.1-sources.jar","browser_download_url":"BASE/dl/src.jar"},
            {"name":"Core-1.3.1.jar","browser_download_url":"BASE/dl/core-1.3.1.jar","size":10}]},
 {"tag_name":"v1.3.0","name":"1.3.0","published_at":"2026-12-01T00:00:00Z",
  "assets":[{"name":"Core-1.3.0.jar","browser_download_url":"BASE/dl/core-1.3.0.jar","size":10}]},
 {"tag_name":"v0.9.0","name":"draft","draft":true,"published_at":"2026-12-13T00:00:00Z",
  "assets":[{"name":"Core-0.9.0.jar","browser_download_url":"BASE/dl/draft.jar"}]}
]`

func inputsCatalog(t *testing.T) *networktest.CatalogServer {
	t.Helper()
	cs := networktest.NewCatalogServer(t, map[string][]byte{
		"/repos/acme/Core/releases":     []byte(githubCoreReleases),
		"/v2/project/luckperms/version": []byte("[" + modrinthVersion("5.5.95", "release", "lp.jar", "2026-12-09T00:00:00Z", "1.21.4", "1.21.3") + "]"),
		"/dl/core-1.3.1.jar":            networktest.BukkitPlugin("Core", "1.3.1"),
		"/dl/core-1.3.0.jar":            networktest.BukkitPlugin("Core", "1.3.0"),
		"/dl/lp.jar":                    networktest.BukkitPlugin("LuckPerms", "5.5.95"),
	})
	catalog := network.NewCatalog(network.CatalogURLs{Modrinth: cs.URL, GitHub: cs.URL})
	prev := network.CatalogFor
	network.CatalogFor = func(*network.Env) *network.Catalog { return catalog }
	t.Cleanup(func() { network.CatalogFor = prev })
	return cs
}

func TestSpinUpWithInputsAndVariables(t *testing.T) {
	f := newFakeNet(t)
	inputsCatalog(t)
	store := &network.ArtifactStore{DB: f.DB, Dir: t.TempDir(), MaxBytes: 1 << 20}
	prevArt := network.ArtifactsFor
	network.ArtifactsFor = func(*network.Env) *network.ArtifactStore { return store }
	t.Cleanup(func() { network.ArtifactsFor = prevArt })
	ctx := context.Background()
	id := saveSpinBlueprint(t, f, network.BlueprintSpec{
		Software: network.BlueprintSoftware{Type: "paper", Version: "{{ .Inputs.paperVersion }}"},
		Inputs:   testInputs(),
		Plugins: []network.BlueprintPlugin{
			{Source: network.PluginSourceGitHub, ID: "acme/Core", Asset: `^Core-[0-9.]+\.jar$`, Name: "Core", Version: "{{ .Inputs.coreVersion }}"},
			{Source: network.PluginSourceAuto, ID: "luckperms", Name: "LuckPerms"},
		},
		Config: []network.ConfigFileSpec{{Path: "config/game.yml", Patches: []network.Patch{
			{Op: "set", Path: "difficulty", Value: "{{ .Inputs.difficulty }}"},
			{Op: "set", Path: "pvp", Value: "{{ .Inputs.pvp }}"},
			{Op: "set", Path: "view-distance", Value: "{{ .Inputs.viewDistance }}"},
			{Op: "set", Path: "motd", Value: "{{ .Inputs.motd }} / {{ .Vars.greeting }}"},
		}}},
		Vars: map[string]string{"greeting": "from the blueprint"},
	}, []network.BlueprintFileView{{Path: "welcome.txt", Template: true,
		Content: ptr("{{ if .Inputs.pvp }}pvp on{{ else }}pvp off{{ end }} {{ .Vars.greeting }}")}})

	req := func(inputs map[string]any, vars map[string]string) json.RawMessage {
		return spinReq(func(r *network.SpinUpRequest) {
			r.Spec = nil
			r.BlueprintID = &id
			r.Register = new(bool)
			r.Inputs = inputs
			r.Variables = vars
		})
	}
	plan, err := network.PlanFor(ctx, f.Env.Env, "spinup", req(map[string]any{"motd": "{{ .Server.Name }}", "difficulty": "hard",
		"pvp": false, "paperVersion": "1.21.3"}, map[string]string{"greeting": "{{ secret \"x\" }}"}))
	require.NoError(t, err)
	assert.Contains(t, plan.Steps[0].Changes[0].Summary, "paper 1.21.3", "the software version comes from the input")
	var inputsChange, varsChange string
	for _, c := range plan.Steps[0].Changes {
		switch c.Kind {
		case "inputs":
			inputsChange = c.Summary
		case "variables":
			varsChange = c.Summary
		}
	}
	assert.Contains(t, inputsChange, "paperVersion=1.21.3")
	assert.Contains(t, inputsChange, "difficulty=hard")
	assert.Contains(t, inputsChange, "viewDistance=10 (default)")
	assert.Contains(t, inputsChange, "coreVersion=latest (default)")
	assert.Equal(t, "variables: greeting", varsChange)

	files, patches, plugins := filesStepData(t, plan)
	require.Len(t, plugins, 2)
	assert.Contains(t, plugins[0].URL, "/dl/core-1.3.1.jar", "latest skips the prerelease and the sources jar")
	assert.Contains(t, plugins[1].URL, "/dl/lp.jar", "auto resolves LuckPerms through the registry")
	require.Len(t, patches, 1)
	values := map[string]any{}
	for _, p := range patches[0].Patches {
		values[p.Path] = p.Value
	}
	assert.Equal(t, "hard", values["difficulty"])
	assert.Equal(t, "false", values["pvp"])
	assert.Equal(t, "10", values["view-distance"])
	assert.Equal(t, `{{ .Server.Name }} / {{ secret "x" }}`, values["motd"], "input and variable values are never executed")
	require.Len(t, files, 1)
	assert.Equal(t, `pvp off {{ secret "x" }}`, files[0].Content)

	// a pinned plugin version from an input
	plan, err = network.PlanFor(ctx, f.Env.Env, "spinup", req(map[string]any{"motd": "x", "coreVersion": "v1.3.0"}, nil))
	require.NoError(t, err)
	_, _, plugins = filesStepData(t, plan)
	assert.Contains(t, plugins[0].URL, "/dl/core-1.3.0.jar")
	assert.Contains(t, plan.Steps[0].Changes[0].Summary, "paper 1.21.4", "default input")

	// refusals are 400s (ErrInvalidRequest)
	for name, r := range map[string]json.RawMessage{
		"unknown input":   req(map[string]any{"motd": "x", "nope": "1"}, nil),
		"missing input":   req(map[string]any{}, nil),
		"bad select":      req(map[string]any{"motd": "x", "difficulty": "insane"}, nil),
		"bad variable":    req(map[string]any{"motd": "x"}, map[string]string{"a-b": "x"}),
		"secret variable": req(map[string]any{"motd": "x"}, map[string]string{"a": "${fugu-secret:x}"}),
		"inline inputs": spinReq(func(r *network.SpinUpRequest) {
			r.Inputs = map[string]any{"motd": "x"}
		}),
	} {
		_, err := network.PlanFor(ctx, f.Env.Env, "spinup", r)
		require.Error(t, err, name)
		assert.ErrorIs(t, err, network.ErrInvalidRequest, name)
	}

	// the job stores the inputs and variables on the member, and the inventory shows them
	v := runNetJob(t, f, "spinup", req(map[string]any{"motd": "Hi"}, map[string]string{"greeting": "hello"}))
	require.Equal(t, network.StatusSuccess, v.Status, "%+v", v.Steps)
	var row models.NetworkMember
	require.NoError(t, f.Env.DB.First(&row, "proxy_name = ?", "mg-1").Error)
	args := network.ParseSpinUpArgs(row.RawSpinUpArgs)
	require.NotNil(t, args)
	assert.Equal(t, "Hi", args.Inputs["motd"])
	assert.Equal(t, "latest", args.Inputs["coreVersion"])
	assert.Equal(t, map[string]string{"greeting": "hello"}, args.Variables)
	welcome, ok := f.Files.Get(row.ServerID, "welcome.txt")
	require.True(t, ok)
	assert.Equal(t, "pvp on hello", welcome)
}

func TestInlineSpinUpVariables(t *testing.T) {
	f := newFakeNet(t)
	plan, err := network.PlanFor(context.Background(), f.Env.Env, "spinup", spinReq(func(r *network.SpinUpRequest) {
		r.Register = new(bool)
		r.Spec.Vars = map[string]string{"motd": "spec", "keep": "kept"}
		r.Spec.Files = []network.SpinUpFile{{Path: "a.txt", Template: true, Content: "{{ .Vars.motd }} {{ .Vars.keep }}"}}
		r.Variables = map[string]string{"motd": "request"}
	}))
	require.NoError(t, err)
	files, _, _ := filesStepData(t, plan)
	require.Len(t, files, 1)
	assert.Equal(t, "request kept", files[0].Content, "request variables win over the spec's vars")
}
