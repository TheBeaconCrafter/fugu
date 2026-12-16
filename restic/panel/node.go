// Package panel is the panel side of Fugu's restic backups: profiles (secrets encrypted with the panel backup
// secret key), runs started on the node's daemon and polled into restic_runs, the schedule, and the network job
// action "restic-backup". See docs/features/network.md, "Restic".
package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/restic"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/pufferpanel/pufferpanel/v3/utils"
	"gorm.io/gorm"
)

// ErrNode is returned when the node cannot be reached or answers with an error.
var ErrNode = pufferpanel.CreateError("the node did not answer the restic request", "ErrResticNode")

// NodeAPI is what the panel needs from a daemon (replaced in tests).
type NodeAPI interface {
	// Supports reports whether the daemon has the fugu-restic feature (error: unreachable).
	Supports(ctx context.Context, node *models.Node) (bool, error)
	Start(ctx context.Context, node *models.Node, req *restic.RunRequest) (restic.RunStatus, error)
	Get(ctx context.Context, node *models.Node, id string) (restic.RunStatus, error)
	Cancel(ctx context.Context, node *models.Node, id string) error
	Capabilities(ctx context.Context, node *models.Node) (restic.Capabilities, error)
}

// DaemonAPI calls the daemon endpoints through services.Node (in process for the panel's own node).
type DaemonAPI struct {
	DB *gorm.DB

	mu       sync.Mutex
	features map[uint]featureEntry
}

type featureEntry struct {
	ok bool
	at time.Time
}

const featureTTL = 5 * time.Minute

func (d *DaemonAPI) call(ctx context.Context, node *models.Node, method, path string, body any, out any) error {
	var rc io.ReadCloser
	headers := http.Header{}
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rc = io.NopCloser(bytes.NewReader(data))
		headers.Set("Content-Type", "application/json")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := (&services.Node{DB: d.DB}).CallNodeContext(ctx, node, method, path, rc, headers)
	if err != nil {
		return pufferpanel.CreateError(fmt.Sprintf("%s: %s", ErrNode.Message, err.Error()), ErrNode.Code)
	}
	defer utils.CloseResponse(res)
	data, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode >= 300 {
		var er pufferpanel.ErrorResponse
		if json.Unmarshal(data, &er) == nil && er.Error != nil {
			// restic errors from the daemon keep their code (ErrResticRunning, ErrResticInvalid, ...)
			if strings.HasPrefix(er.Error.Code, "ErrRestic") {
				return pufferpanel.CreateError(er.Error.GetMessage(), er.Error.Code)
			}
			return pufferpanel.CreateError(fmt.Sprintf("%s (HTTP %d: %s)", ErrNode.Message, res.StatusCode, er.Error.GetMessage()), ErrNode.Code)
		}
		if res.StatusCode == http.StatusNotFound {
			return restic.ErrRunNotFound
		}
		return pufferpanel.CreateError(fmt.Sprintf("%s (HTTP %d)", ErrNode.Message, res.StatusCode), ErrNode.Code)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

func (d *DaemonAPI) Supports(ctx context.Context, node *models.Node) (bool, error) {
	if node.IsLocal() {
		return true, nil // same binary
	}
	d.mu.Lock()
	if d.features == nil {
		d.features = map[uint]featureEntry{}
	}
	e, ok := d.features[node.ID]
	d.mu.Unlock()
	if ok && time.Since(e.at) < featureTTL {
		return e.ok, nil
	}
	var f struct {
		Features []string `json:"features"`
	}
	if err := d.call(ctx, node, http.MethodGet, "/daemon/features", nil, &f); err != nil {
		return false, err
	}
	has := false
	for _, v := range f.Features {
		has = has || v == restic.FeatureRestic
	}
	d.mu.Lock()
	d.features[node.ID] = featureEntry{ok: has, at: time.Now()}
	d.mu.Unlock()
	return has, nil
}

func (d *DaemonAPI) Start(ctx context.Context, node *models.Node, req *restic.RunRequest) (restic.RunStatus, error) {
	var st restic.RunStatus
	err := d.call(ctx, node, http.MethodPost, "/daemon/restic/runs", req, &st)
	return st, err
}

func (d *DaemonAPI) Get(ctx context.Context, node *models.Node, id string) (restic.RunStatus, error) {
	var st restic.RunStatus
	err := d.call(ctx, node, http.MethodGet, "/daemon/restic/runs/"+url.PathEscape(id), nil, &st)
	return st, err
}

func (d *DaemonAPI) Cancel(ctx context.Context, node *models.Node, id string) error {
	return d.call(ctx, node, http.MethodPost, "/daemon/restic/runs/"+url.PathEscape(id)+"/cancel", nil, nil)
}

func (d *DaemonAPI) Capabilities(ctx context.Context, node *models.Node) (restic.Capabilities, error) {
	var c restic.Capabilities
	err := d.call(ctx, node, http.MethodGet, "/daemon/restic/capabilities", nil, &c)
	return c, err
}
