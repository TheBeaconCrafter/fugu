package audit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/models"
)

// maxPeek caps how much of a request or response body the middleware reads.
const maxPeek = 64 << 10

// Spec says what a route records (Middleware).
type Spec struct {
	Action     string
	TargetType string
	// TargetParam is the route parameter holding the target ID.
	TargetParam string
	// Params are route parameters copied into the details.
	Params []string
	// Query are query parameters copied into the details (when present).
	Query []string
	// Self makes the signed-in user the target (own-account actions).
	Self bool
	// FromResponse fills a missing target from the "id"/"name" (or "client_id") of a JSON object response, for
	// routes that create something.
	FromResponse bool
	// Body is called with the request body (up to 64 KiB) to add details. Never set it on upload routes.
	Body func(body []byte, e *Entry)
}

// Middleware records spec.Action after the rest of the chain ran, if the response status is below 400. The
// target's name is looked up before the handler runs, so deletions still name what was deleted. Put it before
// middleware.HasTransaction in the chain so the entry is written after the transaction committed.
func Middleware(spec Spec) gin.HandlerFunc {
	return func(c *gin.Context) {
		e := Entry{Action: spec.Action, TargetType: spec.TargetType}
		if spec.TargetParam != "" {
			e.TargetId = c.Param(spec.TargetParam)
			if e.TargetId != "" {
				if db, err := connection(); err == nil {
					e.TargetName = TargetName(db, e.TargetType, e.TargetId)
				}
			}
		}
		var body []byte
		if spec.Body != nil {
			body = peekBody(c)
		}
		var tee *teeWriter
		if spec.FromResponse {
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
		if spec.Self {
			if u, ok := c.Get("user"); ok {
				if user, ok := u.(*models.User); ok && user != nil && user.ID != 0 {
					e.TargetType = TargetUser
					e.TargetId = fmt.Sprint(user.ID)
					e.TargetName = user.Username
				}
			}
		}
		details := map[string]interface{}{}
		for _, p := range spec.Params {
			details[p] = c.Param(p)
		}
		for _, q := range spec.Query {
			if v, ok := c.GetQuery(q); ok {
				details[q] = v
			}
		}
		if tee != nil {
			fillFromResponse(&e, tee.buf.Bytes())
		}
		e.Details = details
		if spec.Body != nil {
			spec.Body(body, &e)
		}
		if len(e.Details) == 0 {
			e.Details = nil
		}
		Record(c, e)
	}
}

func fillFromResponse(e *Entry, data []byte) {
	resp := map[string]interface{}{}
	if json.Unmarshal(data, &resp) != nil {
		return
	}
	if e.TargetId == "" {
		for _, k := range []string{"id", "client_id", "identifier"} {
			if v, ok := resp[k]; ok && v != nil && fmt.Sprint(v) != "" {
				e.TargetId = fmt.Sprint(v)
				break
			}
		}
	}
	if name, ok := resp["name"].(string); ok && e.TargetName == "" {
		e.TargetName = truncate(name, 255)
	}
}

// peekBody reads up to maxPeek bytes of the request body and puts them back for the handler.
func peekBody(c *gin.Context) []byte {
	if c.Request.Body == nil {
		return nil
	}
	head, err := io.ReadAll(io.LimitReader(c.Request.Body, maxPeek))
	rest := c.Request.Body
	c.Request.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(head), rest), rest}
	if err != nil {
		return nil
	}
	return head
}

// teeWriter keeps the first maxPeek bytes of a response.
type teeWriter struct {
	gin.ResponseWriter
	buf bytes.Buffer
}

func (w *teeWriter) Write(b []byte) (int, error) {
	if room := maxPeek - w.buf.Len(); room > 0 {
		w.buf.Write(b[:min(len(b), room)])
	}
	return w.ResponseWriter.Write(b)
}

func (w *teeWriter) WriteString(s string) (int, error) {
	if room := maxPeek - w.buf.Len(); room > 0 {
		w.buf.WriteString(s[:min(len(s), room)])
	}
	return w.ResponseWriter.WriteString(s)
}

// BodyText copies the request body, as trimmed text of at most max characters, into the details under key.
func BodyText(key string, max int) func([]byte, *Entry) {
	return func(body []byte, e *Entry) {
		text := strings.TrimSpace(string(body))
		if text == "" {
			return
		}
		if len(text) > max {
			text = text[:max] + "…"
		}
		e.Details[key] = text
	}
}

// BodyFields copies top-level fields of a JSON request body into the details.
func BodyFields(fields ...string) func([]byte, *Entry) {
	return func(body []byte, e *Entry) {
		req := map[string]interface{}{}
		if json.Unmarshal(body, &req) != nil {
			return
		}
		for _, f := range fields {
			if v, ok := req[f]; ok && v != nil {
				e.Details[f] = v
			}
		}
	}
}
