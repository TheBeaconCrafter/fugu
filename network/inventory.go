package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
)

// Inventory is the network as detected right now.
type Inventory struct {
	Members   []MemberView       `json:"members"`
	Proxies   []ProxyView        `json:"proxies"`
	Groups    []GroupView        `json:"groups"`
	Externals []ProxyServerEntry `json:"externals"`
	Warnings  []Warning          `json:"warnings"`
	// Detections holds the full detection (plugins, mods) per server id.
	Detections map[string]*Detection `json:"-"`
	// Guards holds the BeaconLabs server guard per proxy server id (proxies without BeaconLabs are missing).
	Guards map[string]*BeaconLabsGuard `json:"-"`
	// ProxyConfigs holds the parsed proxy config per proxy server id.
	ProxyConfigs map[string]*ProxyConfig `json:"-"`
	// GroupSpecs holds the stored groups by name.
	GroupSpecs map[string]GroupSpec `json:"-"`
	// Servers holds the server records by id (excluded servers included).
	Servers map[string]*models.Server `json:"-"`
	// Addresses knows which hosts reach which node (and what proxies use per node), see nodeaddr.go.
	Addresses *AddressBook `json:"-"`
	// Excluded holds the ids of the servers excluded from the network screen. They are not detected and appear
	// nowhere else in the inventory.
	Excluded map[string]bool `json:"-"`
}

// Member returns the member with a server id, proxy name, slug or name (see Selector), or nil.
func (inv *Inventory) Member(ref string) *MemberView {
	if inv == nil {
		return nil
	}
	return FindMember(inv.Members, ref)
}

// Inventory limits: a dead node must not hang the overview.
var (
	// InventoryCallTimeout bounds each daemon call of the inventory.
	InventoryCallTimeout = 5 * time.Second
	// InventoryJarTimeout bounds reading a jar (download from the node) for inspection.
	InventoryJarTimeout = 60 * time.Second
	// InventoryConcurrency is how many servers are detected at the same time.
	InventoryConcurrency = 8
	// ExpiringSoon is how close a temporary server's expiry must be for a warning.
	ExpiringSoon = 24 * time.Hour
)

// Warning severities.
const (
	SeverityInfo    = "info"
	SeverityWarning = "warning"
	SeverityError   = "error"
)

// BuildInventory detects every server and reads every proxy's server list.
//
// Other parts call BuildInventory and may replace the variable in their tests.
var BuildInventory = buildInventory

// IsMinecraftType reports whether a server type belongs to the network by default.
func IsMinecraftType(t string) bool {
	t = strings.ToLower(t)
	if strings.Contains(t, "bedrock") {
		return false
	}
	if strings.Contains(t, "minecraft") {
		return true
	}
	switch t {
	case SoftwareVelocity, SoftwareBungeeCord, SoftwareWaterfall, SoftwarePaper, SoftwarePurpur, SoftwareASP, SoftwareFolia, SoftwareSpigot,
		SoftwareFabric, SoftwareForge, SoftwareNeoForge, SoftwareNanoLimbo, "java-minecraft":
		return true
	}
	return false
}

// unreachable tracks nodes that failed with a connection error or timeout during one inventory build, so
// further calls to them fail at once.
type unreachable struct {
	mu     sync.Mutex
	nodeOf map[string]uint
	down   map[uint]error
}

func (u *unreachable) check(serverID string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if err, ok := u.down[u.nodeOf[serverID]]; ok {
		return fmt.Errorf("node unreachable: %w", err)
	}
	return nil
}

func (u *unreachable) observe(serverID string, err error) {
	if err == nil || !isConnectionError(err) {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if _, ok := u.down[u.nodeOf[serverID]]; !ok {
		u.down[u.nodeOf[serverID]] = err
	}
}

func isConnectionError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return true
	}
	var ue *url.Error
	return errors.As(err, &ue)
}

// timeoutFiles bounds every call and fails fast for unreachable nodes.
type timeoutFiles struct {
	Files
	u *unreachable
}

func (f *timeoutFiles) ReadFile(ctx context.Context, serverID, p string, max int64) ([]byte, error) {
	if err := f.u.check(serverID); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, InventoryCallTimeout)
	defer cancel()
	data, err := f.Files.ReadFile(ctx, serverID, p, max)
	f.u.observe(serverID, err)
	return data, err
}

func (f *timeoutFiles) List(ctx context.Context, serverID, dir string) ([]pufferpanel.FileDesc, error) {
	if err := f.u.check(serverID); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, InventoryCallTimeout)
	defer cancel()
	out, err := f.Files.List(ctx, serverID, dir)
	f.u.observe(serverID, err)
	return out, err
}

