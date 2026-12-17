package network_test

import (
	"context"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// actionEnv is the network fixture with an artifact store and a catalog of recorded answers.
func actionEnv(t *testing.T) (*networktest.Env, *network.ArtifactStore, *networktest.CatalogServer) {
	t.Helper()
	env := networkFixture(t)
	store := &network.ArtifactStore{DB: env.DB, Dir: t.TempDir(), MaxBytes: 64 << 20}
	catalog, cs := catalogFixture(t)
	prevA, prevC, prevPoll, prevEmpty := network.ArtifactsFor, network.CatalogFor, network.PowerPoll, network.DefaultWhenEmptyTimeout
	network.ArtifactsFor = func(*network.Env) *network.ArtifactStore { return store }
	network.CatalogFor = func(*network.Env) *network.Catalog { return catalog }
	network.PowerPoll = 5 * time.Millisecond
	t.Cleanup(func() {
		network.ArtifactsFor, network.CatalogFor, network.PowerPoll, network.DefaultWhenEmptyTimeout = prevA, prevC, prevPoll, prevEmpty
		network.InvalidateDetection()
	})
	return env, store, cs
}

func plan(t *testing.T, env *networktest.Env, action string, req any) *network.Plan {
	t.Helper()
	raw, _ := json.Marshal(req)
	p, err := network.PlanFor(context.Background(), env.Env, action, raw)
	require.NoError(t, err)
	return p
}

func runJob(t *testing.T, env *networktest.Env, action string, req any) (*network.Runner, *network.JobView) {
	t.Helper()
	raw, _ := json.Marshal(req)
	r := network.NewRunner(env.Env, func() int { return 2 })
	job, err := r.Start(context.Background(), action, raw, "", 1, "")
	require.NoError(t, err)
	r.Wait()
	v, err := r.View(job.ID, true)
	require.NoError(t, err)
	return r, v
}

func stepFor(v *network.JobView, serverID string) network.JobStepView {
	for _, s := range v.Steps {
		if s.ServerID == serverID {
			return s
		}
	}
	return network.JobStepView{}
}

func planStep(p *network.Plan, serverID string) network.PlanStep {
	for _, s := range p.Steps {
		if s.ServerID == serverID {
			return s
		}
	}
	return network.PlanStep{}
}

func backupsOf(env *networktest.Env, serverID, suffix string) []string {
	var out []string
	for _, p := range env.Files.Paths(serverID) {
		if strings.HasPrefix(p, network.PreviousFolder+"/") && strings.HasSuffix(p, suffix) {
			out = append(out, p)
		}
	}
	return out
}

func TestSoftwareUpgradeFromArtifact(t *testing.T) {
	env, store, _ := actionEnv(t)
	newJar := networktest.PaperJar("paper", "1.21.4")
	a, err := store.Put(strings.NewReader(string(newJar)), network.ArtifactMeta{FileName: "paper.jar"}, network.Checksums{})
	require.NoError(t, err)
	env.Servers.SetRunning("surv0001", true, 0)
	oldJar, _ := env.Files.Get("surv0001", "asp-server.jar")

	req := map[string]any{"selector": map[string]any{"servers": []string{"lobby", "surv0001", "proxy001"}},
		"target": map[string]any{"artifact": a.SHA256}, "restart": "restart"}
	p := plan(t, env, "software-upgrade", req)
	require.Len(t, p.Steps, 3)
	assert.True(t, planStep(p, "lobby001").Skip, "already on 1.21.4")
	assert.True(t, planStep(p, "proxy001").Skip, "proxies do not take paper")
	surv := planStep(p, "surv0001")
	require.False(t, surv.Skip)
	assert.Equal(t, "asp 1.21.3 → paper 1.21.4", surv.Changes[0].Summary)
	assert.Contains(t, strings.Join(p.Warnings, " "), "switches from asp to paper")
	assert.Equal(t, "asp-server.jar", surv.Changes[0].Path)
	assert.Contains(t, strings.Join(surv.Notes, " "), "stopped before its files are replaced")
	assert.Contains(t, strings.Join(p.Warnings, " "), "velocity cannot become paper")
	assert.Contains(t, strings.Join(planStep(p, "proxy001").Notes, " "), "proxy and game server software do not mix")

	r, job := runJob(t, env, "software-upgrade", req)
	assert.Equal(t, network.StatusSuccess, job.Status, stepFor(job, "surv0001").Message)
	step := stepFor(job, "surv0001")
	assert.True(t, step.CanUndo)
	got, _ := env.Files.Get("surv0001", "asp-server.jar")
	assert.Equal(t, string(newJar), got, "written under the jar name the run command uses")
	backups := backupsOf(env, "surv0001", "/asp-server.jar")
	require.Len(t, backups, 1)
	assert.Equal(t, []string{"surv0001:stop", "surv0001:start"}, env.Servers.PowerLog)
	assert.Contains(t, step.Log, "moved asp-server.jar to .fugu/previous/")

	d := network.DetectServer(context.Background(), env.Env, "surv0001")
	assert.Equal(t, "1.21.4", d.Version)

	_, err = r.Rollback(context.Background(), job.ID, nil)
	require.NoError(t, err)
	got, _ = env.Files.Get("surv0001", "asp-server.jar")
	assert.Equal(t, oldJar, got, "rollback restores the previous jar")
	assert.Empty(t, backupsOf(env, "surv0001", "/asp-server.jar"))
	v, _ := r.View(job.ID, true)
	assert.Equal(t, network.StatusRolledBack, stepFor(v, "surv0001").Status)
}

func TestSoftwareUpgradeFromCatalogSetsVersionVariable(t *testing.T) {
	env, _, cs := actionEnv(t)
	jar := networktest.PaperJar("paper", "1.21.5")
	cs.Set("/v3/projects/paper/versions/1.21.5/builds", []byte(fmt.Sprintf(
		`[{"id":7,"channel":"STABLE","downloads":{"server:default":{"name":"paper-1.21.5-7.jar","checksums":{"sha256":"%s"},"size":%d,"url":"BASE/dl/paper-1.21.5-7.jar"}}}]`,
		sum256(jar), len(jar))))
	cs.Set("/dl/paper-1.21.5-7.jar", jar)

	req := map[string]any{"selector": map[string]any{"servers": []string{"lobby001"}}, "target": map[string]any{"type": "paper", "version": "1.21.5"}}
	p := plan(t, env, "software-upgrade", req)
	step := planStep(p, "lobby001")
	require.False(t, step.Skip)
	assert.Contains(t, step.Changes[0].Summary, "paper 1.21.4 (build 232) → paper 1.21.5 (build 7)")
	assert.Contains(t, step.Changes[2].Summary, "variable version: 1.20.1 → 1.21.5")
	assert.Contains(t, strings.Join(step.Notes, " "), "takes effect on its next restart", "running server without restart is stated")

	r, job := runJob(t, env, "software-upgrade", req)
	require.Equal(t, network.StatusSuccess, job.Status, stepFor(job, "lobby001").Message)
	got, _ := env.Files.Get("lobby001", "server.jar")
	assert.Equal(t, string(jar), got)
	assert.Equal(t, "1.21.5", env.Servers.Def("lobby001").Variables["version"].Value)
	assert.Empty(t, env.Servers.PowerLog, "policy none does not restart")

	_, err := r.Rollback(context.Background(), job.ID, nil)
	require.NoError(t, err)
	assert.Equal(t, "1.20.1", env.Servers.Def("lobby001").Variables["version"].Value)
}

func TestSoftwareUpgradeWhenEmptyAndFailure(t *testing.T) {
	env, store, _ := actionEnv(t)
	a, err := store.Put(strings.NewReader(string(networktest.PaperJar("paper", "1.21.5"))), network.ArtifactMeta{}, network.Checksums{})
	require.NoError(t, err)
	env.Servers.SetRunning("lobby001", true, 2)
	// the players leave once the action has seen them (a sleep raced with slow job starts)
	var seen atomic.Bool
	env.Servers.OnQuery = func(id string, answer network.QueryResult) {
		var running int64
		env.DB.Model(&models.NetworkJobStep{}).Where("status = ?", network.StatusRunning).Count(&running)
		if id == "lobby001" && answer.Players == 2 && running > 0 && seen.CompareAndSwap(false, true) {
			go func() {
				time.Sleep(20 * time.Millisecond)
				env.Servers.SetRunning("lobby001", true, 0)
			}()
		}
	}
	req := map[string]any{"selector": map[string]any{"servers": []string{"lobby001"}}, "target": map[string]any{"artifact": a.SHA256}, "restart": "when-empty"}
	_, job := runJob(t, env, "software-upgrade", req)
	step := stepFor(job, "lobby001")
	require.Equal(t, network.StatusSuccess, step.Status, step.Message)
	assert.Contains(t, step.Log, "waiting until the server is empty (2 online")
	assert.Contains(t, step.Log, "no players online")
	assert.Equal(t, []string{"lobby001:stop", "lobby001:start"}, env.Servers.PowerLog)

	// the wait ends at the timeout and restarts anyway
	prevTimeout := network.DefaultWhenEmptyTimeout
	t.Cleanup(func() { network.DefaultWhenEmptyTimeout = prevTimeout })
	network.DefaultWhenEmptyTimeout = 30 * time.Millisecond
	network.InvalidateDetection()
	b, err := store.Put(strings.NewReader(string(networktest.PaperJar("paper", "1.21.6"))), network.ArtifactMeta{}, network.Checksums{})
	require.NoError(t, err)
	env.Servers.SetRunning("lobby001", true, 4)
	req["target"] = map[string]any{"artifact": b.SHA256}
	_, job = runJob(t, env, "software-upgrade", req)
	step = stepFor(job, "lobby001")
	require.Equal(t, network.StatusSuccess, step.Status, step.Message)
	assert.Contains(t, step.Log, "still 4 player(s) online")

	// a failing move leaves the jar alone and the step failed
	network.InvalidateDetection()
	c, err := store.Put(strings.NewReader(string(networktest.PaperJar("paper", "1.21.7"))), network.ArtifactMeta{}, network.Checksums{})
	require.NoError(t, err)
	before, _ := env.Files.Get("lobby001", "server.jar")
	env.Files.Fail["lobby001:server.jar"] = errors.New("disk full")
	req["target"] = map[string]any{"artifact": c.SHA256}
	req["restart"] = "none"
	_, job = runJob(t, env, "software-upgrade", req)
	assert.Equal(t, network.StatusFailed, job.Status)
	assert.Contains(t, stepFor(job, "lobby001").Message, "disk full")
	after, _ := env.Files.Get("lobby001", "server.jar")
	assert.Equal(t, before, after)
}

func TestSoftwareUpgradeValidation(t *testing.T) {
	env, store, _ := actionEnv(t)
	plugin, err := store.Put(strings.NewReader(string(networktest.BukkitPlugin("X", "1"))), network.ArtifactMeta{}, network.Checksums{})
	require.NoError(t, err)
	for name, req := range map[string]string{
		"unknown field":   `{"selector":{"servers":["lobby001"]},"target":{"type":"paper"},"bogus":1}`,
		"bad restart":     `{"selector":{"servers":["lobby001"]},"target":{"type":"paper"},"restart":"now"}`,
		"no target":       `{"selector":{"servers":["lobby001"]},"target":{}}`,
		"plugin artifact": `{"selector":{"servers":["lobby001"]},"target":{"artifact":"` + plugin.SHA256 + `"}}`,
		"unknown server":  `{"selector":{"servers":["nope"]},"target":{"type":"paper"}}`,
		"empty selection": `{"selector":{},"target":{"type":"paper"}}`,
	} {
		_, err := network.PlanFor(context.Background(), env.Env, "software-upgrade", json.RawMessage(req))
		assert.Error(t, err, name)
	}
	_, err = network.PlanFor(context.Background(), env.Env, "software-upgrade", json.RawMessage(`{"selector":{"servers":["lobby001"]},"target":{"type":"spigot"}}`))
	assert.ErrorIs(t, err, network.ErrCatalogUnsupported)
}

func TestPluginInstallUpgradeRemove(t *testing.T) {
	env, store, cs := actionEnv(t)
	ctx := context.Background()

	via, err := store.Put(strings.NewReader(string(networktest.BukkitPlugin("ViaVersion", "5.2.1"))), network.ArtifactMeta{}, network.Checksums{})
	require.NoError(t, err)
	install := map[string]any{"selector": map[string]any{"match": map[string]any{"role": []string{"backend", "proxy"}}},
		"source": map[string]any{"type": "artifact", "artifact": via.SHA256}}
	p := plan(t, env, "plugin-install", install)
	require.Len(t, p.Steps, 3)
	assert.True(t, planStep(p, "proxy001").Skip, "a bukkit plugin does not run on velocity")
	assert.Equal(t, "install ViaVersion 5.2.1", planStep(p, "lobby001").Changes[0].Summary)
	assert.Equal(t, "plugins/ViaVersion-5.2.1.jar", planStep(p, "lobby001").Changes[0].Path)
	_, job := runJob(t, env, "plugin-install", install)
	require.Equal(t, network.StatusSuccess, job.Status)
	_, ok := env.Files.Get("surv0001", "plugins/ViaVersion-5.2.1.jar")
	assert.True(t, ok)
	network.InvalidateDetection()
	p = plan(t, env, "plugin-install", install)
	assert.True(t, planStep(p, "lobby001").Skip, "already installed")

	// upgrade LuckPerms from Modrinth, found by plugin id whatever the file name
	lp := networktest.BukkitPlugin("LuckPerms", "5.4.145")
	sum := sha512.Sum512(lp)
	cs.Set("/dl/lp-new.jar", lp)
	sum1 := sha1.Sum(lp)
	versions := strings.ReplaceAll(string(fixture(t, "modrinth_versions.json")), "S512_NEW", hex.EncodeToString(sum[:]))
	versions = strings.ReplaceAll(versions, "S1_NEW", hex.EncodeToString(sum1[:]))
	cs.Set("/v2/project/luckperms/version", []byte(versions))
	upgrade := map[string]any{"selector": map[string]any{"servers": []string{"lobby001", "surv0001", "limbo001"}}, "plugin": "LuckPerms",
		"source": map[string]any{"type": "modrinth", "id": "luckperms"}, "restart": "restart"}
	p = plan(t, env, "plugin-upgrade", upgrade)
	assert.Equal(t, "LuckPerms 5.4.100 → 5.4.145", planStep(p, "lobby001").Changes[0].Summary)
	assert.True(t, planStep(p, "limbo001").Skip, "not installed")
	assert.Contains(t, strings.Join(p.Warnings, " "), "runs Minecraft 1.21.3", "Modrinth lists 1.21.4 only")
	r, job := runJob(t, env, "plugin-upgrade", upgrade)
	require.Equal(t, network.StatusSuccess, job.Status, stepFor(job, "lobby001").Message)
	_, oldThere := env.Files.Get("lobby001", "plugins/LuckPerms.jar")
	assert.False(t, oldThere)
	newJar, _ := env.Files.Get("lobby001", "plugins/LuckPerms-5.4.145.jar")
	assert.Equal(t, string(lp), newJar)
	assert.Len(t, backupsOf(env, "lobby001", "plugins/LuckPerms.jar"), 1)
	assert.Contains(t, env.Servers.PowerLog, "lobby001:stop")
	assert.Contains(t, env.Servers.PowerLog, "lobby001:start")

	_, err = r.Rollback(ctx, job.ID, nil)
	require.NoError(t, err)
	_, oldThere = env.Files.Get("lobby001", "plugins/LuckPerms.jar")
	assert.True(t, oldThere)
	_, newThere := env.Files.Get("lobby001", "plugins/LuckPerms-5.4.145.jar")
	assert.False(t, newThere)

	// remove
	network.InvalidateDetection()
	remove := map[string]any{"selector": map[string]any{"servers": []string{"surv0001", "fabric01"}}, "plugin": "luckperms"}
	p = plan(t, env, "plugin-remove", remove)
	assert.True(t, planStep(p, "fabric01").Skip)
	assert.Contains(t, planStep(p, "surv0001").Changes[0].Summary, "remove LuckPerms 5.4.102")
	_, job = runJob(t, env, "plugin-remove", remove)
	require.Equal(t, network.StatusSuccess, job.Status)
	_, there := env.Files.Get("surv0001", "plugins/LuckPerms-5.4.102.jar")
	assert.False(t, there)
	assert.Len(t, backupsOf(env, "surv0001", "plugins/LuckPerms-5.4.102.jar"), 1)

	// a plugin that disappeared after the plan is refused
	remove["selector"] = map[string]any{"servers": []string{"lobby001"}}
	network.InvalidateDetection()
	p = plan(t, env, "plugin-remove", remove)
	require.False(t, planStep(p, "lobby001").Skip)
	raw, _ := json.Marshal(remove)
	runner := network.NewRunner(env.Env, func() int { return 1 })
	require.NoError(t, env.Files.Delete(ctx, "lobby001", "plugins/LuckPerms.jar"))
	j, err := runner.StartPlan(p, raw, 1, "")
	require.NoError(t, err)
	runner.Wait()
	v, _ := runner.View(j.ID, true)
	assert.Equal(t, network.StatusFailed, v.Status)
	assert.Contains(t, v.Steps[0].Message, "no longer there")
}

func TestPluginActionValidation(t *testing.T) {
	env, store, _ := actionEnv(t)
	velocityPlugin, err := store.Put(strings.NewReader(string(networktest.VelocityPlugin("other", "Other", "1"))), network.ArtifactMeta{}, network.Checksums{})
	require.NoError(t, err)
	for name, c := range map[string]struct{ action, body string }{
		"upgrade needs plugin": {"plugin-upgrade", `{"selector":{"servers":["lobby001"]},"source":{"type":"artifact","artifact":"` + velocityPlugin.SHA256 + `"}}`},
		"wrong jar":            {"plugin-upgrade", `{"selector":{"servers":["lobby001"]},"plugin":"luckperms","source":{"type":"artifact","artifact":"` + velocityPlugin.SHA256 + `"}}`},
		"no source":            {"plugin-install", `{"selector":{"servers":["lobby001"]}}`},
		"bad source":           {"plugin-install", `{"selector":{"servers":["lobby001"]},"source":{"type":"ftp"}}`},
		"missing artifact":     {"plugin-install", `{"selector":{"servers":["lobby001"]},"source":{"type":"artifact","artifact":"` + strings.Repeat("a", 64) + `"}}`},
		"remove needs plugin":  {"plugin-remove", `{"selector":{"servers":["lobby001"]}}`},
	} {
		_, err := network.PlanFor(context.Background(), env.Env, c.action, json.RawMessage(c.body))
		assert.Error(t, err, name)
	}
	assert.Contains(t, network.ActionNames(), "plugin-install")
	assert.Contains(t, network.ActionNames(), "software-upgrade")
	_ = pufferpanel.Version
}

func TestSoftwareUpgradeByVersionWithBackupFirst(t *testing.T) {
	env, store, _ := actionEnv(t)
	fb := &fakeBackups{jobs: map[uint]*models.BackupJob{}, failFor: map[string]string{}, running: map[string]bool{}}
	prevNew, prevPoll := network.NewServerBackups, network.BackupPollInterval
	network.NewServerBackups = func(*network.Env) network.ServerBackups { return fb }
	network.BackupPollInterval = 5 * time.Millisecond
	t.Cleanup(func() { network.NewServerBackups, network.BackupPollInterval = prevNew, prevPoll })

	newJar := networktest.PaperJar("paper", "1.21.5")
	a, err := store.Put(strings.NewReader(string(newJar)), network.ArtifactMeta{FileName: "paper.jar"}, network.Checksums{})
	require.NoError(t, err)

	// only the 1.21.3 server is picked by the version filter
	req := map[string]any{"selector": map[string]any{"match": map[string]any{"software": []string{"paper"}, "version": []string{"1.21.3"}}},
		"target": map[string]any{"artifact": a.SHA256}, "restart": "restart", "backup": true}
	p := plan(t, env, "software-upgrade", req)
	require.Len(t, p.Steps, 1)
	step := p.Steps[0]
	assert.Equal(t, "surv0001", step.ServerID)
	assert.Equal(t, "backup", step.Changes[0].Kind)
	assert.Equal(t, "back up the server first (kept on the node)", step.Changes[0].Summary)

	_, err = network.PlanFor(context.Background(), env.Env, "software-upgrade",
		json.RawMessage(`{"selector":{"match":{"version":["newest"]}},"target":{"artifact":"`+a.SHA256+`"}}`))
	assert.True(t, errors.Is(err, network.ErrInvalidRequest), "an invalid version expression is refused: %v", err)

	env.Servers.SetRunning("surv0001", true, 0)
	_, job := runJob(t, env, "software-upgrade", req)
	require.Equal(t, network.StatusSuccess, job.Status, stepFor(job, "surv0001").Message)
	log := stepFor(job, "surv0001").Log
	stopAt, backupAt, movedAt := strings.Index(log, "stop"), strings.Index(log, "backup job 1 done"), strings.Index(log, "moved asp-server.jar")
	assert.True(t, stopAt >= 0 && backupAt > stopAt && movedAt > backupAt, "stop, then back up, then replace:\n%s", log)
	require.Len(t, fb.jobs, 1)
	assert.Equal(t, "surv0001", fb.jobs[1].ServerID)
	got, _ := env.Files.Get("surv0001", "asp-server.jar")
	assert.Equal(t, string(newJar), got)
}

func TestSoftwareUpgradeBackupFailureLeavesServerAlone(t *testing.T) {
	env, store, _ := actionEnv(t)
	fb := &fakeBackups{jobs: map[uint]*models.BackupJob{}, failFor: map[string]string{"surv0001": "webdav: 507 insufficient storage"}, running: map[string]bool{}}
	prevNew, prevPoll := network.NewServerBackups, network.BackupPollInterval
	network.NewServerBackups = func(*network.Env) network.ServerBackups { return fb }
	network.BackupPollInterval = 5 * time.Millisecond
	t.Cleanup(func() { network.NewServerBackups, network.BackupPollInterval = prevNew, prevPoll })

	a, err := store.Put(strings.NewReader(string(networktest.PaperJar("paper", "1.21.5"))), network.ArtifactMeta{FileName: "paper.jar"}, network.Checksums{})
	require.NoError(t, err)
	oldJar, _ := env.Files.Get("surv0001", "asp-server.jar")
	env.Servers.SetRunning("surv0001", true, 0)

	req := map[string]any{"selector": map[string]any{"servers": []string{"surv0001"}},
		"target": map[string]any{"artifact": a.SHA256}, "restart": "restart", "backup": true}
	_, job := runJob(t, env, "software-upgrade", req)
	step := stepFor(job, "surv0001")
	assert.Equal(t, network.StatusFailed, step.Status)
	assert.Contains(t, step.Message, "507 insufficient storage")
	assert.Contains(t, step.Message, "the server was not changed")
	got, _ := env.Files.Get("surv0001", "asp-server.jar")
	assert.Equal(t, oldJar, got, "the jar is untouched")
	assert.Empty(t, backupsOf(env, "surv0001", "/asp-server.jar"))
	assert.Equal(t, []string{"surv0001:stop", "surv0001:start"}, env.Servers.PowerLog, "the server is started again")
}
