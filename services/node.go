package services

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"

	"github.com/gorilla/websocket"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/spf13/cast"
	"gorm.io/gorm"
)

var wsupgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin:     CheckWebSocketOrigin,
}

// CheckWebSocketOrigin allows non-browser requests (no Origin header) and browser requests
// whose Origin host matches the request Host, the X-Forwarded-Host a reverse proxy set, or
// the configured panel masterUrl. A cross-site page cannot set X-Forwarded-Host on a browser
// WebSocket handshake, so trusting it here does not weaken the check.
func CheckWebSocketOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	if fwd := r.Header.Get("X-Forwarded-Host"); fwd != "" {
		first := strings.TrimSpace(strings.Split(fwd, ",")[0])
		if first != "" && strings.EqualFold(u.Host, first) {
			return true
		}
	}
	if master := strings.TrimSpace(config.MasterUrl.Value()); master != "" {
		if mu, err := url.Parse(master); err == nil && mu.Host != "" && strings.EqualFold(u.Host, mu.Host) {
			return true
		}
	}
	return false
}

func init() {
	SyncNodeToConfig()
}

func SyncNodeToConfig() {
	var masterUrl = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(config.MasterUrl.Value(), "http://"), "https://"), "/")
	var masterParts = strings.SplitN(masterUrl, ":", 2)
	SyncLocalNodeNickname()
	models.LocalNode.PublicHost = strings.Split(masterUrl, ":")[0]
	models.LocalNode.PrivateHost = strings.Split(masterUrl, ":")[0]

	if len(masterParts) == 2 {
		port, err := cast.ToUint16E(masterParts[1])
		if err == nil {
			models.LocalNode.PublicPort = port
			models.LocalNode.PrivatePort = port
		}
	} else {
		//default port to 80 or 443 as the url doesn't have one, so we can assume one or other
		if strings.HasPrefix(config.MasterUrl.Value(), "https://") {
			models.LocalNode.PublicPort = 443
			models.LocalNode.PrivatePort = 443
		} else {
			models.LocalNode.PublicPort = 80
			models.LocalNode.PrivatePort = 80
		}
	}

	sftpHost := config.SftpHost.Value()
	sftpParts := strings.SplitN(sftpHost, ":", 2)

	if len(sftpParts) == 2 {
		port, err := cast.ToUint16E(sftpParts[1])
		if err == nil {
			models.LocalNode.SFTPPort = port
		}
	}
}

// SyncLocalNodeNickname loads the local node's nickname from the config.
func SyncLocalNodeNickname() {
	models.LocalNode.Nickname = strings.TrimSpace(config.LocalNodeNickname.Value())
}

type Node struct {
	DB *gorm.DB
}

func (ns *Node) GetAll() ([]*models.Node, error) {
	var nodes []*models.Node

	res := ns.DB.Find(&nodes)

	if res.Error != nil {
		return nil, res.Error
	}

	if config.PanelEnabled.Value() {
		nodes = append(nodes, models.LocalNode)
	}

	return nodes, nil
}

func (ns *Node) Get(id uint) (*models.Node, error) {
	model := &models.Node{}

	if id == models.LocalNode.ID && config.PanelEnabled.Value() {
		return models.LocalNode, nil
	}

	res := ns.DB.First(model, id)
	return model, res.Error
}

func (ns *Node) Update(model *models.Node) error {
	if model.ID == models.LocalNode.ID && config.PanelEnabled.Value() {
		return nil
	}

	res := ns.DB.Save(model)
	return res.Error
}

// SetLocalNodeNickname changes the nickname of the panel's own node, which is not stored in the database, and saves
// it to the config file. Validate it with models.ValidateNickname first.
func (ns *Node) SetLocalNodeNickname(nickname string) error {
	nickname = strings.TrimSpace(nickname)
	if err := config.LocalNodeNickname.Set(nickname, true); err != nil {
		return err
	}
	models.LocalNode.Nickname = nickname
	return nil
}

func (ns *Node) Delete(id uint) error {
	if id == models.LocalNode.ID && config.PanelEnabled.Value() {
		return errors.New("cannot delete local node")
	}

	model := &models.Node{
		ID: id,
	}

	var count int64
	ns.DB.Model(&models.Server{}).Where("node_id = ?", model.ID).Count(&count)
	if count > 0 {
		return pufferpanel.ErrNodeHasServers
	}

	res := ns.DB.Delete(model)
	return res.Error
}

func (ns *Node) Create(node *models.Node) error {
	res := ns.DB.Create(node)
	return res.Error
}

func (ns *Node) CallNode(node *models.Node, method string, path string, body io.ReadCloser, headers http.Header) (*http.Response, error) {
	return ns.CallNodeContext(context.Background(), node, method, path, body, headers)
}

