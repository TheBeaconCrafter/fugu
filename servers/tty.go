package servers

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/utils"
	"github.com/shirou/gopsutil/process"
	"github.com/spf13/cast"
	"golang.org/x/sys/unix"
)

type tty struct {
	mainProcess  *exec.Cmd
	statLocker   sync.Mutex
	lastStats    *pufferpanel.ServerStats
	lastStatTime time.Time
	// Fugu: the process handle of the last CPU sample, see cpuPercent
	cpuProc     *process.Process
	cpuSampleAt time.Time
	//disableStdin        bool
	disableSpecialStats bool
	tmpDirFD            int

	DisableUnshare bool     `json:"disableUnshare"`
	Mounts         []string `json:"mounts"`
}

func CreateTTYEnvironment() pufferpanel.EnvironmentImpl {
	return &tty{}
}

func (t *tty) ExecuteAsyncImpl(environment *pufferpanel.Environment, steps pufferpanel.ExecutionData) (err error) {
	server := environment.Server
	pr, err := t.createCmd(server.GetFileServer().Prefix(), steps.WorkingDirectory)
	if err != nil {
		return err
	}

	pr.Env = append(pr.Env, processEnvironment(os.Environ(), server.GetFileServer().Prefix(), steps.Command, steps.Environment)...)

	t.mainProcess = pr
	environment.DisplayToConsole(true, "Starting process: %s", steps.Command)
	environment.Log(logging.Info, "Starting process in directory [%s]: %s", t.mainProcess.Dir, strings.Replace(strings.Join(t.mainProcess.Args, " "), "${PUFFERPANEL_SERVER_COMMAND}", steps.Command, 1))

	_ = environment.StatusTracker.WriteMessage(pufferpanel.Transmission{
		Message: pufferpanel.ServerRunning{
			Running:    true,
			Installing: environment.IsInstalling(),
		},
		Type: pufferpanel.MessageTypeStatus,
	})

	t.disableSpecialStats = steps.DisableStats
	//t.disableStdin = steps.DisableStdin

	processTty, err := pty.Start(pr)
	if err != nil {
		return
	}

	//if !t.disableStdin {
	//	environment.CreateConsoleStdinProxy(steps.StdInConfig, processTty)
	//}
	environment.CreateConsoleStdinProxy(steps.StdInConfig, processTty)

	environment.Console.Start()

	go func(proxy io.Writer) {
		_, _ = io.Copy(proxy, processTty)
	}(environment.Wrapper)

	go t.handleClose(environment, steps.Callback)
	return
}

func (t *tty) KillImpl(environment *pufferpanel.Environment) (err error) {
	running, err := environment.IsRunning()
	if err != nil {
		return
	}
	if !running {
		return
	}
	return t.mainProcess.Process.Kill()
}

func (t *tty) GetStatsImpl(environment *pufferpanel.Environment) (*pufferpanel.ServerStats, error) {
	running, err := environment.IsRunning()
	if err != nil {
		return nil, err
	}
	if !running {
		stats := &pufferpanel.ServerStats{
			Cpu:    0,
			Memory: 0,
		}

		if environment.Server.Get().Stats.Type == "jcmd" {
			stats.Jvm = &utils.JvmStats{}
		}

		return stats, nil
	}

	t.statLocker.Lock()
	defer t.statLocker.Unlock()

	//only fetch stats once every few seconds (statCacheFor), to avoid excessive spam
	if t.lastStats != nil && t.lastStatTime.Add(statCacheFor).After(time.Now()) {
		return t.lastStats, nil
	}

	pr, cpu, err := t.cpuPercent(int32(t.mainProcess.Process.Pid))
	if err != nil {
		return nil, err
	}

	stats := &pufferpanel.ServerStats{
		Cpu:    cpu,
		Memory: residentMemory(pr.MemoryInfo()),
	}

	if !t.disableSpecialStats && environment.Server.Get().Stats.Type == "jcmd" {
		var socket *net.UnixConn
		if socket, err = t.initiateJCMD(); err == nil && socket != nil {
			for _, s := range jcmdCommand {
				_, err = socket.Write([]byte(s))
				if err != nil {
					logging.Error.Printf("unable to send command to Java process: %v", err)
					break
				}
			}
			//only continue parsing if no errors sending command
			if err == nil {
				var jcmdData []byte
				jcmdData, err = io.ReadAll(socket)
				if err != nil {
					logging.Error.Printf("Could not get result of JCMD: %s", err.Error())
				}

				stats.Jvm = utils.ParseJCMDResponse(jcmdData)
			}
		}
		if stats.Jvm == nil {
			stats.Jvm = &utils.JvmStats{}
		}
	}

	t.lastStats = stats
	t.lastStatTime = time.Now()

	return stats, nil
}