func (f *timeoutFiles) Stat(ctx context.Context, serverID, p string) (*pufferpanel.FileDesc, error) {
	if err := f.u.check(serverID); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, InventoryCallTimeout)
	defer cancel()
	out, err := f.Files.Stat(ctx, serverID, p)
	f.u.observe(serverID, err)
	return out, err
}

type cancelReader struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (r *cancelReader) Close() error {
	err := r.ReadCloser.Close()
	r.cancel()
	return err
}

func (f *timeoutFiles) Open(ctx context.Context, serverID, p string) (io.ReadCloser, int64, error) {
	if err := f.u.check(serverID); err != nil {
		return nil, 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, InventoryJarTimeout)
	r, size, err := f.Files.Open(ctx, serverID, p)
	f.u.observe(serverID, err)
	if err != nil {
		cancel()
		return nil, 0, err
	}
	return &cancelReader{ReadCloser: r, cancel: cancel}, size, nil
}

// timeoutServers bounds the calls the inventory makes.
type timeoutServers struct {
	Servers
	u *unreachable
}

func (s *timeoutServers) Definition(ctx context.Context, serverID string) (*pufferpanel.Server, error) {
	if err := s.u.check(serverID); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, InventoryCallTimeout)
	defer cancel()
	d, err := s.Servers.Definition(ctx, serverID)
	s.u.observe(serverID, err)
	return d, err
}

func (s *timeoutServers) Running(ctx context.Context, serverID string) (bool, error) {
	if err := s.u.check(serverID); err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, InventoryCallTimeout)
	defer cancel()
	r, err := s.Servers.Running(ctx, serverID)
	s.u.observe(serverID, err)
	return r, err
}

func (s *timeoutServers) Query(ctx context.Context, serverID string) (QueryResult, error) {
	if err := s.u.check(serverID); err != nil {
		return QueryResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, InventoryCallTimeout)
	defer cancel()
	q, err := s.Servers.Query(ctx, serverID)
	s.u.observe(serverID, err)
	return q, err
}

// LoadGroupSpecs reads every stored group.
func LoadGroupSpecs(env *Env) ([]models.NetworkGroup, map[string]GroupSpec, error) {
	var rows []models.NetworkGroup
	if err := env.DB.Order("name").Find(&rows).Error; err != nil {
		return nil, nil, err
	}
	specs := make(map[string]GroupSpec, len(rows))
	for _, r := range rows {
		specs[r.Name] = ParseGroupSpec(r.RawSpec)
	}
	return rows, specs, nil
}

// ParseGroupSpec reads a stored group spec (an empty spec when it is broken).
func ParseGroupSpec(raw string) GroupSpec {
	var spec GroupSpec
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &spec)
	}
	if spec.Servers == nil {
		spec.Servers = []string{}
	}
	return spec
}

// GroupViewOf builds a group's view with its resolved members.
func GroupViewOf(row models.NetworkGroup, spec GroupSpec, members []MemberView) GroupView {
	return GroupView{Name: row.Name, Display: row.Display, Description: row.Description, Color: row.Color, Servers: spec.Servers,
		Match: spec.Match, Vars: spec.Vars, Members: ResolveGroup(spec, members)}
}

type serverResult struct {
	server  *models.Server
	row     *models.NetworkMember
	det     *Detection
	running *bool
	query   *QueryResult
	err     string
}

