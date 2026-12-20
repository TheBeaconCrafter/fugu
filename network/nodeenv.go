package network

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/pufferpanel/pufferpanel/v3/utils"
	"github.com/spf13/cast"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// streamClient carries jar uploads and downloads and long waits (install): no overall timeout, contexts bound
// the calls.
var streamClient = &http.Client{
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		TLSHandshakeTimeout:   30 * time.Second,
		ResponseHeaderTimeout: 30 * time.Minute,
		IdleConnTimeout:       90 * time.Second,
	},
}

// NewNodeEnv returns an Env that reaches servers through their nodes with the daemon API (local or remote,
// Fugu or upstream PufferPanel daemons).
func NewNodeEnv(db *gorm.DB, logf func(format string, args ...any)) *Env {
	return &Env{DB: db, Files: &NodeFiles{DB: db}, Servers: &NodeServers{DB: db}, Logf: logf}
}

// ErrDaemon wraps a non-success daemon response.
var ErrDaemon = pufferpanel.CreateError("the server's daemon returned an error", "ErrNetworkDaemon")

func daemonError(res *http.Response) error {
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return nil
	}
	if res.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	data, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	msg := strings.TrimSpace(string(data))
	e := &pufferpanel.ErrorResponse{}
	if json.Unmarshal(data, e) == nil && e.Error != nil {
		msg = e.Error.GetMessage()
	}
	if msg == "" {
		msg = http.StatusText(res.StatusCode)
	}
	return pufferpanel.CreateError(fmt.Sprintf("%s (HTTP %d: %s)", ErrDaemon.Message, res.StatusCode, msg), ErrDaemon.Code)
}

func getServer(db *gorm.DB, serverID string) (*models.Server, error) {
	s, err := (&services.Server{DB: db}).Get(serverID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, pufferpanel.ErrServerNotFound
	}
	return s, err
}

// callServer calls a daemon route of a server. Callers close the response.
func callServer(ctx context.Context, db *gorm.DB, serverID, method, suffix string, body io.Reader, size int64, contentType string) (*http.Response, error) {
	server, err := getServer(db, serverID)
	if err != nil {
		return nil, err
	}
	// Fugu: a server being moved to another node must not change meanwhile (docs/features/server-move.md)
	if method != http.MethodGet && method != http.MethodHead && services.MovingBlocks(ctx, server.Identifier) {
		return nil, pufferpanel.ErrServerMoving
	}
	headers := http.Header{}
	if contentType != "" {
		headers.Set("Content-Type", contentType)
	}
	ns := &services.Node{DB: db}
	res, err := ns.CallNodeStream(ctx, streamClient, &server.Node, method, "/daemon/server/"+url.PathEscape(server.Identifier)+suffix, body, size, headers)
	if err != nil {
		utils.CloseResponse(res)
		return nil, err
	}
	return res, nil
}

// CleanPath validates a path inside a server folder and returns it cleaned. Absolute paths, ".." segments,
// backslashes and control characters are refused (the daemon sandboxes file access too; this keeps query
// strings and traversal out of daemon routes).
func CleanPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\?#%") {
		return "", pufferpanel.ErrIllegalFileAccess
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return "", pufferpanel.ErrIllegalFileAccess
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", pufferpanel.ErrIllegalFileAccess
		}
	}
	clean := path.Clean(p)
	if clean == "." {
		return "", pufferpanel.ErrIllegalFileAccess
	}
	return clean, nil
}

func fileRoute(p string) (string, error) {
	clean, err := CleanPath(p)
	if err != nil {
		return "", err
	}
	parts := strings.Split(clean, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return "/file/" + strings.Join(parts, "/"), nil
}

// NodeFiles implements Files with the daemon file routes.
type NodeFiles struct {
	DB *gorm.DB
}

func (f *NodeFiles) Open(ctx context.Context, serverID, p string) (io.ReadCloser, int64, error) {
	route, err := fileRoute(p)
	if err != nil {
		return nil, 0, err
	}
	res, err := callServer(ctx, f.DB, serverID, http.MethodGet, route, nil, -1, "")
	if err != nil {
		return nil, 0, err
	}
	if err = daemonError(res); err != nil {
		utils.CloseResponse(res)
		return nil, 0, err
	}
	if strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		// a folder listing, not a file
		utils.CloseResponse(res)
		return nil, 0, ErrNotFound
	}
	return res.Body, res.ContentLength, nil
}

