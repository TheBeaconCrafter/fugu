package servers

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/mholt/archiver/v3"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/conditions"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/files"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/utils"
	"github.com/spf13/cast"
)

type Server struct {
	pufferpanel.DaemonServer `json:"-"`
	pufferpanel.Server

	CrashCounter       int                      `json:"-"`
	RunningEnvironment *pufferpanel.Environment `json:"-"`
	Scheduler          *Scheduler               `json:"-"`
	stopChan           chan bool
	waitForConsole     sync.Locker
	fileServer         files.FileServer
	backupServer       files.FileServer
	backupServerLock   sync.Mutex
	backingUp          bool
	restoring          bool
	keepAlive          *time.Ticker
	keepAliveChan      chan bool
	isUnsafeRunning    *sync.Mutex
	skipAutoRestart    bool
}

var queue *list.List
var lock = sync.Mutex{}
var startQueueTicker, statTicker *time.Ticker
var running = false

var ErrServerTypeRequired = errors.New("server type is required")
var ErrEnvironmentTypeRequired = errors.New("environment type is required")

func init() {
	archiver.DefaultZip.OverwriteExisting = true
	archiver.DefaultTarGz.OverwriteExisting = true
}

func InitService() {
	queue = list.New()
	running = true
	go processQueue()
	go processStats()
}

func StartViaService(p *Server) {
	lock.Lock()
	defer func() {
		lock.Unlock()
	}()

	if running {
		queue.PushBack(p)
	}
}

func ShutdownService() {
	if !running {
		return
	}

	lock.Lock()
	defer func() {
		lock.Unlock()
	}()

	running = false
	startQueueTicker.Stop()
	statTicker.Stop()
}

func processQueue() {
	startQueueTicker = time.NewTicker(time.Second)
	for range startQueueTicker.C {
		lock.Lock()
		next := queue.Front()
		if next != nil {
			queue.Remove(next)
		}
		lock.Unlock()
		if next == nil {
			continue
		}
		program := next.Value.(*Server)
		if run, _ := program.IsRunning(); !run {
			err := program.Start()
			if err != nil {
				logging.Error.Printf("[%s] Error starting server: %s", program.Id(), err)
			}
		}
	}
}

func processStats() {
	statTicker = time.NewTicker(5 * time.Second)
	for range statTicker.C {
		SendStatsForServers()
	}
}

func SendStatsForServers() {
	var wg sync.WaitGroup
	for _, v := range allServers {
		//collecting stats is expensive (docker stats takes about a second per container), and only websocket
		//listeners get these, the stats endpoint collects on demand
		if tracker := v.GetEnvironment().GetStatsTracker(); tracker == nil || !tracker.HasListeners() {
			continue
		}
		wg.Add(1)
		go func(p *Server) {
			defer wg.Done()
			stats, err := p.GetEnvironment().GetStats()
			if err != nil {
				return
			}

			_ = p.GetEnvironment().GetStatsTracker().WriteMessage(pufferpanel.Transmission{
				Message: stats,
				Type:    pufferpanel.MessageTypeStats,
			})
		}(v)
	}
	wg.Wait()
}

type FileData struct {
	Contents      io.ReadCloser
	ContentLength int64
	FileList      []pufferpanel.FileDesc
	Name          string
}

func (p *Server) DataToMap() map[string]interface{} {
	var result = p.Server.DataToMap()
	result["core:os"] = runtime.GOOS
	result["core:arch"] = runtime.GOARCH

	return result
}

func CreateProgram() *Server {
	p := &Server{
		Server: pufferpanel.Server{
			Execution: pufferpanel.Execution{
				AutoStart:               false,
				AutoRestartFromCrash:    false,
				AutoRestartFromGraceful: false,
				PreExecution:            make([]pufferpanel.ConditionalMetadataType, 0),
				PostExecution:           make([]pufferpanel.ConditionalMetadataType, 0),
				EnvironmentVariables:    make(map[string]string),
			},
			Type:           pufferpanel.Type{Type: "standard"},
			Variables:      make(map[string]pufferpanel.Variable),
			Display:        "Unknown server",
			Installation:   make([]pufferpanel.ConditionalMetadataType, 0),
			Uninstallation: make([]pufferpanel.ConditionalMetadataType, 0),
			Groups:         make([]pufferpanel.Group, 0),
		},
	}
	p.stopChan = make(chan bool, 1)
	p.waitForConsole = &sync.Mutex{}
	p.isUnsafeRunning = &sync.Mutex{}
	p.keepAliveChan = make(chan bool)
	return p
}

