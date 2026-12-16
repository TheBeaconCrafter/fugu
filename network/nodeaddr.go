package network

import (
	"context"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/services"
)

// Node addresses (docs/features/network.md, "Node addresses"). A proxy reaches a backend on its own node through
// 127.0.0.1 and a backend on another node through some address of that node: its public or private host, a
// WireGuard or LAN address, an IP its host name resolves to. The AddressBook collects every address known per
// node, maps proxy entries to servers with it and picks the address a proxy should use for a new entry.

// Address sources, as the API reports them.
const (
	AddrSourcePublicHost  = "public host"
	AddrSourcePrivateHost = "private host"
	AddrSourceExtra       = "node address"
	AddrSourceInterface   = "interface"
	AddrSourceDNS         = "dns"
	AddrSourceLearned     = "learned"
	AddrSourceLoopback    = "same node"
)

// Resolver looks up the IP addresses of a host name.
type Resolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// HostResolver resolves node host names and proxy entry hosts: 2 s per lookup, answers kept 5 minutes, failures
// 1 minute. Tests replace it.
var HostResolver Resolver = NewCachingResolver(net.DefaultResolver, 2*time.Second, 5*time.Minute, time.Minute)

// LocalAddresses lists the addresses of the panel's own network interfaces, which are the local node's. Tests
// replace it.
var LocalAddresses = interfaceAddresses

// CachingResolver bounds and caches host name lookups.
type CachingResolver struct {
	next    Resolver
	timeout time.Duration
	ttl     time.Duration
	negTTL  time.Duration
	now     func() time.Time

	mu      sync.Mutex
	entries map[string]resolverEntry
}

type resolverEntry struct {
	addrs   []string
	err     error
	expires time.Time
}

// NewCachingResolver wraps a resolver with a per-lookup timeout and a cache.
func NewCachingResolver(next Resolver, timeout, ttl, negTTL time.Duration) *CachingResolver {
	return &CachingResolver{next: next, timeout: timeout, ttl: ttl, negTTL: negTTL, now: time.Now, entries: map[string]resolverEntry{}}
}

// LookupHost returns the cached answer or asks the wrapped resolver.
func (r *CachingResolver) LookupHost(ctx context.Context, host string) ([]string, error) {
	host = normHost(host)
	r.mu.Lock()
	if e, ok := r.entries[host]; ok && r.now().Before(e.expires) {
		r.mu.Unlock()
		return e.addrs, e.err
	}
	r.mu.Unlock()
	lctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	addrs, err := r.next.LookupHost(lctx, host)
	if ctx.Err() != nil {
		// the caller gave up: don't remember that as an answer
		return nil, ctx.Err()
	}
	ttl := r.ttl
	if err != nil || len(addrs) == 0 {
		ttl = r.negTTL
	}
	r.mu.Lock()
	r.entries[host] = resolverEntry{addrs: addrs, err: err, expires: r.now().Add(ttl)}
	r.mu.Unlock()
	return addrs, err
}

// virtualInterfaces are name prefixes of container and VM bridges. Their addresses (172.17.0.1, 10.0.0.1, ...)
// exist on many hosts at once, so they never identify the local node.
var virtualInterfaces = []string{"docker", "br-", "veth", "virbr", "vnet", "cni", "flannel", "cali", "cilium", "kube",
	"lxc", "lxd", "podman", "pelican", "vxlan", "tun-docker", "weave", "zt-docker"}

func isVirtualInterface(name string) bool {
	name = strings.ToLower(name)
	for _, p := range virtualInterfaces {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// interfaceAddresses returns the unicast addresses of the up, non-loopback, non-bridge interfaces.
func interfaceAddresses() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || isVirtualInterface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
				continue
			}
			out = append(out, ip.String())
		}
	}
	return out
}

// normHost lowercases a host, drops brackets and a trailing dot, and writes IPs in canonical form.
func normHost(h string) string {
	h = strings.TrimSuffix(strings.ToLower(strings.Trim(strings.TrimSpace(h), "[]")), ".")
	if ip := net.ParseIP(h); ip != nil {
		return ip.String()
	}
	return h
}

// isPrivateIP reports whether host is an RFC 1918, CGNAT (100.64.0.0/10) or unique local IPv6 address.
func isPrivateIP(host string) bool {
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if ip.IsPrivate() {
		return true
	}
	_, cgnat, _ := net.ParseCIDR("100.64.0.0/10")
	return cgnat.Contains(ip)
}

