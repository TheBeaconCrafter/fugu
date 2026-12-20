package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/audit"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/servermove"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// Fugu: moving servers between nodes (docs/features/server-move.md). Panel admins only: every route needs the
// global "admin" scope, so server owners and users with server.admin neither see nor run moves.

// MoveRunner returns the runner the routes use (replaced in tests).
var MoveRunner = func(db *gorm.DB) *servermove.Runner {
	return servermove.Default(db)
}

func init() {
	network.ServerMover = func(env *network.Env) network.Mover {
		return networkMover{r: MoveRunner(env.DB)}
	}
	// a temporary server being torn down cannot move, and a moving one is not torn down (teardown.go)
	servermove.Busy = func(serverId string) string {
		if network.TearingDown(serverId) {
			return "the network screen is tearing the server down"
		}
		return ""
	}
	// every move and rollback points the proxies at the server's new address (files and, where the proxy can,
	// at runtime); the network "move" action does that in steps of its own (KeepProxies)
	servermove.AfterSwitch = func(ctx context.Context, m *models.ServerMove, logf func(string, ...interface{})) error {
		if !config.NetworkEnabled.Value() {
			return nil
		}
		db, err := database.GetConnection()
		if err != nil {
			return err
		}
		return network.ReaddressAfterMove(ctx, NetworkRunner(db).Env, m.ServerID, m.SourceNodeID, logf)
	}
	network.OnServerDeleted = func(serverID string) {
		if r := servermove.Started(); r != nil {
			r.ForgetServer(serverID)
		}
	}
}

// networkMover lets the network "move" action (network/action_move.go) run moves.
type networkMover struct {
	r *servermove.Runner
}

func (m networkMover) Check(ctx context.Context, serverID string, nodeID uint) (*network.MoveCheck, error) {
	c, err := m.r.Check(ctx, serverID, nodeID)
	if err != nil {
		if errors.Is(err, pufferpanel.ErrServerNotFound) || errors.Is(err, pufferpanel.ErrNodeInvalid) || errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, network.Invalid("%s", err.Error())
		}
		return nil, err
	}
	target, err := (&services.Node{DB: m.r.DB}).Get(c.Target.ID)
	if err != nil {
		return nil, err
	}
	return &network.MoveCheck{Ready: c.Ready, Problems: c.Problems, Warnings: c.Warnings, SourceName: c.Source.Name,
		TargetName: c.Target.Name, Target: target, Running: c.Running, Backups: c.Backups, IP: c.IP, NewIP: c.NewIP}, nil
}

func (m networkMover) Move(ctx context.Context, serverID string, nodeID uint, start *bool) (uint, error) {
	mv, err := m.r.StartMove(ctx, serverID, servermove.Request{NodeID: nodeID, Start: start, KeepProxies: true}, nil)
	if err != nil {
		return 0, err
	}
	return mv.ID, nil
}

func (m networkMover) Rollback(ctx context.Context, moveID uint) (uint, error) {
	mv, err := m.r.StartRollback(ctx, moveID, servermove.RollbackRequest{}, nil)
	if err != nil {
		return 0, err
	}
	return mv.ID, nil
}

func (m networkMover) State(moveID uint) (*network.MoveState, error) {
	mv, err := (&services.ServerMoves{DB: m.r.DB}).Get(moveID)
	if err != nil {
		return nil, err
	}
	return &network.MoveState{ID: mv.ID, Status: mv.Status, Step: mv.Step, Error: mv.Error}, nil
}

// MoveCheckRequest asks whether a server can move to a node.
type MoveCheckRequest struct {
	ServerID string `json:"serverId"`
	NodeID   uint   `json:"nodeId"`
} //@name FuguServerMoveCheckRequest

// MoveStartRequest starts a move.
type MoveStartRequest struct {
	ServerID string `json:"serverId"`
	servermove.Request
} //@name FuguServerMoveStartRequest

func registerMoves(g *gin.RouterGroup) {
	admin := middleware.RequiresPermission(scopes.ScopeAdmin)
	g.GET("", admin, listMoves)
	g.POST("", admin, startMove)
	g.POST("/check", admin, checkMove)
	g.GET("/:id", admin, getMove)
	g.POST("/:id/rollback", admin, rollbackMove)
	g.POST("/:id/cleanup", admin, cleanupMove)
}

