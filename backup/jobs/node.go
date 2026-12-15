package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/servers"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/pufferpanel/pufferpanel/v3/utils"
)

// FeatureFuguBackups mirrors web/daemon.FeatureFuguBackups (not imported to avoid a cycle).
const FeatureFuguBackups = "fugu-backups"

// ArchiveState is what the daemon reports about a backup or restore.
type ArchiveState struct {
	State  string `json:"state"`
	Size   int64  `json:"size"`
	Sha256 string `json:"sha256"`
	Error  string `json:"error"`
}

// NodeClient is everything the job runner needs from a daemon. The calls map to daemon
// endpoints that upstream daemons have, except the ones marked as Fugu only.
type NodeClient interface {
	// FuguBackups reports whether the daemon supports the Fugu backup extensions.
	FuguBackups(ctx context.Context) bool
	// Status reports whether the server is running.
	Status(ctx context.Context, serverId string) (running bool, err error)
	SendCommand(ctx context.Context, serverId, command string) error
	// Stop stops the server and waits until it exited.
	Stop(ctx context.Context, serverId string) error
	Start(ctx context.Context, serverId string) error
	// CreateBackup starts an archive and returns its file name. format and live are Fugu only
	// (ignored by upstream daemons).
	CreateBackup(ctx context.Context, serverId, format string, live bool) (string, error)
	// BackupState reports the state of a backup or restore (Fugu only).
	BackupState(ctx context.Context, serverId, operation, fileName string) (ArchiveState, error)
	// OpenBackup streams an archive.
	OpenBackup(ctx context.Context, serverId, fileName string) (io.ReadCloser, int64, error)
	DeleteBackup(ctx context.Context, serverId, fileName string) error
	// UploadBackup stores an archive on the daemon (Fugu only).
	UploadBackup(ctx context.Context, serverId, fileName string, r io.Reader, size int64) error
	Restore(ctx context.Context, serverId, fileName string) error
}

// NodeError is a non-success answer of a daemon.
type NodeError struct {
	Status int
	Err    *pufferpanel.Error
}

func (e *NodeError) Error() string {
	if e.Err != nil && e.Err.Message != "" {
		return fmt.Sprintf("node returned %d: %s", e.Status, e.Err.Message)
	}
	return fmt.Sprintf("node returned %d %s", e.Status, http.StatusText(e.Status))
}

// IsNotFound reports whether err is a 404 from a daemon.
func IsNotFound(err error) bool {
	var ne *NodeError
	return errors.As(err, &ne) && ne.Status == http.StatusNotFound
}

// streamClient is used for archive transfers and waits: no overall timeout, contexts bound them.
var streamClient = &http.Client{
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		TLSHandshakeTimeout:   30 * time.Second,
		ResponseHeaderTimeout: 30 * time.Minute,
		IdleConnTimeout:       90 * time.Second,
	},
}

type featureCacheEntry struct {
	fugu bool
	at   time.Time
}

var featureCache = struct {
	sync.Mutex
	m map[uint]featureCacheEntry
}{m: map[uint]featureCacheEntry{}}

const featureCacheTTL = 5 * time.Minute

// panelNodeClient talks to a daemon through services.Node. For the panel's own node (the daemon
// runs in the same process) archives are read and written directly on disk instead of being
// buffered by the in-process call.
type panelNodeClient struct {
	ns   *services.Node
	node *models.Node
}

// NewNodeClient returns the NodeClient for a node.
func NewNodeClient(ns *services.Node, node *models.Node) NodeClient {
	return &panelNodeClient{ns: ns, node: node}
}

func (c *panelNodeClient) call(ctx context.Context, method, path string, body io.Reader, size int64) (*http.Response, error) {
	res, err := c.ns.CallNodeStream(ctx, streamClient, c.node, method, path, body, size, nil)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 {
		defer utils.CloseResponse(res)
		ne := &NodeError{Status: res.StatusCode}
		var er pufferpanel.ErrorResponse
		data, _ := io.ReadAll(io.LimitReader(res.Body, 64*1024))
		if json.Unmarshal(data, &er) == nil && er.Error != nil {
			ne.Err = er.Error
		}
		return nil, ne
	}
	return res, nil
}

func (c *panelNodeClient) callJSON(ctx context.Context, method, path string, body io.Reader, out interface{}) error {
	res, err := c.call(ctx, method, path, body, -1)
	if err != nil {
		return err
	}
	defer utils.CloseResponse(res)
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out)
}

func serverPath(serverId, rest string) string {
	return "/daemon/server/" + url.PathEscape(serverId) + rest
}

func (c *panelNodeClient) FuguBackups(ctx context.Context) bool {
	fugu, _ := c.features(ctx)
	return fugu
}

// NodeFeatures reports whether a node supports the Fugu backup extensions and whether it could
// be asked at all (a node that is down reports false, false).
func NodeFeatures(ctx context.Context, ns *services.Node, node *models.Node) (fugu bool, reachable bool) {
	return (&panelNodeClient{ns: ns, node: node}).features(ctx)
}