// AddressTarget is a server a proxy entry can point to.
type AddressTarget struct {
	ServerID string
	NodeID   uint
	Port     int
	// IP is the address the server binds to (0.0.0.0 or empty for all).
	IP string
}

// AddressEntry is a proxy entry with the proxy it belongs to.
type AddressEntry struct {
	ProxyID   string
	ProxyNode uint
	Address   string
	// ServerID is the server the entry maps to (set for LearnRoutes).
	ServerID string
}

// KnownAddress is one address of a node and where it comes from.
type KnownAddress struct {
	Address string `json:"address"`
	Source  string `json:"source"`
}

// NodeRoute is the host proxies on one node use for another node, learned from their entries.
type NodeRoute struct {
	FromNodeID uint   `json:"fromNodeId"`
	Host       string `json:"host"`
}

// BackendHost is the address a proxy should use for a backend, with how it was chosen.
type BackendHost struct {
	Address string `json:"address"`
	Source  string `json:"source"`
	// Guess is true when no configured or learned address exists and an interface address was picked.
	Guess bool `json:"guess,omitempty"`
}

type bookNode struct {
	id          uint
	name        string
	local       bool
	publicHost  string
	privateHost string
	extra       []string
	interfaces  []string
}

// AddressBook knows which hosts reach which node. It is safe for concurrent use.
type AddressBook struct {
	resolver Resolver

	mu    sync.Mutex
	nodes map[uint]*bookNode
	// hosts maps a normalized host or IP to the nodes it reaches, with the first source.
	hosts map[string]map[uint]string
	// resolved holds the IPs of host names looked up through this book.
	resolved map[string][]string
	// routes maps (proxy node, target node) to the host the proxy entries use.
	routes map[[2]uint]string
	// local holds the panel machine's own interface addresses.
	local map[string]bool
}

// NewAddressBook builds a book from nodes, their extra addresses and the local node's interface addresses.
// Host names are resolved through r (nil: no lookups).
func NewAddressBook(ctx context.Context, nodes []*models.Node, extra map[uint][]string, local []string, r Resolver) *AddressBook {
	b := &AddressBook{resolver: r, nodes: map[uint]*bookNode{}, hosts: map[string]map[uint]string{},
		resolved: map[string][]string{}, routes: map[[2]uint]string{}, local: map[string]bool{}}
	for _, a := range local {
		if h := normHost(a); h != "" && !isLocalHost(h) {
			b.local[h] = true
		}
	}
	for _, n := range nodes {
		if n == nil {
			continue
		}
		b.addNode(n)
	}
	for id, addrs := range extra {
		bn := b.nodes[id]
		if bn == nil {
			bn = &bookNode{id: id}
			b.nodes[id] = bn
		}
		for _, a := range addrs {
			bn.extra = append(bn.extra, a)
			b.addHost(a, id, AddrSourceExtra)
		}
	}
	for _, bn := range b.nodes {
		if !bn.local {
			continue
		}
		for _, a := range local {
			if isLocalHost(normHost(a)) {
				continue
			}
			bn.interfaces = append(bn.interfaces, normHost(a))
			b.addHost(a, bn.id, AddrSourceInterface)
		}
	}
	// resolve the node host names
	var names []string
	for h := range b.hosts {
		if net.ParseIP(h) == nil {
			names = append(names, h)
		}
	}
	b.Prefetch(ctx, names)
	for _, name := range names {
		for id := range b.hosts[name] {
			for _, ip := range b.resolved[name] {
				b.addHost(ip, id, AddrSourceDNS)
			}
		}
	}
	return b
}

func (b *AddressBook) addNode(n *models.Node) {
	if _, ok := b.nodes[n.ID]; ok {
		return
	}
	bn := &bookNode{id: n.ID, name: n.Name, local: n.IsLocal(), publicHost: n.PublicHost, privateHost: n.PrivateHost}
	if n.Nickname != "" {
		bn.name = n.Nickname
	}
	b.nodes[n.ID] = bn
	b.addHost(n.PrivateHost, n.ID, AddrSourcePrivateHost)
	b.addHost(n.PublicHost, n.ID, AddrSourcePublicHost)
}

// AddNode adds a node the book does not know yet (servers can carry nodes the node list lacks).
func (b *AddressBook) AddNode(n *models.Node) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.addNode(n)
}