// Start Starts the program.
// This includes starting the environment if it is not running.
func (p *Server) Start() (err error) {
	if err = p.IsIdle(); err != nil {
		return
	}

	if !p.isUnsafeRunning.TryLock() {
		return pufferpanel.ErrServerRunning
	}

	defer func() {
		if err != nil {
			//since we had an issue starting, we need to "unlock"
			//otherwise, the afterExit will unlock this at the end
			p.isUnsafeRunning.Unlock()
		}
	}()

	p.Log(logging.Info, "Starting server %s", p.Id())
	p.RunningEnvironment.DisplayToConsole(true, "Starting server\n")

	var process OperationProcess
	process, err = GenerateProcess(p.Execution.PreExecution, p.RunningEnvironment, p.DataToMap(), p.Execution.EnvironmentVariables)
	if err != nil {
		p.Log(logging.Error, "Error generating pre-execution steps: %s", err)
		p.RunningEnvironment.DisplayToConsole(true, "Error running pre execute\n")
		return
	}

	err = process.Run(p)
	if err != nil {
		p.Log(logging.Error, "Error running pre-execution steps: %s", err)
		p.RunningEnvironment.DisplayToConsole(true, "Error running pre execute\n")
		return
	}

	var command pufferpanel.Command

	if c, ok := p.Execution.Command.(string); ok {
		command = pufferpanel.Command{Command: c}
	} else {
		//we have a list
		var possibleCommands []pufferpanel.Command
		err = utils.UnmarshalTo(p.Execution.Command, &possibleCommands)
		if err != nil {
			return err
		}

		var defaultCommand pufferpanel.Command
		var commandToRun pufferpanel.Command
		for _, v := range possibleCommands {
			if v.If == "" {
				defaultCommand = v
				break
			}
		}

		for _, v := range possibleCommands {
			//now... we see which command to use
			if v.If == "" {
				continue
			}
			useThis, err := p.RunCondition(v.If, nil)
			if err != nil {
				p.Log(logging.Error, "error starting server %s: %s", p.Id(), err)
				p.RunningEnvironment.DisplayToConsole(true, " Failed to start server\n")
				return err
			}
			if useThis {
				commandToRun = v
				break
			}
		}

		command = commandToRun

		//if no command, use default
		if command.Command == "" {
			command = defaultCommand
		}
	}

	if command.StdIn.Type == "" {
		command.StdIn = p.Execution.Stdin
	}

	data := p.DataToMap()

	commandLine := utils.ReplaceTokens(command.Command, data, utils.ShellReplace)
	err = p.RunningEnvironment.ExecuteAsync(pufferpanel.ExecutionData{
		WorkingDirectory: p.Server.Execution.WorkingDirectory,
		Command:          commandLine,
		Environment:      utils.ReplaceTokensInMap(p.Execution.EnvironmentVariables, data),
		Variables:        p.DataToMap(),
		Callback:         p.afterExit,
		StdInConfig:      command.StdIn,
	})

	if err != nil {
		p.Log(logging.Error, "error starting server %s: %s", p.Id(), err)
		p.RunningEnvironment.DisplayToConsole(true, " Failed to start server\n")
		return err
	}
	markStarted(p.Id())

	//keepalive!
	if p.KeepAlive.Frequency != "" && p.KeepAlive.Command != "" {
		dur, err := time.ParseDuration(p.KeepAlive.Frequency)
		if err != nil {
			p.RunningEnvironment.DisplayToConsole(true, " Failed to enable keep-alive: %s", err)
			return nil
		}
		if p.keepAlive == nil {
			p.keepAlive = time.NewTicker(dur)
		} else {
			p.keepAlive.Reset(dur)
		}

		if p.keepAlive != nil {
			go func() {
				for {
					select {
					case <-p.keepAliveChan:
						return
					case <-p.keepAlive.C:
						_ = p.RunningEnvironment.ExecuteInMainProcess(p.KeepAlive.Command)
					}
				}
			}()
		}
	}

	return err
}