// CallNodeContext is CallNode bound to a context, so callers (e.g. automations) can cancel or time out the call.
func (ns *Node) CallNodeContext(ctx context.Context, node *models.Node, method string, path string, body io.ReadCloser, headers http.Header) (*http.Response, error) {
	var fullUrl string
	var err error

	if node.IsLocal() {
		fullUrl = "http://localhost" + path
	} else {
		fullUrl, err = createNodeURL(node, path)
		if err != nil {
			return nil, err
		}
	}

	addr, err := url.Parse(fullUrl)
	if err != nil {
		return nil, err
	}

	request := &http.Request{
		Method: method,
		URL:    addr,
		Header: headers,
	}

	if method != "GET" && body != nil {
		request.Body = body
	}
	request = request.WithContext(ctx)

	ts, err := NewTokenService()
	if err != nil {
		return nil, err
	}

	//generate a new JWT token
	token, err := ts.GenerateRequest()
	if err != nil {
		return nil, err
	}

	if request.Header == nil {
		request.Header = http.Header{}
	}
	request.Header.Set("Authorization", "Bearer "+token)

	if node.IsLocal() {
		w := &httptest.ResponseRecorder{}
		w.Body = &bytes.Buffer{}
		pufferpanel.Engine.ServeHTTP(w, request)
		return w.Result(), err
	}

	response, err := pufferpanel.Http().Do(request)
	forgetStaleScheme(node, response, err)
	return response, err
}

// CallNodeStream is CallNode for large or slow transfers (Fugu): the request honours ctx, uses
// client instead of the shared 30 second client, and announces contentLength (-1 if unknown).
// Callers must close the response body.
func (ns *Node) CallNodeStream(ctx context.Context, client *http.Client, node *models.Node, method string, path string, body io.Reader, contentLength int64, headers http.Header) (*http.Response, error) {
	var fullUrl string
	var err error

	if node.IsLocal() {
		fullUrl = "http://localhost" + path
	} else {
		fullUrl, err = createNodeURL(node, path)
		if err != nil {
			return nil, err
		}
	}

	request, err := http.NewRequestWithContext(ctx, method, fullUrl, body)
	if err != nil {
		return nil, err
	}
	if body != nil && contentLength >= 0 {
		request.ContentLength = contentLength
	}
	for k, v := range headers {
		request.Header[k] = v
	}

	ts, err := NewTokenService()
	if err != nil {
		return nil, err
	}
	token, err := ts.GenerateRequest()
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+token)

	if node.IsLocal() {
		w := httptest.NewRecorder()
		pufferpanel.Engine.ServeHTTP(w, request)
		return w.Result(), nil
	}

	res, err := client.Do(request)
	forgetStaleScheme(node, res, err)
	return res, err
}

func (ns *Node) OpenSocket(node *models.Node, path string, writer http.ResponseWriter, request *http.Request) error {
	conn, err := wsupgrader.Upgrade(writer, request, nil)
	if err != nil {
		return err
	}

	ssl, err := doesDaemonUseSSL(node)
	if err != nil {
		return err
	}

	scheme := "ws"
	if ssl {
		scheme = "wss"
	}
	addr := fmt.Sprintf("%s:%d", node.PrivateHost, node.PrivatePort)

	u := fmt.Sprintf("%s://%s%s", scheme, addr, path)
	logging.Debug.Printf("Proxying connection to %s", u)

	ts, err := NewTokenService()
	if err != nil {
		return err
	}
	token, err := ts.GenerateRequest()
	if err != nil {
		return err
	}

	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)

	c, res, err := websocket.DefaultDialer.Dial(u, header)
	if err != nil {
		forgetStaleScheme(node, res, err)
		//close the connection, because it failed
		_ = conn.Close()
		return err
	}

	go func(daemon *websocket.Conn, client *websocket.Conn) {
		defer func() {
			_ = daemon.Close()
			_ = client.Close()
		}()

		ch := make(chan error)
		go proxyRead(daemon, client, ch)

		err := <-ch

		if err != nil {
			logging.Error.Printf("Error proxying socket: %s", err)
		}
	}(c, conn)

	return nil
}

// doesDaemonUseSSL reports whether a remote node's daemon speaks https. Fugu: the answer of the OPTIONS probe is
// cached per node address (nodeScheme, see nodecall.go) instead of probing before every proxied request, which cost
// one or two extra round trips (a failed TLS handshake and an OPTIONS request for http daemons) per call. Calls that
// fail at the transport level drop the cached scheme (forgetStaleScheme).
func doesDaemonUseSSL(node *models.Node) (bool, error) {
	if node.IsLocal() {
		return false, nil
	}

	scheme, err := nodeScheme(context.Background(), node)
	if err != nil {
		return false, err
	}
	return scheme == "https", nil
}

// forgetStaleScheme drops the cached scheme of node after a call that suggests it changed: a transport error, or the
// "HTTP/1.0 400" a Go TLS server sends to a plain http request (the daemon was switched to https).
func forgetStaleScheme(node *models.Node, res *http.Response, err error) {
	if node.IsLocal() {
		return
	}
	if err != nil || (res != nil && res.StatusCode == http.StatusBadRequest && res.ProtoMajor == 1 && res.ProtoMinor == 0) {
		forgetNodeScheme(node)
	}
}

func createNodeURL(node *models.Node, path string) (string, error) {
	ssl, err := doesDaemonUseSSL(node)
	if err != nil {
		return "", err
	}

	path = strings.TrimPrefix(path, "/")
	path = strings.TrimSuffix(path, "/")

	protocol := "http"
	if ssl {
		protocol = "https"
	}

	return fmt.Sprintf("%s://%s:%d/%s", protocol, node.PrivateHost, node.PrivatePort, path), nil
}

func proxyRead(source, dest *websocket.Conn, ch chan error) {
	for {
		messageType, data, err := source.ReadMessage()

		if err != nil {
			ch <- err
			return
		}
		err = dest.WriteMessage(messageType, data)
		if err != nil {
			ch <- err
			return
		}
	}
}
