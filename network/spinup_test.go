package network_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func spinReq(mod func(r *network.SpinUpRequest)) json.RawMessage {
	r := network.SpinUpRequest{Name: "mg-1", Spec: &network.SpinUpSpec{Software: network.SpinUpSoftware{Type: "paper", Version: "1.21.4"}, Memory: 1024}}
	if mod != nil {
		mod(&r)
	}
	b, _ := json.Marshal(r)
	return b
}

func runNetJob(t *testing.T, f *fakeNet, action string, req json.RawMessage) *network.JobView {
	t.Helper()
	runner := network.NewRunner(f.Env.Env, func() int { return 2 })
	job, err := runner.Start(context.Background(), action, req, "", 7, "")
	require.NoError(t, err)
	runner.Wait()
	v, err := runner.View(job.ID, true)
	require.NoError(t, err)
	return v
}

func TestFreePorts(t *testing.T) {
	f := newFakeNet(t)
	require.NoError(t, config.NetworkPortRange.Set("25564-25570", false))
	t.Cleanup(func() { _ = config.NetworkPortRange.Set("25600-25799", false) })
	inv, err := network.BuildInventory(context.Background(), f.Env.Env)
	require.NoError(t, err)
	v, err := network.FreePorts(context.Background(), f.Env.Env, inv, 0, 10)
	require.NoError(t, err)
	// 25565 proxy, 25566 lobby record + variable; proxy entries use 25566 too
	assert.Equal(t, []int{25564, 25567, 25568, 25569, 25570}, v.Ports)
	assert.Equal(t, 2, v.Used)
	v, err = network.FreePorts(context.Background(), f.Env.Env, inv, 0, 2)
	require.NoError(t, err)
	assert.Equal(t, []int{25564, 25567}, v.Ports)
	// node 3 only has the EU proxy on 25565 (and proxy entries are excluded everywhere)
	v, err = network.FreePorts(context.Background(), f.Env.Env, inv, 3, 10)
	require.NoError(t, err)
	assert.Equal(t, []int{25564, 25567, 25568, 25569, 25570}, v.Ports)
}

func TestSpinUpPlan(t *testing.T) {
	f := newFakeNet(t)
	plan, err := network.PlanFor(context.Background(), f.Env.Env, "spinup", spinReq(func(r *network.SpinUpRequest) {
		r.Access = &network.SpinUpAccess{Mode: "permission", Groups: []string{"staff"}}
		r.Groups = []string{"minigames"}
		r.Try = true
	}))
	require.NoError(t, err)
	var names []string
	for _, s := range plan.Steps {
		names = append(names, s.Name)
	}
	assert.Equal(t, []string{
		"create mg-1 on LocalNode, port 25600",
		"install paper 1.21.4",
		"configure proxy forwarding (modern)",
		"start and wait until it answers",
		"register on Proxy NA",
		"register on Proxy EU",
		"server guard on Proxy NA",
		"server guard on Proxy EU",
		"LuckPerms on Proxy NA",
		"add to groups minigames",
	}, names)
	assert.True(t, plan.Sequential)
	assert.Equal(t, []string{"labsvelocity servers register mg-1 127.0.0.1:25600"}, plan.Steps[4].Commands)
	assert.Contains(t, plan.Steps[4].Changes[0].After, "mg-1 = \"127.0.0.1:25600\"")
	assert.Contains(t, plan.Steps[4].Notes[0], "after the proxy restarts")
	assert.NotContains(t, mustJSON(t, plan), testSecret, "the plan never carries the forwarding secret")

	// the EU proxy on node 3 reaches the local node through its stored extra address (the local node's hosts
	// are loopback)
	h, p := hostPort(strings.Fields(plan.Steps[5].Commands[0])[4])
	assert.Equal(t, "10.66.66.1", h)
	assert.Equal(t, 25600, p)
	assert.Contains(t, plan.Steps[5].Notes, "Proxy EU reaches LocalNode at 10.66.66.1:25600 (node address)")

	// same plan twice: same hash (no time-dependent data)
	plan2, err := network.PlanFor(context.Background(), f.Env.Env, "spinup", spinReq(func(r *network.SpinUpRequest) {
		r.Access = &network.SpinUpAccess{Mode: "permission", Groups: []string{"staff"}}
		r.Groups = []string{"minigames"}
		r.Try = true
	}))
	require.NoError(t, err)
	assert.Equal(t, plan.Hash, plan2.Hash)
}

