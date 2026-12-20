package servermove

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"strings"
	"sync/atomic"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/servers"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// Request starts a move.
type Request struct {
	// NodeID is the node the server moves to (0 is the panel's own node).
	NodeID uint `json:"nodeId"`
	// Start starts the server on the new node when the move is done. nil: when it was running before.
	Start *bool `json:"start,omitempty"`
	// KeepProxies skips AfterSwitch (the network "move" action re-addresses the proxies in steps of its own).
	KeepProxies bool `json:"-"`
} //@name FuguServerMoveRequest

// StartMove checks a move and runs it in the background. The returned move is a snapshot taken at the start.
func (r *Runner) StartMove(ctx context.Context, serverId string, req Request, userId *uint) (*models.ServerMove, error) {
	c, err := r.Check(ctx, serverId, req.NodeID)
	if err != nil {
		return nil, err
	}
	if !c.Ready {
		if len(c.Problems) == 0 {
			c.Problems = []string{"the check did not finish"}
		}
		if c.Source.ID == c.Target.ID {
			return nil, pufferpanel.ErrMoveSameNode
		}
		return nil, pufferpanel.ErrMoveNotPossible(strings.Join(c.Problems, "; "))
	}
	release, err := r.lock(serverId)
	if err != nil {
		return nil, err
	}
	m := &models.ServerMove{
		Kind:           models.ServerMoveKindMove,
		ServerID:       serverId,
		ServerName:     c.ServerName,
		UserID:         userId,
		SourceNodeID:   c.Source.ID,
		SourceNodeName: c.Source.Name,
		TargetNodeID:   c.Target.ID,
		TargetNodeName: c.Target.Name,
		Status:         models.ServerMoveStatusRunning,
		Step:           "queued",
		CopyBackups:    true,
		SourceIP:       c.IP,
		TargetIP:       c.NewIP,
		BackupsTotal:   c.Backups,
		StartedAt:      r.Now().UTC(),
	}
	if req.Start != nil {
		m.StartAfter = *req.Start
	}
	if err = r.moves().Create(m); err != nil {
		release()
		return nil, err
	}
	run := &moveRun{r: r, m: m, src: r.NodeFor(c.src), dst: r.NodeFor(c.dst), autoStart: req.Start == nil, release: release, keepProxies: req.KeepProxies}
	snapshot := *m
	r.launch(run, func(ctx context.Context, run *moveRun) error {
		return r.runMove(ctx, run)
	})
	return &snapshot, nil
}

