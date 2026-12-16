package network

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib" // database/sql driver "pgx" for LuckPerms PostgreSQL storage
	"github.com/pufferpanel/pufferpanel/v3/models"
	"go.yaml.in/yaml/v3"
)

// LuckPerms on a proxy (docs/features/network.md, Access): Fugu reads groups and their permissions from the
// proxy's storage (yaml/json files, or MySQL/MariaDB/PostgreSQL with the credentials in LuckPerms' config.yml)
// and changes them through the proxy console (lpv/lpb), so LuckPerms itself stores and syncs every change.

// Timeouts of LuckPerms database reads, replaceable in tests.
var (
	lpConnectTimeout = 3 * time.Second
	lpQueryTimeout   = 5 * time.Second
)

// lpNode is a permission node of a group in a context that applies on the proxy.
type lpNode struct {
	Perm  string
	Value bool
}

// luckPermsInfo is what Fugu can read of LuckPerms on a proxy.
type luckPermsInfo struct {
	// Storage is the storage method in lower case (yaml, json, mysql, mariadb, postgresql, h2, ...).
	Storage string
	// Server is LuckPerms' "server" setting (the server context of the proxy).
	Server string
	// Dir is the LuckPerms plugin folder on the proxy.
	Dir string
	// Readable is true when the groups were read; Groups then maps a lower-case group name to its nodes.
	Readable bool
	Groups   map[string][]lpNode
	// Source tells where the groups were read from; Context which contexts were considered.
	Source  string
	Context string
	Note    string
}

// lpConfig is the part of LuckPerms' config.yml Fugu needs.
type lpConfig struct {
	Server  string `yaml:"server"`
	Storage string `yaml:"storage-method"`
	Data    struct {
		Address     string  `yaml:"address"`
		Database    string  `yaml:"database"`
		Username    string  `yaml:"username"`
		Password    string  `yaml:"password"`
		TablePrefix *string `yaml:"table-prefix"`
	} `yaml:"data"`
	Split struct {
		Enabled bool              `yaml:"enabled"`
		Methods map[string]string `yaml:"methods"`
	} `yaml:"split-storage"`
}

// lpSQLSource is a LuckPerms database as config.yml describes it.
type lpSQLSource struct {
	Driver   string // mysql or pgx
	Kind     string // mysql, mariadb or postgresql
	Host     string
	Port     int
	Database string
	User     string
	Password string
	Prefix   string
}

func (s lpSQLSource) String() string {
	return fmt.Sprintf("%s database %s on %s", lpStorageName(s.Kind), s.Database, net.JoinHostPort(s.Host, strconv.Itoa(s.Port)))
}

func lpStorageName(kind string) string {
	switch kind {
	case "mariadb":
		return "MariaDB"
	case "mysql":
		return "MySQL"
	case "postgresql":
		return "PostgreSQL"
	}
	return kind
}

// lpTablePrefix limits table prefixes to what a table name may hold unquoted.
var lpTablePrefix = regexp.MustCompile(`^[A-Za-z0-9_]{0,64}$`)

// lpOpenSQL opens a LuckPerms database; tests replace it.
var lpOpenSQL = func(src lpSQLSource) (*sql.DB, error) {
	switch src.Driver {
	case "mysql":
		cfg := mysql.NewConfig()
		cfg.User, cfg.Passwd, cfg.DBName = src.User, src.Password, src.Database
		cfg.Net, cfg.Addr = "tcp", net.JoinHostPort(src.Host, strconv.Itoa(src.Port))
		cfg.Timeout, cfg.ReadTimeout, cfg.WriteTimeout = lpConnectTimeout, lpQueryTimeout, lpQueryTimeout
		cfg.AllowNativePasswords = true
		connector, err := mysql.NewConnector(cfg)
		if err != nil {
			return nil, err
		}
		return sql.OpenDB(connector), nil
	case "pgx":
		q := func(v string) string { return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'" }
		dsn := fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=%s connect_timeout=%d sslmode=prefer",
			q(src.Host), src.Port, q(src.User), q(src.Password), q(src.Database), int(lpConnectTimeout.Seconds()+0.5))
		return sql.Open("pgx", dsn)
	}
	return nil, fmt.Errorf("unknown driver %s", src.Driver)
}