func TestSpinUpOnOtherNode(t *testing.T) {
	f := newFakeNet(t)
	plan, err := network.PlanFor(context.Background(), f.Env.Env, "spinup", spinReq(func(r *network.SpinUpRequest) {
		r.Node = "node3"
		r.Port = 25650
	}))
	require.NoError(t, err)
	assert.Equal(t, "create mg-1 on node3, port 25650", plan.Steps[0].Name)
	// NA (local node) reaches node 3 through its private host, EU (node 3) through loopback
	assert.Equal(t, "labsvelocity servers register mg-1 10.0.0.3:25650", plan.Steps[4].Commands[0])
	assert.Equal(t, "labsvelocity servers register mg-1 127.0.0.1:25650", plan.Steps[5].Commands[0])
	assert.Contains(t, plan.Steps[0].Changes[0].Summary, "0.0.0.0:25650", "binds to all addresses when a proxy is on another node")
}

func TestSpinUpValidation(t *testing.T) {
	f := newFakeNet(t)
	cases := map[string]func(r *network.SpinUpRequest){
		"bad name":  func(r *network.SpinUpRequest) { r.Name = "Bad Name" },
		"name used": func(r *network.SpinUpRequest) { r.Name = "lobby" },
		"port used": func(r *network.SpinUpRequest) { r.Port = 25566 },
		"low port":  func(r *network.SpinUpRequest) { r.Port = 80 },
		"no spec":   func(r *network.SpinUpRequest) { r.Spec = nil },
		"software":  func(r *network.SpinUpRequest) { r.Spec.Software.Type = "velocity" },
		"memory":    func(r *network.SpinUpRequest) { r.Spec.Memory = 10 },
		"node":      func(r *network.SpinUpRequest) { r.Node = "nope" },
		"proxy":     func(r *network.SpinUpRequest) { r.Proxies = []string{"nope"} },
		"restart":   func(r *network.SpinUpRequest) { r.RestartProxies = "sometimes" },
		"file path": func(r *network.SpinUpRequest) { r.Spec.Files = []network.SpinUpFile{{Path: "../x"}} },
		"plugin":    func(r *network.SpinUpRequest) { r.Spec.Plugins = []network.SpinUpPlugin{{}} },
		"fabric build": func(r *network.SpinUpRequest) {
			r.Spec.Software = network.SpinUpSoftware{Type: "fabric", Version: "1.21.4"}
		},
		"group":     func(r *network.SpinUpRequest) { r.Groups = []string{"Bad Group"} },
		"access":    func(r *network.SpinUpRequest) { r.Access = &network.SpinUpAccess{Mode: "nah"} },
		"blueprint": func(r *network.SpinUpRequest) { id := uint(1); r.BlueprintID = &id; r.Spec = nil },
	}
	for name, mod := range cases {
		_, err := network.PlanFor(context.Background(), f.Env.Env, "spinup", spinReq(mod))
		assert.Error(t, err, name)
	}
}

func TestSpinUpBlueprintSeam(t *testing.T) {
	f := newFakeNet(t)
	prev := network.LoadSpinUpBlueprint
	network.LoadSpinUpBlueprint = func(_ context.Context, _ *network.Env, id uint, _ network.SpinUpArgs) (*network.SpinUpSpec, error) {
		return &network.SpinUpSpec{Software: network.SpinUpSoftware{Type: "paper", Version: "1.20.4"}, Memory: 3072, Groups: []string{"bp"}}, nil
	}
	t.Cleanup(func() { network.LoadSpinUpBlueprint = prev })
	id := uint(4)
	plan, err := network.PlanFor(context.Background(), f.Env.Env, "spinup", spinReq(func(r *network.SpinUpRequest) {
		r.BlueprintID = &id
		r.Spec = &network.SpinUpSpec{Memory: 4096}
	}))
	require.NoError(t, err)
	assert.Contains(t, plan.Steps[0].Changes[0].Summary, "paper 1.20.4, Java 17, 4096 MB")
	assert.Equal(t, "add to groups bp", plan.Steps[len(plan.Steps)-1].Name)
}

