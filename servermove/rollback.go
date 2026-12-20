package servermove

import (
	"context"
	"errors"
	"fmt"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// RollbackRequest switches a server back to the copy a move left on its old node.
type RollbackRequest struct {
	// Start starts the old copy when it is live again. nil: when the server was running.
	Start *bool `json:"start,omitempty"`
	// Force rolls back while the new node is unreachable. Its copy cannot be stopped or parked then; it is
	// parked as soon as the node answers again.
	Force bool `json:"force,omitempty"`
} //@name FuguServerMoveRollbackRequest

// Reversible returns why a move cannot be rolled back now, "" when it can. A move can be rolled back while it is
// the newest one that switched the server, its old copy is parked and the server still runs from its target.
func (r *Runner) Reversible(m *models.ServerMove) string {
	if m.Status != models.ServerMoveStatusSuccess || m.SwitchedAt == nil {
		return "it did not finish"
	}
	if m.SourceState != models.ServerMoveSourceParked {
		switch m.SourceState {
		case models.ServerMoveSourceRestored:
			return "it was rolled back already"
		case models.ServerMoveSourceReplaced:
			return "a later move replaced the old copy"
		case models.ServerMoveSourceRemoved:
			return "the old copy was removed"
		case models.ServerMoveSourceStale:
			return "the old copy is not parked yet"
		}
		return "no old copy is left"
	}
	latest, err := r.moves().Latest(m.ServerID)
	if err != nil {
		return err.Error()
	}
	if latest == nil || latest.ID != m.ID {
		return "the server was moved again since"
	}
	server, err := (&services.Server{DB: r.DB}).Get(m.ServerID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "the server was deleted"
		}
		return err.Error()
	}
	if services.NodeIDOf(server) != m.TargetNodeID {
		return "the server is not on " + m.TargetNodeName + " any more"
	}
	if services.IsServerMoving(m.ServerID) {
		return "a move of this server is running"
	}
	return ""
}

// StartRollback switches a server back to the old copy of move id, in the background. Changes made on the new
// node since the move are not carried back.
func (r *Runner) StartRollback(ctx context.Context, id uint, req RollbackRequest, userId *uint) (*models.ServerMove, error) {
	orig, err := r.moves().Get(id)
	if err != nil {
		return nil, err
	}
	if reason := r.Reversible(orig); reason != "" {
		return nil, pufferpanel.ErrMoveNotReversible(reason)
	}
	current, err := r.node(orig.TargetNodeID)
	if err != nil {
		return nil, fmt.Errorf("node %s: %w", orig.TargetNodeName, err)
	}
	old, err := r.node(orig.SourceNodeID)
	if err != nil {
		return nil, fmt.Errorf("node %s: %w", orig.SourceNodeName, err)
	}
	cur, back := r.NodeFor(current), r.NodeFor(old)

	cctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	if ok, err := supports(cctx, back); err != nil {
		return nil, pufferpanel.ErrMoveNodeUnreachable(old.DisplayName())
	} else if !ok {
		return nil, pufferpanel.ErrMoveNodeUnsupported(old.DisplayName())
	}
	exists, err := back.Exists(cctx, orig.ServerID)
	if err != nil {
		return nil, pufferpanel.ErrMoveNodeUnreachable(old.DisplayName())
	}
	if !exists {
		return nil, pufferpanel.ErrMoveNotReversible("the old copy on " + old.DisplayName() + " is gone")
	}
	reachable := true
	if ok, err := supports(cctx, cur); err != nil || !ok {
		reachable = false
		if !req.Force {
			return nil, pufferpanel.ErrMoveNodeUnreachable(current.DisplayName())
		}
	}

	release, err := r.lock(orig.ServerID)
	if err != nil {
		return nil, err
	}
	server, err := (&services.Server{DB: r.DB}).Get(orig.ServerID)
	if err != nil {
		release()
		return nil, err
	}
	ip := server.IP
	if ip == orig.TargetIP {
		ip = orig.SourceIP
	}
	reverses := orig.ID
	m := &models.ServerMove{
		Kind:           models.ServerMoveKindRollback,
		ServerID:       orig.ServerID,
		ServerName:     server.Name,
		UserID:         userId,
		SourceNodeID:   current.ID,
		SourceNodeName: current.DisplayName(),
		TargetNodeID:   old.ID,
		TargetNodeName: old.DisplayName(),
		Status:         models.ServerMoveStatusRunning,
		Step:           "queued",
		SourceIP:       server.IP,
		TargetIP:       ip,
		ReversesID:     &reverses,
		StartedAt:      r.Now().UTC(),
	}
	if req.Start != nil {
		m.StartAfter = *req.Start
	}
	if err = r.moves().Create(m); err != nil {
		release()
		return nil, err
	}
	run := &moveRun{r: r, m: m, dst: back, autoStart: req.Start == nil, release: release}
	if reachable {
		run.src = cur
	}
	snapshot := *m
	r.launch(run, func(ctx context.Context, run *moveRun) error {
		return r.runRollback(ctx, run, orig)
	})
	return &snapshot, nil
}