func buildInventory(ctx context.Context, env *Env) (*Inventory, error) {
	servers, err := env.Servers.List(ctx)
	if err != nil {
		return nil, err
	}
	var rows []models.NetworkMember
	if err := env.DB.Find(&rows).Error; err != nil {
		return nil, err
	}
	memberRows := map[string]*models.NetworkMember{}
	for i := range rows {
		memberRows[rows[i].ServerID] = &rows[i]
	}
	groupRows, specs, err := LoadGroupSpecs(env)
	if err != nil {
		return nil, err
	}

	u := &unreachable{nodeOf: map[string]uint{}, down: map[uint]error{}}
	for _, s := range servers {
		u.nodeOf[s.Identifier] = NodeIDOf(s)
	}
	tenv := &Env{DB: env.DB, Files: &timeoutFiles{Files: env.Files, u: u}, Servers: &timeoutServers{Servers: env.Servers, u: u}, Now: env.Now, Logf: env.Logf}

	excluded := map[string]bool{}
	var results []*serverResult
	for _, s := range servers {
		row := memberRows[s.Identifier]
		if row != nil && row.Excluded {
			excluded[s.Identifier] = true
			continue
		}
		if row == nil && !IsMinecraftType(s.Type) {
			continue
		}
		results = append(results, &serverResult{server: s, row: row})
	}

	limit := InventoryConcurrency
	if limit < 1 {
		limit = 1
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for _, r := range results {
		wg.Add(1)
		go func(r *serverResult) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			id := r.server.Identifier
			// status and player count are asked while the files are read
			statusDone := make(chan error, 1)
			go func() {
				running, err := tenv.Servers.Running(ctx, id)
				if err == nil {
					r.running = &running
					if running {
						if q, err := tenv.Servers.Query(ctx, id); err == nil && q.Online {
							r.query = &q
						}
					}
				}
				statusDone <- err
			}()
			r.det = Detect(ctx, tenv, id)
			if err := <-statusDone; err != nil && r.det.Error == "" {
				r.err = err.Error()
			}
		}(r)
	}
	wg.Wait()

	inv := &Inventory{Members: []MemberView{}, Proxies: []ProxyView{}, Groups: []GroupView{}, Externals: []ProxyServerEntry{},
		Warnings: []Warning{}, Detections: map[string]*Detection{}, Guards: map[string]*BeaconLabsGuard{},
		ProxyConfigs: map[string]*ProxyConfig{}, GroupSpecs: specs, Servers: map[string]*models.Server{}, Excluded: excluded}
	for _, s := range servers {
		inv.Servers[s.Identifier] = s
	}

	software := func(r *serverResult) string {
		if r.row != nil && r.row.Software != "" {
			return r.row.Software
		}
		return r.det.Software
	}

	// proxies
	var proxyResults []*serverResult
	for _, r := range results {
		inv.Detections[r.server.Identifier] = r.det
		role := ""
		if r.row != nil {
			role = r.row.Role
		}
		if role == RoleProxy || (role == "" && IsProxySoftware(software(r))) {
			proxyResults = append(proxyResults, r)
		}
	}
	proxyReads := make([]*ProxyRead, len(proxyResults))
	for i, r := range proxyResults {
		wg.Add(1)
		go func(i int, r *serverResult) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			d := *r.det
			d.Software = software(r)
			proxyReads[i] = ReadProxy(ctx, tenv, r.server, &d)
		}(i, r)
	}
	wg.Wait()

	proxyNames := map[string]string{}
	onProxies := map[string][]string{}
	externals := map[string]bool{}
	sort.SliceStable(proxyReads, func(i, j int) bool { return proxyReads[i].View.Name < proxyReads[j].View.Name })

	// map the proxy entries: first learn private addresses the entries agree on, then map, then learn which
	// host each proxy node uses for each other node (registration reuses it)
	book := LoadAddressBook(ctx, env, servers)
	inv.Addresses = book
	targets := TargetsOf(servers)
	var entries []AddressEntry
	var entryHosts []string
	for _, pr := range proxyReads {
		r := proxyResultFor(proxyResults, pr.View.ServerID)
		for _, e := range pr.View.Servers {
			entries = append(entries, AddressEntry{ProxyID: pr.View.ServerID, ProxyNode: NodeIDOf(r.server), Address: e.Address})
			host, _ := SplitAddress(e.Address)
			entryHosts = append(entryHosts, host)
		}
	}
	book.Prefetch(ctx, entryHosts)
	book.LearnHosts(ctx, entries, targets)
	nodeOf := map[string]uint{}
	for _, s := range servers {
		nodeOf[s.Identifier] = NodeIDOf(s)
	}
	entries = entries[:0]

	for i, pr := range proxyReads {
		r := proxyResultFor(proxyResults, pr.View.ServerID)
		pv := &proxyReads[i].View
		for j := range pv.Servers {
			e := &pv.Servers[j]
			e.ServerID = book.Map(ctx, e.Address, NodeIDOf(r.server), r.server.Identifier, targets)
			entries = append(entries, AddressEntry{ProxyID: pv.ServerID, ProxyNode: NodeIDOf(r.server), Address: e.Address, ServerID: e.ServerID})
			if excluded[e.ServerID] {
				// the entry stays in the proxy's list, but the excluded server is not a member
				e.Excluded = true
				continue
			}
			if e.ServerID == "" {
				key := e.Name + "|" + e.Address
				if !externals[key] {
					externals[key] = true
					inv.Externals = append(inv.Externals, *e)
				}
				continue
			}
			if _, ok := proxyNames[e.ServerID]; !ok {
				proxyNames[e.ServerID] = e.Name
			}
			if !containsString(onProxies[e.ServerID], pv.ServerID) {
				onProxies[e.ServerID] = append(onProxies[e.ServerID], pv.ServerID)
			}
		}
		pv.Running = r.running != nil && *r.running
		if r.query != nil {
			players := r.query.Players
			pv.Players = &players
		}
		if pv.Error == "" && r.det.Error != "" {
			pv.Error = r.det.Error
		}
		if pr.Guard != nil {
			inv.Guards[pv.ServerID] = pr.Guard
		}
		if pr.Config != nil {
			inv.ProxyConfigs[pv.ServerID] = pr.Config
		}
		inv.Proxies = append(inv.Proxies, *pv)
	}
	book.LearnRoutes(entries, nodeOf)

	// members
	for _, r := range results {
		s := r.server
		m := MemberView{ServerID: s.Identifier, Name: s.Name, NodeID: NodeIDOf(s), NodeName: nodeName(s), IP: s.IP, Port: int(s.Port),
			Type: s.Type, Software: software(r), Version: r.det.Version, Jar: r.det.Jar, Confidence: r.det.Confidence,
			Groups: []string{}, OnProxies: onProxies[s.Identifier], PluginCount: len(r.det.Plugins) + len(r.det.Mods)}
		if m.OnProxies == nil {
			m.OnProxies = []string{}
		}
		if s.Slug != nil {
			m.Slug = *s.Slug
		}
		if r.row != nil {
			m.Role, m.ProxyName, m.Notes = r.row.Role, r.row.ProxyName, r.row.Notes
			m.TemporaryUntil, m.TeardownWhenEmptyMinutes = r.row.TemporaryUntil, r.row.TeardownWhenEmptyMinutes
			m.CreatedByNetwork, m.BlueprintID = r.row.CreatedByNetwork, r.row.BlueprintID
			m.Temporary = TemporaryOf(r.row, EmptySince(s.Identifier))
			m.SpinUp = ParseSpinUpArgs(r.row.RawSpinUpArgs)
		}
		if m.ProxyName == "" {
			m.ProxyName = proxyNames[s.Identifier]
		}
		if m.Role == "" {
			switch {
			case IsProxySoftware(m.Software):
				m.Role = RoleProxy
			case m.Software == SoftwareNanoLimbo:
				m.Role = RoleLimbo
			case len(m.OnProxies) > 0:
				m.Role = RoleBackend
			default:
				m.Role = RoleStandalone
			}
		}
		if m.ProxyName != "" {
			for _, pid := range m.OnProxies {
				if g := inv.Guards[pid]; g != nil {
					m.Access = g.AccessFor(m.ProxyName)
					break
				}
			}
		}
		m.Running = r.running
		if r.query != nil {
			players, max := r.query.Players, r.query.MaxPlayers
			m.Players, m.MaxPlayers = &players, &max
		}
		inv.Members = append(inv.Members, m)
	}
	sort.SliceStable(inv.Members, func(i, j int) bool {
		return strings.ToLower(inv.Members[i].Name) < strings.ToLower(inv.Members[j].Name)
	})

	// groups
	for _, row := range groupRows {
		gv := GroupViewOf(row, specs[row.Name], inv.Members)
		inv.Groups = append(inv.Groups, gv)
		for _, id := range gv.Members {
			for i := range inv.Members {
				if inv.Members[i].ServerID == id {
					inv.Members[i].Groups = append(inv.Members[i].Groups, row.Name)
				}
			}
		}
	}

	inv.Warnings = inventoryWarnings(inv, results, env.now())
	return inv, nil
}

