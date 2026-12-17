package network_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func proxyRegisterReq(mod func(r *network.ProxyRegisterRequest)) json.RawMessage {
	r := network.ProxyRegisterRequest{Selector: network.Selector{Servers: []string{"event001"}}}
	if mod != nil {
		mod(&r)
	}
	b, _ := json.Marshal(r)
	return b
}

// newFakeNetWithEvent is the fake network plus "Build Event", a server on no proxy.
func newFakeNetWithEvent(t *testing.T) *fakeNet {
	f := newFakeNet(t)
	node0 := uint(0)
	f.Env.Servers.Add(&models.Server{Identifier: "event001", Name: "Build Event", RawNodeID: &node0, Port: 25570, Type: "minecraft-java"},
		&pufferpanel.Server{})
	return f
}

func TestProxyRegisterPlan(t *testing.T) {
	f := newFakeNetWithEvent(t)
	plan, err := network.PlanFor(context.Background(), f.Env.Env, "proxy-register", proxyRegisterReq(nil))
	require.NoError(t, err)
	require.Len(t, plan.Steps, 2)
	assert.Equal(t, "add Build Event to Proxy EU as build-event", plan.Steps[0].Name)
	assert.Equal(t, "add Build Event to Proxy NA as build-event", plan.Steps[1].Name)
	assert.Equal(t, []string{"labsvelocity servers register build-event 127.0.0.1:25570"}, plan.Steps[1].Commands)
	assert.Contains(t, plan.Steps[1].Changes[0].After, "build-event = \"127.0.0.1:25570\"")
	// the EU proxy is on another node and reaches the local node through its stored address
	assert.Equal(t, []string{"labsvelocity servers register build-event 10.66.66.1:25570"}, plan.Steps[0].Commands)

	// one proxy and a name of its own
	plan, err = network.PlanFor(context.Background(), f.Env.Env, "proxy-register", proxyRegisterReq(func(r *network.ProxyRegisterRequest) {
		r.Proxies = []string{"Proxy NA"}
		r.Name = "event"
		r.Try = true
	}))
	require.NoError(t, err)
	require.Len(t, plan.Steps, 1)
	assert.Equal(t, "proxyna1", plan.Steps[0].ServerID)
	assert.Contains(t, plan.Steps[0].Changes[0].After, "event = \"127.0.0.1:25570\"")
}

func TestProxyRegisterSkipsWhatIsThere(t *testing.T) {
	f := newFakeNetWithEvent(t)
	plan, err := network.PlanFor(context.Background(), f.Env.Env, "proxy-register", proxyRegisterReq(func(r *network.ProxyRegisterRequest) {
		r.Selector.Servers = []string{"lobby001", "proxyna1"}
	}))
	require.NoError(t, err)
	assert.Empty(t, plan.Steps)
	assert.Contains(t, plan.Warnings, "lobby is already on Proxy NA")
	assert.Contains(t, plan.Warnings, "Proxy NA is a proxy itself and is left out")
}

func TestProxyRegisterValidation(t *testing.T) {
	f := newFakeNetWithEvent(t)
	cases := map[string]func(r *network.ProxyRegisterRequest){
		"bad name":   func(r *network.ProxyRegisterRequest) { r.Name = "Bad Name" },
		"name taken": func(r *network.ProxyRegisterRequest) { r.Name = "lobby" },
		"name for many": func(r *network.ProxyRegisterRequest) {
			r.Name = "x"
			r.Selector.Servers = []string{"event001", "lobby001"}
		},
		"proxy":   func(r *network.ProxyRegisterRequest) { r.Proxies = []string{"nope"} },
		"restart": func(r *network.ProxyRegisterRequest) { r.RestartProxies = "sometimes" },
		"server":  func(r *network.ProxyRegisterRequest) { r.Selector.Servers = []string{"nope"} },
	}
	for name, mod := range cases {
		_, err := network.PlanFor(context.Background(), f.Env.Env, "proxy-register", proxyRegisterReq(mod))
		assert.Error(t, err, name)
	}
}

func TestProxyRegisterRunsAndUndoes(t *testing.T) {
	f := newFakeNetWithEvent(t)
	v := runNetJob(t, f, "proxy-register", proxyRegisterReq(func(r *network.ProxyRegisterRequest) { r.Proxies = []string{"proxyna1"} }))
	require.Equal(t, network.StatusSuccess, v.Status, mustJSON(t, v))
	assert.Contains(t, f.Servers.Commands["proxyna1"], "labsvelocity servers register build-event 127.0.0.1:25570")
	toml, ok := f.Files.Get("proxyna1", "velocity.toml")
	require.True(t, ok)
	assert.Contains(t, toml, "build-event = \"127.0.0.1:25570\"")

	runner := network.NewRunner(f.Env.Env, func() int { return 2 })
	_, err := runner.Rollback(context.Background(), v.ID, nil)
	require.NoError(t, err)
	toml, _ = f.Files.Get("proxyna1", "velocity.toml")
	assert.NotContains(t, toml, "build-event")
	assert.Contains(t, f.Servers.Commands["proxyna1"], "labsvelocity servers unregister build-event")
}
