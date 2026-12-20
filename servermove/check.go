package servermove

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// NodeRef names a node.
type NodeRef struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

// Check is what a move of a server to a node would do and what stops it. A move starts only without Problems.
type Check struct {
	ServerID   string  `json:"serverId"`
	ServerName string  `json:"serverName"`
	Source     NodeRef `json:"source"`
	Target     NodeRef `json:"target"`
	// Running: the server runs and is stopped for the move (nil: unknown).
	Running *bool `json:"running,omitempty"`
	// Backups is how many backups are copied along.
	Backups int `json:"backups"`
	// ReplacesMoveID is the earlier move whose old copy on the target node is replaced (moving back).
	ReplacesMoveID *uint `json:"replacesMoveId,omitempty"`
	// IP is the server's IP in the panel now and NewIP after the move (they differ when it is a node's host).
	IP    string `json:"ip"`
	NewIP string `json:"newIp"`
	// Problems stop the move; Warnings do not.
	Problems []string `json:"problems"`
	Warnings []string `json:"warnings"`
	Ready    bool     `json:"ready"`

	server *models.Server
	src    *models.Node
	dst    *models.Node
	old    *models.ServerMove
}

// checkTimeout bounds each node call of a check.
const checkTimeout = 15 * time.Second

func (c *Check) problem(format string, args ...interface{}) {
	c.Problems = append(c.Problems, fmt.Sprintf(format, args...))
}

func (c *Check) warning(format string, args ...interface{}) {
	c.Warnings = append(c.Warnings, fmt.Sprintf(format, args...))
}

// Check answers whether a server can be moved to a node now. An error means the check itself failed (unknown
// server or node); everything else is reported as a problem.
func (r *Runner) Check(ctx context.Context, serverId string, targetNodeId uint) (*Check, error) {
	server, err := (&services.Server{DB: r.DB}).Get(serverId)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, pufferpanel.ErrServerNotFound
		}
		return nil, err
	}
	srcId := services.NodeIDOf(server)
	src, err := r.node(srcId)
	if err != nil {
		return nil, fmt.Errorf("the server's node %d: %w", srcId, err)
	}
	dst, err := r.node(targetNodeId)
	if err != nil {
		return nil, err
	}
	c := &Check{
		ServerID:   server.Identifier,
		ServerName: server.Name,
		Source:     NodeRef{ID: src.ID, Name: src.DisplayName()},
		Target:     NodeRef{ID: dst.ID, Name: dst.DisplayName()},
		IP:         server.IP,
		NewIP:      MapIP(server.IP, src, dst),
		Problems:   []string{},
		Warnings:   []string{},
		server:     server,
		src:        src,
		dst:        dst,
	}
	if src.ID == dst.ID {
		c.problem("the server is already on %s", dst.DisplayName())
		return c, nil
	}
	if services.IsServerMoving(serverId) {
		c.problem("a move of this server is already running")
	}
	if reason := busy(serverId); reason != "" {
		c.problem("%s", reason)
	}
	if c.NewIP != c.IP {
		c.warning("the server's IP changes from %s to %s (the host of %s)", c.IP, c.NewIP, dst.DisplayName())
	}

	var backups []*models.Backup
	if err = r.DB.Where("server_id = ?", serverId).Find(&backups).Error; err != nil {
		return nil, err
	}
	c.Backups = len(backups)

	r.checkPort(c)

	srcNode, dstNode := r.NodeFor(src), r.NodeFor(dst)
	r.checkNode(ctx, c, srcNode, src)
	r.checkNode(ctx, c, dstNode, dst)
	if len(c.Problems) > 0 {
		return c, nil
	}

	cctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	exists, err := srcNode.Exists(cctx, serverId)
	switch {
	case err != nil:
		c.problem("%s did not answer: %s", src.DisplayName(), err)
	case !exists:
		c.problem("%s does not have the server", src.DisplayName())
	default:
		running, err := srcNode.Running(cctx, serverId)
		if err != nil {
			c.problem("%s did not report whether the server runs: %s", src.DisplayName(), err)
		} else {
			c.Running = &running
			if running {
				c.warning("the server runs: it is stopped for the move and players are disconnected")
			}
		}
	}

	exists, err = dstNode.Exists(cctx, serverId)
	switch {
	case err != nil:
		c.problem("%s did not answer: %s", dst.DisplayName(), err)
	case exists:
		old, err := r.moves().OldCopyOn(serverId, dst.ID)
		if err != nil {
			return nil, err
		}
		if old == nil {
			c.problem("%s already has a server with this id that no move left there; remove it first", dst.DisplayName())
			break
		}
		running, err := dstNode.Running(cctx, serverId)
		if err != nil {
			c.problem("%s did not report whether its old copy runs: %s", dst.DisplayName(), err)
		} else if running {
			c.problem("the old copy on %s runs; stop it first", dst.DisplayName())
		}
		c.old = old
		id := old.ID
		c.ReplacesMoveID = &id
		c.warning("the old copy on %s (left by move #%d) is replaced with the server's current data", dst.DisplayName(), old.ID)
	}
	c.Ready = len(c.Problems) == 0
	return c, nil
}

func (r *Runner) checkNode(ctx context.Context, c *Check, n Node, node *models.Node) {
	cctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	ok, err := supports(cctx, n)
	if err != nil {
		c.problem("%s cannot be reached: %s", node.DisplayName(), err)
	} else if !ok {
		c.problem("%s cannot take part in a move; update it to a Fugu version with server moves", node.DisplayName())
	}
}

// checkPort refuses a move onto a node where another server uses the same port and address.
func (r *Runner) checkPort(c *Check) {
	if c.server.Port == 0 {
		return
	}
	var list []*models.Server
	if err := r.DB.Where("port = ? AND identifier <> ?", c.server.Port, c.server.Identifier).Find(&list).Error; err != nil {
		c.problem("checking ports: %s", err)
		return
	}
	for _, s := range list {
		if services.NodeIDOf(s) != c.dst.ID {
			continue
		}
		if ipsOverlap(s.IP, c.NewIP) {
			c.problem("port %d is used by %s on %s", c.server.Port, s.Name, c.dst.DisplayName())
		}
	}
}

// ipsOverlap reports whether two bind addresses can collide.
func ipsOverlap(a, b string) bool {
	return isAnyAddress(a) || isAnyAddress(b) || strings.EqualFold(a, b)
}

func isAnyAddress(ip string) bool {
	switch strings.TrimSpace(ip) {
	case "", "0.0.0.0", "::", "[::]":
		return true
	}
	return false
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// MapIP returns the IP a server has after moving from src to dst: a server whose IP is a host of the source node
// gets the matching host of the target node. Any other address (0.0.0.0, loopback, an address of its own) stays.
func MapIP(ip string, src, dst *models.Node) string {
	ip = strings.TrimSpace(ip)
	if ip == "" || isAnyAddress(ip) || isLoopback(ip) {
		return ip
	}
	pick := func(h string) string {
		if h == "" || isLoopback(h) || isAnyAddress(h) {
			return ""
		}
		return h
	}
	switch {
	case strings.EqualFold(ip, src.PublicHost):
		if h := pick(dst.PublicHost); h != "" {
			return h
		}
	case strings.EqualFold(ip, src.PrivateHost):
		if h := pick(dst.PrivateHost); h != "" {
			return h
		}
		if h := pick(dst.PublicHost); h != "" {
			return h
		}
	}
	return ip
}