func (f *NodeFiles) ReadFile(ctx context.Context, serverID, p string, max int64) ([]byte, error) {
	r, size, err := f.Open(ctx, serverID, p)
	if err != nil {
		return nil, err
	}
	defer utils.Close(r)
	if max > 0 && size > max {
		return nil, ErrFileTooLarge
	}
	var reader io.Reader = r
	if max > 0 {
		reader = io.LimitReader(r, max+1)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	if max > 0 && int64(len(data)) > max {
		return nil, ErrFileTooLarge
	}
	return data, nil
}

func (f *NodeFiles) WriteFile(ctx context.Context, serverID, p string, r io.Reader, size int64) error {
	route, err := fileRoute(p)
	if err != nil {
		return err
	}
	if dir := path.Dir(path.Clean(p)); dir != "." {
		if err = f.Mkdir(ctx, serverID, dir); err != nil {
			return err
		}
	}
	res, err := callServer(ctx, f.DB, serverID, http.MethodPut, route, r, size, "application/octet-stream")
	defer utils.CloseResponse(res)
	if err != nil {
		return err
	}
	return daemonError(res)
}

func (f *NodeFiles) List(ctx context.Context, serverID, dir string) ([]pufferpanel.FileDesc, error) {
	route := "/file/"
	if dir != "" && dir != "." {
		var err error
		if route, err = fileRoute(dir); err != nil {
			return nil, err
		}
		route += "/"
	}
	res, err := callServer(ctx, f.DB, serverID, http.MethodGet, route, nil, -1, "")
	defer utils.CloseResponse(res)
	if err != nil {
		return nil, err
	}
	if err = daemonError(res); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		return nil, ErrNotFound
	}
	var out []pufferpanel.FileDesc
	if err = json.NewDecoder(io.LimitReader(res.Body, MaxTextFile)).Decode(&out); err != nil {
		return nil, err
	}
	filtered := out[:0]
	for _, e := range out {
		// upstream lists ".." for sub folders
		if e.Name != ".." && e.Name != "." {
			filtered = append(filtered, e)
		}
	}
	return filtered, nil
}

func (f *NodeFiles) Stat(ctx context.Context, serverID, p string) (*pufferpanel.FileDesc, error) {
	clean, err := CleanPath(p)
	if err != nil {
		return nil, err
	}
	entries, err := f.List(ctx, serverID, path.Dir(clean))
	if err != nil {
		return nil, err
	}
	name := path.Base(clean)
	for i := range entries {
		if entries[i].Name == name {
			return &entries[i], nil
		}
	}
	return nil, ErrNotFound
}

// ErrFolderNotEmpty refuses deleting a folder with content.
var ErrFolderNotEmpty = pufferpanel.CreateError("the folder is not empty", "ErrNetworkFolderNotEmpty")

func (f *NodeFiles) Delete(ctx context.Context, serverID, p string) error {
	route, err := fileRoute(p)
	if err != nil {
		return err
	}
	// the daemon deletes folders recursively; the network only ever deletes empty ones
	entry, err := f.Stat(ctx, serverID, p)
	if err != nil {
		return err
	}
	if !entry.File {
		children, err := f.List(ctx, serverID, p)
		if err != nil {
			return err
		}
		if len(children) > 0 {
			return ErrFolderNotEmpty
		}
	}
	res, err := callServer(ctx, f.DB, serverID, http.MethodDelete, route, nil, -1, "")
	defer utils.CloseResponse(res)
	if err != nil {
		return err
	}
	return daemonError(res)
}

func (f *NodeFiles) Move(ctx context.Context, serverID, from, to string) error {
	route, err := fileRoute(from)
	if err != nil {
		return err
	}
	target, err := CleanPath(to)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(pufferpanel.FileActionRequest{Action: "move", To: target, Overwrite: true})
	res, err := callServer(ctx, f.DB, serverID, http.MethodPost, route, bytes.NewReader(body), int64(len(body)), "application/json")
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusNotImplemented && res.StatusCode != http.StatusMethodNotAllowed {
		defer utils.CloseResponse(res)
		return daemonError(res)
	}
	utils.CloseResponse(res)

	// upstream daemon: copy, then delete the source
	r, size, err := f.Open(ctx, serverID, from)
	if err != nil {
		return err
	}
	err = f.WriteFile(ctx, serverID, target, r, size)
	utils.Close(r)
	if err != nil {
		return err
	}
	return f.Delete(ctx, serverID, from)
}

func (f *NodeFiles) Mkdir(ctx context.Context, serverID, p string) error {
	route, err := fileRoute(p)
	if err != nil {
		return err
	}
	res, err := callServer(ctx, f.DB, serverID, http.MethodPut, route+"?folder=true", nil, -1, "")
	defer utils.CloseResponse(res)
	if err != nil {
		return err
	}
	return daemonError(res)
}

