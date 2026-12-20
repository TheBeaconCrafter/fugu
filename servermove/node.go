package servermove

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/backup/jobs"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/servers"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/pufferpanel/pufferpanel/v3/utils"
)

// Daemon features a node needs to take part in a move.
const (
	FeatureFuguBackups = jobs.FeatureFuguBackups
	FeatureFuguMove    = "fugu-move" // mirrors web/daemon.FeatureFuguMove (not imported to avoid a cycle)
)

// Flags are a server's management flags (autostart, restart on crash, restart after a graceful exit).
type Flags struct {
	AutoStart             bool `json:"autoStart"`
	AutoRestartOnCrash    bool `json:"autoRestartOnCrash"`
	AutoRestartOnGraceful bool `json:"autoRestartOnGraceful"`
}

// Upload is what a node reports about an archive it received.
type Upload struct {
	Size   int64
	Sha256 string
}

// Node is everything a move needs from one daemon. Every call is about one server id. The production
// implementation talks to the daemon API; tests use an in-memory fake.
type Node interface {
	// Features reports the daemon's features; an error means the node cannot be reached.
	Features(ctx context.Context) ([]string, error)
	// Exists reports whether the daemon has the server.
	Exists(ctx context.Context, id string) (bool, error)
	Definition(ctx context.Context, id string) (*pufferpanel.Server, error)
	// Create creates the server from a definition (no install runs).
	Create(ctx context.Context, id string, def *pufferpanel.Server) error
	// Delete removes the server and its files (the daemon refuses running servers). Archives stay.
	Delete(ctx context.Context, id string) error
	// Running reports whether the server runs or installs.
	Running(ctx context.Context, id string) (bool, error)
	// Stop stops the server and waits until it exited.
	// Stop asks the server to stop (without auto-restart) and returns; Kill ends its process.
	Stop(ctx context.Context, id string) error
	Kill(ctx context.Context, id string) error
	Start(ctx context.Context, id string) error
	SetFlags(ctx context.Context, id string, f Flags) error
	Scheduler(ctx context.Context, id string) (servers.SchedulerState, error)
	SetScheduler(ctx context.Context, id string, st servers.SchedulerState) error
	// CreateBackup starts an archive of the stopped server and returns its file name.
	CreateBackup(ctx context.Context, id string) (string, error)
	BackupState(ctx context.Context, id, operation, fileName string) (jobs.ArchiveState, error)
	OpenBackup(ctx context.Context, id, fileName string) (io.ReadCloser, int64, error)
	// UploadBackup stores an archive; existing archives are never overwritten (pufferpanel.ErrFileExists).
	UploadBackup(ctx context.Context, id, fileName string, r io.Reader, size int64) (Upload, error)
	DeleteBackup(ctx context.Context, id, fileName string) error
	Restore(ctx context.Context, id, fileName string) error
}

// streamClient carries archives: no overall timeout, the contexts bound every call.
var streamClient = &http.Client{
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		TLSHandshakeTimeout:   30 * time.Second,
		ResponseHeaderTimeout: 30 * time.Minute,
		IdleConnTimeout:       90 * time.Second,
	},
}

// panelNode talks to a daemon through services.Node. Archive downloads and uploads of the panel's own node go
// straight to disk (through the backup jobs client) instead of being buffered by an in-process call.
type panelNode struct {
	ns      *services.Node
	node    *models.Node
	archive jobs.NodeClient
}

// NewNode returns the daemon client of a node.
func NewNode(ns *services.Node, node *models.Node) Node {
	return &panelNode{ns: ns, node: node, archive: jobs.NewNodeClient(ns, node)}
}

func serverPath(id, rest string) string {
	return "/daemon/server/" + url.PathEscape(id) + rest
}

func (n *panelNode) call(ctx context.Context, method, path string, body io.Reader, size int64) (*http.Response, error) {
	var headers http.Header
	if body != nil {
		headers = http.Header{"Content-Type": {"application/json"}}
	}
	res, err := n.ns.CallNodeStream(ctx, streamClient, n.node, method, path, body, size, headers)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 {
		defer utils.CloseResponse(res)
		ne := &jobs.NodeError{Status: res.StatusCode}
		var er pufferpanel.ErrorResponse
		data, _ := io.ReadAll(io.LimitReader(res.Body, 64*1024))
		if json.Unmarshal(data, &er) == nil && er.Error != nil {
			ne.Err = er.Error
		}
		return nil, ne
	}
	return res, nil
}

func (n *panelNode) callJSON(ctx context.Context, method, path string, in, out interface{}) error {
	var body io.Reader
	size := int64(-1)
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
		size = int64(len(data))
	}
	res, err := n.call(ctx, method, path, body, size)
	if err != nil {
		return err
	}
	defer utils.CloseResponse(res)
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(out)
}

var featureCache = struct {
	sync.Mutex
	m map[uint]featureEntry
}{m: map[uint]featureEntry{}}

type featureEntry struct {
	features []string
	at       time.Time
}

const featureTTL = time.Minute

