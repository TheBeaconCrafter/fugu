package network_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeResolver answers from a map; unknown names fail like NXDOMAIN.
type fakeResolver struct {
	mu    sync.Mutex
	hosts map[string][]string
	calls map[string]int
	delay time.Duration
}

func (r *fakeResolver) LookupHost(ctx context.Context, host string) ([]string, error) {
	r.mu.Lock()
	if r.calls == nil {
		r.calls = map[string]int{}
	}
	r.calls[host]++
	addrs, ok := r.hosts[host]
	delay := r.delay
	r.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if !ok {
		return nil, errors.New("no such host")
	}
	return addrs, nil
}

func (r *fakeResolver) count(host string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls[host]
}

// stubAddresses replaces the local interface addresses and the resolver for one test.
func stubAddresses(t *testing.T, local []string, r network.Resolver) {
	t.Helper()
	if r == nil {
		r = &fakeResolver{}
	}
	prevLocal, prevRes := network.LocalAddresses, network.HostResolver
	network.LocalAddresses = func() []string { return local }
	network.HostResolver = r
	t.Cleanup(func() { network.LocalAddresses, network.HostResolver = prevLocal, prevRes })
}

// prodLike is shaped after a real two-proxy network: the panel's local node (NA proxy and most backends), a
// node reached by host name (nc-alex-man), a laptop reached over WireGuard (t430s) and the EU proxy's node.
var (
	pLocal = &models.Node{ID: 0, Name: "LocalNode", PublicHost: "127.0.0.1", PrivateHost: "127.0.0.1", Local: true}
	pAlex  = &models.Node{ID: 2, Name: "nc-alex-man", PublicHost: "nc-alex-man.example.org", PrivateHost: "nc-alex-man.example.org"}
	pT430  = &models.Node{ID: 3, Name: "T430S", PublicHost: "10.66.66.9", PrivateHost: "10.66.66.9"}
	pEU    = &models.Node{ID: 4, Name: "nc-nano-nur", PublicHost: "nc-nano-nur.example.org", PrivateHost: "nc-nano-nur.example.org"}

	prodResolver = map[string][]string{
		"nc-alex-man.example.org": {"152.53.243.47"},
		"nc-nano-nur.example.org": {"37.120.179.213"},
		"panel.example.org":       {"152.53.52.102"},
		"play.partner.net":        {"198.51.100.20"},
	}
	prodLocal   = []string{"152.53.52.102", "10.66.66.1", "100.64.0.15"}
	prodTargets = []network.AddressTarget{
		{ServerID: "naproxy", NodeID: 0, Port: 25565, IP: "0.0.0.0"},
		{ServerID: "bungee", NodeID: 0, Port: 25565, IP: "0.0.0.0"},
		{ServerID: "trackwork", NodeID: 0, Port: 25565, IP: "0.0.0.0"},
		{ServerID: "survival", NodeID: 0, Port: 25561, IP: "0.0.0.0"},
		{ServerID: "lobby", NodeID: 0, Port: 25566, IP: "0.0.0.0"},
		{ServerID: "fun", NodeID: 0, Port: 25567, IP: "0.0.0.0"},
		{ServerID: "private", NodeID: 2, Port: 25565, IP: "0.0.0.0"},
		{ServerID: "ente", NodeID: 2, Port: 25566, IP: "0.0.0.0"},
		{ServerID: "entemods", NodeID: 2, Port: 25567, IP: "0.0.0.0"},
		{ServerID: "bound", NodeID: 2, Port: 25590, IP: "192.0.2.50"},
		{ServerID: "local", NodeID: 3, Port: 25565, IP: "0.0.0.0"},
		{ServerID: "euproxy", NodeID: 4, Port: 25565, IP: "0.0.0.0"},
		{ServerID: "eubackend", NodeID: 4, Port: 25580, IP: "0.0.0.0"},
	}
)

func prodBook(t *testing.T, resolver map[string][]string, extra map[uint][]string) *network.AddressBook {
	t.Helper()
	return network.NewAddressBook(context.Background(), []*models.Node{pLocal, pAlex, pT430, pEU}, extra, prodLocal,
		&fakeResolver{hosts: resolver})
}