// maxLuckPermsGroups caps how many group files are read; maxLuckPermsRows how many database rows.
const (
	maxLuckPermsGroups = 300
	maxLuckPermsRows   = 200000
)

// readLuckPerms reads LuckPerms of a proxy: nil when the proxy has no LuckPerms.
func readLuckPerms(ctx context.Context, env *Env, proxyID string) *luckPermsInfo {
	return readLuckPermsWith(ctx, env, proxyID, nil)
}

// readLuckPermsWith is readLuckPerms with shared database reads and the address book (reads may be nil).
func readLuckPermsWith(ctx context.Context, env *Env, proxyID string, reads *lpReads) *luckPermsInfo {
	dir := findPluginDir(ctx, env, proxyID, "luckperms")
	cfgData, err := env.Files.ReadFile(ctx, proxyID, dir+"/config.yml", MaxTextFile)
	if err != nil {
		if IsNotFound(err) {
			return nil
		}
		return &luckPermsInfo{Dir: dir, Note: "could not read LuckPerms config.yml: " + err.Error()}
	}
	var cfg lpConfig
	if err := yaml.Unmarshal(cfgData, &cfg); err != nil {
		return &luckPermsInfo{Dir: dir, Note: "could not parse LuckPerms config.yml: " + err.Error()}
	}
	info := &luckPermsInfo{Dir: dir, Storage: lpNormalizeStorage(cfg.Storage), Server: strings.TrimSpace(cfg.Server)}
	if cfg.Split.Enabled {
		if m := cfg.Split.Methods["group"]; m != "" {
			info.Storage = lpNormalizeStorage(m)
		}
	}
	if info.Server == "" {
		info.Server = "global"
	}
	info.Context = "global"
	if !strings.EqualFold(info.Server, "global") {
		info.Context = "global and server=" + info.Server
	}
	switch info.Storage {
	case "yaml", "json":
		readLuckPermsFiles(ctx, env, proxyID, info)
	case "mysql", "mariadb", "postgresql":
		src, note := lpSource(ctx, env, proxyID, info.Storage, &cfg)
		if note != "" {
			info.Note = note
			return info
		}
		if reads == nil {
			reads = newLPReads(nil)
		}
		res := reads.sql(ctx, env, proxyID, src)
		if res.err != nil {
			info.Note = fmt.Sprintf("could not read LuckPerms groups from %s: %s", src, res.err.Error())
			if len(res.tried) > 0 {
				info.Note += " (" + strings.Join(res.tried, "; ") + ")"
			}
			return info
		}
		res.tables.apply(info, env.now())
		info.Source = src.String()
		if res.via != "" {
			info.Source += " (connected through " + res.via + ")"
		}
	default:
		info.Note = fmt.Sprintf("LuckPerms uses %s storage; Fugu reads groups from yaml or json files and MySQL, MariaDB or PostgreSQL, so which groups have a permission is unknown", info.Storage)
	}
	return info
}

func lpNormalizeStorage(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "":
		return "h2"
	case "postgres":
		return "postgresql"
	}
	return s
}

