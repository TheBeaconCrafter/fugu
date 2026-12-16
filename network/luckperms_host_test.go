package network

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mapResolver map[string][]string

func (m mapResolver) LookupHost(_ context.Context, host string) ([]string, error) {
	if ips, ok := m[host]; ok {
		return ips, nil
	}
	return nil, errors.New("no such host")
}

// lpBook is shaped after the real install: the panel runs on the local node, whose public IP is 152.53.52.102;
// the EU proxy runs on nc-nano-nur, reached over WireGuard at 10.66.66.4.
func lpBook() *AddressBook {
	local := &models.Node{ID: 0, Name: "LocalNode", PublicHost: "127.0.0.1", PrivateHost: "127.0.0.1", Local: true}
	eu := &models.Node{ID: 4, Name: "nc-nano-nur", PublicHost: "nc-nano-nur.example.org", PrivateHost: "nc-nano-nur.example.org"}
	return NewAddressBook(context.Background(), []*models.Node{local, eu}, map[uint][]string{4: {"10.66.66.4"}},
		[]string{"152.53.52.102", "10.66.66.1"}, mapResolver{"nc-nano-nur.example.org": {"37.120.179.213"}, "panel.example.org": {"152.53.52.102"}})
}

func TestLuckPermsHosts(t *testing.T) {
	book := lpBook()
	euID := uint(4)
	eu := &models.Server{Identifier: "proxyeu1", RawNodeID: &euID, Node: models.Node{ID: 4, Name: "nc-nano-nur"}}
	env := &Env{Servers: fakeServers{server: eu, env: "host"}}
	src := lpSQLSource{Driver: "mysql", Kind: "mariadb", Port: 3306, Database: "luckperms", Prefix: "luckperms_"}

	// the panel's own public IP: 127.0.0.1 first
	src.Host = "152.53.52.102"
	hosts, panel := lpHosts(context.Background(), env, "proxyeu1", src, book)
	assert.True(t, panel)
	assert.Equal(t, []string{"127.0.0.1", "152.53.52.102"}, hosts)
	src.Host = "panel.example.org"
	hosts, panel = lpHosts(context.Background(), env, "proxyeu1", src, book)
	assert.True(t, panel, "a name resolving to the panel's IP")
	assert.Equal(t, []string{"127.0.0.1", "panel.example.org"}, hosts)

	// the EU node's own public address from its proxy: the node's extra (WireGuard) address first
	src.Host = "37.120.179.213"
	hosts, panel = lpHosts(context.Background(), env, "proxyeu1", src, book)
	assert.False(t, panel)
	assert.Equal(t, []string{"10.66.66.4", "37.120.179.213"}, hosts)

	// another host is used as is
	src.Host = "db.example.com"
	hosts, _ = lpHosts(context.Background(), env, "proxyeu1", src, book)
	assert.Equal(t, []string{"db.example.com"}, hosts)
	hosts, _ = lpHosts(context.Background(), env, "proxyeu1", src, nil)
	assert.Equal(t, []string{"db.example.com"}, hosts, "no book, no guesses")
	assert.False(t, book.IsPanelHost(context.Background(), "37.120.179.213"))
	assert.True(t, book.IsPanelHost(context.Background(), "localhost"))
}

// fakeLPFetch replaces lpFetchSQL: hosts in down fail like a connect timeout; every call is counted.
type fakeLPFetch struct {
	mu    sync.Mutex
	calls []string
	down  map[string]bool
}

func (f *fakeLPFetch) fetch(_ context.Context, src lpSQLSource) (*lpTables, error) {
	f.mu.Lock()
	f.calls = append(f.calls, src.Host)
	f.mu.Unlock()
	if f.down[src.Host] {
		return nil, errors.New("dial tcp " + src.Host + ":3306: i/o timeout")
	}
	return &lpTables{groups: []string{"default", "vip"}, rows: []lpRow{
		{name: "vip", perm: "beaconlabs.server.survival", value: true, server: "global", world: "global"},
		{name: "vip", perm: "beaconlabs.server.eu-only", value: true, server: "eu"},
	}}, nil
}

func useFakeLPFetch(t *testing.T, down ...string) *fakeLPFetch {
	f := &fakeLPFetch{down: map[string]bool{}}
	for _, d := range down {
		f.down[d] = true
	}
	prev := lpFetchSQL
	lpFetchSQL = f.fetch
	t.Cleanup(func() { lpFetchSQL = prev })
	return f
}