// statCacheFor is how long GetStats answers from the last sample (upstream meant to, for 5 seconds, but never stored
// the time). Below the 5 second stats ticker (server.go), so every tick still gets a fresh sample.
var statCacheFor = 4 * time.Second

// cpuSampleMaxAge is the longest gap between two samples that is still reported as the CPU usage between them.
var cpuSampleMaxAge = 30 * time.Second

// cpuPercent returns the process and its CPU usage in percent. Fugu: upstream measured every call over one second
// of sleep (process.Percent(time.Second)), so every stats request took more than a second. The process handle is
// kept instead, and a call within cpuSampleMaxAge of the previous sample reports the usage since that sample without
// waiting (process.Percent(0), the same calculation). The first sample of a process, or one after a long gap, still
// measures over one second.
// residentMemory is the RSS from MemoryInfo, or 0 when it could not be read
// (for example because the process exited between the CPU and memory reads).
func residentMemory(info *process.MemoryInfoStat, err error) float64 {
	if err != nil || info == nil {
		return 0
	}
	return cast.ToFloat64(info.RSS)
}

func (t *tty) cpuPercent(pid int32) (*process.Process, float64, error) {
	if t.cpuProc != nil && t.cpuProc.Pid == pid && time.Since(t.cpuSampleAt) < cpuSampleMaxAge {
		cpu, err := t.cpuProc.Percent(0)
		if err == nil {
			t.cpuSampleAt = time.Now()
			return t.cpuProc, cpu, nil
		}
	}

	pr, err := process.NewProcess(pid)
	if err != nil {
		t.cpuProc = nil
		return nil, 0, err
	}
	cpu, err := pr.Percent(time.Second * 1)
	if err != nil {
		// as before: the stats are still reported, with 0 CPU
		t.cpuProc = nil
		return pr, 0, nil
	}
	t.cpuProc = pr
	t.cpuSampleAt = time.Now()
	return pr, cpu, nil
}

func (t *tty) SendCodeImpl(environment *pufferpanel.Environment, code int) error {
	running, err := environment.IsRunning()

	if err != nil || !running {
		return err
	}

	return t.mainProcess.Process.Signal(syscall.Signal(code))
}

func (t *tty) GetUidImpl(*pufferpanel.Environment) int {
	return -1
}

func (t *tty) GetGidImpl(*pufferpanel.Environment) int {
	return -1
}

func (t *tty) IsRunningImpl(*pufferpanel.Environment) (isRunning bool, err error) {
	isRunning = t.mainProcess != nil && t.mainProcess.Process != nil
	if isRunning {
		pr, pErr := os.FindProcess(t.mainProcess.Process.Pid)
		if pr == nil || pErr != nil {
			isRunning = false
		} else if pr.Signal(syscall.Signal(0)) != nil {
			isRunning = false
		}
	}
	return
}

// processEnvironment builds the environment of a server process from the panel's own environment (environ, as
// returned by os.Environ). The panel's configuration variables (FUGU_*, PUFFER_*, which can hold secrets such as
// database urls) are never passed on; the template's variables (extra) are applied last and may set anything.
func processEnvironment(environ []string, home, command string, extra map[string]string) []string {
	var envVars = make(map[string]string)

	for _, v := range environ {
		key, value, valid := strings.Cut(v, "=")
		if !valid {
			continue
		}
		if config.IsPanelEnvVar(key) {
			continue
		}
		envVars[key] = value
	}
	envVars["HOME"] = home
	envVars["TERM"] = "xterm-256color"
	envVars["PUFFERPANEL_SERVER_COMMAND"] = command
	for k, v := range extra {
		envVars[k] = v
	}

	result := make([]string, 0, len(envVars))
	for k, v := range envVars {
		result = append(result, fmt.Sprintf("%s=%s", k, v))
	}
	return result
}

