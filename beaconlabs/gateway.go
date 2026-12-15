package beaconlabs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/pufferpanel/pufferpanel/v3/utils"
	"gorm.io/gorm"
)

// MaxFileSize caps config, log and chat-log reads/writes through the daemon.
const MaxFileSize = 4 * 1024 * 1024

// Gateway is how the integration reaches the proxy server. The default
// implementation talks to the server's node (local or remote) with the
// upstream daemon API, so it also works with upstream PufferPanel daemons.
type Gateway interface {
	// SendCommand writes one line to the server console.
	SendCommand(serverID, command string) error
	// Console returns console output newer than epoch and the new epoch.
	Console(serverID string, epoch int64) ([]byte, int64, error)
	// ReadFile reads a file relative to the server root (at most MaxFileSize).
	ReadFile(serverID, file string) ([]byte, error)
	// ReadFileTail reads the last max bytes of a file; truncated reports whether
	// earlier content was dropped.
	ReadFileTail(serverID, file string, max int) (data []byte, truncated bool, err error)
	// WriteFile replaces a file relative to the server root.
	WriteFile(serverID, file string, data []byte) error
	// ListDir lists a folder relative to the server root.
	ListDir(serverID, dir string) ([]pufferpanel.FileDesc, error)
}

// ErrDaemon wraps a non-success daemon response.
var ErrDaemon = pufferpanel.CreateError("the proxy server's daemon returned an error", "ErrBeaconLabsDaemon")

// NodeGateway implements Gateway on top of services.Node.CallNode.
type NodeGateway struct {
	DB *gorm.DB
}

func (g *NodeGateway) call(serverID, method, p string, body []byte) (*http.Response, error) {
	ss := &services.Server{DB: g.DB}
	server, err := ss.Get(serverID)
	if err != nil {
		return nil, err
	}
	ns := &services.Node{DB: g.DB}
	var rc io.ReadCloser
	headers := http.Header{}
	if body != nil {
		rc = io.NopCloser(bytes.NewReader(body))
		headers.Set("Content-Type", "application/octet-stream")
	}
	res, err := ns.CallNode(&server.Node, method, "/daemon/server/"+url.PathEscape(server.Identifier)+p, rc, headers)
	if err != nil {
		utils.CloseResponse(res)
		return nil, err
	}
	return res, nil
}

func checkStatus(res *http.Response) error {
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return nil
	}
	if res.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	msg, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
	return pufferpanel.CreateError(fmt.Sprintf("%s (HTTP %d: %s)", ErrDaemon.Message, res.StatusCode, strings.TrimSpace(string(msg))), ErrDaemon.Code)
}

// filePath turns a validated relative path into the daemon file route.
func filePath(file string) (string, error) {
	clean, err := CleanRelativePath(file)
	if err != nil {
		return "", err
	}
	parts := strings.Split(clean, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return "/file/" + strings.Join(parts, "/"), nil
}

// CleanRelativePath validates a path inside the server directory. Absolute
// paths, ".." segments, backslashes and control characters are rejected (the
// daemon sandboxes file access as well; this is defence in depth and keeps
// query strings out of the daemon route, which appends them to file names).
func CleanRelativePath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\?#%\x00") {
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
	if clean == "." || strings.HasPrefix(clean, "../") || clean == ".." {
		return "", pufferpanel.ErrIllegalFileAccess
	}
	return clean, nil
}

func (g *NodeGateway) SendCommand(serverID, command string) error {
	if strings.ContainsAny(command, "\r\n") {
		return ErrInvalidText
	}
	res, err := g.call(serverID, http.MethodPost, "/console", []byte(command))
	defer utils.CloseResponse(res)
	if err != nil {
		return err
	}
	return checkStatus(res)
}

func (g *NodeGateway) Console(serverID string, epoch int64) ([]byte, int64, error) {
	res, err := g.call(serverID, http.MethodGet, "/console?time="+strconv.FormatInt(epoch, 10), nil)
	defer utils.CloseResponse(res)
	if err != nil {
		return nil, 0, err
	}
	if err = checkStatus(res); err != nil {
		return nil, 0, err
	}
	var logs pufferpanel.ServerLogs
	if err = json.NewDecoder(io.LimitReader(res.Body, 16*MaxFileSize)).Decode(&logs); err != nil {
		return nil, 0, err
	}
	return logs.Logs, logs.Epoch, nil
}

func (g *NodeGateway) open(serverID, file string) (*http.Response, error) {
	p, err := filePath(file)
	if err != nil {
		return nil, err
	}
	res, err := g.call(serverID, http.MethodGet, p, nil)
	if err != nil {
		return nil, err
	}
	if err = checkStatus(res); err != nil {
		utils.CloseResponse(res)
		return nil, err
	}
	if strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		// a directory listing, not a file
		utils.CloseResponse(res)
		return nil, ErrNotFound
	}
	return res, nil
}

func (g *NodeGateway) ReadFile(serverID, file string) ([]byte, error) {
	res, err := g.open(serverID, file)
	if err != nil {
		return nil, err
	}
	defer utils.CloseResponse(res)
	data, err := io.ReadAll(io.LimitReader(res.Body, MaxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFileSize {
		return nil, ErrTooLarge
	}
	return data, nil
}

func (g *NodeGateway) ReadFileTail(serverID, file string, max int) ([]byte, bool, error) {
	res, err := g.open(serverID, file)
	if err != nil {
		return nil, false, err
	}
	defer utils.CloseResponse(res)
	return TailReader(res.Body, max)
}

// TailReader keeps the last max bytes of r.
func TailReader(r io.Reader, max int) ([]byte, bool, error) {
	if max <= 0 {
		max = MaxFileSize
	}
	buf := make([]byte, 0, max)
	chunk := make([]byte, 64*1024)
	truncated := false
	for {
		n, err := r.Read(chunk)
		if n > 0 {
			buf = append(buf, chunk[:n]...)
			if len(buf) > max {
				buf = append(buf[:0], buf[len(buf)-max:]...)
				truncated = true
			}
		}
		if err == io.EOF {
			return buf, truncated, nil
		}
		if err != nil {
			return nil, false, err
		}
	}
}

func (g *NodeGateway) ListDir(serverID, dir string) ([]pufferpanel.FileDesc, error) {
	p := "/file/"
	if dir != "." && dir != "" {
		var err error
		if p, err = filePath(dir); err != nil {
			return nil, err
		}
		p += "/"
	}
	res, err := g.call(serverID, http.MethodGet, p, nil)
	defer utils.CloseResponse(res)
	if err != nil {
		return nil, err
	}
	if err = checkStatus(res); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		// a file, not a folder
		return nil, ErrNotFound
	}
	var out []pufferpanel.FileDesc
	if err = json.NewDecoder(io.LimitReader(res.Body, MaxFileSize)).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func (g *NodeGateway) WriteFile(serverID, file string, data []byte) error {
	if len(data) > MaxFileSize {
		return ErrTooLarge
	}
	p, err := filePath(file)
	if err != nil {
		return err
	}
	res, err := g.call(serverID, http.MethodPut, p, data)
	defer utils.CloseResponse(res)
	if err != nil {
		return err
	}
	return checkStatus(res)
}
