// Package networktest has in-memory fakes of network.Files and network.Servers for tests.
package networktest

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
)

type file struct {
	data    []byte
	modTime time.Time
}

// Files is an in-memory network.Files: server id -> path -> content. Folders exist implicitly.
type Files struct {
	mu    sync.Mutex
	files map[string]map[string]*file
	dirs  map[string]map[string]bool
	// Fail makes operations on matching "server:path" keys fail (simulated daemon errors).
	Fail map[string]error
	// Writes counts WriteFile calls per "server:path".
	Writes map[string]int
}

// NewFiles creates empty fake files.
func NewFiles() *Files {
	return &Files{files: map[string]map[string]*file{}, dirs: map[string]map[string]bool{}, Fail: map[string]error{}, Writes: map[string]int{}}
}

func clean(p string) string {
	p = path.Clean("/" + strings.ReplaceAll(p, "\\", "/"))
	return strings.TrimPrefix(p, "/")
}

// Put sets a file (test setup).
func (f *Files) Put(serverID, p string, content string) {
	f.PutBytes(serverID, p, []byte(content))
}

// PutBytes sets a file with binary content (test setup).
func (f *Files) PutBytes(serverID, p string, content []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.put(serverID, clean(p), content)
}

func (f *Files) put(serverID, p string, content []byte) {
	if f.files[serverID] == nil {
		f.files[serverID] = map[string]*file{}
	}
	f.files[serverID][p] = &file{data: append([]byte{}, content...), modTime: time.Unix(1700000000+int64(len(f.files[serverID])), 0)}
	for d := path.Dir(p); d != "." && d != "/"; d = path.Dir(d) {
		f.mkdir(serverID, d)
	}
}

func (f *Files) mkdir(serverID, d string) {
	if f.dirs[serverID] == nil {
		f.dirs[serverID] = map[string]bool{}
	}
	f.dirs[serverID][d] = true
}

// Get returns a file's content and whether it exists.
func (f *Files) Get(serverID, p string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fl, ok := f.files[serverID][clean(p)]
	if !ok {
		return "", false
	}
	return string(fl.data), true
}

// Paths lists every file of a server, sorted.
func (f *Files) Paths(serverID string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.files[serverID]))
	for p := range f.files[serverID] {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func (f *Files) fail(serverID, p string) error {
	if err, ok := f.Fail[serverID+":"+clean(p)]; ok {
		return err
	}
	if err, ok := f.Fail[serverID+":*"]; ok {
		return err
	}
	return nil
}

func (f *Files) ReadFile(_ context.Context, serverID, p string, max int64) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail(serverID, p); err != nil {
		return nil, err
	}
	fl, ok := f.files[serverID][clean(p)]
	if !ok {
		return nil, network.ErrNotFound
	}
	if max > 0 && int64(len(fl.data)) > max {
		return nil, network.ErrFileTooLarge
	}
	return append([]byte{}, fl.data...), nil
}

func (f *Files) Open(ctx context.Context, serverID, p string) (io.ReadCloser, int64, error) {
	data, err := f.ReadFile(ctx, serverID, p, 0)
	if err != nil {
		return nil, 0, err
	}
	return io.NopCloser(bytes.NewReader(data)), int64(len(data)), nil
}

func (f *Files) WriteFile(_ context.Context, serverID, p string, r io.Reader, _ int64) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail(serverID, p); err != nil {
		return err
	}
	f.put(serverID, clean(p), data)
	f.Writes[serverID+":"+clean(p)]++
	return nil
}