// lpSource builds the database source of a proxy's LuckPerms, or a note why the panel cannot reach it. A loopback
// address means the proxy's machine: the panel reaches it only when the proxy runs on the panel's own node and not
// in a container.
func lpSource(ctx context.Context, env *Env, proxyID, storage string, cfg *lpConfig) (lpSQLSource, string) {
	src := lpSQLSource{Kind: storage, Driver: "mysql", Port: 3306, Database: cfg.Data.Database, User: cfg.Data.Username,
		Password: cfg.Data.Password, Prefix: "luckperms_"}
	if storage == "postgresql" {
		src.Driver, src.Port = "pgx", 5432
	}
	if cfg.Data.TablePrefix != nil {
		src.Prefix = *cfg.Data.TablePrefix
	}
	if !lpTablePrefix.MatchString(src.Prefix) {
		return src, fmt.Sprintf("LuckPerms table prefix %q is not supported", src.Prefix)
	}
	if src.Database == "" {
		src.Database = "minecraft"
	}
	addr := strings.TrimSpace(cfg.Data.Address)
	if addr == "" {
		addr = "localhost"
	}
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		host = strings.Trim(addr, "[]")
	} else if p, err := strconv.Atoi(portStr); err == nil && p > 0 {
		src.Port = p
	}
	src.Host = host
	if !isLocalHost(host) {
		return src, ""
	}
	server, err := env.Servers.Get(ctx, proxyID)
	if err != nil {
		return src, "could not look up the proxy's node: " + err.Error()
	}
	name := lpStorageName(storage)
	if !onPanelNode(server) {
		node := server.Node.DisplayName()
		if node == "" {
			node = fmt.Sprintf("%d", NodeIDOf(server))
		}
		return src, fmt.Sprintf("LuckPerms uses %s at %s, which is the proxy's node %s; the panel runs on another node and cannot reach it there. Give data.address in LuckPerms' config.yml a host name the panel can reach, or let a proxy on the panel's node share the database",
			name, addr, node)
	}
	if def, err := env.Servers.Definition(ctx, proxyID); err == nil && def.Environment.Type == "docker" {
		return src, fmt.Sprintf("LuckPerms uses %s at %s inside the proxy's Docker container; the panel cannot reach it there", name, addr)
	}
	return src, ""
}

// onPanelNode reports whether a server runs on the panel's own (local) node.
func onPanelNode(s *models.Server) bool {
	if s.Node.IsLocal() || NodeIDOf(s) == models.LocalNode.ID {
		return true
	}
	host := s.Node.PrivateHost
	if host == "" {
		host = s.Node.PublicHost
	}
	return host != "" && isLocalHost(host)
}

// lpRow is one row of LuckPerms' group_permissions table.
type lpRow struct {
	name, perm              string
	value                   bool
	server, world, contexts string
	expiry                  int64
}

// lpTables is what Fugu reads of a LuckPerms database: every group and every group permission. Contexts are
// filtered per proxy afterwards (apply), so proxies sharing a database share one read.
type lpTables struct {
	groups []string
	rows   []lpRow
}

// apply fills info with the groups and the nodes that apply on its proxy.
func (t *lpTables) apply(info *luckPermsInfo, now time.Time) {
	groups := make(map[string][]lpNode, len(t.groups))
	for _, g := range t.groups {
		groups[strings.ToLower(g)] = []lpNode{}
	}
	for _, r := range t.rows {
		if !lpApplies(info.Server, r.server, r.world, r.contexts, r.expiry, now) {
			continue
		}
		g := strings.ToLower(r.name)
		groups[g] = append(groups[g], lpNode{Perm: r.perm, Value: r.value})
	}
	info.Groups, info.Readable = groups, true
}

// readLuckPermsSQL reads groups and their nodes from a LuckPerms database (read-only, one short-lived connection).
func readLuckPermsSQL(ctx context.Context, src lpSQLSource, info *luckPermsInfo, now time.Time) error {
	t, err := lpFetchSQL(ctx, src)
	if err != nil {
		return err
	}
	t.apply(info, now)
	return nil
}

// lpFetchSQL reads the LuckPerms tables of a database; tests replace it.
var lpFetchSQL = fetchLuckPermsSQL