func TestSpinUpRunAndRollback(t *testing.T) {
	f := newFakeNet(t)
	origToml, _ := f.Files.Get("proxyna1", "velocity.toml")
	origGuard, _ := f.Files.Get("proxyna1", "plugins/beaconlabsvelocity/servers.yml")
	v := runNetJob(t, f, "spinup", spinReq(func(r *network.SpinUpRequest) {
		r.Display = "Minigame 1"
		r.Access = &network.SpinUpAccess{Mode: "permission", Groups: []string{"staff"}}
		r.Groups = []string{"minigames"}
		r.Try = true
		r.ForcedHosts = []string{"mg.example.com"}
		r.Temporary = &network.SpinUpTemporary{Minutes: 30, TeardownWhenEmptyMinutes: 10}
		r.Spec.Files = []network.SpinUpFile{{Path: "plugins/Foo/config.yml", Content: "a: 1\n"}}
	}))
	for _, s := range v.Steps {
		require.Equal(t, network.StatusSuccess, s.Status, "%s: %s\n%s", s.Name, s.Message, s.Log)
		assert.Contains(t, s.Log, "took ")
	}
	require.Len(t, f.Servers.Created, 1)
	c := f.Servers.Created[0]
	assert.Equal(t, "Minigame 1", c.Name)
	assert.Equal(t, uint(7), c.OwnerID, "the job's user owns the server")
	assert.Equal(t, "minecraft-java", c.Definition.Type.Type)
	assert.Equal(t, "minecraft", c.Definition.Query.Type)
	assert.Equal(t, "paperdl", c.Definition.Installation[1].Type)
	assert.Equal(t, "javadl", c.Definition.Execution.PreExecution[0].Type)
	assert.Equal(t, "0.0.0.0", c.Definition.Variables["ip"].Value, "the EU proxy is on another node")
	assert.Equal(t, 25600, c.Definition.Variables["port"].Value)
	_, dup := c.Definition.Installation[1].Metadata["type"]
	assert.False(t, dup, "no duplicate type keys")
	assert.Equal(t, "1.21.4", c.Definition.Variables["version"].Value)

	id := "new00001"
	paper, ok := f.Files.Get(id, "config/paper-global.yml")
	require.True(t, ok)
	assert.Contains(t, paper, "secret: "+testSecret)
	assert.Contains(t, paper, "enabled: true")
	foo, _ := f.Files.Get(id, "plugins/Foo/config.yml")
	assert.Equal(t, "a: 1\n", foo)
	assert.Contains(t, f.Servers.PowerLog, id+":install")
	assert.Contains(t, f.Servers.PowerLog, id+":start")

	for _, p := range []string{"proxyna1", "proxyeu1"} {
		toml, _ := f.Files.Get(p, "velocity.toml")
		cfg := parseVel(t, []byte(toml))
		addr, ok := cfg.Server("mg-1")
		assert.True(t, ok)
		if p == "proxyna1" {
			assert.Equal(t, "127.0.0.1:25600", addr)
		} else {
			assert.Equal(t, "10.66.66.1:25600", addr)
		}
		assert.Equal(t, []string{"lobby", "mg-1"}, cfg.Try)
		assert.Equal(t, []string{"mg-1"}, cfg.ForcedHosts["mg.example.com"])
		assert.Contains(t, f.Servers.Commands[p], "labsvelocity servers register mg-1 "+addr)
		assert.Equal(t, "beaconlabs.server.mg-1", guardOf(t, f, p)["permissions"].(map[string]any)["mg-1"])
	}
	assert.Contains(t, f.Servers.Commands["proxyna1"], "lpv group staff permission set beaconlabs.server.mg-1 true")

	var m models.NetworkMember
	require.NoError(t, f.DB.First(&m, "server_id = ?", id).Error)
	assert.True(t, m.CreatedByNetwork)
	assert.Equal(t, "mg-1", m.ProxyName)
	assert.Equal(t, network.RoleBackend, m.Role)
	require.NotNil(t, m.TemporaryUntil)
	assert.WithinDuration(t, time.Now().Add(30*time.Minute), *m.TemporaryUntil, time.Minute)
	assert.Equal(t, 10, m.TeardownWhenEmptyMinutes)
	var g models.NetworkGroup
	require.NoError(t, f.DB.First(&g, "name = ?", "minigames").Error)
	assert.Contains(t, g.RawSpec, id)

	// rolling back tears the server down again
	runner := network.NewRunner(f.Env.Env, func() int { return 1 })
	rv, err := runner.Rollback(context.Background(), v.ID, nil)
	require.NoError(t, err)
	for _, s := range rv.Steps {
		if s.Status != network.StatusRolledBack && s.CanUndo {
			t.Errorf("%s not rolled back: %s", s.Name, s.Message)
		}
	}
	toml, _ := f.Files.Get("proxyna1", "velocity.toml")
	assert.Equal(t, origToml, toml, "velocity.toml is byte-identical again")
	guard, _ := f.Files.Get("proxyna1", "plugins/beaconlabsvelocity/servers.yml")
	assert.Equal(t, origGuard, guard)
	assert.Contains(t, f.Servers.Commands["proxyeu1"], "labsvelocity servers unregister mg-1")
	assert.Contains(t, f.Servers.Commands["proxyna1"], "lpv group staff permission unset beaconlabs.server.mg-1")
	assert.Equal(t, []string{id}, f.Servers.Deleted)
	assert.Error(t, f.DB.First(&m, "server_id = ?", id).Error)
	assert.Error(t, f.DB.First(&g, "name = ?", "minigames").Error, "the group it created is gone")
}

