// Package overview implements Fugu's installation status page (docs/features/status.md).
//
// A Fugu daemon answers GET /daemon/overview with a NodeReport: host usage and the state of every server it
// runs, collected on demand in one request. The panel (Aggregator) asks every node once, concurrently and with
// a short timeout, and merges the answers with its database into a Status for GET /api/status. Both sides
// cache their result for a few seconds, so several admins or refreshes do not multiply the load.
//
// The NodeReport JSON is the panel <-> daemon protocol of this feature; only add optional fields to it.
package overview

import "time"

// Server states reported by a daemon and passed on by the panel. StateUnknown is only set by the panel, for
// servers on nodes that are offline or do not support the overview endpoint.
const (
	StateRunning    = "running"
	StateStopped    = "stopped"
	StateInstalling = "installing"
	StateCrashed    = "crashed"
	StateUnknown    = "unknown"
)

// Node states as seen by the panel.
const (
	// NodeOnline: the node answered GET /daemon/overview.
	NodeOnline = "online"
	// NodeLimited: the node is reachable but has no overview endpoint (upstream PufferPanel or an older Fugu),
	// so only its version, OS and architecture are known.
	NodeLimited = "limited"
	// NodeOffline: the node did not answer in time.
	NodeOffline = "offline"
)

// NodeReport is the answer of GET /daemon/overview.
type NodeReport struct {
	Version     string         `json:"version"`
	OS          string         `json:"os"`
	Arch        string         `json:"arch"`
	StartedAt   time.Time      `json:"startedAt"`
	CollectedAt time.Time      `json:"collectedAt"`
	Host        *HostStats     `json:"host,omitempty"`
	Servers     []ServerReport `json:"servers"`
}

// HostStats is the usage of the machine a daemon runs on. Fields that could not be read are zero.
type HostStats struct {
	CPUPercent    float64 `json:"cpuPercent"`
	CPUCores      int     `json:"cpuCores"`
	Load1         float64 `json:"load1"`
	MemoryTotal   uint64  `json:"memoryTotal"`
	MemoryUsed    uint64  `json:"memoryUsed"`
	DiskTotal     uint64  `json:"diskTotal"`
	DiskUsed      uint64  `json:"diskUsed"`
	UptimeSeconds uint64  `json:"uptimeSeconds"`
}

// ServerReport is the state of one server on a node. CPU and Memory are only set for running servers whose
// stats arrived in time; Players and MaxPlayers only for running servers that answer a game query.
type ServerReport struct {
	ID         string     `json:"id"`
	State      string     `json:"state"`
	CPU        *float64   `json:"cpu,omitempty"`
	Memory     *float64   `json:"memory,omitempty"`
	Players    *int       `json:"players,omitempty"`
	MaxPlayers *int       `json:"maxPlayers,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	BackingUp  bool       `json:"backingUp,omitempty"`
}

// Status is the answer of GET /api/status.
type Status struct {
	GeneratedAt time.Time      `json:"generatedAt"`
	Panel       PanelInfo      `json:"panel"`
	Totals      Totals         `json:"totals"`
	Nodes       []NodeStatus   `json:"nodes"`
	Servers     []ServerStatus `json:"servers"`
} //@name OverviewStatus

// PanelInfo describes the panel process itself.
type PanelInfo struct {
	Version   string    `json:"version"`
	StartedAt time.Time `json:"startedAt"`
} //@name OverviewPanelInfo

// Totals sums up the whole installation.
type Totals struct {
	Servers              int  `json:"servers"`
	Running              int  `json:"running"`
	Stopped              int  `json:"stopped"`
	Installing           int  `json:"installing"`
	Crashed              int  `json:"crashed"`
	Unknown              int  `json:"unknown"`
	Nodes                int  `json:"nodes"`
	NodesOnline          int  `json:"nodesOnline"`
	Users                int  `json:"users"`
	PlayersOnline        int  `json:"playersOnline"`
	PlayersKnown         bool `json:"playersKnown"`
	ActiveBackups        int  `json:"activeBackups"`
	ActiveAutomationRuns int  `json:"activeAutomationRuns"`
} //@name OverviewTotals

// NodeStatus is one node as seen by the panel.
type NodeStatus struct {
	ID         uint       `json:"id"`
	Name       string     `json:"name"`
	Nickname   string     `json:"nickname,omitempty"`
	Local      bool       `json:"isLocal"`
	State      string     `json:"state"`
	Error      string     `json:"error,omitempty"`
	Version    string     `json:"version,omitempty"`
	OS         string     `json:"os,omitempty"`
	Arch       string     `json:"arch,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	Host       *HostStats `json:"host,omitempty"`
	ResponseMs int64      `json:"responseMs"`
	Servers    int        `json:"servers"`
	Running    int        `json:"running"`
	Players    int        `json:"players"`
} //@name OverviewNode

// ServerStatus is one server row of the status page.
type ServerStatus struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Type       string     `json:"type"`
	NodeID     uint       `json:"nodeId"`
	State      string     `json:"state"`
	CPU        *float64   `json:"cpu,omitempty"`
	Memory     *float64   `json:"memory,omitempty"`
	Players    *int       `json:"players,omitempty"`
	MaxPlayers *int       `json:"maxPlayers,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	BackingUp  bool       `json:"backingUp,omitempty"`
} //@name OverviewServer