// NodeServers implements Servers with the panel database and daemon server routes.
type NodeServers struct {
	DB *gorm.DB
}

func (s *NodeServers) List(context.Context) ([]*models.Server, error) {
	var out []*models.Server
	err := s.DB.Preload(clause.Associations).Order("name").Find(&out).Error
	return out, err
}

func (s *NodeServers) Get(_ context.Context, serverID string) (*models.Server, error) {
	return getServer(s.DB, serverID)
}

func (s *NodeServers) simple(ctx context.Context, serverID, method, suffix string, body []byte, contentType string) error {
	var r io.Reader
	size := int64(-1)
	if body != nil {
		r = bytes.NewReader(body)
		size = int64(len(body))
	}
	res, err := callServer(ctx, s.DB, serverID, method, suffix, r, size, contentType)
	defer utils.CloseResponse(res)
	if err != nil {
		return err
	}
	return daemonError(res)
}

func (s *NodeServers) Definition(ctx context.Context, serverID string) (*pufferpanel.Server, error) {
	res, err := callServer(ctx, s.DB, serverID, http.MethodGet, "/definition", nil, -1, "")
	defer utils.CloseResponse(res)
	if err != nil {
		return nil, err
	}
	if err = daemonError(res); err != nil {
		return nil, err
	}
	def := &pufferpanel.Server{}
	if err = json.NewDecoder(io.LimitReader(res.Body, MaxTextFile)).Decode(def); err != nil {
		return nil, err
	}
	return def, nil
}

func (s *NodeServers) SetVariables(ctx context.Context, serverID string, values map[string]any) error {
	body, err := json.Marshal(values)
	if err != nil {
		return err
	}
	// PUT is the admin variant: it may change variables users cannot edit
	return s.simple(ctx, serverID, http.MethodPut, "/data", body, "application/json")
}

// ErrInvalidCommand refuses console commands with line breaks.
var ErrInvalidCommand = pufferpanel.CreateError("console commands cannot contain line breaks", "ErrNetworkInvalidCommand")

func (s *NodeServers) SendCommand(ctx context.Context, serverID, command string) error {
	if strings.ContainsAny(command, "\r\n") {
		return ErrInvalidCommand
	}
	return s.simple(ctx, serverID, http.MethodPost, "/console", []byte(command), "text/plain")
}

func (s *NodeServers) Console(ctx context.Context, serverID string, epoch int64) ([]byte, int64, error) {
	res, err := callServer(ctx, s.DB, serverID, http.MethodGet, "/console?time="+strconv.FormatInt(epoch, 10), nil, -1, "")
	defer utils.CloseResponse(res)
	if err != nil {
		return nil, 0, err
	}
	if err = daemonError(res); err != nil {
		return nil, 0, err
	}
	var logs pufferpanel.ServerLogs
	if err = json.NewDecoder(io.LimitReader(res.Body, 4*MaxTextFile)).Decode(&logs); err != nil {
		return nil, 0, err
	}
	return logs.Logs, logs.Epoch, nil
}

func (s *NodeServers) Power(ctx context.Context, serverID, action string) error {
	switch action {
	case "start", "stop", "restart", "kill":
	default:
		return fmt.Errorf("unknown power action %q", action)
	}
	return s.simple(ctx, serverID, http.MethodPost, "/"+action, nil, "")
}

func (s *NodeServers) Running(ctx context.Context, serverID string) (bool, error) {
	res, err := callServer(ctx, s.DB, serverID, http.MethodGet, "/status", nil, -1, "")
	defer utils.CloseResponse(res)
	if err != nil {
		return false, err
	}
	if err = daemonError(res); err != nil {
		return false, err
	}
	st := &pufferpanel.ServerRunning{}
	if err = json.NewDecoder(io.LimitReader(res.Body, utils.Data1MB)).Decode(st); err != nil {
		return false, err
	}
	return st.Running, nil
}

func (s *NodeServers) Query(ctx context.Context, serverID string) (QueryResult, error) {
	res, err := callServer(ctx, s.DB, serverID, http.MethodGet, "/query", nil, -1, "")
	defer utils.CloseResponse(res)
	if err != nil {
		return QueryResult{}, err
	}
	if res.StatusCode != http.StatusOK {
		// 204: no answer (offline or no query configured); 404: daemon without query support
		return QueryResult{}, nil
	}
	return ParseQuery(io.LimitReader(res.Body, utils.Data1MB))
}

