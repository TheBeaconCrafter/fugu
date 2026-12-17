package servers

import (
	"errors"
	"os/exec"
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/shirou/gopsutil/process"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// startBusyProcess runs a shell that keeps one CPU busy.
func startBusyProcess(t *testing.T) (*tty, *pufferpanel.Environment) {
	t.Helper()
	cmd := exec.Command("sh", "-c", "while :; do :; done")
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	impl := &tty{mainProcess: cmd}
	env := &pufferpanel.Environment{Implementation: impl, Server: &Server{}}
	return impl, env
}

func TestTtyStats_SamplesWithoutWaiting(t *testing.T) {
	prevCache, prevAge := statCacheFor, cpuSampleMaxAge
	defer func() { statCacheFor, cpuSampleMaxAge = prevCache, prevAge }()
	statCacheFor = 0

	impl, env := startBusyProcess(t)

	// the first sample of a process measures over one second, as before
	start := time.Now()
	first, err := impl.GetStatsImpl(env)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, time.Since(start), time.Second)
	assert.Greater(t, first.Cpu, 50.0, "a busy loop uses most of one CPU")
	assert.Greater(t, first.Memory, 0.0)

	// later samples report the usage since the previous one without sleeping
	time.Sleep(300 * time.Millisecond)
	start = time.Now()
	second, err := impl.GetStatsImpl(env)
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 200*time.Millisecond)
	assert.Greater(t, second.Cpu, 50.0)
	assert.Less(t, second.Cpu, 150.0, "one busy thread is about 100%")
	assert.Greater(t, second.Memory, 0.0)

	// after a long gap the window would be stale: measure over one second again
	cpuSampleMaxAge = 0
	start = time.Now()
	_, err = impl.GetStatsImpl(env)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, time.Since(start), time.Second)
}

func TestTtyStats_CachedBetweenTicks(t *testing.T) {
	impl, env := startBusyProcess(t)
	first, err := impl.GetStatsImpl(env)
	require.NoError(t, err)
	start := time.Now()
	again, err := impl.GetStatsImpl(env)
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 100*time.Millisecond)
	assert.Same(t, first, again, "requests right after a sample share it")
	assert.Less(t, statCacheFor, 5*time.Second, "the 5 second stats ticker must get a fresh sample every time")
}

func TestTtyStats_NewProcessIsMeasuredAgain(t *testing.T) {
	prevCache := statCacheFor
	defer func() { statCacheFor = prevCache }()
	statCacheFor = 0

	impl, env := startBusyProcess(t)
	_, err := impl.GetStatsImpl(env)
	require.NoError(t, err)
	oldPid := impl.cpuProc.Pid

	// the server restarted: a different process must not be compared with the old one's CPU times
	other := exec.Command("sh", "-c", "sleep 30")
	require.NoError(t, other.Start())
	defer func() { _ = other.Process.Kill(); _, _ = other.Process.Wait() }()
	impl.mainProcess = other
	stats, err := impl.GetStatsImpl(env)
	require.NoError(t, err)
	assert.NotEqual(t, oldPid, impl.cpuProc.Pid)
	assert.Less(t, stats.Cpu, 20.0, "a sleeping process")
}

// BenchmarkTtyStats is one stats request for a running host server.
func BenchmarkTtyStats(b *testing.B) {
	prevCache := statCacheFor
	defer func() { statCacheFor = prevCache }()
	statCacheFor = 0
	cmd := exec.Command("sh", "-c", "sleep 300")
	if err := cmd.Start(); err != nil {
		b.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() }()
	impl := &tty{mainProcess: cmd}
	env := &pufferpanel.Environment{Implementation: impl, Server: &Server{}}
	b.Run("one_second_sample", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			impl.cpuProc = nil // what every call did before
			if _, err := impl.GetStatsImpl(env); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("since_last_sample", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := impl.GetStatsImpl(env); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func TestResidentMemory(t *testing.T) {
	assert.Equal(t, 0.0, residentMemory(nil, errors.New("process gone")))
	assert.Equal(t, 0.0, residentMemory(nil, nil))
	assert.Equal(t, 0.0, residentMemory(&process.MemoryInfoStat{RSS: 42}, errors.New("partial")))
	assert.Equal(t, 1024.0, residentMemory(&process.MemoryInfoStat{RSS: 1024}, nil))
}
