package daemon

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/servers"
)

// FeatureFuguBackups is listed in GET /daemon/features by daemons that support the Fugu backup
// extensions: ?format= and ?live= on backup/create, backup/status and backup/upload.
const FeatureFuguBackups = "fugu-backups"

// UploadedBackup is returned after an archive was uploaded to the daemon.
type UploadedBackup struct {
	FileName string `json:"fileName"`
	Size     int64  `json:"size"`
	Sha256   string `json:"sha256"`
} //@name FuguUploadedBackup

// getBackupStatus reports whether an asynchronous backup or restore finished.
func getBackupStatus(c *gin.Context) {
	server := getServerFromGin(c)
	op := c.DefaultQuery("operation", servers.BackupOpBackup)
	if op != servers.BackupOpBackup && op != servers.BackupOpRestore {
		response.HandleError(c, pufferpanel.ErrFieldNotValid("operation"), http.StatusBadRequest)
		return
	}
	state, err := server.GetBackupState(op, c.Query("fileName"))
	if errors.Is(err, servers.ErrInvalidBackupFileName) {
		response.HandleError(c, pufferpanel.ErrFieldNotValid("fileName"), http.StatusBadRequest)
		return
	}
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, state)
}

// uploadBackup stores an archive sent by the panel in the server's backup folder.
func uploadBackup(c *gin.Context) {
	server := getServerFromGin(c)
	fileName := c.Query("fileName")
	if servers.ValidateBackupFileName(fileName) != nil {
		response.HandleError(c, pufferpanel.ErrFieldNotValid("fileName"), http.StatusBadRequest)
		return
	}
	size, sha, err := server.ReceiveBackup(fileName, c.Request.Body)
	if errors.Is(err, pufferpanel.ErrFileExists) {
		response.HandleError(c, err, http.StatusConflict)
		return
	}
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, &UploadedBackup{FileName: fileName, Size: size, Sha256: sha})
}