// Stop Stops the program.
// This will also stop the environment it is ran in.
func (p *Server) Stop() error {
	var err error
	if r, err := p.IsRunning(); !r || err != nil {
		return err
	}

	p.Log(logging.Info, "Stopping server %s", p.Id())
	markStopRequested(p.Id())
	if p.Execution.StopCode != 0 {
		err = p.RunningEnvironment.SendCode(p.Execution.StopCode)
	} else {
		err = p.RunningEnvironment.ExecuteInMainProcess(p.Execution.StopCommand)
	}
	if err != nil {
		p.Log(logging.Error, "Error stopping server: %s", err)
		p.RunningEnvironment.DisplayToConsole(true, "Failed to stop server\n")
	} else {
		p.RunningEnvironment.DisplayToConsole(true, "Server was told to stop\n")
	}
	return err
}

// Kill Kills the program.
// This will also stop the environment it is ran in.
func (p *Server) Kill() (err error) {
	p.Log(logging.Info, "Killing server %s", p.Id())
	markStopRequested(p.Id())
	err = p.RunningEnvironment.Kill()
	if err != nil {
		p.Log(logging.Error, "Error killing server: %s", err)
		p.RunningEnvironment.DisplayToConsole(true, "Failed to kill server\n")
	} else {
		p.RunningEnvironment.DisplayToConsole(true, "Server killed\n")
	}
	return
}

// Create Creates any files needed for the program.
// This includes creating the environment.
func (p *Server) Create() (err error) {
	p.Log(logging.Info, "Creating server %s", p.Id())
	p.RunningEnvironment.DisplayToConsole(true, "Allocating server\n")
	err = p.RunningEnvironment.Create()
	if err != nil {
		p.Log(logging.Error, "Error creating server: %s", err)
		p.RunningEnvironment.DisplayToConsole(true, "Failed to create server\n")
	} else {
		p.RunningEnvironment.DisplayToConsole(true, "Server allocated\n")
	}

	return
}

// Destroy Destroys the server.
// This will delete the server, environment, and any files related to it.
func (p *Server) Destroy() (err error) {
	if err := p.IsIdle(); err != nil {
		return err
	}

	p.Log(logging.Info, "Destroying server %s", p.Id())

	p.Log(logging.Debug, "Stopping scheduler")
	if p.Scheduler != nil && p.Scheduler.IsRunning() {
		p.Scheduler.Stop()
	}

	p.Log(logging.Debug, "Starting uninstall processes")
	process, err := GenerateProcess(p.Uninstallation, p.RunningEnvironment, p.DataToMap(), p.Execution.EnvironmentVariables)
	if err != nil {
		p.Log(logging.Error, "Error uninstalling server: %s", err)
		p.RunningEnvironment.DisplayToConsole(true, "Failed to uninstall server\n")
		return
	}

	err = process.Run(p)
	if err != nil {
		p.Log(logging.Error, "Error uninstalling server: %s", err)
		p.RunningEnvironment.DisplayToConsole(true, "Failed to uninstall server\n")
		return
	}

	p.Log(logging.Debug, "Deleting environment")
	err = p.RunningEnvironment.Delete()
	if err != nil {
		p.Log(logging.Error, "Error uninstalling server: %s", err)
		p.RunningEnvironment.DisplayToConsole(true, "Failed to uninstall server\n")
	}

	return
}

func (p *Server) Install() error {
	if err := p.IsIdle(); err != nil {
		return err
	}

	p.GetEnvironment().SetInstalling(true)
	defer p.GetEnvironment().SetInstalling(false)

	p.Log(logging.Info, "Installing server %s", p.Id())
	r, err := p.IsRunning()
	if err != nil {
		p.Log(logging.Error, "Error checking server status: %s", err)
		p.RunningEnvironment.DisplayToConsole(true, "Error on checking to see if server is running\n")
		return err
	}

	if r {
		err = p.Stop()
	}

	if err != nil {
		p.Log(logging.Error, "Error stopping server: %s", err)
		p.RunningEnvironment.DisplayToConsole(true, "Failed to stop server\n")
		return err
	}

	p.RunningEnvironment.DisplayToConsole(true, "Installing server\n")

	if len(p.Installation) > 0 {
		var process OperationProcess

		data := p.DataToMap()
		process, err = GenerateProcess(p.Installation, p.RunningEnvironment, data, p.Execution.EnvironmentVariables)
		if err != nil {
			p.Log(logging.Error, "Error installing server: %s", err)
			p.RunningEnvironment.DisplayToConsole(true, "Failed to install server\n")
			return err
		}

		err = process.Run(p)
		if err != nil {
			p.Log(logging.Error, "Error installing server: %s", err)
			p.RunningEnvironment.DisplayToConsole(true, "Failed to install server\n")
			return err
		}
	}

	p.RunningEnvironment.DisplayToConsole(true, "Server installed\n")
	return nil
}

