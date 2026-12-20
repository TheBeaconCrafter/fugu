package automations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/pufferpanel/pufferpanel/v3/utils"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DefaultOptions builds engine options from the panel configuration.
func DefaultOptions(db *gorm.DB) Options {
	poll := time.Duration(config.AutomationsStatusPollSeconds.Value()) * time.Second
	if poll > 0 && poll < 5*time.Second {
		poll = 5 * time.Second
	}
	return Options{
		DB:                 db,
		MaxConcurrentRuns:  config.AutomationsMaxConcurrentRuns.Value(),
		RunRetention:       config.AutomationsRunRetention.Value(),
		StatusPollInterval: poll,
		StartupEventDelay:  15 * time.Second,
	}
}

// NodeController controls servers through the daemon API of their node. It only uses endpoints upstream
// PufferPanel daemons have, so remote upstream daemons work unchanged.
type NodeController struct {
	DB *gorm.DB
}

func (c *NodeController) call(ctx context.Context, t *Target, method, suffix string, body []byte) (*http.Response, error) {
	if t.Server == nil {
		return nil, fmt.Errorf("server %s has no panel record", t.ID)
	}
	// Fugu: a server being moved to another node must not change meanwhile (docs/features/server-move.md)
	if method != http.MethodGet && services.MovingBlocks(ctx, t.ID) {
		return nil, pufferpanel.ErrServerMoving
	}
	ns := &services.Node{DB: c.DB}
	var reader io.ReadCloser
	if body != nil {
		reader = io.NopCloser(bytes.NewReader(body))
	}
	headers := http.Header{}
	if body != nil {
		headers.Set("Content-Type", "text/plain")
	}
	return ns.CallNodeContext(ctx, &t.Server.Node, method, "/daemon/server/"+url.PathEscape(t.ID)+suffix, reader, headers)
}

// responseError turns a non 2xx daemon response into an error.
func responseError(res *http.Response) error {
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return nil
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
	return fmt.Errorf("daemon returned %d: %s", res.StatusCode, msg)
}

func (c *NodeController) SendCommand(ctx context.Context, t *Target, command string) error {
	res, err := c.call(ctx, t, http.MethodPost, "/console", []byte(command))
	defer utils.CloseResponse(res)
	if err != nil {
		return err
	}
	return responseError(res)
}

func (c *NodeController) Power(ctx context.Context, t *Target, action string) error {
	switch action {
	case "start", "stop", "restart", "kill":
	default:
		return fmt.Errorf("unknown power action %q", action)
	}
	res, err := c.call(ctx, t, http.MethodPost, "/"+action, nil)
	defer utils.CloseResponse(res)
	if err != nil {
		return err
	}
	return responseError(res)
}

func (c *NodeController) Status(ctx context.Context, t *Target) (ServerStatus, error) {
	res, err := c.call(ctx, t, http.MethodGet, "/status", nil)
	defer utils.CloseResponse(res)
	if err != nil {
		return ServerStatus{}, err
	}
	if err = responseError(res); err != nil {
		return ServerStatus{}, err
	}
	s := &pufferpanel.ServerRunning{}
	if err = json.NewDecoder(io.LimitReader(res.Body, utils.Data1MB)).Decode(s); err != nil {
		return ServerStatus{}, err
	}
	return ServerStatus{Running: s.Running, Installing: s.Installing}, nil
}

func (c *NodeController) Query(ctx context.Context, t *Target) (QueryResult, error) {
	res, err := c.call(ctx, t, http.MethodGet, "/query", nil)
	defer utils.CloseResponse(res)
	if err != nil {
		return QueryResult{}, err
	}
	if res.StatusCode != http.StatusOK {
		//204: no query for this server or it is offline; 404: daemon without query support
		return QueryResult{}, nil
	}
	return parseQuery(io.LimitReader(res.Body, utils.Data1MB))
}

