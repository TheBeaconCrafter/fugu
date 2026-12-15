package pufferpanel

import "github.com/pufferpanel/pufferpanel/v3/utils"

type ServerIdResponse struct {
	Id string `json:"id"`
} //@name ServerId

type ServerStats struct {
	Cpu    float64         `json:"cpu"`
	Memory float64         `json:"memory"`
	Jvm    *utils.JvmStats `json:"jvm,omitempty"`
} //@name ServerStats

type ServerLogs struct {
	Epoch int64  `json:"epoch"`
	Logs  []byte `json:"logs"`
} //@name ServerLogs

type ServerRunning struct {
	Running    bool `json:"running"`
	Installing bool `json:"installing"`
} //@name ServerRunning

type ServerData struct {
	Variables map[string]Variable `json:"data"`
	Groups    []Group             `json:"groups,omitempty"`
} //@name ServerData

type ServerDataAdmin struct {
	*Server
}

type DaemonRunning struct {
	Message string `json:"message"`
} //@name DaemonRunning

type ServerTasks struct {
	Tasks map[string]ServerTask `json:"tasks"`
} //@name ServerTasks

type ServerTask struct {
	//IsRunning bool `json:"isRunning"`
	Task
} //@name ServerTask

type ErrorResponse struct {
	Error *Error `json:"error"`
} //@name ErrorResponse

type Metadata struct {
	Paging *Paging `json:"paging"`
} //@name Metadata

type Paging struct {
	Page    uint  `json:"page"`
	Size    uint  `json:"pageSize"`
	MaxSize uint  `json:"maxSize"`
	Total   int64 `json:"total"`
} //@name Paging

type ServerFlags struct {
	AutoStart             *bool `json:"autoStart,omitempty"`
	AutoRestartOnCrash    *bool `json:"autoRestartOnCrash,omitempty"`
	AutoRestartOnGraceful *bool `json:"autoRestartOnGraceful,omitempty"`
} //@name ServerFlags

type ServerBackupResponse struct {
	BackupFileName string `json:"backupFileName"`
} //@name ServerBackup

// FileActionRequest is the body of POST /api/servers/{id}/file/{path}
// (Fugu addition; upstream daemons answer that route with 501).
// Action "move" moves or renames the file or folder at {path} to To, a path
// relative to the server root. An existing target is only replaced when
// Overwrite is set.
type FileActionRequest struct {
	Action    string `json:"action" enums:"move"`
	To        string `json:"to"`
	Overwrite bool   `json:"overwrite,omitempty"`
} //@name FileActionRequest