func (p *Server) IsRunning() (bool, error) {
	return p.RunningEnvironment.IsRunning()
}

func (p *Server) Execute(command string) (err error) {
	err = p.RunningEnvironment.ExecuteInMainProcess(command)
	return
}

func (p *Server) SetEnvironment(environment *pufferpanel.Environment) (err error) {
	p.RunningEnvironment = environment
	return
}

func (p *Server) Id() string {
	return p.Identifier
}

func (p *Server) GetEnvironment() *pufferpanel.Environment {
	return p.RunningEnvironment
}

func (p *Server) SetAutoStart(isAutoStart bool) (err error) {
	p.Execution.AutoStart = isAutoStart
	return
}

func (p *Server) IsAutoStart() (isAutoStart bool) {
	isAutoStart = p.Execution.AutoStart
	return
}

func (p *Server) Save() (err error) {
	p.Log(logging.Info, "Saving server %s", p.Id())

	file := p.Id() + ".json"

	if err = p.valid(); err != nil {
		p.Log(logging.Error, "Server %s contained invalid data, this server is.... broken", p.Identifier)
		//we can't even reload from disk....
		//so, puke back, and for now we'll handle it later
		return err
	}

	var data []byte
	data, err = json.MarshalIndent(p, "", "  ")
	if err != nil {
		return
	}

	err = files.ServerFS.WriteFile(file, data, 0664)
	return
}

func (p *Server) EditData(data map[string]interface{}, asAdmin bool) (err error) {
	for k, v := range data {
		var elem pufferpanel.Variable

		if _, ok := p.Variables[k]; ok {
			elem = p.Variables[k]
		}
		if !asAdmin && !elem.UserEditable {
			continue
		}

		elem.SetValue(v)

		p.Variables[k] = elem
	}

	err = p.Save()
	return
}

func (p *Server) GetData() map[string]pufferpanel.Variable {
	return p.Variables
}

func (p *Server) GetNetwork() string {
	data := p.GetData()
	ip := "0.0.0.0"
	port := "0"

	if ipData, ok := data["ip"]; ok {
		ip = cast.ToString(ipData.Value)
	}

	if portData, ok := data["port"]; ok {
		port = cast.ToString(portData.Value)
	}

	return ip + ":" + port
}

func (p *Server) afterExit(exitCode int) {
	if p.keepAlive != nil {
		p.keepAlive.Stop()
		p.keepAliveChan <- true
	}

	graceful := exitCode == p.Execution.ExpectedExitCode
	if graceful {
		p.CrashCounter = 0
	}
	markExited(p.Id(), graceful)

	mapping := p.DataToMap()
	mapping["success"] = graceful
	mapping["exitCode"] = exitCode

	processes, err := GenerateProcess(p.Execution.PostExecution, p.RunningEnvironment, mapping, p.Execution.EnvironmentVariables)
	if err != nil {
		p.Log(logging.Error, "Error generating post processing tasks for server %s: %s", p.Id(), err)
		p.RunningEnvironment.DisplayToConsole(true, "Failed to run post-execution steps\n")
	} else {
		p.RunningEnvironment.DisplayToConsole(true, "Running post-execution steps\n")
		p.Log(logging.Info, "Running post execution steps: %s", p.Id())

		err = processes.Run(p)
		if err != nil {
			p.Log(logging.Error, "Error running post processing for server: %s", err)
			p.RunningEnvironment.DisplayToConsole(true, "Failed to run post-execution steps\n")
		}
	}

	p.isUnsafeRunning.Unlock()

	if p.skipAutoRestart {
		p.skipAutoRestart = false
	} else if graceful && p.Execution.AutoRestartFromGraceful {
		StartViaService(p)
	} else if !graceful && p.Execution.AutoRestartFromCrash && p.CrashCounter < config.CrashLimit.Value() {
		p.CrashCounter++
		StartViaService(p)
	}
}