func (t *tty) handleClose(environment *pufferpanel.Environment, callback func(exitCode int)) {
	err := t.mainProcess.Wait()

	_ = environment.Console.Close()

	var exitCode int
	if t.mainProcess.ProcessState == nil || err != nil {
		var psErr *exec.ExitError
		if errors.As(err, &psErr) {
			exitCode = psErr.ExitCode()
		} else {
			exitCode = 1
		}
	} else {
		exitCode = t.mainProcess.ProcessState.ExitCode()
	}
	environment.LastExitCode = exitCode

	if err != nil {
		environment.Log(logging.Error, "Error waiting on process: %s\n", err)
	}

	if t.mainProcess != nil && t.mainProcess.ProcessState != nil {
		environment.Log(logging.Debug, "%s\n", t.mainProcess.ProcessState.String())
	}

	if t.mainProcess != nil && t.mainProcess.Process != nil {
		_ = t.mainProcess.Process.Release()
	}

	//wait for a stats collection that is still running against the old process
	//lint:ignore SA2001 the empty critical section is intentional
	t.statLocker.Lock()
	t.statLocker.Unlock()

	//if we are using unshare AND we're in tmp, we can nuke the workspace at this point
	if !t.DisableUnshare && t.tmpDirFD != 0 {
		err = unix.Flock(t.tmpDirFD, unix.LOCK_UN)
		if err != nil {
			logging.Debug.Printf("Failed to unlock %s: %s", t.mainProcess.Dir, err.Error())
		}

		t.tmpDirFD = 0
		err = os.RemoveAll(t.mainProcess.Dir)
		if err != nil {
			logging.Debug.Printf("Failed to delete %s: %s", t.mainProcess.Dir, err.Error())
		}
	}

	t.mainProcess = nil

	_ = environment.StatusTracker.WriteMessage(pufferpanel.Transmission{
		Message: pufferpanel.ServerRunning{
			Running:    false,
			Installing: environment.IsInstalling(),
		},
		Type: pufferpanel.MessageTypeStatus,
	})

	//t.disableStdin = false
	t.disableSpecialStats = false

	environment.Wait.Unlock()

	if callback != nil {
		callback(exitCode)
	}
}

func activateAttachAPI(pid int) error {
	// It's not, lets do a quick ceremony of touching a file and
	// sending SIGQUIT to activate this feature
	attachpath := attachPath(pid)
	if err := os.WriteFile(attachpath, nil, 0660); err != nil {
		return fmt.Errorf("could not touch file to activate attach api: %w", err)
	}

	defer func() {
		_ = os.Remove(attachpath)
	}()

	proc, err := os.FindProcess(pid)
	if err != nil { // can't happen on unix
		return fmt.Errorf("could not find process: %w", err)
	}

	if err = proc.Signal(syscall.SIGQUIT); err != nil {
		return fmt.Errorf("could not send signal 3 to activate attach API: %w", err)
	}

	// Check if the UNIX socket is active
	sock := socketPath(pid)
	for i := 1; i < 10; i++ {
		if _, err = os.Stat(sock); err != nil && !os.IsNotExist(err) {
			return err
		}

		// exponential backoff
		time.Sleep(time.Duration(1<<uint(i)) * time.Millisecond)
	}

	//if we got here, then the file wasn't available or otherwise not good anymore
	return err
}

func attachPath(pid int) string {
	return fmt.Sprintf("/proc/%v/cwd/.attach_pid%v", pid, pid)
}

func socketPath(pid int) string {
	return fmt.Sprintf("/proc/%v/root/tmp/.java_pid%v", pid, pid)
}

func (t *tty) initiateJCMD() (*net.UnixConn, error) {
	pid := t.mainProcess.Process.Pid
	sock := socketPath(pid)

	// Check if the UNIX socket is active
	if _, err := os.Stat(sock); err != nil && os.IsNotExist(err) {
		if err = activateAttachAPI(pid); err != nil {
			return nil, err
		}
	}

	addr, err := net.ResolveUnixAddr("unix", sock)
	if err != nil {
		return nil, err // can't happen (on linux)
	}

	return net.DialUnix("unix", nil, addr)
}