func TestLuckPermsSharedReadAndFallback(t *testing.T) {
	book := lpBook()
	euID := uint(4)
	servers := map[string]*models.Server{
		"proxyna1": {Identifier: "proxyna1", Node: *models.LocalNode},
		"proxyeu1": {Identifier: "proxyeu1", RawNodeID: &euID, Node: models.Node{ID: 4, Name: "nc-nano-nur"}},
	}
	env := &Env{Servers: serversByID{servers: servers}, Now: func() time.Time { return time.Unix(1_800_000_000, 0) }}
	base := lpSQLSource{Driver: "mysql", Kind: "mariadb", Port: 3306, Database: "luckperms", User: "lp", Password: "pw", Prefix: "luckperms_"}

	// the NA proxy uses localhost, the EU proxy the panel's public IP, which the panel cannot reach: one read
	// through 127.0.0.1 serves both
	f := useFakeLPFetch(t, "152.53.52.102")
	reads := newLPReads(book)
	na, eu := base, base
	na.Host, eu.Host = "localhost", "152.53.52.102"
	var wg sync.WaitGroup
	results := make([]*lpShared, 2)
	for i, s := range []struct {
		id  string
		src lpSQLSource
	}{{"proxyna1", na}, {"proxyeu1", eu}} {
		wg.Add(1)
		go func(i int, id string, src lpSQLSource) {
			defer wg.Done()
			results[i] = reads.sql(context.Background(), env, id, src)
		}(i, s.id, s.src)
	}
	wg.Wait()
	require.Len(t, f.calls, 1, "one read for both proxies: %v", f.calls)
	assert.Same(t, results[0], results[1])
	require.NoError(t, results[0].err)
	assert.Contains(t, []string{"localhost", "127.0.0.1"}, f.calls[0])

	// contexts are applied per proxy
	naInfo, euInfo := &luckPermsInfo{Server: "na"}, &luckPermsInfo{Server: "eu"}
	results[0].tables.apply(naInfo, env.now())
	results[1].tables.apply(euInfo, env.now())
	assert.Len(t, naInfo.Groups["vip"], 1)
	assert.Len(t, euInfo.Groups["vip"], 2)

	// the EU proxy alone: 127.0.0.1 first, and it says how it connected
	f = useFakeLPFetch(t, "152.53.52.102")
	res := newLPReads(book).sql(context.Background(), env, "proxyeu1", eu)
	require.NoError(t, res.err)
	assert.Equal(t, []string{"127.0.0.1"}, f.calls)
	assert.Equal(t, "127.0.0.1:3306", res.via)

	// different databases are read separately
	f = useFakeLPFetch(t)
	reads = newLPReads(book)
	other := na
	other.Database = "other"
	reads.sql(context.Background(), env, "proxyna1", na)
	reads.sql(context.Background(), env, "proxyna1", other)
	assert.Len(t, f.calls, 2)

	// both addresses fail: a clear error naming what was tried
	f = useFakeLPFetch(t, "152.53.52.102", "127.0.0.1")
	res = newLPReads(book).sql(context.Background(), env, "proxyeu1", eu)
	require.Error(t, res.err)
	assert.Equal(t, []string{"127.0.0.1", "152.53.52.102"}, f.calls)
	require.Len(t, res.tried, 1)
	assert.Contains(t, res.tried[0], "tried 127.0.0.1:3306 (152.53.52.102 is an address of the panel's own node) first")
	assert.Contains(t, res.err.Error(), "152.53.52.102:3306")
}

func TestReadLuckPermsNoteNamesTheTries(t *testing.T) {
	useFakeLPFetch(t, "152.53.52.102", "127.0.0.1")
	euID := uint(4)
	eu := &models.Server{Identifier: "proxyeu1", RawNodeID: &euID, Node: models.Node{ID: 4, Name: "nc-nano-nur"}}
	files := &memFiles{files: map[string]string{
		"plugins/luckperms/config.yml": "server: eu\nstorage-method: MariaDB\ndata:\n  address: 152.53.52.102:3306\n  database: luckperms\n  username: lp\n  password: secret-pw\n",
	}}
	env := &Env{Servers: fakeServers{server: eu, env: "host"}, Files: files}
	info := readLuckPermsWith(context.Background(), env, "proxyeu1", newLPReads(lpBook()))
	require.NotNil(t, info)
	assert.False(t, info.Readable)
	assert.Contains(t, info.Note, "could not read LuckPerms groups from MariaDB database luckperms on 152.53.52.102:3306")
	assert.Contains(t, info.Note, "tried 127.0.0.1:3306")
	assert.NotContains(t, info.Note, "secret-pw")
}

// serversByID answers Get from a map.
type serversByID struct {
	Servers
	servers map[string]*models.Server
}

func (s serversByID) Get(_ context.Context, id string) (*models.Server, error) {
	if sv, ok := s.servers[id]; ok {
		return sv, nil
	}
	return nil, errors.New("not found")
}

// memFiles is a read-only Files over a map (no folders).
type memFiles struct {
	Files
	files map[string]string
}

func (m *memFiles) ReadFile(_ context.Context, _ string, p string, _ int64) ([]byte, error) {
	if s, ok := m.files[p]; ok {
		return []byte(s), nil
	}
	return nil, ErrNotFound
}

func (m *memFiles) List(context.Context, string, string) ([]pufferpanel.FileDesc, error) {
	return nil, ErrNotFound
}