func (p *Server) GetItem(name string) (*FileData, error) {
	info, err := p.GetFileServer().Stat(name)
	if err != nil {
		return nil, err
	}

	if info.IsDir() {
		return &FileData{FileList: listDirectory(p.GetFileServer(), name)}, nil
	} else {
		file, err := p.GetFileServer().Open(name)
		if err != nil {
			return nil, err
		}
		return &FileData{Contents: file, ContentLength: info.Size(), Name: info.Name()}, nil
	}
}

// dirStatter is implemented by file servers that can list a directory together with the entries' file info.
type dirStatter interface {
	ReadDirStat(name string) ([]fs.FileInfo, error)
}

// listDirectory builds the file manager listing of a directory. Regular files include size, modification time
// and extension; directories and symlinks only their name. Entries that cannot be stat'ed are left out.
func listDirectory(fileServer files.FileServer, name string) []pufferpanel.FileDesc {
	var fileNames []pufferpanel.FileDesc
	if name == "" || name == "." || name == "/" {
		fileNames = make([]pufferpanel.FileDesc, 0)
	} else {
		fileNames = []pufferpanel.FileDesc{{Name: "..", File: false}}
	}

	if statter, ok := fileServer.(dirStatter); ok {
		infos, _ := statter.ReadDirStat(name)
		for _, info := range infos {
			newFile := pufferpanel.FileDesc{
				Name: info.Name(),
				File: !info.IsDir(),
			}
			if !info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
				newFile.Size = info.Size()
				newFile.Modified = info.ModTime().Unix()
				newFile.Extension = filepath.Ext(info.Name())
			}
			fileNames = append(fileNames, newFile)
		}
		return fileNames
	}

	fileList, _ := fileServer.ReadDir(name)
	for _, file := range fileList {
		newFile := pufferpanel.FileDesc{
			Name: file.Name(),
			File: !file.IsDir(),
		}

		if !file.IsDir() && file.Type()&os.ModeSymlink == 0 {
			infoData, err := fileServer.Stat(filepath.Join(name, file.Name()))
			if err != nil {
				continue
			}
			newFile.Size = infoData.Size()
			newFile.Modified = infoData.ModTime().Unix()
			newFile.Extension = filepath.Ext(file.Name())
		}

		fileNames = append(fileNames, newFile)
	}
	return fileNames
}

func (p *Server) ArchiveItems(sourceFiles []string, destination string) error {
	// This may technically error out in other cases
	if _, err := p.GetFileServer().Stat(destination); err != nil && !os.IsNotExist(err) {
		return pufferpanel.ErrFileExists
	}
	return files.Compress(p.GetFileServer(), p.GetFileServer(), destination, sourceFiles)
}

func (p *Server) Extract(source, destination string) error {
	return files.Extract(p.GetFileServer(), source, p.GetFileServer(), destination, "*", false, nil)
}

// BackupOptions are the Fugu extensions to a server backup. The zero value behaves like upstream:
// a tar.gz archive, refused while the server is running.
type BackupOptions struct {
	// Format is one of BackupFormats; empty means DefaultBackupFormat.
	Format string
	// Live allows backing up a running server (files may change while they are archived).
	Live bool
}

func (p *Server) StartBackup() (string, error) {
	return p.StartBackupWithOptions(BackupOptions{})
}