func (n *panelNode) Features(ctx context.Context) ([]string, error) {
	if n.node.IsLocal() {
		return []string{FeatureFuguBackups, FeatureFuguMove}, nil // same binary
	}
	featureCache.Lock()
	e, ok := featureCache.m[n.node.ID]
	featureCache.Unlock()
	if ok && time.Since(e.at) < featureTTL {
		return e.features, nil
	}
	var f struct {
		Features []string `json:"features"`
	}
	tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := n.callJSON(tctx, http.MethodGet, "/daemon/features", nil, &f); err != nil {
		return nil, err
	}
	featureCache.Lock()
	featureCache.m[n.node.ID] = featureEntry{features: f.Features, at: time.Now()}
	featureCache.Unlock()
	return f.Features, nil
}

func (n *panelNode) Exists(ctx context.Context, id string) (bool, error) {
	res, err := n.call(ctx, http.MethodGet, serverPath(id, "/definition"), nil, -1)
	if jobs.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	utils.CloseResponse(res)
	return true, nil
}

func (n *panelNode) Definition(ctx context.Context, id string) (*pufferpanel.Server, error) {
	def := &pufferpanel.Server{}
	return def, n.callJSON(ctx, http.MethodGet, serverPath(id, "/definition"), nil, def)
}

func (n *panelNode) Create(ctx context.Context, id string, def *pufferpanel.Server) error {
	return n.callJSON(ctx, http.MethodPut, serverPath(id, ""), def, nil)
}

func (n *panelNode) Delete(ctx context.Context, id string) error {
	err := n.callJSON(ctx, http.MethodDelete, serverPath(id, ""), nil, nil)
	if jobs.IsNotFound(err) {
		return nil
	}
	return err
}

func (n *panelNode) Running(ctx context.Context, id string) (bool, error) {
	var s pufferpanel.ServerRunning
	err := n.callJSON(ctx, http.MethodGet, serverPath(id, "/status"), nil, &s)
	return s.Running || s.Installing, err
}

func (n *panelNode) Stop(ctx context.Context, id string) error {
	return n.callJSON(ctx, http.MethodPost, serverPath(id, "/stop?skipRestart=true"), nil, nil)
}

func (n *panelNode) Kill(ctx context.Context, id string) error {
	return n.callJSON(ctx, http.MethodPost, serverPath(id, "/kill"), nil, nil)
}

func (n *panelNode) Start(ctx context.Context, id string) error {
	return n.callJSON(ctx, http.MethodPost, serverPath(id, "/start"), nil, nil)
}

func (n *panelNode) SetFlags(ctx context.Context, id string, f Flags) error {
	req := pufferpanel.ServerFlags{AutoStart: &f.AutoStart, AutoRestartOnCrash: &f.AutoRestartOnCrash, AutoRestartOnGraceful: &f.AutoRestartOnGraceful}
	return n.callJSON(ctx, http.MethodPost, serverPath(id, "/flags"), req, nil)
}

func (n *panelNode) Scheduler(ctx context.Context, id string) (servers.SchedulerState, error) {
	var st servers.SchedulerState
	err := n.callJSON(ctx, http.MethodGet, serverPath(id, "/scheduler"), nil, &st)
	if st.Tasks == nil {
		st.Tasks = map[string]pufferpanel.Task{}
	}
	return st, err
}

func (n *panelNode) SetScheduler(ctx context.Context, id string, st servers.SchedulerState) error {
	if st.Tasks == nil {
		st.Tasks = map[string]pufferpanel.Task{}
	}
	return n.callJSON(ctx, http.MethodPut, serverPath(id, "/scheduler"), st, nil)
}

func (n *panelNode) CreateBackup(ctx context.Context, id string) (string, error) {
	return n.archive.CreateBackup(ctx, id, "", false)
}

func (n *panelNode) BackupState(ctx context.Context, id, operation, fileName string) (jobs.ArchiveState, error) {
	return n.archive.BackupState(ctx, id, operation, fileName)
}

func (n *panelNode) OpenBackup(ctx context.Context, id, fileName string) (io.ReadCloser, int64, error) {
	return n.archive.OpenBackup(ctx, id, fileName)
}

func (n *panelNode) UploadBackup(ctx context.Context, id, fileName string, r io.Reader, size int64) (Upload, error) {
	if n.node.IsLocal() {
		srv := servers.GetFromCache(id)
		if srv == nil {
			return Upload{}, &jobs.NodeError{Status: http.StatusNotFound}
		}
		written, sha, err := srv.ReceiveBackup(fileName, r)
		return Upload{Size: written, Sha256: sha}, err
	}
	q := url.Values{"fileName": {fileName}}
	res, err := n.call(ctx, http.MethodPut, serverPath(id, "/backup/upload?"+q.Encode()), r, size)
	if err != nil {
		var ne *jobs.NodeError
		if errors.As(err, &ne) && ne.Status == http.StatusConflict {
			return Upload{}, pufferpanel.ErrFileExists
		}
		return Upload{}, err
	}
	defer utils.CloseResponse(res)
	var up struct {
		Size   int64  `json:"size"`
		Sha256 string `json:"sha256"`
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, 64*1024)).Decode(&up); err != nil {
		return Upload{}, err
	}
	return Upload{Size: up.Size, Sha256: up.Sha256}, nil
}

func (n *panelNode) DeleteBackup(ctx context.Context, id, fileName string) error {
	return n.archive.DeleteBackup(ctx, id, fileName)
}

func (n *panelNode) Restore(ctx context.Context, id, fileName string) error {
	return n.archive.Restore(ctx, id, fileName)
}