func TestAddressBookMap(t *testing.T) {
	extra := map[uint][]string{4: {"10.66.66.7"}}
	cases := []struct {
		name     string
		resolver map[string][]string
		proxy    string
		node     uint
		addr     string
		want     string
	}{
		{"loopback on the proxy's node", prodResolver, "naproxy", 0, "127.0.0.1:25566", "lobby"},
		{"localhost name", prodResolver, "naproxy", 0, "localhost:25561", "survival"},
		{"loopback with two servers on the port is ambiguous", prodResolver, "naproxy", 0, "127.0.0.1:25565", ""},
		{"public IP of a node found through DNS", prodResolver, "naproxy", 0, "152.53.243.47:25566", "ente"},
		{"same IP without DNS is unknown, the lobby's port does not count", nil, "naproxy", 0, "152.53.243.47:25566", ""},
		{"node host name", prodResolver, "naproxy", 0, "nc-alex-man.example.org:25567", "entemods"},
		{"WireGuard private host", prodResolver, "naproxy", 0, "10.66.66.9:25565", "local"},
		{"unknown WireGuard peer", prodResolver, "naproxy", 0, "10.66.66.4:25565", ""},
		{"external host name", prodResolver, "naproxy", 0, "play.partner.net:25566", ""},
		{"external IP with a port the lobby uses", prodResolver, "naproxy", 0, "203.0.113.5:25566", ""},
		{"node's extra address", prodResolver, "naproxy", 0, "10.66.66.7:25580", "eubackend"},
		{"server bound to an IP", prodResolver, "naproxy", 0, "192.0.2.50:25590", "bound"},
		{"no port number", prodResolver, "naproxy", 0, "127.0.0.1:x", ""},
		{"remote proxy: local node's WireGuard address", prodResolver, "euproxy", 4, "10.66.66.1:25566", "lobby"},
		{"remote proxy: local node's public IP", prodResolver, "euproxy", 4, "152.53.52.102:25561", "survival"},
		{"remote proxy: name resolving to the local node", prodResolver, "euproxy", 4, "panel.example.org:25567", "fun"},
		{"remote proxy: Tailscale address", prodResolver, "euproxy", 4, "100.64.0.15:25566", "lobby"},
		{"remote proxy: loopback is its own node", prodResolver, "euproxy", 4, "127.0.0.1:25580", "eubackend"},
		{"remote proxy: loopback port only used elsewhere", prodResolver, "euproxy", 4, "127.0.0.1:25566", ""},
		{"remote proxy: other node through DNS", prodResolver, "euproxy", 4, "152.53.243.47:25565", "private"},
		{"remote proxy: local docker bridge is not the local node", prodResolver, "euproxy", 4, "172.17.0.1:25566", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			book := prodBook(t, c.resolver, extra)
			assert.Equal(t, c.want, book.Map(context.Background(), c.addr, c.node, c.proxy, prodTargets))
		})
	}
}

func TestAddressBookLearnHosts(t *testing.T) {
	entries := func(proxy string, node uint, addrs ...string) []network.AddressEntry {
		var out []network.AddressEntry
		for _, a := range addrs {
			out = append(out, network.AddressEntry{ProxyID: proxy, ProxyNode: node, Address: a})
		}
		return out
	}
	cases := []struct {
		name    string
		entries []network.AddressEntry
		check   string
		want    string
	}{
		{"private host used for two ports that only the local node has", entries("euproxy", 4, "10.66.66.8:25566", "10.66.66.8:25561"),
			"10.66.66.8:25566", "lobby"},
		{"ports that two nodes have stay unknown", entries("euproxy", 4, "10.66.66.8:25565", "10.66.66.8:25566", "10.66.66.8:25567"),
			"10.66.66.8:25566", ""},
		{"a single entry is not enough", entries("euproxy", 4, "10.66.66.8:25566"), "10.66.66.8:25566", ""},
		{"public hosts are never learned", entries("euproxy", 4, "198.51.100.7:25566", "198.51.100.7:25561"), "198.51.100.7:25566", ""},
		{"a port no server uses blocks learning", entries("euproxy", 4, "10.66.66.8:25566", "10.66.66.8:25999"), "10.66.66.8:25566", ""},
		{"the proxy itself does not count", entries("euproxy", 4, "10.66.66.8:25580", "10.66.66.8:25565"), "10.66.66.8:25580", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			book := prodBook(t, prodResolver, nil)
			book.LearnHosts(context.Background(), c.entries, prodTargets)
			assert.Equal(t, c.want, book.Map(context.Background(), c.check, 4, "euproxy", prodTargets))
		})
	}
}

