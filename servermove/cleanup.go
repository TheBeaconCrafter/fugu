package servermove

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// cleanupTimeout bounds removing an old copy.
const cleanupTimeout = 10 * time.Minute

// Removable returns why the old copy of a move cannot be removed now, "" when it can.
func (r *Runner) Removable(m *models.ServerMove) string {
	if m.SourceState != models.ServerMoveSourceParked && m.SourceState != models.ServerMoveSourceStale {
		return "no old copy is left"
	}
	if services.IsServerMoving(m.ServerID) {
		return "a move of this server is running"
	}
	server, err := (&services.Server{DB: r.DB}).Get(m.ServerID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err.Error()
	}
	if server != nil && services.NodeIDOf(server) == m.SourceNodeID {
		return "the server runs from that copy"
	}
	return ""
}

// Cleanup removes the old copy a move left on its source node, with the move's archive and the backups it copied
// from there. The server can then no longer be rolled back to that copy.
func (r *Runner) Cleanup(ctx context.Context, id uint, userId *uint) (*models.ServerMove, error) {
	m, err := r.moves().Get(id)
	if err != nil {
		return nil, err
	}
	if reason := r.Removable(m); reason != "" {
		return nil, pufferpanel.ErrMoveCleanupRefused(reason)
	}
	release, err := r.lock(m.ServerID)
	if err != nil {
		return nil, err
	}
	defer release()
	// checked again under the lock: nothing may switch the server to that copy meanwhile
	if reason := r.Removable(m); reason != "" && reason != "a move of this server is running" {
		return nil, pufferpanel.ErrMoveCleanupRefused(reason)
	}
	ctx, cancel := context.WithTimeout(ctx, cleanupTimeout)
	defer cancel()
	who := "an admin"
	if userId != nil {
		who = fmt.Sprintf("user %d", *userId)
	}
	if err = r.removeOldCopy(ctx, m, who); err != nil {
		return nil, err
	}
	return m, nil
}

func (r *Runner) removeOldCopy(ctx context.Context, m *models.ServerMove, who string) error {
	node, err := r.node(m.SourceNodeID)
	if err != nil {
		return pufferpanel.ErrMoveCleanupRefused(m.SourceNodeName + " is not a node of the panel any more")
	}
	n := r.NodeFor(node)
	if _, err = n.Features(ctx); err != nil {
		return pufferpanel.ErrMoveNodeUnreachable(node.DisplayName())
	}
	exists, err := n.Exists(ctx, m.ServerID)
	if err != nil {
		return pufferpanel.ErrMoveNodeUnreachable(node.DisplayName())
	}
	var p progress
	if m.Progress != "" {
		_ = json.Unmarshal([]byte(m.Progress), &p)
	}
	if exists {
		if running, err := n.Running(ctx, m.ServerID); err != nil {
			return err
		} else if running {
			if err = r.stopServer(ctx, n, m.ServerID, func(string, ...interface{}) {}); err != nil {
				return fmt.Errorf("stopping the old copy: %w", err)
			}
		}
		files := append([]string{}, p.CopiedBackups...)
		if m.ArchiveName != "" {
			files = append(files, m.ArchiveName)
		}
		var failed []string
		for _, f := range files {
			if err := n.DeleteBackup(ctx, m.ServerID, f); err != nil && !isNotFound(err) {
				failed = append(failed, f)
			}
		}
		if len(failed) > 0 {
			m.AddWarning("these archives could not be removed from " + m.SourceNodeName + ": " + strings.Join(failed, ", "))
		}
		if err = n.Delete(ctx, m.ServerID); err != nil {
			return fmt.Errorf("removing the old copy from %s: %w", m.SourceNodeName, err)
		}
	}
	m.SourceState = models.ServerMoveSourceRemoved
	m.Log += "\n" + r.Now().UTC().Format(time.RFC3339) + " the old copy on " + m.SourceNodeName + " was removed by " + who
	logging.Info.Printf("server move %d (%s): old copy on %s removed by %s", m.ID, m.ServerID, m.SourceNodeName, who)
	return r.moves().Save(m)
}

// ForgetServer removes the old copies of a server deleted from the panel, in the background. Copies on nodes
// that cannot be reached stay recorded (and are listed) until removed by hand.
func (r *Runner) ForgetServer(serverId string) {
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		list, err := r.moves().OldCopies(serverId)
		if err != nil || len(list) == 0 {
			return
		}
		release, err := r.lock(serverId)
		if err != nil {
			return
		}
		defer release()
		ctx, cancel := context.WithTimeout(r.ctx, cleanupTimeout)
		defer cancel()
		for _, m := range list {
			if err := r.removeOldCopy(ctx, m, "the deletion of the server"); err != nil {
				logging.Error.Printf("server move %d: removing the old copy of deleted server %s failed: %s", m.ID, serverId, err)
			}
		}
	}()
}