func moveView(r *servermove.Runner, m *models.ServerMove) *models.ServerMoveView {
	v := &models.ServerMoveView{
		ID: m.ID, Kind: m.Kind, ServerID: m.ServerID, ServerName: m.ServerName, UserID: m.UserID,
		SourceNodeID: m.SourceNodeID, SourceNodeName: m.SourceNodeName, TargetNodeID: m.TargetNodeID, TargetNodeName: m.TargetNodeName,
		Status: m.Status, Step: m.Step, Error: m.Error, Warnings: lines(m.Warnings), Log: lines(m.Log),
		StartAfter: m.StartAfter, CopyBackups: m.CopyBackups, WasRunning: m.WasRunning,
		ArchiveName: m.ArchiveName, ArchiveSize: m.ArchiveSize, ArchiveSha256: m.ArchiveSha256, BytesSent: m.BytesSent,
		BackupsTotal: m.BackupsTotal, BackupsCopied: m.BackupsCopied, SourceIP: m.SourceIP, TargetIP: m.TargetIP,
		SourceState: m.SourceState, SwitchedAt: m.SwitchedAt, ReversesID: m.ReversesID, ReversedByID: m.ReversedByID,
		StartedAt: m.StartedAt, FinishedAt: m.FinishedAt,
	}
	if m.FinishedAt != nil {
		v.DurationMs = m.FinishedAt.Sub(m.StartedAt).Milliseconds()
	}
	if m.Status != models.ServerMoveStatusRunning {
		v.CanRollback = r.Reversible(m) == ""
		v.CanCleanup = r.Removable(m) == ""
	}
	return v
}

func lines(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(s, "\n")
}

func moveError(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	var pe *pufferpanel.Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound), errors.Is(err, pufferpanel.ErrServerNotFound):
		response.HandleError(c, err, http.StatusNotFound)
	case errors.Is(err, pufferpanel.ErrNodeInvalid), errors.Is(err, pufferpanel.ErrMoveSameNode):
		response.HandleError(c, err, http.StatusBadRequest)
	case errors.As(err, &pe) && (pe.Code == pufferpanel.ErrMoveRunning.Code || pe.Code == pufferpanel.ErrBackupJobRunning.Code ||
		pe.Code == "ErrMoveNotPossible" || pe.Code == "ErrMoveNotReversible" || pe.Code == "ErrMoveCleanupRefused"):
		response.HandleError(c, err, http.StatusConflict)
	case errors.As(err, &pe) && (pe.Code == "ErrMoveNodeUnreachable" || pe.Code == "ErrMoveNodeUnsupported"):
		response.HandleError(c, err, http.StatusBadGateway)
	default:
		response.HandleError(c, err, http.StatusInternalServerError)
	}
	return true
}

func moveID(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		response.HandleError(c, pufferpanel.ErrFieldNotValid("id"), http.StatusBadRequest)
		return 0, false
	}
	return uint(id), true
}

func bindMoveBody(c *gin.Context, v interface{}) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	if err := c.ShouldBindJSON(v); err != nil {
		response.HandleError(c, pufferpanel.ErrFieldInvalid("body", err.Error()), http.StatusBadRequest)
		return false
	}
	return true
}

// @Summary List server moves
// @Description Fugu addition, panel admins only. Newest first, of one server with serverId.
// @Success 200 {object} []models.ServerMoveView
// @Param serverId query string false "Only moves of this server"
// @Param limit query int false "At most this many (default 50, max 500)"
// @Router /api/moves [get]
// @Security OAuth2Application[admin]
func listMoves(c *gin.Context) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	db := middleware.GetDatabase(c)
	r := MoveRunner(db)
	list, err := (&services.ServerMoves{DB: db}).List(c.Query("serverId"), limit)
	if moveError(c, err) {
		return
	}
	out := make([]*models.ServerMoveView, 0, len(list))
	for _, m := range list {
		out = append(out, moveView(r, m))
	}
	c.JSON(http.StatusOK, out)
}

// @Summary Get a server move
// @Description Fugu addition, panel admins only. With its log.
// @Success 200 {object} models.ServerMoveView
// @Param id path int true "Move ID"
// @Router /api/moves/{id} [get]
// @Security OAuth2Application[admin]
func getMove(c *gin.Context) {
	id, ok := moveID(c)
	if !ok {
		return
	}
	db := middleware.GetDatabase(c)
	m, err := (&services.ServerMoves{DB: db}).Get(id)
	if moveError(c, err) {
		return
	}
	c.JSON(http.StatusOK, moveView(MoveRunner(db), m))
}