func (c *panelNodeClient) features(ctx context.Context) (bool, bool) {
	if c.node.IsLocal() {
		return true, true // same binary
	}
	featureCache.Lock()
	e, ok := featureCache.m[c.node.ID]
	featureCache.Unlock()
	if ok && time.Since(e.at) < featureCacheTTL {
		return e.fugu, true
	}
	var f struct {
		Features []string `json:"features"`
	}
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := c.callJSON(tctx, http.MethodGet, "/daemon/features", nil, &f); err != nil {
		return false, false // do not cache failures
	}
	fugu := false
	for _, v := range f.Features {
		fugu = fugu || v == FeatureFuguBackups
	}
	featureCache.Lock()
	featureCache.m[c.node.ID] = featureCacheEntry{fugu: fugu, at: time.Now()}
	featureCache.Unlock()
	return fugu, true
}

func (c *panelNodeClient) Status(ctx context.Context, serverId string) (bool, error) {
	var s pufferpanel.ServerRunning
	err := c.callJSON(ctx, http.MethodGet, serverPath(serverId, "/status"), nil, &s)
	return s.Running || s.Installing, err
}

func (c *panelNodeClient) SendCommand(ctx context.Context, serverId, command string) error {
	return c.callJSON(ctx, http.MethodPost, serverPath(serverId, "/console"), strings.NewReader(command), nil)
}

func (c *panelNodeClient) Stop(ctx context.Context, serverId string) error {
	return c.callJSON(ctx, http.MethodPost, serverPath(serverId, "/stop?wait=true&skipRestart=true"), nil, nil)
}

func (c *panelNodeClient) Start(ctx context.Context, serverId string) error {
	return c.callJSON(ctx, http.MethodPost, serverPath(serverId, "/start"), nil, nil)
}

func (c *panelNodeClient) CreateBackup(ctx context.Context, serverId, format string, live bool) (string, error) {
	q := url.Values{}
	if format != "" {
		q.Set("format", format)
	}
	if live {
		q.Set("live", "true")
	}
	path := serverPath(serverId, "/backup/create")
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var res pufferpanel.ServerBackupResponse
	if err := c.callJSON(ctx, http.MethodPost, path, nil, &res); err != nil {
		return "", err
	}
	if servers.ValidateBackupFileName(res.BackupFileName) != nil {
		return "", fmt.Errorf("node returned an invalid backup file name %q", res.BackupFileName)
	}
	return res.BackupFileName, nil
}

func (c *panelNodeClient) BackupState(ctx context.Context, serverId, operation, fileName string) (ArchiveState, error) {
	var s ArchiveState
	q := url.Values{"operation": {operation}, "fileName": {fileName}}
	err := c.callJSON(ctx, http.MethodGet, serverPath(serverId, "/backup/status?"+q.Encode()), nil, &s)
	return s, err
}

// localBackupPath is the archive path for the panel's own node.
func localBackupPath(serverId, fileName string) (string, error) {
	if servers.ValidateBackupFileName(fileName) != nil || strings.ContainsAny(serverId, `/\`) || serverId == "" || strings.Contains(serverId, "..") {
		return "", servers.ErrInvalidBackupFileName
	}
	return filepath.Join(config.BackupsFolder.Value(), serverId, fileName), nil
}

func (c *panelNodeClient) OpenBackup(ctx context.Context, serverId, fileName string) (io.ReadCloser, int64, error) {
	if c.node.IsLocal() {
		p, err := localBackupPath(serverId, fileName)
		if err != nil {
			return nil, 0, err
		}
		f, err := os.Open(p)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, 0, &NodeError{Status: http.StatusNotFound}
			}
			return nil, 0, err
		}
		fi, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return nil, 0, err
		}
		return f, fi.Size(), nil
	}
	q := url.Values{"fileName": {fileName}}
	res, err := c.call(ctx, http.MethodGet, serverPath(serverId, "/backup/download?"+q.Encode()), nil, -1)
	if err != nil {
		return nil, 0, err
	}
	return res.Body, res.ContentLength, nil
}

func (c *panelNodeClient) DeleteBackup(ctx context.Context, serverId, fileName string) error {
	q := url.Values{"fileName": {fileName}}
	return c.callJSON(ctx, http.MethodDelete, serverPath(serverId, "/backup?"+q.Encode()), nil, nil)
}

func (c *panelNodeClient) UploadBackup(ctx context.Context, serverId, fileName string, r io.Reader, size int64) error {
	if c.node.IsLocal() {
		srv := servers.GetFromCache(serverId)
		if srv == nil {
			return &NodeError{Status: http.StatusNotFound}
		}
		_, _, err := srv.ReceiveBackup(fileName, r)
		return err
	}
	q := url.Values{"fileName": {fileName}}
	res, err := c.call(ctx, http.MethodPut, serverPath(serverId, "/backup/upload?"+q.Encode()), r, size)
	if err != nil {
		return err
	}
	utils.CloseResponse(res)
	return nil
}

func (c *panelNodeClient) Restore(ctx context.Context, serverId, fileName string) error {
	q := url.Values{"fileName": {fileName}}
	return c.callJSON(ctx, http.MethodPost, serverPath(serverId, "/backup/restore?"+q.Encode()), nil, nil)
}
