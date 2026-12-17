package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/audit"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/network"
)

// Fugu: audit log entries of the network screen (docs/features/network.md, Audit log). Every mutating network
// route has netAudit in its chain: after a successful response it records the action with the user as actor,
// the target and a few whitelisted request and response fields. Request fields that are not listed (secret
// values, file contents, YAML) never reach the log.

// maxAuditBody caps how much of a request or response body netAudit looks at.
const maxAuditBody = 256 << 10

// netAuditSpec says what a route records.
type netAuditSpec struct {
	action     string
	targetType string
	// targetParam is the route parameter holding the target id.
	targetParam string
	// query parameters copied into the details.
	query []string
	// request lists top-level request JSON fields copied into the details.
	request []string
	// targetFrom names a request field (string or list) that holds the target id(s) when there is no parameter.
	targetFrom string
	// response lists top-level response JSON fields copied into the details; "id" and "name" of an object
	// response also fill the target when it is still empty.
	response []string
	// actionOf picks the action from the request (job starts).
	actionOf func(req map[string]any) string
}

// netAudit records a network mutation after it succeeded.
func netAudit(spec netAuditSpec) gin.HandlerFunc {
	return func(c *gin.Context) {
		var reqBody []byte
		if len(spec.request) > 0 || spec.targetFrom != "" || spec.actionOf != nil {
			reqBody = peekBody(c)
		}
		// the name is looked up first, so a delete still says what it removed
		var name string
		if spec.targetParam != "" {
			name = audit.TargetName(middleware.GetDatabase(c), spec.targetType, c.Param(spec.targetParam))
		}
		var tee *teeWriter
		if len(spec.response) > 0 || spec.targetParam == "" {
			tee = &teeWriter{ResponseWriter: c.Writer}
			c.Writer = tee
		}
		c.Next()
		if tee != nil {
			c.Writer = tee.ResponseWriter
		}
		if c.Writer.Status() >= http.StatusBadRequest {
			return
		}
		e := audit.Entry{Action: spec.action, TargetType: spec.targetType, TargetName: name, Details: map[string]interface{}{}}
		if spec.targetParam != "" {
			e.TargetId = c.Param(spec.targetParam)
			// a rename records the new name; a delete keeps the one looked up before
			if fresh := audit.TargetName(middleware.GetDatabase(c), spec.targetType, e.TargetId); fresh != "" {
				e.TargetName = fresh
			}
		}
		for _, q := range spec.query {
			if v := c.Query(q); v != "" {
				e.Details[q] = v
			}
		}
		req := jsonObject(reqBody)
		for _, f := range spec.request {
			if v, ok := req[f]; ok && v != nil {
				e.Details[f] = v
			}
		}
		if spec.actionOf != nil {
			e.Action = spec.actionOf(req)
		}
		if spec.targetFrom != "" && e.TargetId == "" {
			e.TargetId = targetIDs(req[spec.targetFrom])
		}
		if tee != nil {
			resp := jsonObject(tee.buf.Bytes())
			for _, f := range spec.response {
				if v, ok := resp[f]; ok && v != nil {
					e.Details[f] = v
				}
			}
			if e.TargetId == "" {
				if id, ok := resp["id"]; ok && id != nil {
					e.TargetId = fmt.Sprint(id)
				}
			}
			if name, ok := resp["name"].(string); ok && e.TargetName == "" {
				e.TargetName = name
			}
		}
		if extra, ok := c.Get(netAuditDetailsKey); ok {
			if m, ok := extra.(map[string]interface{}); ok {
				for k, v := range m {
					e.Details[k] = v
				}
			}
		}
		if len(e.Details) == 0 {
			e.Details = nil
		}
		audit.Record(c, e)
	}
}

// netAuditDetailsKey holds details a handler adds to its route's audit entry (netAuditDetail).
const netAuditDetailsKey = "fugu.network.auditDetails"

// netAuditDetail adds a detail to the audit entry of the current request.
func netAuditDetail(c *gin.Context, key string, value any) {
	m, _ := c.Get(netAuditDetailsKey)
	details, _ := m.(map[string]interface{})
	if details == nil {
		details = map[string]interface{}{}
		c.Set(netAuditDetailsKey, details)
	}
	details[key] = value
}

// peekBody reads a JSON request body (up to maxAuditBody) and puts it back for the handler.
func peekBody(c *gin.Context) []byte {
	if c.Request.Body == nil || !strings.Contains(c.ContentType(), "json") && c.ContentType() != "" {
		return nil
	}
	head, err := io.ReadAll(io.LimitReader(c.Request.Body, maxAuditBody+1))
	rest := c.Request.Body
	c.Request.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(head), rest), rest}
	if err != nil || len(head) > maxAuditBody {
		return nil
	}
	return head
}

func jsonObject(data []byte) map[string]any {
	out := map[string]any{}
	if len(data) > 0 {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

func targetIDs(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		parts := make([]string, 0, len(t))
		for _, x := range t {
			parts = append(parts, fmt.Sprint(x))
		}
		return strings.Join(parts, ",")
	}
	return ""
}

// teeWriter keeps the first maxAuditBody bytes of a response.
type teeWriter struct {
	gin.ResponseWriter
	buf bytes.Buffer
}

func (w *teeWriter) Write(b []byte) (int, error) {
	if room := maxAuditBody - w.buf.Len(); room > 0 {
		w.buf.Write(b[:min(len(b), room)])
	}
	return w.ResponseWriter.Write(b)
}

func (w *teeWriter) WriteString(s string) (int, error) {
	if room := maxAuditBody - w.buf.Len(); room > 0 {
		w.buf.WriteString(s[:min(len(s), room)])
	}
	return w.ResponseWriter.WriteString(s)
}

// jobStartAudit picks the action of POST /api/network/jobs from the started action.
func jobStartAudit(req map[string]any) string {
	a, _ := req["action"].(string)
	return network.JobAuditAction(a)
}