func (b *AddressBook) addHost(host string, id uint, source string) {
	h := normHost(host)
	if isLocalHost(h) {
		return
	}
	m := b.hosts[h]
	if m == nil {
		m = map[uint]string{}
		b.hosts[h] = m
	}
	if _, ok := m[id]; !ok {
		m[id] = source
	}
}

// Prefetch resolves host names in parallel, so later Map calls don't wait for DNS one by one.
func (b *AddressBook) Prefetch(ctx context.Context, hosts []string) {
	if b.resolver == nil {
		return
	}
	var todo []string
	seen := map[string]bool{}
	b.mu.Lock()
	for _, h := range hosts {
		h = normHost(h)
		if h == "" || seen[h] || net.ParseIP(h) != nil || isLocalHost(h) {
			continue
		}
		seen[h] = true
		if _, ok := b.resolved[h]; !ok {
			todo = append(todo, h)
		}
	}
	b.mu.Unlock()
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, h := range todo {
		wg.Add(1)
		go func(h string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			addrs, _ := b.resolver.LookupHost(ctx, h)
			ips := make([]string, 0, len(addrs))
			for _, a := range addrs {
				ips = append(ips, normHost(a))
			}
			b.mu.Lock()
			b.resolved[h] = ips
			b.mu.Unlock()
		}(h)
	}
	wg.Wait()
}

