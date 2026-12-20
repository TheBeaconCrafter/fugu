package services

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// Fugu: moving servers between nodes (docs/features/server-move.md). The move engine lives in package
// servermove; this file holds what the rest of the panel needs to know about moves without importing it: which
// servers are being moved right now (their files and power must not change meanwhile) and the move history.

var movingServers = struct {
	sync.Mutex
	m map[string]bool
}{m: map[string]bool{}}

// MarkServerMoving marks a server as being moved. ok is false when it already is; release clears the mark.
func MarkServerMoving(serverId string) (release func(), ok bool) {
	movingServers.Lock()
	defer movingServers.Unlock()
	if movingServers.m[serverId] {
		return func() {}, false
	}
	movingServers.m[serverId] = true
	var once sync.Once
	return func() {
		once.Do(func() {
			movingServers.Lock()
			delete(movingServers.m, serverId)
			movingServers.Unlock()
		})
	}, true
}

type allowWhileMovingKey struct{}

// AllowWhileMoving marks a context whose calls may change a server that is being moved: the move's own work
// after the panel switched (pointing the proxies at the new address).
func AllowWhileMoving(ctx context.Context) context.Context {
	return context.WithValue(ctx, allowWhileMovingKey{}, true)
}

// MovingBlocks reports whether a call with ctx that changes the server must be refused because it is moving.
func MovingBlocks(ctx context.Context, serverId string) bool {
	if ctx != nil && ctx.Value(allowWhileMovingKey{}) != nil {
		return false
	}
	return IsServerMoving(serverId)
}

// IsServerMoving reports whether a move or rollback of the server is running.
func IsServerMoving(serverId string) bool {
	movingServers.Lock()
	defer movingServers.Unlock()
	return movingServers.m[serverId]
}

// ServerMoves stores the move history.
type ServerMoves struct {
	DB *gorm.DB
}

func (sm *ServerMoves) Create(m *models.ServerMove) error {
	return sm.DB.Create(m).Error
}

func (sm *ServerMoves) Save(m *models.ServerMove) error {
	return sm.DB.Save(m).Error
}

// Get returns a move; gorm.ErrRecordNotFound when it does not exist.
func (sm *ServerMoves) Get(id uint) (*models.ServerMove, error) {
	m := &models.ServerMove{}
	err := sm.DB.First(m, id).Error
	if err != nil {
		return nil, err
	}
	return m, nil
}

// List returns moves newest first, of one server when serverId is set.
func (sm *ServerMoves) List(serverId string, limit int) ([]*models.ServerMove, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	q := sm.DB.Order("id DESC").Limit(limit)
	if serverId != "" {
		q = q.Where("server_id = ?", serverId)
	}
	var list []*models.ServerMove
	return list, q.Find(&list).Error
}

// Latest returns the newest move of a server that switched it to another node, nil if there is none.
func (sm *ServerMoves) Latest(serverId string) (*models.ServerMove, error) {
	m := &models.ServerMove{}
	err := sm.DB.Where("server_id = ? AND switched_at IS NOT NULL", serverId).Order("id DESC").First(m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return m, nil
}

// OldCopies returns the moves that left a copy of the server behind (parked or stale), newest first.
func (sm *ServerMoves) OldCopies(serverId string) ([]*models.ServerMove, error) {
	var list []*models.ServerMove
	q := sm.DB.Where("source_state IN ?", []string{models.ServerMoveSourceParked, models.ServerMoveSourceStale}).Order("id DESC")
	if serverId != "" {
		q = q.Where("server_id = ?", serverId)
	}
	return list, q.Find(&list).Error
}

// OldCopyOn returns the move that left a copy of the server on a node, nil if there is none.
func (sm *ServerMoves) OldCopyOn(serverId string, nodeId uint) (*models.ServerMove, error) {
	m := &models.ServerMove{}
	err := sm.DB.Where("server_id = ? AND source_node_id = ? AND source_state IN ?", serverId, nodeId,
		[]string{models.ServerMoveSourceParked, models.ServerMoveSourceStale}).Order("id DESC").First(m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return m, nil
}

// Running returns the moves marked running (after a panel restart: the interrupted ones).
func (sm *ServerMoves) Running() ([]*models.ServerMove, error) {
	var list []*models.ServerMove
	return list, sm.DB.Where("status = ?", models.ServerMoveStatusRunning).Order("id").Find(&list).Error
}

// SwitchNode points a server at another node, only when it is still on fromNode. ip is stored as the server's IP.
// It reports false (and changes nothing) when the server is not on fromNode any more.
func (sm *ServerMoves) SwitchNode(tx *gorm.DB, serverId string, fromNode, toNode uint, ip string) (bool, error) {
	var server models.Server
	if err := tx.Where("identifier = ?", serverId).First(&server).Error; err != nil {
		return false, err
	}
	if NodeIDOf(&server) != fromNode {
		return false, nil
	}
	var nodeValue interface{}
	if toNode != models.LocalNode.ID {
		nodeValue = toNode
	}
	res := tx.Table("servers").Where("identifier = ?", serverId).
		Updates(map[string]interface{}{"node_id": nodeValue, "ip": ip, "updated_at": time.Now()})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// NodeIDOf returns the node id of a server loaded from the database (0 for the local node).
func NodeIDOf(s *models.Server) uint {
	if s.RawNodeID != nil {
		return *s.RawNodeID
	}
	if s.NodeID != 0 {
		return s.NodeID
	}
	return s.Node.ID
}
