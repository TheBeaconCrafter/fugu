package overview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// DefaultNodeTimeout bounds the call to one node. A node that does not answer in time is shown as offline, so
// one slow node never holds up the page for longer than this.
const DefaultNodeTimeout = 4 * time.Second

// maxReportSize caps the body read from a node.
const maxReportSize = 8 << 20

// NodeCaller sends an authenticated request to a node's daemon (services.Node.CallNodeContext in production).
type NodeCaller func(ctx context.Context, node *models.Node, method, path string) (*http.Response, error)

// Aggregator builds the Status of the whole installation.
type Aggregator struct {
	DB *gorm.DB
	// Nodes lists every node, the local one included.
	Nodes func() ([]*models.Node, error)
	Call  NodeCaller
	// NodeTimeout defaults to DefaultNodeTimeout.
	NodeTimeout time.Duration
	// SkipNode, if set, marks a node offline with the returned reason instead of calling it
	// (e.g. the local node when this binary runs without the daemon).
	SkipNode     func(node *models.Node) string
	PanelVersion string
	StartedAt    time.Time
	Now          func() time.Time
}

type nodeResult struct {
	status  NodeStatus
	servers map[string]ServerReport
}

// Collect asks every node once, concurrently, and merges the answers with the database.
func (a *Aggregator) Collect(ctx context.Context) (*Status, error) {
	now := time.Now
	if a.Now != nil {
		now = a.Now
	}

	nodes, err := a.Nodes()
	if err != nil {
		return nil, err
	}

	// the database queries run while the nodes are asked
	results := make([]nodeResult, len(nodes))
	var wg sync.WaitGroup
	for i, node := range nodes {
		wg.Add(1)
		go func(i int, node *models.Node) {
			defer wg.Done()
			results[i] = a.collectNode(ctx, node)
		}(i, node)
	}

	var dbServers []*models.Server
	var users, backups, runs int64
	err = a.DB.Order("name").Find(&dbServers).Error
	if err == nil {
		err = a.DB.Model(&models.User{}).Count(&users).Error
	}
	if err == nil {
		err = a.DB.Model(&models.BackupJob{}).Where("status = ?", models.BackupJobStatusRunning).Count(&backups).Error
	}
	if err == nil {
		err = a.DB.Model(&models.AutomationRun{}).Where("status IN ?", []string{models.AutomationStatusQueued, models.AutomationStatusRunning}).Count(&runs).Error
	}
	wg.Wait()
	if err != nil {
		return nil, err
	}

	status := &Status{
		GeneratedAt: now().UTC(),
		Panel:       PanelInfo{Version: a.PanelVersion, StartedAt: a.StartedAt},
		Nodes:       make([]NodeStatus, 0, len(nodes)),
		Servers:     make([]ServerStatus, 0, len(dbServers)),
	}
	status.Totals.Users = int(users)
	status.Totals.ActiveBackups = int(backups)
	status.Totals.ActiveAutomationRuns = int(runs)
	status.Totals.Nodes = len(nodes)

	byNode := make(map[uint]*nodeResult, len(results))
	for i := range results {
		byNode[results[i].status.ID] = &results[i]
	}

	for _, s := range dbServers {
		nodeId := serverNodeID(s)
		row := ServerStatus{ID: s.Identifier, Name: s.Name, Type: s.Type, NodeID: nodeId, State: StateUnknown}
		if r, ok := byNode[nodeId]; ok {
			r.status.Servers++
			if rep, ok := r.servers[s.Identifier]; ok {
				row.State = rep.State
				row.CPU, row.Memory = rep.CPU, rep.Memory
				row.Players, row.MaxPlayers = rep.Players, rep.MaxPlayers
				row.StartedAt, row.BackingUp = rep.StartedAt, rep.BackingUp
			}
			if row.State == StateRunning {
				r.status.Running++
			}
			if row.Players != nil {
				r.status.Players += *row.Players
			}
		}
		addTotals(&status.Totals, row)
		status.Servers = append(status.Servers, row)
	}

	for _, r := range results {
		if r.status.State == NodeOnline || r.status.State == NodeLimited {
			status.Totals.NodesOnline++
		}
		status.Nodes = append(status.Nodes, r.status)
	}
	sort.SliceStable(status.Nodes, func(i, j int) bool {
		if status.Nodes[i].Local != status.Nodes[j].Local {
			return status.Nodes[i].Local
		}
		return status.Nodes[i].Name < status.Nodes[j].Name
	})

	return status, nil
}