func fetchLuckPermsSQL(ctx context.Context, src lpSQLSource) (*lpTables, error) {
	db, err := lpOpenSQL(src)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(time.Minute)
	ctx, cancel := context.WithTimeout(ctx, lpConnectTimeout+lpQueryTimeout)
	defer cancel()

	t := &lpTables{}
	rows, err := db.QueryContext(ctx, "SELECT name FROM "+src.Prefix+"groups")
	if err != nil {
		return nil, lpSQLError(err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return nil, err
		}
		t.groups = append(t.groups, name)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = db.QueryContext(ctx, fmt.Sprintf("SELECT name, permission, value, server, world, expiry, contexts FROM %sgroup_permissions ORDER BY id LIMIT %d",
		src.Prefix, maxLuckPermsRows))
	if err != nil {
		return nil, lpSQLError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name, perm string
		var value any
		var server, world, contexts sql.NullString
		var expiry sql.NullInt64
		if err := rows.Scan(&name, &perm, &value, &server, &world, &expiry, &contexts); err != nil {
			return nil, err
		}
		t.rows = append(t.rows, lpRow{name: name, perm: perm, value: lpBool(value), server: server.String, world: world.String,
			contexts: contexts.String, expiry: expiry.Int64})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return t, nil
}

// lpReads shares LuckPerms database reads between the proxies of one access read: proxies whose config points
// at the same database (same host after normalisation, port, database, table prefix and credentials) read it
// once. It also picks the host the panel connects to (lpHosts).
type lpReads struct {
	book *AddressBook
	mu   sync.Mutex
	dbs  map[string]*lpShared
}

type lpShared struct {
	once   sync.Once
	tables *lpTables
	err    error
	// via is the host actually used when it is not the configured one; tried lists the failed attempts.
	via   string
	tried []string
}

func newLPReads(book *AddressBook) *lpReads {
	return &lpReads{book: book, dbs: map[string]*lpShared{}}
}

// sql reads a proxy's LuckPerms database once per normalised source.
func (r *lpReads) sql(ctx context.Context, env *Env, proxyID string, src lpSQLSource) *lpShared {
	hosts, panelHost := lpHosts(ctx, env, proxyID, src, r.book)
	key := lpSourceKey(src, panelHost)
	r.mu.Lock()
	sh := r.dbs[key]
	if sh == nil {
		sh = &lpShared{}
		r.dbs[key] = sh
	}
	r.mu.Unlock()
	sh.once.Do(func() {
		var errs []string
		for i, h := range hosts {
			try := src
			try.Host = h
			t, err := lpFetchSQL(ctx, try)
			if err == nil {
				sh.tables, sh.err = t, nil
				if normHost(h) != normHost(src.Host) {
					sh.via = net.JoinHostPort(h, strconv.Itoa(src.Port))
				}
				if i > 0 {
					sh.tried = errs
				}
				return
			}
			sh.err = err
			if i < len(hosts)-1 {
				why := ""
				if panelHost && i == 0 {
					why = " (" + src.Host + " is an address of the panel's own node)"
				}
				errs = append(errs, fmt.Sprintf("tried %s%s first: %s", net.JoinHostPort(h, strconv.Itoa(src.Port)), why, err.Error()))
			}
		}
		sh.tried = errs
	})
	return sh
}

// lpSourceKey identifies a database for sharing reads: the configured host is replaced by "panel" when it is the
// panel's own machine (loopback on the panel's node, or an address of that node), so localhost and the node's
// public IP count as the same database.
func lpSourceKey(src lpSQLSource, panelHost bool) string {
	host := normHost(src.Host)
	if panelHost || isLocalHost(host) {
		host = "panel"
	}
	return strings.Join([]string{src.Driver, host, strconv.Itoa(src.Port), src.Database, src.Prefix, src.User, src.Password}, "\x00")
}

// lpHosts lists the hosts to try for a LuckPerms database, best first, and reports whether the configured host is
// the panel's own machine. An address of the panel's node is tried as 127.0.0.1 first (a server often cannot reach
// its own public IP); an address of the proxy's node on another node is tried through that node's private and
// extra addresses first. The configured host always comes last.
func lpHosts(ctx context.Context, env *Env, proxyID string, src lpSQLSource, book *AddressBook) ([]string, bool) {
	host := normHost(src.Host)
	if isLocalHost(host) || book == nil {
		return []string{src.Host}, isLocalHost(host)
	}
	var out []string
	seen := map[string]bool{host: true}
	add := func(h string) {
		n := normHost(h)
		if n == "" || seen[n] {
			return
		}
		seen[n] = true
		out = append(out, h)
	}
	panel := book.IsPanelHost(ctx, host)
	if panel {
		add("127.0.0.1")
	} else if server, err := env.Servers.Get(ctx, proxyID); err == nil && server != nil {
		node := NodeIDOf(server)
		if book.nodesFor(ctx, host)[node] {
			for _, h := range book.NodeHosts(node) {
				if !isLocalHost(normHost(h)) {
					add(h)
				}
			}
		}
	}
	return append(out, src.Host), panel
}

func lpSQLError(err error) error {
	return fmt.Errorf("%w (are the LuckPerms tables there?)", err)
}

// lpApplies reports whether a node's context applies to every player on the proxy: global server (or the proxy's
// own server name), global world (on a proxy the world is the backend server a player is on), no extra contexts,
// and not expired.
func lpApplies(proxyServer, server, world, contexts string, expiry int64, now time.Time) bool {
	server = strings.TrimSpace(server)
	if server != "" && !strings.EqualFold(server, "global") && !strings.EqualFold(server, proxyServer) {
		return false
	}
	if world = strings.TrimSpace(world); world != "" && !strings.EqualFold(world, "global") {
		return false
	}
	if c := strings.TrimSpace(contexts); c != "" && c != "{}" {
		var m map[string]any
		if json.Unmarshal([]byte(c), &m) != nil || len(m) > 0 {
			return false
		}
	}
	return expiry <= 0 || expiry > now.Unix()
}

func lpBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int64:
		return x != 0
	case int:
		return x != 0
	case []byte:
		s := strings.ToLower(string(x))
		return s == "1" || s == "true" || s == "t"
	case string:
		s := strings.ToLower(x)
		return s == "1" || s == "true" || s == "t"
	}
	return false
}