var cmdList = []string{
	"mount --make-rprivate --make-rslave --bind . .",
	"mkdir -p dev bin usr lib etc tmp proc",
	"mount -t tmpfs -o size=50m tmpfs tmp",
	"mount --bind /bin bin",
	"mount --bind /lib lib",
	"mount --rbind /usr usr",
	"mount --rbind /etc etc",
	"mount --rbind /dev dev",
	"mount --rbind /proc proc",
}

const Shell = "bash"

func (t *tty) createCmd(rootDir, workDir string) (pr *exec.Cmd, err error) {
	if workDir == "" {
		workDir = rootDir
	} else {
		workDir = filepath.Join(rootDir, workDir)
	}

	if t.DisableUnshare || config.SecurityDisableUnshare.Value() {
		pr = exec.Command(Shell, "-c", "${PUFFERPANEL_SERVER_COMMAND}")
		pr.SysProcAttr = &syscall.SysProcAttr{Setctty: true, Setsid: true}
		pr.Dir = workDir
		return
	}

	rootDirMount := removeRoot(rootDir)
	binaryFolderMount := removeRoot(config.BinariesFolder.Value())
	cacheFolderMount := removeRoot(config.CacheFolder.Value())

	mountFolders := []string{rootDirMount, binaryFolderMount, cacheFolderMount}
	for _, v := range t.Mounts {
		mountFolders = append(mountFolders, removeRoot(v))
	}

	unshareArgs := make([]string, len(cmdList))
	copy(unshareArgs, cmdList)

	if runtime.GOARCH == "amd64" {
		unshareArgs = append(unshareArgs,
			"mkdir -p lib64",
			"mount --bind /lib64 lib64",
		)
	}

	var lstat os.FileInfo
	lstat, err = os.Lstat("/etc/resolv.conf")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return
	}
	if err == nil && lstat.Mode()&os.ModeSymlink != 0 {
		var absPath string
		absPath, err = filepath.EvalSymlinks("/etc/resolv.conf")
		if err != nil {
			return
		}
		localPath := removeRoot(absPath)
		dir := removeRoot(filepath.Dir(absPath))
		unshareArgs = append(unshareArgs,
			fmt.Sprintf("mkdir -p %s", dir),
			fmt.Sprintf("touch %s", localPath),
			fmt.Sprintf("mount --rbind %s %s", absPath, localPath),
		)
	}

	unshareArgs = append(unshareArgs,
		fmt.Sprintf("mkdir -p %s", strings.Join(mountFolders, " ")),
		fmt.Sprintf("mount --bind %s %s", rootDir, rootDirMount),
		fmt.Sprintf("mount --bind -o ro %s %s", config.BinariesFolder.Value(), binaryFolderMount),
		//fmt.Sprintf("mount --bind -o ro %s %s", config.CacheFolder.Value(), cacheFolderMount),
	)

	for _, v := range t.Mounts {
		unshareArgs = append(unshareArgs, fmt.Sprintf("mount --bind %s %s", v, removeRoot(v)))
	}

	unshareArgs = append(unshareArgs,
		//move cwd to bind mounted instace of .
		"cd .",
		"mkdir -p old-root",
		//make . the root for everything in the current namespace
		"pivot_root . old-root",
		//make the old root unaccessible by unmounting it
		//needs to be lazy because the old root is considered busy as it's still the root outside the namespace
		"umount -l /old-root",
		"rm -r /old-root",
		fmt.Sprintf("unshare -U -w %s --map-user=%d --map-group=%d %s -c '${PUFFERPANEL_SERVER_COMMAND}'", workDir, os.Getuid(), os.Getgid(), Shell))

	pr = exec.Command(Shell, "-c", strings.Join(unshareArgs, " && "))
	pr.Dir, err = os.MkdirTemp("", "unshare-pp-")
	if err != nil {
		return
	}
	t.tmpDirFD, pr.SysProcAttr, err = unshareProcAttr(pr.Dir)
	return
}

func removeRoot(path string) string {
	return strings.TrimPrefix(path, "/")
}

var jcmdCommand = []string{"1", "\x00", "jcmd", "\x00", "GC.heap_info", "\x00", "\x00", "\x00"}