// @Summary Check a server move
// @Description Fugu addition, panel admins only. Reports what moving a server to a node would do and what stops
// @Description it, without changing anything.
// @Success 200 {object} servermove.Check
// @Param body body MoveCheckRequest true "Server and node"
// @Router /api/moves/check [post]
// @Security OAuth2Application[admin]
func checkMove(c *gin.Context) {
	var req MoveCheckRequest
	if !bindMoveBody(c, &req) {
		return
	}
	if req.ServerID == "" {
		response.HandleError(c, pufferpanel.ErrFieldRequired("serverId"), http.StatusBadRequest)
		return
	}
	chk, err := MoveRunner(middleware.GetDatabase(c)).Check(c.Request.Context(), req.ServerID, req.NodeID)
	if moveError(c, err) {
		return
	}
	c.JSON(http.StatusOK, chk)
}

// @Summary Move a server to another node
// @Description Fugu addition, panel admins only. Checks the move and runs it in the background: the server is
// @Description stopped, archived on its node, copied to the new node and verified, then the panel switches to
// @Description the new node. The old copy stays parked on the old node for a rollback.
// @Success 202 {object} models.ServerMoveView
// @Failure 409 {object} pufferpanel.ErrorResponse "the move is not possible now"
// @Param body body MoveStartRequest true "Server, node and options"
// @Router /api/moves [post]
// @Security OAuth2Application[admin]
func startMove(c *gin.Context) {
	var req MoveStartRequest
	if !bindMoveBody(c, &req) {
		return
	}
	if req.ServerID == "" {
		response.HandleError(c, pufferpanel.ErrFieldRequired("serverId"), http.StatusBadRequest)
		return
	}
	db := middleware.GetDatabase(c)
	r := MoveRunner(db)
	m, err := r.StartMove(c.Request.Context(), req.ServerID, req.Request, currentUserId(c))
	if moveError(c, err) {
		return
	}
	audit.Record(c, audit.Entry{Action: "server.move", TargetType: audit.TargetServer, TargetId: m.ServerID, TargetName: m.ServerName,
		Details: map[string]interface{}{"moveId": m.ID, "from": m.SourceNodeName, "to": m.TargetNodeName}})
	c.JSON(http.StatusAccepted, moveView(r, m))
}

// @Summary Roll back a server move
// @Description Fugu addition, panel admins only. Switches the server back to the copy the move left on its old
// @Description node, in the background. Changes made on the new node since the move stay there and are not
// @Description carried back. force rolls back while the new node is unreachable.
// @Success 202 {object} models.ServerMoveView
// @Param id path int true "Move ID"
// @Param body body servermove.RollbackRequest false "Options"
// @Router /api/moves/{id}/rollback [post]
// @Security OAuth2Application[admin]
func rollbackMove(c *gin.Context) {
	id, ok := moveID(c)
	if !ok {
		return
	}
	var req servermove.RollbackRequest
	if c.Request.ContentLength != 0 && !bindMoveBody(c, &req) {
		return
	}
	db := middleware.GetDatabase(c)
	r := MoveRunner(db)
	m, err := r.StartRollback(c.Request.Context(), id, req, currentUserId(c))
	if moveError(c, err) {
		return
	}
	audit.Record(c, audit.Entry{Action: "server.move.rollback", TargetType: audit.TargetServer, TargetId: m.ServerID, TargetName: m.ServerName,
		Details: map[string]interface{}{"moveId": id, "rollbackId": m.ID, "to": m.TargetNodeName, "force": req.Force}})
	c.JSON(http.StatusAccepted, moveView(r, m))
}

// @Summary Remove the old copy of a server move
// @Description Fugu addition, panel admins only. Deletes the parked copy, the move archive and the copied backups
// @Description from the old node. The move cannot be rolled back afterwards.
// @Success 200 {object} models.ServerMoveView
// @Param id path int true "Move ID"
// @Router /api/moves/{id}/cleanup [post]
// @Security OAuth2Application[admin]
func cleanupMove(c *gin.Context) {
	id, ok := moveID(c)
	if !ok {
		return
	}
	db := middleware.GetDatabase(c)
	r := MoveRunner(db)
	m, err := r.Cleanup(c.Request.Context(), id, currentUserId(c))
	if moveError(c, err) {
		return
	}
	audit.Record(c, audit.Entry{Action: "server.move.cleanup", TargetType: audit.TargetServer, TargetId: m.ServerID, TargetName: m.ServerName,
		Details: map[string]interface{}{"moveId": id, "node": m.SourceNodeName}})
	c.JSON(http.StatusOK, moveView(r, m))
}