func (r *Runner) runRollback(ctx context.Context, run *moveRun, orig *models.ServerMove) error {
	m := run.m
	id := m.ServerID
	if err := run.stage(ctx, "prepare", "rolling back move #%d: switching %s back to its copy on %s", orig.ID, m.ServerName, m.TargetNodeName); err != nil {
		return err
	}

	if running, err := run.dst.Running(ctx, id); err != nil {
		return fmt.Errorf("checking the old copy on %s: %w", m.TargetNodeName, err)
	} else if running {
		return fmt.Errorf("the old copy on %s runs, although it is parked", m.TargetNodeName)
	}

	if run.src != nil {
		// the settings made on the new node since the move come back with the server
		def, err := run.src.Definition(ctx, id)
		if err != nil {
			return fmt.Errorf("reading the server from %s: %w", m.SourceNodeName, err)
		}
		sched, err := run.src.Scheduler(ctx, id)
		if err != nil {
			return fmt.Errorf("reading the scheduled tasks from %s: %w", m.SourceNodeName, err)
		}
		run.remember(flagsOf(def), sched)
		run.p.SourceParked = true
		if err := run.stage(ctx, "park-source", "parking the server on %s", m.SourceNodeName); err != nil {
			return err
		}
		if err = park(ctx, run.src, id, sched); err != nil {
			return fmt.Errorf("parking the server on %s: %w", m.SourceNodeName, err)
		}
		running, err := run.src.Running(ctx, id)
		if err != nil {
			return fmt.Errorf("getting the server status: %w", err)
		}
		m.WasRunning = running
		if running {
			run.p.SourceStopped = true
			if err := run.stage(ctx, "stop", "stopping the server on %s", m.SourceNodeName); err != nil {
				return err
			}
			if err = r.stopServer(ctx, run.src, id, run.logf); err != nil {
				return fmt.Errorf("stopping the server: %w", err)
			}
		}
	} else {
		flags, sched, err := stored(orig)
		if err != nil {
			return err
		}
		run.remember(flags, sched)
		run.warn("%s cannot be reached: its copy keeps running there until the node answers again, then it is parked", m.SourceNodeName)
	}
	if run.autoStart {
		m.StartAfter = m.WasRunning || run.src == nil && orig.WasRunning
	}

	run.p.TargetUnparked = true
	if err := run.stage(ctx, "switch", "switching the panel back to %s", m.TargetNodeName); err != nil {
		return err
	}
	if err := unpark(ctx, run.dst, id, run.flags, run.sched); err != nil {
		return fmt.Errorf("setting up the old copy on %s: %w", m.TargetNodeName, err)
	}
	state := models.ServerMoveSourceParked
	if run.src == nil {
		state = models.ServerMoveSourceStale
	}
	if err := r.switchNode(run, m.SourceNodeID, m.TargetNodeID, m.TargetIP, func(tx *gorm.DB) error {
		m.SourceState = state
		return tx.Model(&models.ServerMove{}).Where("id = ?", orig.ID).Updates(map[string]interface{}{
			"source_state":   models.ServerMoveSourceRestored,
			"reversed_by_id": m.ID,
		}).Error
	}); err != nil {
		return err
	}
	run.logf("the server runs from %s again; changes made on %s since move #%d stay in the copy there", m.TargetNodeName, m.SourceNodeName, orig.ID)
	r.afterSwitch(ctx, run)
	r.startAfter(ctx, run, run.dst, m.TargetNodeName)
	run.step("done", "rolled back")
	return nil
}