func (r *Runner) runMove(ctx context.Context, run *moveRun) error {
	m := run.m
	id := m.ServerID
	src, dst := run.src, run.dst

	if err := run.stage(ctx, "prepare", "moving %s from %s to %s", m.ServerName, m.SourceNodeName, m.TargetNodeName); err != nil {
		return err
	}
	def, err := src.Definition(ctx, id)
	if err != nil {
		return fmt.Errorf("reading the server from %s: %w", m.SourceNodeName, err)
	}
	sched, err := src.Scheduler(ctx, id)
	if err != nil {
		return fmt.Errorf("reading the scheduled tasks from %s: %w", m.SourceNodeName, err)
	}
	run.remember(flagsOf(def), sched)
	run.logf("%d scheduled task(s); autostart %t", len(sched.Tasks), run.flags.AutoStart)

	// first keep the old copy from starting by itself (autostart, restarts, tasks), then stop it
	run.p.SourceParked = true
	if err := run.stage(ctx, "park-source", "parking the server on %s", m.SourceNodeName); err != nil {
		return err
	}
	if err = park(ctx, src, id, sched); err != nil {
		return fmt.Errorf("parking the server on %s: %w", m.SourceNodeName, err)
	}
	running, err := src.Running(ctx, id)
	if err != nil {
		return fmt.Errorf("getting the server status: %w", err)
	}
	m.WasRunning = running
	if run.autoStart {
		m.StartAfter = running
	}
	if running {
		run.p.SourceStopped = true
		if err := run.stage(ctx, "stop", "stopping the server on %s", m.SourceNodeName); err != nil {
			return err
		}
		if err = r.stopServer(ctx, src, id, run.logf); err != nil {
			return fmt.Errorf("stopping the server: %w", err)
		}
	}

	if err := run.stage(ctx, "archive", "archiving the server on %s", m.SourceNodeName); err != nil {
		return err
	}
	archive, err := src.CreateBackup(ctx, id)
	if err != nil {
		return fmt.Errorf("starting the archive: %w", err)
	}
	run.p.Archive = archive
	m.ArchiveName = archive
	run.save()
	state, err := r.waitArchive(ctx, src, id, servers.BackupOpBackup, archive)
	if err != nil {
		return err
	}
	if state.Sha256 == "" || state.Size <= 0 {
		return fmt.Errorf("%s did not report the size and checksum of the archive", m.SourceNodeName)
	}
	m.ArchiveSize, m.ArchiveSha256 = state.Size, state.Sha256
	run.logf("archive %s: %d bytes, sha256 %s", archive, state.Size, state.Sha256)

	if err := run.stage(ctx, "prepare-target", "creating the server on %s", m.TargetNodeName); err != nil {
		return err
	}
	if err = r.clearTarget(ctx, run); err != nil {
		return err
	}
	parked := *def
	parked.Variables = copyVariables(def.Variables)
	parked.Execution.AutoStart = false
	parked.Execution.AutoRestartFromCrash = false
	parked.Execution.AutoRestartFromGraceful = false
	if m.TargetIP != m.SourceIP {
		if v, ok := parked.Variables["ip"]; ok && fmt.Sprint(v.Value) == m.SourceIP {
			v.Value = m.TargetIP
			parked.Variables["ip"] = v
			run.logf("the ip variable changes from %s to %s", m.SourceIP, m.TargetIP)
		}
	}
	run.p.TargetCreated = true
	run.save()
	if err = dst.Create(ctx, id, &parked); err != nil {
		return fmt.Errorf("creating the server on %s: %w", m.TargetNodeName, err)
	}

	transport := fmt.Sprintf("fugu-move-%d.%s", m.ID, archiveExt(archive))
	run.p.TargetFiles = append(run.p.TargetFiles, transport)
	if err := run.stage(ctx, "copy", "sending the archive to %s", m.TargetNodeName); err != nil {
		return err
	}
	if _, err = r.copyArchive(ctx, run, archive, transport, state.Size, state.Sha256, true); err != nil {
		return fmt.Errorf("sending the archive: %w", err)
	}
	run.logf("the archive arrived complete (sha256 verified)")

	if err := run.stage(ctx, "restore", "unpacking the archive on %s", m.TargetNodeName); err != nil {
		return err
	}
	if err = dst.Restore(ctx, id, transport); err != nil {
		return fmt.Errorf("starting the restore: %w", err)
	}
	if _, err = r.waitArchive(ctx, dst, id, servers.BackupOpRestore, transport); err != nil {
		return err
	}
	if err = dst.DeleteBackup(ctx, id, transport); err != nil {
		run.warn("removing the transfer archive from %s failed: %s", m.TargetNodeName, err)
	} else {
		run.p.TargetFiles = removeString(run.p.TargetFiles, transport)
	}

	if err = r.copyBackups(ctx, run); err != nil {
		return err
	}

	if err := run.stage(ctx, "switch", "switching the panel to %s", m.TargetNodeName); err != nil {
		return err
	}
	run.p.TargetUnparked = true
	run.save()
	if err = unpark(ctx, dst, id, run.flags, run.sched); err != nil {
		return fmt.Errorf("setting up the server on %s: %w", m.TargetNodeName, err)
	}
	if err = r.switchNode(run, m.SourceNodeID, m.TargetNodeID, m.TargetIP, func(tx *gorm.DB) error {
		m.SourceState = models.ServerMoveSourceParked
		if run.p.Replaced != 0 {
			return tx.Model(&models.ServerMove{}).Where("id = ?", run.p.Replaced).
				Update("source_state", models.ServerMoveSourceReplaced).Error
		}
		return nil
	}); err != nil {
		return err
	}
	run.logf("the server now runs from %s; the old copy and archive %s stay on %s", m.TargetNodeName, archive, m.SourceNodeName)
	r.afterSwitch(ctx, run)

	r.startAfter(ctx, run, dst, m.TargetNodeName)
	run.step("done", "moved")
	return nil
}