// readLuckPermsFiles reads yaml/json file storage.
func readLuckPermsFiles(ctx context.Context, env *Env, proxyID string, info *luckPermsInfo) {
	folder := info.Dir + "/" + info.Storage + "-storage/groups"
	entries, err := env.Files.List(ctx, proxyID, folder)
	if err != nil {
		info.Note = "could not list LuckPerms groups: " + err.Error()
		return
	}
	info.Readable = true
	info.Source = folder
	info.Groups = map[string][]lpNode{}
	n := 0
	for _, e := range entries {
		ext := path.Ext(e.Name)
		if !e.File || (ext != ".yml" && ext != ".yaml" && ext != ".json") {
			continue
		}
		if n++; n > maxLuckPermsGroups {
			info.Note = fmt.Sprintf("only the first %d groups were read", maxLuckPermsGroups)
			break
		}
		data, err := env.Files.ReadFile(ctx, proxyID, folder+"/"+e.Name, MaxTextFile)
		if err != nil {
			continue
		}
		name, nodes := parseLuckPermsGroup(data, info.Server, env.now())
		if name == "" {
			name = strings.TrimSuffix(e.Name, ext)
		}
		info.Groups[strings.ToLower(name)] = nodes
	}
}

// parseLuckPermsGroup reads a LuckPerms yaml/json group file and returns its name and the nodes that apply on the
// proxy. Permission items are "perm", {perm: {value: v, context: {...}}} or {permission: perm, value: v, ...};
// parents are "group" or {group: name} / {name: {context: ...}} and become group.<name> nodes.
func parseLuckPermsGroup(data []byte, proxyServer string, now time.Time) (string, []lpNode) {
	var doc struct {
		Name        string `yaml:"name"`
		Permissions []any  `yaml:"permissions"`
		Parents     []any  `yaml:"parents"`
	}
	if yaml.Unmarshal(data, &doc) != nil {
		return "", nil
	}
	var out []lpNode
	add := func(perm string, attrs map[string]any) {
		value := true
		if v, ok := attrs["value"].(bool); ok {
			value = v
		}
		server, world := cast2string(attrs["server"]), cast2string(attrs["world"])
		var expiry int64
		if e, ok := attrs["expiry"]; ok {
			expiry, _ = strconv.ParseInt(fmt.Sprint(e), 10, 64)
		}
		contexts := ""
		if c, ok := attrs["context"].(map[string]any); ok {
			// server and world may sit in the context section
			rest := map[string]any{}
			for k, v := range c {
				switch strings.ToLower(k) {
				case "server":
					server = cast2string(v)
				case "world":
					world = cast2string(v)
				default:
					rest[k] = v
				}
			}
			if len(rest) > 0 {
				contexts = "x"
			}
		}
		if contexts == "" && lpApplies(proxyServer, server, world, "", expiry, now) {
			out = append(out, lpNode{Perm: perm, Value: value})
		}
	}
	items := func(list []any, keyed string, prefix string) {
		for _, item := range list {
			switch v := item.(type) {
			case string:
				add(prefix+v, nil)
			case map[string]any:
				if p, ok := v[keyed].(string); ok {
					add(prefix+p, v)
					continue
				}
				for k, inner := range v {
					m, _ := inner.(map[string]any)
					add(prefix+k, m)
				}
			}
		}
	}
	items(doc.Permissions, "permission", "")
	items(doc.Parents, "group", "group.")
	return doc.Name, out
}