// ParseQuery reads the daemon's query answer, e.g. {"minecraft": {"numPlayers": 1, "maxPlayers": 20}}.
func ParseQuery(r io.Reader) (QueryResult, error) {
	var data map[string]struct {
		NumPlayers *int `json:"numPlayers"`
		MaxPlayers int  `json:"maxPlayers"`
	}
	if err := json.NewDecoder(r).Decode(&data); err != nil {
		return QueryResult{}, err
	}
	for _, v := range data {
		if v.NumPlayers != nil {
			return QueryResult{Online: true, Players: *v.NumPlayers, MaxPlayers: v.MaxPlayers}, nil
		}
	}
	return QueryResult{}, nil
}

// ErrNodeNotFound is returned when a create request names a missing node.
var ErrNodeNotFound = pufferpanel.CreateError("node not found", "ErrNetworkNodeNotFound")

func (s *NodeServers) Create(ctx context.Context, req CreateServerRequest) (string, error) {
	ns := &services.Node{DB: s.DB}
	node, err := ns.Get(req.NodeID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", ErrNodeNotFound
	} else if err != nil {
		return "", err
	}
	gen, err := uuid.NewV4()
	if err != nil {
		return "", err
	}
	id := gen.String()[:8]

	def := req.Definition
	def.Identifier = id
	ip, port := "0.0.0.0", uint16(0)
	if v, ok := def.Variables["ip"]; ok && v.Value != nil {
		ip = cast.ToString(v.Value)
	}
	if v, ok := def.Variables["port"]; ok && v.Value != nil {
		port = cast.ToUint16(v.Value)
	}
	name := req.Name
	if name == "" {
		name = id
	}
	server := &models.Server{Name: name, Identifier: id, NodeID: node.ID, IP: ip, Port: port, Type: def.Type.Type, Icon: def.Icon}

	err = s.DB.Transaction(func(tx *gorm.DB) error {
		if err := (&services.Server{DB: tx}).Create(server); err != nil {
			return err
		}
		if req.OwnerID == 0 {
			return nil
		}
		ps := &services.Permission{DB: tx}
		perm, err := ps.GetForUserAndServer(req.OwnerID, id)
		if err != nil {
			return err
		}
		perm.Scopes = services.DefaultServerUserScopes()
		return ps.UpdatePermissions(perm)
	})
	if err != nil {
		return "", err
	}

	body, err := json.Marshal(&def)
	if err == nil {
		var res *http.Response
		res, err = ns.CallNodeStream(ctx, streamClient, node, http.MethodPut, "/daemon/server/"+id, bytes.NewReader(body), int64(len(body)),
			http.Header{"Content-Type": []string{"application/json"}})
		if err == nil {
			err = daemonError(res)
		}
		utils.CloseResponse(res)
	}
	if err != nil {
		// the daemon refused the server: drop the panel record again
		if derr := s.DB.Transaction(func(tx *gorm.DB) error { return (&services.Server{DB: tx}).Delete(id) }); derr != nil {
			return "", fmt.Errorf("%w (and removing the panel record failed: %v)", err, derr)
		}
		return "", err
	}
	return id, nil
}

func (s *NodeServers) Install(ctx context.Context, serverID string) error {
	return s.simple(ctx, serverID, http.MethodPost, "/install?wait", nil, "")
}

func (s *NodeServers) Delete(ctx context.Context, serverID string) error {
	server, err := getServer(s.DB, serverID)
	if err != nil {
		return err
	}
	if services.IsServerMoving(serverID) {
		return pufferpanel.ErrServerMoving
	}
	ns := &services.Node{DB: s.DB}
	res, err := ns.CallNodeStream(ctx, streamClient, &server.Node, http.MethodDelete, "/daemon/server/"+url.PathEscape(serverID), nil, -1, nil)
	if err != nil {
		utils.CloseResponse(res)
		return err
	}
	// 404: the node no longer has it, remove the panel record anyway
	if res.StatusCode != http.StatusNotFound {
		if err = daemonError(res); err != nil {
			utils.CloseResponse(res)
			return err
		}
	}
	utils.CloseResponse(res)
	if err = s.DB.Transaction(func(tx *gorm.DB) error { return (&services.Server{DB: tx}).Delete(serverID) }); err != nil {
		return err
	}
	if OnServerDeleted != nil {
		OnServerDeleted(serverID)
	}
	return nil
}

// OnServerDeleted runs after the network deleted a server (teardown): the copies earlier moves left on other
// nodes go with it (set by web/api, docs/features/server-move.md).
var OnServerDeleted func(serverID string)

var (
	_ Files   = (*NodeFiles)(nil)
	_ Servers = (*NodeServers)(nil)
)