// parseQuery reads the daemon's query response, e.g. {"minecraft": {"numPlayers": 1, "maxPlayers": 20}}.
func parseQuery(r io.Reader) (QueryResult, error) {
	var data map[string]struct {
		NumPlayers *int `json:"numPlayers"`
		MaxPlayers int  `json:"maxPlayers"`
	}
	if err := json.NewDecoder(r).Decode(&data); err != nil {
		return QueryResult{}, err
	}
	for _, v := range data {
		if v.NumPlayers != nil {
			return QueryResult{Available: true, Players: *v.NumPlayers, MaxPlayers: v.MaxPlayers}, nil
		}
	}
	return QueryResult{}, nil
}

// NodeBackupProvider creates a daemon backup and records it, like POST /api/servers/{id}/backup/create.
type NodeBackupProvider struct {
	DB *gorm.DB
}

func (b *NodeBackupProvider) CreateBackup(ctx context.Context, t *Target, name string) (string, error) {
	c := &NodeController{DB: b.DB}
	res, err := c.call(ctx, t, http.MethodPost, "/backup/create", nil)
	defer utils.CloseResponse(res)
	if err != nil {
		return "", err
	}
	if err = responseError(res); err != nil {
		return "", err
	}
	data := &pufferpanel.ServerBackupResponse{}
	if err = json.NewDecoder(io.LimitReader(res.Body, utils.Data1MB)).Decode(data); err != nil {
		return "", err
	}
	bs := &services.Backup{DB: b.DB}
	if err = bs.Create(&models.Backup{Name: name, FileName: data.BackupFileName, ServerID: t.ID}); err != nil {
		return "", err
	}
	return data.BackupFileName, nil
}

// DBPermissions checks permissions stored in the panel database.
type DBPermissions struct {
	DB *gorm.DB
}

func (p *DBPermissions) HasServerScope(userId uint, serverId string, scope *scopes.Scope) (bool, error) {
	if userId == 0 {
		return false, nil
	}
	// A suspended, locked, or non-login user may not run automations.
	sec, err := (&services.UserSecurity{DB: p.DB}).Get(userId)
	if err != nil {
		return false, err
	}
	if services.BlocksSessions(sec, time.Now()) {
		return false, nil
	}
	ps := &services.Permission{DB: p.DB}
	canLogin, err := ps.HasPermission(userId, "", scopes.ScopeLogin)
	if err != nil || !canLogin {
		return false, err
	}
	return ps.HasPermission(userId, serverId, scope)
}

// DBResolver resolves targets from the servers table.
type DBResolver struct {
	DB *gorm.DB
}

func (r *DBResolver) Resolve(targets models.AutomationTargets) ([]*Target, error) {
	var servers []*models.Server
	query := r.DB.Preload(clause.Associations).Order("name")

	if !targets.All {
		var conds []string
		var args []interface{}
		if len(targets.Servers) > 0 {
			conds = append(conds, "identifier IN ?")
			args = append(args, targets.Servers)
		}
		var nodes []uint
		local := false
		for _, n := range targets.Nodes {
			if n == models.LocalNode.ID {
				local = true
			} else {
				nodes = append(nodes, n)
			}
		}
		if len(nodes) > 0 {
			conds = append(conds, "node_id IN ?")
			args = append(args, nodes)
		}
		if local {
			conds = append(conds, "node_id IS NULL")
		}
		if len(targets.Types) > 0 {
			conds = append(conds, "type IN ?")
			args = append(args, targets.Types)
		}
		if len(conds) == 0 {
			return []*Target{}, nil
		}
		query = query.Where(strings.Join(conds, " OR "), args...)
	}

	if err := query.Find(&servers).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return []*Target{}, nil
		}
		return nil, err
	}
	res := make([]*Target, 0, len(servers))
	for _, s := range servers {
		res = append(res, TargetFromServer(s))
	}
	return res, nil
}

// TargetFromServer converts a panel server record.
func TargetFromServer(s *models.Server) *Target {
	t := &Target{ID: s.Identifier, Name: s.Name, Type: s.Type, NodeName: s.Node.Name, Server: s}
	if s.RawNodeID != nil {
		t.NodeID = *s.RawNodeID
	}
	return t
}