// ParkStaleCopies parks the copies a rollback could not park because their node was down.
func (r *Runner) ParkStaleCopies(ctx context.Context) {
	var list []*models.ServerMove
	if err := r.DB.Where("source_state = ?", models.ServerMoveSourceStale).Find(&list).Error; err != nil {
		return
	}
	for _, m := range list {
		if ctx.Err() != nil {
			return
		}
		r.parkStale(ctx, m)
	}
}

func (r *Runner) parkStale(ctx context.Context, m *models.ServerMove) {
	node, err := r.node(m.SourceNodeID)
	if err != nil {
		return
	}
	release, err := r.lock(m.ServerID)
	if err != nil {
		return
	}
	defer release()
	if fresh, err := r.moves().Get(m.ID); err != nil || fresh.SourceState != models.ServerMoveSourceStale {
		return
	} else {
		m = fresh
	}
	server, err := (&services.Server{DB: r.DB}).Get(m.ServerID)
	if err == nil && services.NodeIDOf(server) == m.SourceNodeID {
		return // the panel uses that copy (should not happen)
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	n := r.NodeFor(node)
	if _, err = n.Features(cctx); err != nil {
		return
	}
	exists, err := n.Exists(cctx, m.ServerID)
	if err != nil {
		return
	}
	note := func(msg string) {
		m.Log += "\n" + r.Now().UTC().Format(time.RFC3339) + " " + msg
		logging.Info.Printf("server move %d (%s): %s", m.ID, m.ServerID, msg)
	}
	if !exists {
		m.SourceState = models.ServerMoveSourceRemoved
		note(m.SourceNodeName + " answers again and has no copy of the server any more")
		_ = r.moves().Save(m)
		return
	}
	sched, err := n.Scheduler(cctx, m.ServerID)
	if err != nil {
		return
	}
	if err = park(cctx, n, m.ServerID, sched); err != nil {
		note("parking the copy on " + m.SourceNodeName + " failed: " + err.Error())
		_ = r.moves().Save(m)
		return
	}
	if running, err := n.Running(cctx, m.ServerID); err == nil && running {
		if err = n.Stop(cctx, m.ServerID); err != nil {
			note("stopping the copy on " + m.SourceNodeName + " failed: " + err.Error())
			_ = r.moves().Save(m)
			return
		}
	}
	m.SourceState = models.ServerMoveSourceParked
	note(m.SourceNodeName + " answers again: its copy was stopped and parked")
	_ = r.moves().Save(m)
}

// RecoverInterrupted handles moves a previous panel process left running: moves that switched are marked done,
// the others are undone in the background (the server stays where it was).
func (r *Runner) RecoverInterrupted() error {
	list, err := r.moves().Running()
	if err != nil {
		return err
	}
	for _, m := range list {
		m := m
		if m.SwitchedAt != nil {
			now := r.Now().UTC()
			m.Status = models.ServerMoveStatusSuccess
			m.FinishedAt = &now
			m.AddWarning("the panel restarted after the switch; check that the server runs")
			if err := r.moves().Save(m); err != nil {
				return err
			}
			continue
		}
		release, ok := services.MarkServerMoving(m.ServerID)
		if !ok {
			continue
		}
		run := &moveRun{r: r, m: m, release: release}
		if m.Progress != "" {
			_ = json.Unmarshal([]byte(m.Progress), &run.p)
		}
		if m.Flags != "" {
			run.flags, run.sched, _ = stored(m)
		}
		if src, err := r.node(m.SourceNodeID); err == nil {
			run.src = r.NodeFor(src)
		}
		if dst, err := r.node(m.TargetNodeID); err == nil {
			run.dst = r.NodeFor(dst)
		}
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			defer run.release()
			run.logf("the panel restarted during the move")
			r.waitForNodes(r.ctx, run)
			run.undo()
			run.finish(errors.New("interrupted by a panel restart; the changes were undone"))
		}()
	}
	return nil
}

// waitForNodes waits (up to RecoverWait) until both nodes of an interrupted move answer, so the undo does not run
// against nodes that are still starting up. The server stays marked as moving meanwhile.
func (r *Runner) waitForNodes(ctx context.Context, run *moveRun) {
	deadline := r.Now().Add(r.RecoverWait)
	logged := false
	for {
		ok := true
		for _, n := range []Node{run.src, run.dst} {
			if n == nil {
				continue
			}
			cctx, cancel := context.WithTimeout(ctx, checkTimeout)
			_, err := n.Features(cctx)
			cancel()
			ok = ok && err == nil
		}
		if ok || !r.Now().Before(deadline) || ctx.Err() != nil {
			return
		}
		if !logged {
			run.logf("waiting for the nodes to answer before undoing the move")
			run.save()
			logged = true
		}
		if r.sleep(ctx, r.RecoverRetry) != nil {
			return
		}
	}
}