func cast2string(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []any:
		if len(x) == 1 {
			return fmt.Sprint(x[0])
		}
		return "x"
	}
	return fmt.Sprint(v)
}

// GroupNames returns the group names, sorted.
func (l *luckPermsInfo) GroupNames() []string {
	out := []string{}
	if l == nil {
		return out
	}
	for g := range l.Groups {
		out = append(out, g)
	}
	sort.Strings(out)
	return out
}

// direct returns the value a group sets for a permission itself (exact node only).
func (l *luckPermsInfo) direct(group, perm string) (bool, bool) {
	for _, n := range l.Groups[strings.ToLower(group)] {
		if strings.EqualFold(n.Perm, perm) {
			return n.Value, true
		}
	}
	return false, false
}

// groupsWith returns the groups that set a permission to true themselves.
func (l *luckPermsInfo) groupsWith(perm string) []string {
	out := []string{}
	if l == nil || !l.Readable {
		return out
	}
	for g := range l.Groups {
		if v, ok := l.direct(g, perm); ok && v {
			out = append(out, g)
		}
	}
	sort.Strings(out)
	return out
}

// groupsInheriting returns the groups that have a permission only through parent groups or wildcards.
func (l *luckPermsInfo) groupsInheriting(perm string) []string {
	out := []string{}
	if l == nil || !l.Readable {
		return out
	}
	for g := range l.Groups {
		if v, ok := l.direct(g, perm); ok && v {
			continue
		}
		if l.has(g, perm) {
			out = append(out, g)
		}
	}
	sort.Strings(out)
	return out
}

// has resolves a permission for a group like LuckPerms does: the group's own nodes come first, then its parents
// depth first (the first holder of a node wins); an exact node beats wildcards, a longer wildcard beats a shorter one.
func (l *luckPermsInfo) has(group, perm string) bool {
	values := map[string]bool{}
	seen := map[string]bool{}
	var walk func(g string, depth int)
	walk = func(g string, depth int) {
		g = strings.ToLower(g)
		if seen[g] || depth > 32 {
			return
		}
		seen[g] = true
		var parents []string
		for _, n := range l.Groups[g] {
			key := strings.ToLower(n.Perm)
			if _, ok := values[key]; !ok {
				values[key] = n.Value
			}
			if n.Value && strings.HasPrefix(key, "group.") {
				parents = append(parents, strings.TrimPrefix(key, "group."))
			}
		}
		for _, p := range parents {
			walk(p, depth+1)
		}
	}
	walk(group, 0)
	perm = strings.ToLower(perm)
	if v, ok := values[perm]; ok {
		return v
	}
	parts := strings.Split(perm, ".")
	for i := len(parts) - 1; i >= 1; i-- {
		if v, ok := values[strings.Join(parts[:i], ".")+".*"]; ok {
			return v
		}
	}
	if v, ok := values["*"]; ok {
		return v
	}
	return false
}

// lpCommandPrefix is the LuckPerms console command of a proxy: lpv on Velocity, lpb on BungeeCord/Waterfall.
func lpCommandPrefix(software string) string {
	switch software {
	case SoftwareBungeeCord, SoftwareWaterfall:
		return "lpb"
	}
	return "lpv"
}