func TestSpinUpWithoutRuntimeRegister(t *testing.T) {
	f := newFakeNet(t)
	for id, p := range f.proxies {
		p.BeaconLabs.RuntimeRegister = false
		f.proxies[id] = p
	}
	plan, err := network.PlanFor(context.Background(), f.Env.Env, "spinup", spinReq(nil))
	require.NoError(t, err)
	assert.Len(t, plan.Warnings, 2)
	assert.Empty(t, plan.Steps[4].Commands)

	v := runNetJob(t, f, "spinup", spinReq(func(r *network.SpinUpRequest) { r.RestartProxies = "restart"; r.Proxies = []string{"na"} }))
	require.Equal(t, network.StatusSuccess, v.Status)
	assert.Subset(t, f.Servers.PowerLog, []string{"proxyna1:stop", "proxyna1:start"})
	assert.NotContains(t, f.Servers.PowerLog, "proxyeu1:stop")
	for _, cmd := range f.Servers.Commands["proxyna1"] {
		assert.NotContains(t, cmd, "labsvelocity")
	}
}

func TestSpinUpRegisterError(t *testing.T) {
	f := newFakeNet(t)
	f.Servers.OnCommand = func(id, cmd string) {
		if strings.HasPrefix(cmd, "labsvelocity servers register") {
			f.Servers.AppendConsole(id, "[12:00:00 WARN]: BeaconLabs servers: error: a server named mg-1 already exists")
		}
	}
	v := runNetJob(t, f, "spinup", spinReq(func(r *network.SpinUpRequest) { r.Proxies = []string{"na"} }))
	assert.Equal(t, network.StatusPartial, v.Status)
	last := v.Steps[len(v.Steps)-1]
	assert.Equal(t, network.StatusFailed, last.Status)
	assert.Contains(t, last.Message, "already exists")
}

func TestSpinUpStandalone(t *testing.T) {
	f := newFakeNet(t)
	v := runNetJob(t, f, "spinup", spinReq(func(r *network.SpinUpRequest) { r.Register = new(bool) }))
	// register false: no proxy steps, no forwarding
	for _, s := range v.Steps {
		assert.NotContains(t, s.Name, "register")
		assert.NotContains(t, s.Name, "forwarding")
	}
	assert.Equal(t, network.StatusSuccess, v.Status)
	c := f.Servers.Created[0]
	assert.Equal(t, "0.0.0.0", c.Definition.Variables["ip"].Value)
	assert.Contains(t, c.Definition.Installation[3].Metadata["text"], "online-mode=true")
}

