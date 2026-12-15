package services

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/utils"
)

// Fugu: CallNodeBounded is a GET/HEAD-style node call whose whole duration is bounded by ctx. CallNodeContext
// probes https and then http with the shared 30 second client before every call, without the context, so an
// unreachable node can hold a caller for a minute. The status page (overview) asks every node at once with a
// short timeout and needs the bound to hold.
//
// The scheme found by the probe is remembered per node address for nodeSchemeTTL, so a reachable node costs
// one request per call instead of three.

const nodeSchemeTTL = 10 * time.Minute

type nodeSchemeEntry struct {
	scheme string
	at     time.Time
}

var nodeSchemes = struct {
	sync.Mutex
	m map[string]nodeSchemeEntry
}{m: map[string]nodeSchemeEntry{}}

func nodeAddress(node *models.Node) string {
	return fmt.Sprintf("%s:%d", node.PrivateHost, node.PrivatePort)
}

// nodeScheme returns "https" or "http" for a remote node, probing (bounded by ctx) when it is not cached.
func nodeScheme(ctx context.Context, node *models.Node) (string, error) {
	addr := nodeAddress(node)
	nodeSchemes.Lock()
	e, ok := nodeSchemes.m[addr]
	nodeSchemes.Unlock()
	if ok && time.Since(e.at) < nodeSchemeTTL {
		return e.scheme, nil
	}

	var lastErr error
	for _, scheme := range []string{"https", "http"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodOptions, scheme+"://"+addr+"/daemon", nil)
		if err != nil {
			return "", err
		}
		res, err := pufferpanel.Http().Do(req)
		utils.CloseResponse(res)
		if err == nil {
			nodeSchemes.Lock()
			nodeSchemes.m[addr] = nodeSchemeEntry{scheme: scheme, at: time.Now()}
			nodeSchemes.Unlock()
			return scheme, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return "", lastErr
}

// forgetNodeScheme drops the cached scheme, e.g. after the node stopped answering on it.
func forgetNodeScheme(node *models.Node) {
	nodeSchemes.Lock()
	delete(nodeSchemes.m, nodeAddress(node))
	nodeSchemes.Unlock()
}

// CallNodeBounded sends an authenticated request without a body to a node's daemon; every network step honours
// ctx. Callers must close the response body.
func (ns *Node) CallNodeBounded(ctx context.Context, node *models.Node, method, path string) (*http.Response, error) {
	ts, err := NewTokenService()
	if err != nil {
		return nil, err
	}
	token, err := ts.GenerateRequest()
	if err != nil {
		return nil, err
	}

	if node.IsLocal() {
		req, err := http.NewRequestWithContext(ctx, method, "http://localhost"+path, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}
		pufferpanel.Engine.ServeHTTP(w, req)
		return w.Result(), nil
	}

	scheme, err := nodeScheme(ctx, node)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, scheme+"://"+nodeAddress(node)+"/"+strings.TrimPrefix(path, "/"), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := pufferpanel.Http().Do(req)
	if err != nil {
		forgetNodeScheme(node)
	}
	return res, err
}