// clearTarget removes the old copy a previous move left on the target node (moving a server back).
func (r *Runner) clearTarget(ctx context.Context, run *moveRun) error {
	m := run.m
	exists, err := run.dst.Exists(ctx, m.ServerID)
	if err != nil {
		return fmt.Errorf("checking %s: %w", m.TargetNodeName, err)
	}
	if !exists {
		return nil
	}
	old, err := r.moves().OldCopyOn(m.ServerID, m.TargetNodeID)
	if err != nil {
		return err
	}
	if old == nil {
		return fmt.Errorf("%s already has a server with this id that no move left there", m.TargetNodeName)
	}
	if running, err := run.dst.Running(ctx, m.ServerID); err != nil || running {
		if err == nil {
			err = errors.New("it runs")
		}
		return fmt.Errorf("the old copy on %s: %w", m.TargetNodeName, err)
	}
	run.logf("removing the old copy on %s (left by move #%d)", m.TargetNodeName, old.ID)
	if old.ArchiveName != "" {
		if err := run.dst.DeleteBackup(ctx, m.ServerID, old.ArchiveName); err != nil && !isNotFound(err) {
			run.warn("removing the old archive %s from %s failed: %s", old.ArchiveName, m.TargetNodeName, err)
		}
	}
	if err = run.dst.Delete(ctx, m.ServerID); err != nil {
		return fmt.Errorf("removing the old copy on %s: %w", m.TargetNodeName, err)
	}
	old.SourceState = models.ServerMoveSourceRemoved
	old.AddWarning(fmt.Sprintf("the old copy was removed by move #%d", m.ID))
	if err = r.moves().Save(old); err != nil {
		return err
	}
	run.p.Replaced = old.ID
	run.save()
	return nil
}

// copyBackups copies the server's backups to the target node. Archives the target has already (same size) are
// kept; archives missing on the source are skipped with a warning.
func (r *Runner) copyBackups(ctx context.Context, run *moveRun) error {
	m := run.m
	var list []*models.Backup
	if err := r.DB.Where("server_id = ?", m.ServerID).Order("id").Find(&list).Error; err != nil {
		return err
	}
	m.BackupsTotal = len(list)
	if len(list) == 0 {
		return nil
	}
	if err := run.stage(ctx, "backups", "copying %d backup(s) to %s", len(list), m.TargetNodeName); err != nil {
		return err
	}
	for _, b := range list {
		if err := ctx.Err(); err != nil {
			return err
		}
		if servers.ValidateBackupFileName(b.FileName) != nil {
			run.warn("backup %q has an invalid file name and stays on %s", b.Name, m.SourceNodeName)
			continue
		}
		have, err := run.src.BackupState(ctx, m.ServerID, servers.BackupOpBackup, b.FileName)
		if err != nil {
			return fmt.Errorf("checking backup %s: %w", b.FileName, err)
		}
		if have.State != servers.BackupStateDone {
			run.warn("backup %q (%s) is not on %s any more and was skipped", b.Name, b.FileName, m.SourceNodeName)
			continue
		}
		there, err := run.dst.BackupState(ctx, m.ServerID, servers.BackupOpBackup, b.FileName)
		if err != nil {
			return fmt.Errorf("checking backup %s on %s: %w", b.FileName, m.TargetNodeName, err)
		}
		if there.State == servers.BackupStateDone {
			if there.Size != have.Size {
				return fmt.Errorf("%s already has a different archive named %s", m.TargetNodeName, b.FileName)
			}
			run.logf("backup %s is already on %s", b.FileName, m.TargetNodeName)
			m.BackupsCopied++
			continue
		}
		run.p.TargetFiles = append(run.p.TargetFiles, b.FileName)
		run.save()
		if _, err = r.copyArchive(ctx, run, b.FileName, b.FileName, have.Size, have.Sha256, false); err != nil {
			return fmt.Errorf("copying backup %s: %w", b.FileName, err)
		}
		run.p.CopiedBackups = append(run.p.CopiedBackups, b.FileName)
		m.BackupsCopied++
		run.logf("copied backup %s (%d bytes)", b.FileName, have.Size)
		run.save()
	}
	return nil
}