func TestAddressBookBackendAddress(t *testing.T) {
	type route struct {
		proxyNode uint
		addr      string
		server    string
	}
	nodeOf := map[string]uint{"lobby": 0, "survival": 0, "ente": 2, "local": 3, "eubackend": 4}
	cases := []struct {
		name      string
		extra     map[uint][]string
		local     []string
		routes    []route
		proxyNode uint
		target    *models.Node
		want      network.BackendHost
	}{
		{name: "same node uses loopback", proxyNode: 0, target: pLocal,
			want: network.BackendHost{Address: "127.0.0.1:25600", Source: network.AddrSourceLoopback}},
		{name: "same remote node uses loopback", proxyNode: 4, target: pEU,
			want: network.BackendHost{Address: "127.0.0.1:25600", Source: network.AddrSourceLoopback}},
		{name: "host the proxy already uses for that node", extra: map[uint][]string{0: {"wg.example"}}, local: prodLocal,
			routes: []route{{4, "10.66.66.1:25566", "lobby"}, {4, "10.66.66.1:25561", "survival"}}, proxyNode: 4, target: pLocal,
			want: network.BackendHost{Address: "10.66.66.1:25600", Source: network.AddrSourceLearned}},
		{name: "routes of another proxy node do not count", local: prodLocal, extra: map[uint][]string{0: {"10.66.66.1"}},
			routes: []route{{3, "152.53.52.102:25566", "lobby"}}, proxyNode: 4, target: pLocal,
			want: network.BackendHost{Address: "10.66.66.1:25600", Source: network.AddrSourceExtra}},
		{name: "proxy entries that disagree teach nothing", extra: map[uint][]string{0: {"10.66.66.1"}}, local: prodLocal,
			routes: []route{{4, "10.66.66.1:25566", "lobby"}, {4, "152.53.52.102:25561", "survival"}}, proxyNode: 4, target: pLocal,
			want: network.BackendHost{Address: "10.66.66.1:25600", Source: network.AddrSourceExtra}},
		{name: "loopback entries of the same node teach nothing", local: prodLocal,
			routes: []route{{0, "127.0.0.1:25566", "lobby"}}, proxyNode: 0, target: pAlex,
			want: network.BackendHost{Address: "nc-alex-man.example.org:25600", Source: network.AddrSourcePrivateHost}},
		{name: "extra address before the private host", extra: map[uint][]string{2: {"10.66.66.4", "10.0.9.4"}},
			proxyNode: 0, target: pAlex, want: network.BackendHost{Address: "10.66.66.4:25600", Source: network.AddrSourceExtra}},
		{name: "private host", proxyNode: 4, target: pT430,
			want: network.BackendHost{Address: "10.66.66.9:25600", Source: network.AddrSourcePrivateHost}},
		{name: "public host when the private host is loopback", proxyNode: 0,
			target: &models.Node{ID: 7, PublicHost: "eu.example.com", PrivateHost: "localhost"},
			want:   network.BackendHost{Address: "eu.example.com:25600", Source: network.AddrSourcePublicHost}},
		{name: "local node without addresses: public interface address, flagged as a guess", local: []string{"10.66.66.1", "152.53.52.102"},
			proxyNode: 4, target: pLocal,
			want: network.BackendHost{Address: "152.53.52.102:25600", Source: network.AddrSourceInterface, Guess: true}},
		{name: "nothing known: public host, flagged as a guess", proxyNode: 4, target: pLocal,
			want: network.BackendHost{Address: "127.0.0.1:25600", Source: network.AddrSourcePublicHost, Guess: true}},
		{name: "IPv6 extra address", extra: map[uint][]string{2: {"fd42:42:42::4"}}, proxyNode: 0, target: pAlex,
			want: network.BackendHost{Address: "[fd42:42:42::4]:25600", Source: network.AddrSourceExtra}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			book := network.NewAddressBook(context.Background(), []*models.Node{pLocal, pAlex, pT430, pEU}, c.extra, c.local,
				&fakeResolver{hosts: prodResolver})
			var entries []network.AddressEntry
			for _, r := range c.routes {
				entries = append(entries, network.AddressEntry{ProxyID: "p", ProxyNode: r.proxyNode, Address: r.addr, ServerID: r.server})
			}
			book.LearnRoutes(entries, nodeOf)
			assert.Equal(t, c.want, book.BackendAddress(c.proxyNode, c.target, 25600))
		})
	}
}