// StartBackupWithOptions starts an asynchronous backup and returns the archive file name. Its
// progress is tracked in the backup state registry (see GetBackupState).
func (p *Server) StartBackupWithOptions(opts BackupOptions) (string, error) {
	format := opts.Format
	if format == "" {
		format = DefaultBackupFormat
	}
	if !ValidBackupFormat(format) {
		return "", ErrInvalidBackupFormat
	}

	if opts.Live {
		if p.IsRestoring() || p.IsBackingUp() {
			return "", pufferpanel.ErrBackupInProgress
		}
	} else if err := p.IsIdle(); err != nil {
		return "", err
	}

	backupFS, err := p.getBackupServer()
	if err != nil {
		return "", err
	}

	backupId, err := uuid.NewV4()
	if err != nil {
		return "", err
	}
	backupFileName := backupId.String() + "." + format

	p.backingUp = true
	backupStates.start(p.Id(), BackupOpBackup, backupFileName)
	p.RunningEnvironment.DisplayToConsole(true, "Backing up server")

	go func(file string) {
		var err error
		var size int64
		var sha string
		defer func() {
			p.backingUp = false
			backupStates.finish(p.Id(), BackupOpBackup, file, size, sha, err)
			if err == nil {
				p.RunningEnvironment.DisplayToConsole(true, "Backup complete")
			} else {
				p.RunningEnvironment.DisplayToConsole(true, "Backup failed")
			}
		}()
		sourceFiles := []string{filepath.Join(p.GetFileServer().Prefix())}

		err = files.Compress(p.GetFileServer(), backupFS, file, sourceFiles)
		if err != nil {
			p.Log(logging.Error, "Error creating backup file: %s", err)
			p.RunningEnvironment.DisplayToConsole(true, "Failed to create backup file")
			_ = backupFS.Remove(file)
			return
		}
		size, sha, err = hashBackupFile(backupFS, file)
		if err != nil {
			p.Log(logging.Error, "Error hashing backup file: %s", err)
		}
	}(backupFileName)

	return backupFileName, nil
}

// getBackupServer returns the sandboxed file system of this server's backup folder, creating
// the folder on first use.
func (p *Server) getBackupServer() (files.FileServer, error) {
	p.backupServerLock.Lock()
	defer p.backupServerLock.Unlock()
	if p.backupServer != nil {
		return p.backupServer, nil
	}
	dir := filepath.Join(config.BackupsFolder.Value(), p.Id())
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	bfs, err := files.NewFileServer(dir, 0, 0, false)
	if err != nil {
		return nil, err
	}
	p.backupServer = bfs
	return bfs, nil
}