// countingReader counts and hashes what passes and reports progress.
type countingReader struct {
	r  io.Reader
	h  hash.Hash
	n  atomic.Int64
	on func(n int64)
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.h.Write(p[:n])
		total := c.n.Add(int64(n))
		if c.on != nil {
			c.on(total)
		}
	}
	return n, err
}

// copyArchive streams an archive from the source node to the target node and verifies it on the way: the bytes
// read must match the size and checksum the source reported, and the target must report the same checksum.
func (r *Runner) copyArchive(ctx context.Context, run *moveRun, from, to string, wantSize int64, wantSha string, progress bool) (Upload, error) {
	m := run.m
	rc, size, err := run.src.OpenBackup(ctx, m.ServerID, from)
	if err != nil {
		return Upload{}, fmt.Errorf("reading %s from %s: %w", from, m.SourceNodeName, err)
	}
	defer rc.Close()
	if size >= 0 && wantSize > 0 && size != wantSize {
		return Upload{}, fmt.Errorf("%s has %d bytes, %d were expected", from, size, wantSize)
	}
	if size < 0 {
		size = wantSize
	}
	cr := &countingReader{r: rc, h: sha256.New()}
	if progress {
		cr.on = func(n int64) {
			m.BytesSent = n
			if r.Now().Sub(run.lastSave) >= 2*time.Second {
				run.save()
			}
		}
	}
	up, err := run.dst.UploadBackup(ctx, m.ServerID, to, cr, size)
	if err != nil {
		return up, fmt.Errorf("storing %s on %s: %w", to, m.TargetNodeName, err)
	}
	got := hex.EncodeToString(cr.h.Sum(nil))
	sent := cr.n.Load()
	if progress {
		m.BytesSent = sent
	}
	switch {
	case wantSize > 0 && sent != wantSize:
		return up, fmt.Errorf("%d of %d bytes were read from %s", sent, wantSize, m.SourceNodeName)
	case wantSha != "" && !strings.EqualFold(got, wantSha):
		return up, fmt.Errorf("the archive read from %s does not match its checksum", m.SourceNodeName)
	case up.Size != sent:
		return up, fmt.Errorf("%s stored %d of %d bytes", m.TargetNodeName, up.Size, sent)
	case up.Sha256 == "" || !strings.EqualFold(up.Sha256, got):
		return up, fmt.Errorf("%s stored data that does not match the archive", m.TargetNodeName)
	}
	return up, nil
}

// switchNode points the panel at the other node, in one transaction with the move record. extra runs inside it.
func (r *Runner) switchNode(run *moveRun, from, to uint, ip string, extra func(tx *gorm.DB) error) error {
	m := run.m
	now := r.Now().UTC()
	err := r.DB.Transaction(func(tx *gorm.DB) error {
		ok, err := (&services.ServerMoves{DB: tx}).SwitchNode(tx, m.ServerID, from, to, ip)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("the server's node changed in the panel during the move")
		}
		if extra != nil {
			if err = extra(tx); err != nil {
				return err
			}
		}
		m.SwitchedAt = &now
		m.Step = "switched"
		return tx.Save(m).Error
	})
	if err != nil {
		m.SwitchedAt = nil
		m.SourceState = models.ServerMoveSourceNone
		return fmt.Errorf("switching the panel to %s: %w", m.TargetNodeName, err)
	}
	run.save()
	return nil
}