func proxyResultFor(results []*serverResult, id string) *serverResult {
	for _, r := range results {
		if r.server.Identifier == id {
			return r
		}
	}
	return nil
}

func nodeName(s *models.Server) string {
	if s.Node.Nickname != "" {
		return s.Node.Nickname
	}
	return s.Node.Name
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func inventoryWarnings(inv *Inventory, results []*serverResult, now time.Time) []Warning {
	out := []Warning{}
	nameOf := map[string]string{}
	for _, m := range inv.Members {
		nameOf[m.ServerID] = m.Name
	}
	names := func(ids []string) string {
		n := make([]string, len(ids))
		for i, id := range ids {
			n[i] = nameOf[id]
		}
		return strings.Join(n, ", ")
	}

	for _, p := range inv.Proxies {
		if p.Error != "" {
			out = append(out, Warning{Kind: "proxy-error", Severity: SeverityError, Servers: []string{p.ServerID},
				Message: fmt.Sprintf("Proxy %s: %s", p.Name, p.Error)})
		}
	}
	for _, r := range results {
		if IsProxySoftware(r.det.Software) {
			continue
		}
		msg := r.det.Error
		if msg == "" {
			msg = r.err
		}
		if msg != "" {
			out = append(out, Warning{Kind: "server-error", Severity: SeverityWarning, Servers: []string{r.server.Identifier},
				Message: fmt.Sprintf("%s: %s", r.server.Name, msg)})
		}
	}

	if len(inv.Proxies) > 0 {
		var missing []string
		for _, m := range inv.Members {
			if m.Role == RoleProxy || len(m.OnProxies) > 0 {
				continue
			}
			if m.Role == RoleBackend || m.Role == RoleLimbo || m.Role == RoleStandalone {
				missing = append(missing, m.ServerID)
			}
		}
		if len(missing) > 0 {
			out = append(out, Warning{Kind: "not-on-proxy", Severity: SeverityInfo, Servers: missing,
				Message: fmt.Sprintf("%d server(s) are not on any proxy: %s", len(missing), names(missing))})
		}
	}

	// version drift per software type
	bySoftware := map[string]map[string][]string{}
	for _, m := range inv.Members {
		if m.Software == "" || m.Software == SoftwareUnknown || m.Version == "" {
			continue
		}
		sw := SoftwareFamily(m.Software)
		if bySoftware[sw] == nil {
			bySoftware[sw] = map[string][]string{}
		}
		bySoftware[sw][m.Version] = append(bySoftware[sw][m.Version], m.ServerID)
	}
	for _, sw := range sortedMapKeys(bySoftware) {
		versions := bySoftware[sw]
		if len(versions) < 2 {
			continue
		}
		var ids []string
		var parts []string
		for _, v := range sortedMapKeys(versions) {
			ids = append(ids, versions[v]...)
			parts = append(parts, fmt.Sprintf("%s on %d", v, len(versions[v])))
		}
		sort.Strings(ids)
		out = append(out, Warning{Kind: "version-drift", Severity: SeverityWarning, Servers: ids,
			Message: fmt.Sprintf("%s servers run different versions: %s", sw, strings.Join(parts, ", "))})
	}

	// plugin version drift
	byPlugin := map[string]map[string][]string{}
	pluginName := map[string]string{}
	for id, d := range inv.Detections {
		for i, list := range [][]PluginInfo{d.Plugins, d.Mods} {
			for _, p := range list {
				if p.Error != "" || p.Version == "" {
					continue
				}
				// mods are built per Minecraft version: only servers on the same version can drift
				key := p.ID
				if i == 1 {
					key = p.ID + "\x00" + d.Version
				}
				if byPlugin[key] == nil {
					byPlugin[key] = map[string][]string{}
				}
				if !containsString(byPlugin[key][p.Version], id) {
					byPlugin[key][p.Version] = append(byPlugin[key][p.Version], id)
				}
				pluginName[key] = p.Name
			}
		}
	}
	for _, pid := range sortedMapKeys(byPlugin) {
		versions := byPlugin[pid]
		if len(versions) < 2 {
			continue
		}
		var ids []string
		for _, v := range versions {
			for _, id := range v {
				if !containsString(ids, id) {
					ids = append(ids, id)
				}
			}
		}
		sort.Strings(ids)
		out = append(out, Warning{Kind: "plugin-drift", Severity: SeverityInfo, Servers: ids,
			Message: fmt.Sprintf("%s has %d versions: %s", pluginName[pid], len(versions), strings.Join(sortedMapKeys(versions), ", "))})
	}

	for _, m := range inv.Members {
		if m.TemporaryUntil == nil || (m.Temporary != nil && m.Temporary.Paused) {
			continue
		}
		left := m.TemporaryUntil.Sub(now)
		switch {
		case left <= 0:
			out = append(out, Warning{Kind: "temporary-expired", Severity: SeverityWarning, Servers: []string{m.ServerID},
				Message: fmt.Sprintf("Temporary server %s expired %s ago", m.Name, (-left).Round(time.Minute))})
		case left <= ExpiringSoon:
			out = append(out, Warning{Kind: "temporary-expiring", Severity: SeverityInfo, Servers: []string{m.ServerID},
				Message: fmt.Sprintf("Temporary server %s expires in %s", m.Name, left.Round(time.Minute))})
		}
	}
	return out
}

func sortedMapKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