// nodesFor returns the nodes a (non-loopback) host reaches: directly, or through the IPs it resolves to.
func (b *AddressBook) nodesFor(ctx context.Context, host string) map[uint]bool {
	h := normHost(host)
	if net.ParseIP(h) == nil {
		b.Prefetch(ctx, []string{h})
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[uint]bool{}
	for id := range b.hosts[h] {
		out[id] = true
	}
	for _, ip := range b.resolved[h] {
		for id := range b.hosts[ip] {
			out[id] = true
		}
	}
	return out
}

// Map finds the server a proxy entry's address points to. A loopback host means the proxy's node; any other
// host must be a known address of a node (or the IP a server binds to). The port then has to pick exactly one
// server: an unknown host or two servers on the same port give "" (external or ambiguous), never a guess.
func (b *AddressBook) Map(ctx context.Context, addr string, proxyNode uint, proxyID string, targets []AddressTarget) string {
	host, port := SplitAddress(addr)
	if port == 0 {
		return ""
	}
	host = normHost(host)
	loopback := isLocalHost(host)
	var nodes map[uint]bool
	if loopback {
		nodes = map[uint]bool{proxyNode: true}
	} else {
		nodes = b.nodesFor(ctx, host)
	}
	match := ""
	for _, t := range targets {
		if t.ServerID == proxyID || t.Port != port {
			continue
		}
		bound := !loopback && t.IP != "" && !isLocalHost(normHost(t.IP)) && normHost(t.IP) == host
		if !nodes[t.NodeID] && !bound {
			continue
		}
		if match != "" && match != t.ServerID {
			return ""
		}
		match = t.ServerID
	}
	return match
}

// LearnHosts learns unknown private addresses (WireGuard, LAN) from proxy entries. A host is learned for a node
// only when it is a private IP that no node claims yet, at least two entries use it with different ports, and
// exactly one node runs a (non-proxy) server on every one of those ports. Public hosts are never learned this
// way: they are often other people's servers.
func (b *AddressBook) LearnHosts(ctx context.Context, entries []AddressEntry, targets []AddressTarget) {
	proxies := map[string]bool{}
	for _, e := range entries {
		proxies[e.ProxyID] = true
	}
	ports := map[string]map[int]bool{}
	for _, e := range entries {
		host, port := SplitAddress(e.Address)
		host = normHost(host)
		if port == 0 || isLocalHost(host) || !isPrivateIP(host) {
			continue
		}
		if ports[host] == nil {
			ports[host] = map[int]bool{}
		}
		ports[host][port] = true
	}
	hosts := make([]string, 0, len(ports))
	for h := range ports {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	for _, h := range hosts {
		ps := ports[h]
		if len(ps) < 2 || len(b.nodesFor(ctx, h)) > 0 {
			continue
		}
		onNode := map[uint]map[int]bool{}
		for _, t := range targets {
			if proxies[t.ServerID] || !ps[t.Port] {
				continue
			}
			if onNode[t.NodeID] == nil {
				onNode[t.NodeID] = map[int]bool{}
			}
			onNode[t.NodeID][t.Port] = true
		}
		var candidates []uint
		for id, have := range onNode {
			if len(have) == len(ps) {
				candidates = append(candidates, id)
			}
		}
		if len(candidates) != 1 {
			continue
		}
		b.mu.Lock()
		if b.nodes[candidates[0]] == nil {
			b.nodes[candidates[0]] = &bookNode{id: candidates[0]}
		}
		b.addHost(h, candidates[0], AddrSourceLearned)
		b.mu.Unlock()
	}
}

// LearnRoutes remembers which host proxies on one node use for servers on another node. A pair of nodes gets a
// route only when all its mapped entries agree on the host.
func (b *AddressBook) LearnRoutes(entries []AddressEntry, nodeOf map[string]uint) {
	seen := map[[2]uint]map[string]string{}
	for _, e := range entries {
		if e.ServerID == "" {
			continue
		}
		target, ok := nodeOf[e.ServerID]
		if !ok || target == e.ProxyNode {
			continue
		}
		host, _ := SplitAddress(e.Address)
		n := normHost(host)
		if isLocalHost(n) {
			continue
		}
		key := [2]uint{e.ProxyNode, target}
		if seen[key] == nil {
			seen[key] = map[string]string{}
		}
		if _, ok := seen[key][n]; !ok {
			seen[key][n] = strings.Trim(strings.TrimSpace(host), "[]")
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for key, hosts := range seen {
		if len(hosts) != 1 {
			delete(b.routes, key)
			continue
		}
		for _, h := range hosts {
			b.routes[key] = h
		}
	}
}

// BackendAddress is the address a proxy on proxyNode should use for a backend on target, port port:
// 127.0.0.1 on the same node, otherwise the host the proxies on proxyNode already use for target, the node's
// first extra address, its private host, its public host, and for the local node an interface address.
func (b *AddressBook) BackendAddress(proxyNode uint, target *models.Node, port int) BackendHost {
	hp := func(h string) string { return net.JoinHostPort(h, strconv.Itoa(port)) }
	if proxyNode == target.ID {
		return BackendHost{Address: hp("127.0.0.1"), Source: AddrSourceLoopback}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if h, ok := b.routes[[2]uint{proxyNode, target.ID}]; ok {
		return BackendHost{Address: hp(h), Source: AddrSourceLearned}
	}
	bn := b.nodes[target.ID]
	if bn != nil && len(bn.extra) > 0 {
		return BackendHost{Address: hp(bn.extra[0]), Source: AddrSourceExtra}
	}
	private, public := target.PrivateHost, target.PublicHost
	if bn != nil && bn.publicHost+bn.privateHost != "" {
		private, public = bn.privateHost, bn.publicHost
	}
	if !isLocalHost(normHost(private)) {
		return BackendHost{Address: hp(private), Source: AddrSourcePrivateHost}
	}
	if !isLocalHost(normHost(public)) {
		return BackendHost{Address: hp(public), Source: AddrSourcePublicHost}
	}
	if bn != nil {
		if ip := preferredInterface(bn.interfaces); ip != "" {
			return BackendHost{Address: hp(ip), Source: AddrSourceInterface, Guess: true}
		}
	}
	return BackendHost{Address: hp(public), Source: AddrSourcePublicHost, Guess: true}
}

// preferredInterface picks a public IPv4 address, else a private IPv4, else the first address.
func preferredInterface(addrs []string) string {
	rank := func(a string) int {
		ip := net.ParseIP(a)
		switch {
		case ip == nil:
			return 4
		case ip.To4() != nil && !isPrivateIP(a):
			return 0
		case ip.To4() != nil:
			return 1
		case !isPrivateIP(a):
			return 2
		}
		return 3
	}
	best := ""
	for _, a := range addrs {
		if best == "" || rank(a) < rank(best) {
			best = a
		}
	}
	return best
}

// IsPanelHost reports whether a host is the panel's own machine: loopback, one of the panel's interface
// addresses (directly or through DNS), or an address of the panel's local node (or of a node whose address is
// loopback).
func (b *AddressBook) IsPanelHost(ctx context.Context, host string) bool {
	h := normHost(host)
	if h == "" {
		return false
	}
	if isLocalHost(h) {
		return true
	}
	ids := b.nodesFor(ctx, h)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.local[h] {
		return true
	}
	for _, ip := range b.resolved[h] {
		if b.local[ip] {
			return true
		}
	}
	for id := range ids {
		bn := b.nodes[id]
		if bn == nil {
			continue
		}
		first := bn.privateHost
		if first == "" {
			first = bn.publicHost
		}
		if bn.local || (first != "" && isLocalHost(normHost(first))) {
			return true
		}
	}
	return false
}

// NodeHosts lists the addresses the panel may reach a node through besides its public host: its private host and
// extra addresses, in that order.
func (b *AddressBook) NodeHosts(nodeID uint) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	bn := b.nodes[nodeID]
	if bn == nil {
		return nil
	}
	var out []string
	if bn.privateHost != "" && normHost(bn.privateHost) != normHost(bn.publicHost) {
		out = append(out, bn.privateHost)
	}
	return append(out, bn.extra...)
}

// Known lists a node's addresses with their sources, sorted.
func (b *AddressBook) Known(nodeID uint) []KnownAddress {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []KnownAddress{}
	for h, m := range b.hosts {
		if src, ok := m[nodeID]; ok {
			out = append(out, KnownAddress{Address: h, Source: src})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}

// Routes lists the learned hosts proxies on other nodes use for nodeID.
func (b *AddressBook) Routes(nodeID uint) []NodeRoute {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []NodeRoute{}
	for key, h := range b.routes {
		if key[1] == nodeID {
			out = append(out, NodeRoute{FromNodeID: key[0], Host: h})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FromNodeID < out[j].FromNodeID })
	return out
}

// LoadNodeAddresses reads the stored extra addresses per node (empty when the table is missing).
func LoadNodeAddresses(env *Env) map[uint][]string {
	var rows []models.NetworkNodeAddress
	if err := env.DB.Order("node_id, position, id").Find(&rows).Error; err != nil {
		return map[uint][]string{}
	}
	out := map[uint][]string{}
	for _, r := range rows {
		out[r.NodeID] = append(out[r.NodeID], r.Address)
	}
	return out
}

// LoadAddressBook builds the book from the panel's nodes, the stored extra addresses and the local interfaces.
// Nodes of the given servers are added when the node list lacks them.
func LoadAddressBook(ctx context.Context, env *Env, servers []*models.Server) *AddressBook {
	nodes, err := (&services.Node{DB: env.DB}).GetAll()
	if err != nil {
		nodes = []*models.Node{models.LocalNode}
	}
	for _, s := range servers {
		n := s.Node
		if n.ID == 0 && s.RawNodeID != nil {
			n.ID = *s.RawNodeID
		}
		if n.ID == models.LocalNode.ID {
			n = *models.LocalNode
		}
		found := false
		for _, have := range nodes {
			if have.ID == n.ID {
				found = true
				break
			}
		}
		if !found {
			nn := n
			nodes = append(nodes, &nn)
		}
	}
	return NewAddressBook(ctx, nodes, LoadNodeAddresses(env), LocalAddresses(), HostResolver)
}

// TargetsOf lists servers as address targets.
func TargetsOf(servers []*models.Server) []AddressTarget {
	out := make([]AddressTarget, 0, len(servers))
	for _, s := range servers {
		out = append(out, AddressTarget{ServerID: s.Identifier, NodeID: NodeIDOf(s), Port: int(s.Port), IP: s.IP})
	}
	return out
}

// addressBookFor returns the inventory's book, or builds one from the inventory (inventories built by tests or
// other code may lack it) and learns from its mapped entries.
func addressBookFor(ctx context.Context, env *Env, inv *Inventory) *AddressBook {
	if inv.Addresses != nil {
		return inv.Addresses
	}
	var servers []*models.Server
	for _, s := range inv.Servers {
		servers = append(servers, s)
	}
	b := LoadAddressBook(ctx, env, servers)
	nodeOf := map[string]uint{}
	for _, m := range inv.Members {
		nodeOf[m.ServerID] = m.NodeID
	}
	var entries []AddressEntry
	for _, p := range inv.Proxies {
		pn := nodeOf[p.ServerID]
		for _, e := range p.Servers {
			entries = append(entries, AddressEntry{ProxyID: p.ServerID, ProxyNode: pn, Address: e.Address, ServerID: e.ServerID})
		}
	}
	b.LearnRoutes(entries, nodeOf)
	inv.Addresses = b
	return b
}