// startAfter starts the server on its new node when asked to; a failure is a warning (the move is done).
func (r *Runner) startAfter(ctx context.Context, run *moveRun, n Node, nodeName string) {
	if !run.m.StartAfter {
		return
	}
	run.step("start", "starting the server on %s", nodeName)
	if err := n.Start(ctx, run.m.ServerID); err != nil {
		run.warn("starting the server on %s failed: %s", nodeName, err)
	}
}

// undo reverts what a move or rollback changed before the switch, with its own deadline: it also runs when the
// move was cancelled. It never touches the copy the panel uses.
func (run *moveRun) undo() {
	r, m := run.r, run.m
	ctx, cancel := context.WithTimeout(context.Background(), r.UndoTimeout)
	defer cancel()
	run.m.Step = "undo"
	run.logf("undoing the changes")

	current := uint(0)
	server, err := (&services.Server{DB: r.DB}).Get(m.ServerID)
	switch {
	case err != nil && !errors.Is(err, gorm.ErrRecordNotFound):
		run.warn("reading the server failed, nothing was undone: %s", err)
		return
	case server != nil:
		current = services.NodeIDOf(server)
	}
	if server != nil && current == m.TargetNodeID {
		run.warn("the panel already uses %s; nothing was undone", m.TargetNodeName)
		return
	}

	if run.dst != nil {
		for _, f := range run.p.TargetFiles {
			if err := run.dst.DeleteBackup(ctx, m.ServerID, f); err != nil && !isNotFound(err) {
				run.warn("removing %s from %s failed: %s", f, m.TargetNodeName, err)
			}
		}
		switch {
		case run.p.TargetCreated:
			if running, err := run.dst.Running(ctx, m.ServerID); err == nil && running {
				_ = run.r.stopServer(ctx, run.dst, m.ServerID, run.logf)
			}
			if err := run.dst.Delete(ctx, m.ServerID); err != nil && !isNotFound(err) {
				run.warn("removing the unfinished copy from %s failed, remove it by hand: %s", m.TargetNodeName, err)
			} else {
				run.logf("removed the unfinished copy from %s", m.TargetNodeName)
			}
		case run.p.TargetUnparked:
			// a rollback gave the old copy its flags back: park it again
			if err := park(ctx, run.dst, m.ServerID, run.sched); err != nil {
				run.warn("parking the copy on %s again failed: %s", m.TargetNodeName, err)
			}
		}
	}

	if run.src != nil {
		if run.p.Archive != "" {
			if err := run.src.DeleteBackup(ctx, m.ServerID, run.p.Archive); err != nil && !isNotFound(err) {
				run.warn("removing the archive %s from %s failed: %s", run.p.Archive, m.SourceNodeName, err)
			}
			m.ArchiveName = ""
		}
		if run.p.SourceParked {
			if err := unpark(ctx, run.src, m.ServerID, run.flags, run.sched); err != nil {
				run.warn("giving the server on %s its autostart and tasks back failed, check them: %s", m.SourceNodeName, err)
			}
		}
		if run.p.SourceStopped && m.WasRunning {
			if err := run.src.Start(ctx, m.ServerID); err != nil {
				run.warn("starting the server on %s again failed: %s", m.SourceNodeName, err)
			} else {
				run.logf("started the server on %s again", m.SourceNodeName)
			}
		}
	}
	m.SourceState = models.ServerMoveSourceNone
	run.p = progress{}
	run.logf("the server stays on %s as it was", m.SourceNodeName)
}

func copyVariables(in map[string]pufferpanel.Variable) map[string]pufferpanel.Variable {
	out := make(map[string]pufferpanel.Variable, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func removeString(list []string, s string) []string {
	out := list[:0]
	for _, v := range list {
		if v != s {
			out = append(out, v)
		}
	}
	return out
}