func hashBackupFile(bfs files.FileServer, name string) (int64, string, error) {
	f, err := bfs.Open(name)
	if err != nil {
		return 0, "", err
	}
	defer utils.Close(f)
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return 0, "", err
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// GetBackupState reports the state of a backup or restore of fileName. Entries the daemon does
// not remember (e.g. after a restart) are reported as done when the archive exists, else missing.
func (p *Server) GetBackupState(op, fileName string) (BackupState, error) {
	if err := ValidateBackupFileName(fileName); err != nil {
		return BackupState{}, err
	}
	if s, ok := backupStates.get(p.Id(), op, fileName); ok {
		return s, nil
	}
	backupFS, err := p.getBackupServer()
	if err != nil {
		return BackupState{}, err
	}
	info, err := backupFS.Stat(fileName)
	if err != nil {
		if os.IsNotExist(err) || errors.Is(err, fs.ErrNotExist) {
			return BackupState{Operation: op, FileName: fileName, State: BackupStateMissing}, nil
		}
		return BackupState{}, err
	}
	return BackupState{Operation: op, FileName: fileName, State: BackupStateDone, Size: info.Size()}, nil
}

// ReceiveBackup stores an uploaded archive (used by the panel to restore a backup that only
// exists on a remote backup target). Existing archives are never overwritten.
func (p *Server) ReceiveBackup(fileName string, source io.Reader) (int64, string, error) {
	if err := ValidateBackupFileName(fileName); err != nil {
		return 0, "", err
	}
	backupFS, err := p.getBackupServer()
	if err != nil {
		return 0, "", err
	}
	if _, err = backupFS.Stat(fileName); err == nil {
		return 0, "", pufferpanel.ErrFileExists
	}
	partial := fileName + ".partial"
	f, err := backupFS.OpenFile(partial, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return 0, "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), source)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = backupFS.Remove(partial)
		return 0, "", err
	}
	if err = backupFS.Rename(partial, fileName); err != nil {
		_ = backupFS.Remove(partial)
		return 0, "", err
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

func (p *Server) DeleteBackup(fileName string) error {
	backupFile := filepath.Join(p.Id(), strings.TrimPrefix(filepath.Clean(fileName), "/"))

	err := files.BackupFS.Remove(backupFile)
	if err != nil && !os.IsNotExist(err) {
		return err
	}

	return nil
}

func (p *Server) StartRestore(fileName string) error {
	if err := p.IsIdle(); err != nil {
		return err
	}

	backupFS, err := p.getBackupServer()
	if err != nil {
		return err
	}

	// never wipe the server files for an archive that is not there
	if _, err = backupFS.Stat(fileName); err != nil {
		return err
	}

	p.restoring = true
	backupStates.start(p.Id(), BackupOpRestore, fileName)
	p.RunningEnvironment.DisplayToConsole(true, "Restoring server")

	go func(source string) {
		var err error
		defer func() {
			p.restoring = false
			backupStates.finish(p.Id(), BackupOpRestore, source, 0, "", err)
			if err == nil {
				p.RunningEnvironment.DisplayToConsole(true, "Restore complete")
			} else {
				p.RunningEnvironment.DisplayToConsole(true, "Restore failed")
			}
		}()

		//Check if any files exist, as remove all errors if its empty
		var existingFiles []string
		existingFiles, err = p.GetFileServer().Glob("*")
		if err != nil {
			p.Log(logging.Error, "Error globbing files: %s", err)
			return
		}

		for _, existingFile := range existingFiles {
			var file fs.FileInfo
			file, err = p.GetFileServer().Stat(existingFile)
			if err != nil {
				p.Log(logging.Error, "Error deleting files: %s", err)
				return
			}

			if file.IsDir() {
				err = p.GetFileServer().RemoveAll(existingFile)
			} else {
				err = p.GetFileServer().Remove(existingFile)
			}

			if err != nil {
				p.Log(logging.Error, "Error deleting files: %s", err)
				return
			}
		}

		err = files.Extract(backupFS, source, p.GetFileServer(), "/", "*", true, nil)
		if err != nil {
			p.Log(logging.Error, "Error restoring files: %s", err)
			p.RunningEnvironment.DisplayToConsole(true, "Failed to restore files: %s", err)
		}
	}(fileName)

	return nil
}

func (p *Server) GetBackup(fileName string) (*FileData, error) {
	backupFS, err := p.getBackupServer()
	if err != nil {
		return nil, err
	}
	info, err := backupFS.Stat(fileName)
	if err != nil {
		return nil, err
	}
	return &FileData{ContentLength: info.Size(), Name: info.Name()}, nil
}

func (p *Server) GetBackupFile(fileName string) (*FileData, error) {
	backupFS, err := p.getBackupServer()
	if err != nil {
		return nil, err
	}
	file, err := backupFS.Open(fileName)
	if err != nil {
		return nil, err
	}

	info, err := file.Stat()
	if err != nil {
		return nil, err
	}

	return &FileData{Contents: file, ContentLength: info.Size(), Name: info.Name()}, nil
}

func (p *Server) valid() error {
	//we need a type at least, this is a safe check
	if p.Type.Type == "" {
		return ErrServerTypeRequired
	}

	if p.Environment.Type == "" {
		return ErrEnvironmentTypeRequired
	}

	return nil
}

func (p *Server) Log(l *log.Logger, format string, obj ...interface{}) {
	msg := fmt.Sprintf("[%s] ", p.Id()) + format
	l.Printf(msg, obj...)
}

func (p *Server) RunCondition(condition string, extraData map[string]interface{}) (bool, error) {
	data := map[string]interface{}{
		conditions.VariableEnv:      p.RunningEnvironment.Type,
		conditions.VariableServerId: p.Id(),
	}

	for k, v := range extraData {
		data[k] = v
	}

	if p.Variables != nil {
		for k, v := range p.Variables {
			data[k] = v.Value
		}
	}

	return conditions.ResolveIf(condition, data, CreateFunctions(p.GetEnvironment()))
}

func (p *Server) GetFileServer() files.FileServer {
	return p.fileServer
}

func (p *Server) SetFileServer(fs files.FileServer) {
	p.fileServer = fs
}

func (p *Server) IsBackingUp() bool {
	return p.backingUp
}

func (p *Server) IsRestoring() bool {
	return p.restoring
}

func (p *Server) IsIdle() error {
	if p.IsRestoring() || p.IsBackingUp() {
		return pufferpanel.ErrBackupInProgress
	}

	r, _ := p.GetEnvironment().IsRunning()
	if r {
		return pufferpanel.ErrServerRunning
	}

	if p.GetEnvironment().IsInstalling() {
		return pufferpanel.ErrServerRunning
	}

	return nil
}

func (p *Server) SkipAutoRestart() {
	p.skipAutoRestart = true
}

func (p *Server) GetRootDirectory() string {
	return filepath.Join(files.ServerFS.Prefix(), p.Id())
}

func (p *Server) Get() pufferpanel.Server {
	return p.Server
}