func TestDefaultJava(t *testing.T) {
	f := newFakeNet(t)
	for version, java := range map[string]string{"1.16.5": "Java 8", "1.17.1": "Java 16", "1.20.4": "Java 17", "1.20.6": "Java 21", "1.21.4": "Java 21", "26.1": "Java 25", "latest": "Java 25"} {
		plan, err := network.PlanFor(context.Background(), f.Env.Env, "spinup", spinReq(func(r *network.SpinUpRequest) { r.Spec.Software.Version = version }))
		require.NoError(t, err)
		assert.Contains(t, plan.Steps[0].Changes[0].Summary, java+",", version)
	}
}

func TestSpinUpPluginFromURL(t *testing.T) {
	f := newFakeNet(t)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("plugin.yml")
	_, _ = w.Write([]byte("name: Foo\nversion: 1.0\nmain: foo.Foo\n"))
	require.NoError(t, zw.Close())
	jar := buf.Bytes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(jar) }))
	t.Cleanup(srv.Close)
	store := &network.ArtifactStore{DB: f.DB, Dir: t.TempDir(), MaxBytes: 1 << 20, Client: srv.Client()}
	prev := network.ArtifactsFor
	network.ArtifactsFor = func(*network.Env) *network.ArtifactStore { return store }
	t.Cleanup(func() { network.ArtifactsFor = prev })

	v := runNetJob(t, f, "spinup", spinReq(func(r *network.SpinUpRequest) {
		r.Register = new(bool)
		r.Spec.Plugins = []network.SpinUpPlugin{{URL: srv.URL + "/dl/Foo-1.0.jar"}}
	}))
	require.Equal(t, network.StatusSuccess, v.Status, v.Steps)
	got, ok := f.Files.Get("new00001", "plugins/Foo-1.0.jar")
	require.True(t, ok)
	assert.Equal(t, string(jar), got)

	// a wrong checksum fails the step
	v = runNetJob(t, f, "spinup", spinReq(func(r *network.SpinUpRequest) {
		r.Name = "mg-2"
		r.Register = new(bool)
		r.Spec.Plugins = []network.SpinUpPlugin{{URL: srv.URL + "/dl/Bar.jar", SHA256: strings.Repeat("a", 64)}}
	}))
	assert.Equal(t, network.StatusPartial, v.Status)
}

// registration on every proxy uses the address that proxy already uses for the new server's node
func TestSpinUpRegistersWithProxyAddress(t *testing.T) {
	cases := []struct {
		name     string
		euLobby  string
		extra    bool
		local    []string
		wantEU   string
		wantWarn bool
	}{
		{"learned from the EU proxy's entries beats the stored address", "wg-nc1.lan:25566", true, nil, "wg-nc1.lan:25600", false},
		{"stored extra address", "127.0.0.1:25566", true, nil, "10.66.66.1:25600", false},
		{"interface address is a guess", "127.0.0.1:25566", false, []string{"10.66.66.1", "198.51.100.1"}, "198.51.100.1:25600", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeNet(t)
			stubAddresses(t, c.local, nil)
			if !c.extra {
				require.NoError(t, f.DB.Where("1 = 1").Delete(&models.NetworkNodeAddress{}).Error)
			}
			toml, _ := f.Files.Get("proxyeu1", "velocity.toml")
			f.Files.Put("proxyeu1", "velocity.toml", strings.Replace(toml, `lobby = "127.0.0.1:25566"`, `lobby = "`+c.euLobby+`"`, 1))

			plan, err := network.PlanFor(context.Background(), f.Env.Env, "spinup", spinReq(nil))
			require.NoError(t, err)
			assert.Equal(t, []string{"labsvelocity servers register mg-1 127.0.0.1:25600"}, plan.Steps[4].Commands, "NA is on the same node")
			assert.Equal(t, []string{"labsvelocity servers register mg-1 " + c.wantEU}, plan.Steps[5].Commands)
			assert.Contains(t, plan.Steps[5].Changes[0].After, `mg-1 = "`+c.wantEU+`"`)
			guess := false
			for _, w := range plan.Warnings {
				if strings.Contains(w, "is a guess") {
					guess = true
				}
			}
			assert.Equal(t, c.wantWarn, guess, plan.Warnings)
		})
	}
}