func TestAddressBookKnownAndRoutes(t *testing.T) {
	book := prodBook(t, prodResolver, map[uint][]string{2: {"10.66.66.4"}})
	book.LearnRoutes([]network.AddressEntry{{ProxyID: "euproxy", ProxyNode: 4, Address: "10.66.66.1:25566", ServerID: "lobby"}},
		map[string]uint{"lobby": 0})
	assert.Equal(t, []network.KnownAddress{
		{Address: "10.66.66.1", Source: network.AddrSourceInterface},
		{Address: "100.64.0.15", Source: network.AddrSourceInterface},
		{Address: "152.53.52.102", Source: network.AddrSourceInterface},
	}, book.Known(0), "loopback hosts are not listed")
	assert.Equal(t, []network.KnownAddress{
		{Address: "10.66.66.4", Source: network.AddrSourceExtra},
		{Address: "152.53.243.47", Source: network.AddrSourceDNS},
		{Address: "nc-alex-man.example.org", Source: network.AddrSourcePrivateHost},
	}, book.Known(2))
	assert.Equal(t, []network.NodeRoute{{FromNodeID: 4, Host: "10.66.66.1"}}, book.Routes(0))
	assert.Empty(t, book.Routes(2))
}

func TestMapAddressWithoutBook(t *testing.T) {
	n1, n2 := uint(1), uint(2)
	proxy := &models.Server{Identifier: "proxy", RawNodeID: &n1, Node: models.Node{ID: 1, PublicHost: "na.example.com", PrivateHost: "10.0.0.1"}}
	servers := []*models.Server{
		proxy,
		{Identifier: "lobby", RawNodeID: &n1, Node: proxy.Node, Port: 25566},
		{Identifier: "eu", RawNodeID: &n2, Node: models.Node{ID: 2, PublicHost: "eu.example.com", PrivateHost: "10.0.0.2"}, Port: 25566},
	}
	assert.Equal(t, "lobby", network.MapAddress("127.0.0.1:25566", proxy, servers))
	assert.Equal(t, "eu", network.MapAddress("10.0.0.2:25566", proxy, servers))
	assert.Equal(t, "eu", network.MapAddress("EU.example.com:25566", proxy, servers))
	assert.Equal(t, "", network.MapAddress("203.0.113.1:25566", proxy, servers))
}

func TestCachingResolver(t *testing.T) {
	r := &fakeResolver{hosts: map[string][]string{"a.example": {"192.0.2.1"}}}
	c := network.NewCachingResolver(r, 50*time.Millisecond, time.Minute, time.Minute)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		addrs, err := c.LookupHost(ctx, "A.example.")
		require.NoError(t, err)
		assert.Equal(t, []string{"192.0.2.1"}, addrs)
	}
	assert.Equal(t, 1, r.count("a.example"), "answers are cached and names normalized")
	for i := 0; i < 2; i++ {
		_, err := c.LookupHost(ctx, "missing.example")
		assert.Error(t, err)
	}
	assert.Equal(t, 1, r.count("missing.example"), "failures are cached too")

	slow := &fakeResolver{hosts: map[string][]string{"slow.example": {"192.0.2.2"}}, delay: time.Second}
	c = network.NewCachingResolver(slow, 20*time.Millisecond, time.Minute, time.Minute)
	start := time.Now()
	_, err := c.LookupHost(ctx, "slow.example")
	assert.Error(t, err)
	assert.Less(t, time.Since(start), 500*time.Millisecond, "lookups are bounded by the timeout")
}

func TestNormalizeNodeAddresses(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want []string
		err  bool
	}{
		{"clean and dedupe", []string{" 10.66.66.1 ", "WG.Example.org.", "10.66.66.1", ""}, []string{"10.66.66.1", "wg.example.org"}, false},
		{"IPv6", []string{"[fd42:42:42::1]"}, []string{"fd42:42:42::1"}, false},
		{"no port", []string{"10.66.66.1:25565"}, nil, true},
		{"no scheme", []string{"http://wg.example.org"}, nil, true},
		{"no loopback", []string{"127.0.0.1"}, nil, true},
		{"no localhost", []string{"localhost"}, nil, true},
		{"no unspecified", []string{"0.0.0.0"}, nil, true},
		{"bad label", []string{"wg_.example"}, nil, true},
		{"empty list", nil, []string{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := network.NormalizeNodeAddresses(c.in)
			if c.err {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
	many := make([]string, network.MaxNodeAddresses+1)
	for i := range many {
		many[i] = "10.0.0." + string(rune('a'+i)) + ".example"
	}
	_, err := network.NormalizeNodeAddresses(many)
	assert.Error(t, err)
}