func serverNodeID(s *models.Server) uint {
	if s.RawNodeID == nil {
		return models.LocalNode.ID
	}
	return *s.RawNodeID
}

func addTotals(t *Totals, row ServerStatus) {
	t.Servers++
	switch row.State {
	case StateRunning:
		t.Running++
	case StateStopped:
		t.Stopped++
	case StateInstalling:
		t.Installing++
	case StateCrashed:
		t.Crashed++
	default:
		t.Unknown++
	}
	if row.Players != nil {
		t.PlayersOnline += *row.Players
		t.PlayersKnown = true
	}
}

// collectNode asks one node for its overview, falling back to /daemon/features for nodes without it.
func (a *Aggregator) collectNode(ctx context.Context, node *models.Node) nodeResult {
	res := nodeResult{status: NodeStatus{
		ID:       node.ID,
		Name:     node.Name,
		Nickname: node.Nickname,
		Local:    node.IsLocal(),
		State:    NodeOffline,
	}}

	if a.SkipNode != nil {
		if reason := a.SkipNode(node); reason != "" {
			res.status.Error = reason
			return res
		}
	}

	timeout := a.NodeTimeout
	if timeout <= 0 {
		timeout = DefaultNodeTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	var report NodeReport
	code, err := a.getJSON(ctx, node, "/daemon/overview", &report)
	res.status.ResponseMs = time.Since(start).Milliseconds()
	if err == nil && report.Servers != nil {
		res.status.State = NodeOnline
		res.status.Version, res.status.OS, res.status.Arch = report.Version, report.OS, report.Arch
		res.status.Host = report.Host
		if !report.StartedAt.IsZero() {
			started := report.StartedAt
			res.status.StartedAt = &started
		}
		res.servers = make(map[string]ServerReport, len(report.Servers))
		for _, s := range report.Servers {
			res.servers[s.ID] = s
		}
		return res
	}
	if code == 0 {
		// no HTTP answer at all: unreachable or too slow
		res.status.Error = describeError(err)
		return res
	}

	// The node answered but has no (working) overview endpoint, e.g. upstream PufferPanel. Its unauthenticated
	// features endpoint still tells the version and platform.
	var features struct {
		OS      string `json:"os"`
		Arch    string `json:"arch"`
		Version string `json:"version"`
	}
	if _, ferr := a.getJSON(ctx, node, "/daemon/features", &features); ferr != nil {
		res.status.Error = describeError(ferr)
		return res
	}
	res.status.State = NodeLimited
	res.status.Version, res.status.OS, res.status.Arch = features.Version, features.OS, features.Arch
	res.status.Error = fmt.Sprintf("overview not supported (HTTP %d)", code)
	return res
}

var errNotJSON = errors.New("unexpected response")

// getJSON returns the HTTP status code (0 if there was no answer) and decodes a 200 answer into v.
func (a *Aggregator) getJSON(ctx context.Context, node *models.Node, path string, v interface{}) (int, error) {
	resp, err := a.Call(ctx, node, http.MethodGet, path)
	if err != nil {
		return 0, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxReportSize))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReportSize)).Decode(v); err != nil {
		return resp.StatusCode, errNotJSON
	}
	return resp.StatusCode, nil
}

func describeError(err error) string {
	if err == nil {
		return "unexpected response"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timed out"
	}
	// drop the "Get \"https://host:port/daemon/...\":" prefix, the node's address is shown elsewhere
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err.Error()
	}
	return err.Error()
}
