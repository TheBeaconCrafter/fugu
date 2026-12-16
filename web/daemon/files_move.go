package daemon

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
	"syscall"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/files"
	"github.com/pufferpanel/pufferpanel/v3/response"
)

// FeatureFuguFileMove is listed in GET /daemon/features by daemons that
// implement POST /daemon/server/:id/file/*path (move/rename). Upstream
// daemons answer that route with 501.
const FeatureFuguFileMove = "fugu-file-move"

const fileActionMove = "move"

// @Summary Move or rename file/folder
// @Description Fugu addition. Moves or renames the file or folder at {filepath} to "to", a path relative
// @Description to the server root. Missing parent folders of the target are created. An existing target
// @Description is only replaced when "overwrite" is true; a folder can never be moved into itself.
// @Description Upstream PufferPanel daemons answer this route with 501 Not Implemented.
// @Success 204 {object} nil
// @Failure 400 {object} pufferpanel.ErrorResponse "invalid body or path"
// @Failure 404 {object} pufferpanel.ErrorResponse "source does not exist"
// @Failure 409 {object} pufferpanel.ErrorResponse "target exists"
// @Param id path string true "Server ID"
// @Param filepath path string true "File path"
// @Param body body pufferpanel.FileActionRequest true "Action"
// @Accept json
// @Router /api/servers/{id}/file/{filepath} [post]
// @Security OAuth2Application[server.files.edit]
func postFile(c *gin.Context) {
	server := getServerFromGin(c)

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	var req pufferpanel.FileActionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.HandleError(c, pufferpanel.ErrFieldInvalid("body", err.Error()), http.StatusBadRequest)
		return
	}
	if req.Action != fileActionMove {
		response.HandleError(c, pufferpanel.ErrFieldInvalid("action", "unsupported action"), http.StatusBadRequest)
		return
	}

	status, err := moveFile(server.GetFileServer(), getFullFilename(c), req.To, req.Overwrite)
	if err != nil {
		response.HandleError(c, err, status)
		return
	}
	c.Status(http.StatusNoContent)
}

// cleanServerPath turns a client supplied path into a clean path relative to
// the server root. Paths that use ".." are refused outright instead of being
// clamped to the root, and the root itself is not a valid source or target.
func cleanServerPath(p string) (string, bool) {
	if strings.ContainsRune(p, 0) {
		return "", false
	}
	// backslashes are valid in Linux file names, but a ".." between them
	// would be a traversal on a Windows daemon, so they split segments here
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return "", false
		}
	}
	p = strings.TrimPrefix(path.Clean("/"+p), "/")
	if p == "" || p == "." {
		return "", false
	}
	return p, true
}

// moveFile validates and performs a move inside fs, returning the status
// code to answer with on error.
func moveFile(fsys files.FileServer, from, to string, overwrite bool) (int, error) {
	source, ok := cleanServerPath(from)
	if !ok {
		return http.StatusBadRequest, pufferpanel.ErrFieldInvalid("path", "must name a file or folder inside the server")
	}
	target, ok := cleanServerPath(to)
	if !ok {
		if strings.TrimSpace(to) == "" {
			return http.StatusBadRequest, pufferpanel.ErrFieldRequired("to")
		}
		return http.StatusBadRequest, pufferpanel.ErrFieldInvalid("to", "must be a path inside the server")
	}
	if source == target {
		return http.StatusBadRequest, pufferpanel.ErrFieldInvalid("to", "source and target are the same")
	}

	sourceInfo, err := fsys.Lstat(source)
	if err != nil {
		return fsStatus(err), mapFsError(err)
	}
	if sourceInfo.IsDir() && strings.HasPrefix(target, source+"/") {
		return http.StatusBadRequest, pufferpanel.ErrFieldInvalid("to", "a folder cannot be moved into itself")
	}

	if _, err := fsys.Lstat(target); err == nil {
		if !overwrite {
			return http.StatusConflict, pufferpanel.ErrFileExists
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fsStatus(err), mapFsError(err)
	}

	if parent := path.Dir(target); parent != "." {
		if info, err := fsys.Stat(parent); err == nil {
			if !info.IsDir() {
				return http.StatusConflict, pufferpanel.ErrFieldInvalid("to", "parent is not a folder")
			}
		} else if errors.Is(err, fs.ErrNotExist) {
			if err := fsys.MkdirAll(parent, 0755); err != nil {
				return fsStatus(err), mapFsError(err)
			}
		} else {
			return fsStatus(err), mapFsError(err)
		}
	}

	if err := fsys.Rename(source, target); err != nil {
		return fsStatus(err), mapFsError(err)
	}
	return 0, nil
}

func fsStatus(err error) int {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return http.StatusNotFound
	case errors.Is(err, fs.ErrExist), errors.Is(err, syscall.ENOTEMPTY), errors.Is(err, syscall.EISDIR), errors.Is(err, syscall.ENOTDIR):
		return http.StatusConflict
	case errors.Is(err, pufferpanel.ErrIllegalFileAccess), errors.Is(err, syscall.EXDEV), errors.Is(err, os.ErrPermission):
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

func mapFsError(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return pufferpanel.ErrFileNotFound
	case errors.Is(err, fs.ErrExist), errors.Is(err, syscall.ENOTEMPTY):
		return pufferpanel.ErrFileExists
	}
	return err
}