func (f *Files) List(_ context.Context, serverID, dir string) ([]pufferpanel.FileDesc, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail(serverID, dir); err != nil {
		return nil, err
	}
	dir = clean(dir)
	if dir != "" && !f.dirs[serverID][dir] {
		return nil, network.ErrNotFound
	}
	seen := map[string]bool{}
	var out []pufferpanel.FileDesc
	prefix := ""
	if dir != "" {
		prefix = dir + "/"
	}
	for p, fl := range f.files[serverID] {
		if !strings.HasPrefix(p, prefix) {
			continue
		}
		rest := strings.TrimPrefix(p, prefix)
		if i := strings.Index(rest, "/"); i >= 0 {
			name := rest[:i]
			if !seen[name] {
				seen[name] = true
				out = append(out, pufferpanel.FileDesc{Name: name, File: false})
			}
			continue
		}
		out = append(out, pufferpanel.FileDesc{Name: rest, File: true, Size: int64(len(fl.data)), Modified: fl.modTime.Unix(), Extension: path.Ext(rest)})
	}
	for d := range f.dirs[serverID] {
		if path.Dir(d) == dir || (dir == "" && !strings.Contains(d, "/")) {
			name := path.Base(d)
			if !seen[name] {
				seen[name] = true
				out = append(out, pufferpanel.FileDesc{Name: name, File: false})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (f *Files) Stat(ctx context.Context, serverID, p string) (*pufferpanel.FileDesc, error) {
	p = clean(p)
	entries, err := f.List(ctx, serverID, path.Dir(p))
	if err != nil {
		return nil, err
	}
	for i := range entries {
		if entries[i].Name == path.Base(p) {
			return &entries[i], nil
		}
	}
	return nil, network.ErrNotFound
}

func (f *Files) Delete(_ context.Context, serverID, p string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail(serverID, p); err != nil {
		return err
	}
	p = clean(p)
	if _, ok := f.files[serverID][p]; ok {
		delete(f.files[serverID], p)
		return nil
	}
	if f.dirs[serverID][p] {
		for q := range f.files[serverID] {
			if strings.HasPrefix(q, p+"/") {
				return fmt.Errorf("folder %s is not empty", p)
			}
		}
		delete(f.dirs[serverID], p)
		return nil
	}
	return network.ErrNotFound
}

func (f *Files) Move(_ context.Context, serverID, from, to string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail(serverID, from); err != nil {
		return err
	}
	from, to = clean(from), clean(to)
	fl, ok := f.files[serverID][from]
	if !ok {
		return network.ErrNotFound
	}
	delete(f.files[serverID], from)
	f.put(serverID, to, fl.data)
	return nil
}

func (f *Files) Mkdir(_ context.Context, serverID, p string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	p = clean(p)
	for d := p; d != "." && d != ""; d = path.Dir(d) {
		f.mkdir(serverID, d)
	}
	return nil
}

// Servers is an in-memory network.Servers.
type Servers struct {
	mu      sync.Mutex
	servers map[string]*models.Server
	defs    map[string]*pufferpanel.Server
	running map[string]bool
	query   map[string]network.QueryResult
	console map[string][]string
	// Commands records every console command per server.
	Commands map[string][]string
	// PowerLog records power actions as "server:action".
	PowerLog []string
	// Created records created servers.
	Created []network.CreateServerRequest
	// Deleted records deleted server ids.
	Deleted []string
	// OnCommand, when set, is called for each console command (e.g. to simulate plugin output).
	OnCommand func(serverID, command string)
	// OnQuery, when set, is called after each Query with the answer given (e.g. to empty a server after the
	// first look).
	OnQuery func(serverID string, answer network.QueryResult)
	// FailPower makes power actions on a server fail.
	FailPower map[string]error
	nextID    int
}

// NewServers creates an empty fake.
func NewServers() *Servers {
	return &Servers{servers: map[string]*models.Server{}, defs: map[string]*pufferpanel.Server{}, running: map[string]bool{},
		query: map[string]network.QueryResult{}, console: map[string][]string{}, Commands: map[string][]string{}, FailPower: map[string]error{}}
}

// Add registers a server with its definition (test setup).
func (s *Servers) Add(server *models.Server, def *pufferpanel.Server) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.servers[server.Identifier] = server
	if def == nil {
		def = &pufferpanel.Server{}
	}
	s.defs[server.Identifier] = def
}

// SetRunning sets whether a server runs and what the query answers.
func (s *Servers) SetRunning(serverID string, running bool, players int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running[serverID] = running
	s.query[serverID] = network.QueryResult{Online: running, Players: players, MaxPlayers: 100}
}

// AppendConsole adds console output (simulating the game server).
func (s *Servers) AppendConsole(serverID, line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.console[serverID] = append(s.console[serverID], line)
}

// Def returns the current definition of a server.
func (s *Servers) Def(serverID string) *pufferpanel.Server {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.defs[serverID]
}

func (s *Servers) List(context.Context) ([]*models.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*models.Server, 0, len(s.servers))
	for _, v := range s.servers {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Identifier < out[j].Identifier })
	return out, nil
}

func (s *Servers) Get(_ context.Context, id string) (*models.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.servers[id]
	if !ok {
		return nil, pufferpanel.ErrServerNotFound
	}
	return v, nil
}

func (s *Servers) Definition(_ context.Context, id string) (*pufferpanel.Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.defs[id]
	if !ok {
		return nil, pufferpanel.ErrServerNotFound
	}
	return d, nil
}

func (s *Servers) SetVariables(_ context.Context, id string, values map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.defs[id]
	if !ok {
		return pufferpanel.ErrServerNotFound
	}
	if d.Variables == nil {
		d.Variables = map[string]pufferpanel.Variable{}
	}
	for k, v := range values {
		variable := d.Variables[k]
		variable.Value = v
		d.Variables[k] = variable
	}
	return nil
}

func (s *Servers) SendCommand(_ context.Context, id, command string) error {
	s.mu.Lock()
	if _, ok := s.servers[id]; !ok {
		s.mu.Unlock()
		return pufferpanel.ErrServerNotFound
	}
	s.Commands[id] = append(s.Commands[id], command)
	cb := s.OnCommand
	s.mu.Unlock()
	if cb != nil {
		cb(id, command)
	}
	return nil
}

func (s *Servers) Console(_ context.Context, id string, epoch int64) ([]byte, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lines := s.console[id]
	if epoch < 0 || epoch > int64(len(lines)) {
		epoch = 0
	}
	out := strings.Join(lines[epoch:], "\n")
	if out != "" {
		out += "\n"
	}
	return []byte(out), int64(len(lines)), nil
}

func (s *Servers) Power(_ context.Context, id, action string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.FailPower[id]; err != nil {
		return err
	}
	s.PowerLog = append(s.PowerLog, id+":"+action)
	switch action {
	case "start", "restart":
		s.running[id] = true
		q := s.query[id]
		q.Online = true
		if q.MaxPlayers == 0 {
			q.MaxPlayers = 100
		}
		s.query[id] = q
	case "stop", "kill":
		s.running[id] = false
		q := s.query[id]
		q.Online = false
		q.Players = 0
		s.query[id] = q
	}
	return nil
}

func (s *Servers) Running(_ context.Context, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[id], nil
}

func (s *Servers) Query(_ context.Context, id string) (network.QueryResult, error) {
	s.mu.Lock()
	answer := s.query[id]
	cb := s.OnQuery
	s.mu.Unlock()
	if cb != nil {
		cb(id, answer)
	}
	return answer, nil
}

func (s *Servers) Create(_ context.Context, req network.CreateServerRequest) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	id := fmt.Sprintf("new%05d", s.nextID)
	def := req.Definition
	s.servers[id] = &models.Server{Identifier: id, Name: req.Name, RawNodeID: &req.NodeID, Type: def.Type.Type}
	s.defs[id] = &def
	s.Created = append(s.Created, req)
	return id, nil
}

func (s *Servers) Install(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.servers[id]; !ok {
		return pufferpanel.ErrServerNotFound
	}
	s.PowerLog = append(s.PowerLog, id+":install")
	return nil
}

func (s *Servers) Delete(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.servers, id)
	delete(s.defs, id)
	s.Deleted = append(s.Deleted, id)
	return nil
}

var (
	_ network.Files   = (*Files)(nil)
	_ network.Servers = (*Servers)(nil)
)
