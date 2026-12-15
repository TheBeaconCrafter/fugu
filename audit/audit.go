// Package audit records security-relevant and administrative actions in the panel's audit log.
//
// Other features record their actions with Record (inside a request) or RecordSystem (background jobs):
//
//	audit.Record(c, audit.Entry{
//		Action:     "backup.create",
//		TargetType: audit.TargetServer,
//		TargetId:   serverId,
//		Details:    map[string]interface{}{"backupId": id},
//	})
//
// Never put secrets (passwords, tokens, keys) into Details. Entries are written with the global database
// connection, so call Record after your own transaction committed, or the write may wait for its lock (SQLite).
// Failures to write an entry are logged and never fail the request.
package audit

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// Common target types. Features may use their own, short lowercase identifiers.
const (
	TargetUser       = "user"
	TargetServer     = "server"
	TargetNode       = "node"
	TargetSettings   = "settings"
	TargetRole       = "role"
	TargetTemplate   = "template"
	TargetBackup     = "backup"
	TargetAutomation = "automation"
	TargetClient     = "client"
	TargetSession    = "session"
)

// maxDetailsSize caps the stored JSON details, so a careless caller cannot bloat the table.
const maxDetailsSize = 8192

// Entry describes one action. Action is a dotted identifier such as "user.status.change" or "server.start".
type Entry struct {
	Action     string
	TargetType string
	TargetId   string
	TargetName string
	// Failed marks an attempt that did not succeed (e.g. a failed login).
	Failed  bool
	Details map[string]interface{}

	// Actor overrides the actor taken from the request (used by login, where nobody is authenticated yet).
	Actor *models.User
}

// Record writes an entry for the current request: actor (user or OAuth2 client), client IP and user agent are
// taken from c. c may be nil, then the entry is recorded as a system action.
func Record(c *gin.Context, e Entry) {
	db, err := database.GetConnection()
	if err != nil {
		logging.Error.Printf("audit: no database: %s", err)
		return
	}
	RecordWith(db, c, e)
}

// RecordSystem writes an entry for an action not caused by a request (scheduler, maintenance, automation).
func RecordSystem(e Entry) {
	Record(nil, e)
}

// RecordWith is Record with an explicit database handle (tests, or callers outside a transaction).
func RecordWith(db *gorm.DB, c *gin.Context, e Entry) {
	if db == nil {
		return
	}
	entry := build(c, e, time.Now())
	if err := db.Create(entry).Error; err != nil {
		logging.Error.Printf("audit: recording %s: %s", e.Action, err)
	}
}

// OnSuccess returns middleware that records action after the rest of the chain ran, if the response status is
// below 400. targetParam names the route parameter holding the target ID (empty for none); detailParams are
// further route parameters copied into Details. Put it before middleware.HasTransaction in the chain so the
// entry is written after the transaction committed.
func OnSuccess(action, targetType, targetParam string, detailParams ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if c.Writer.Status() >= http.StatusBadRequest {
			return
		}
		e := Entry{Action: action, TargetType: targetType}
		if targetParam != "" {
			e.TargetId = c.Param(targetParam)
		}
		if len(detailParams) > 0 {
			e.Details = make(map[string]interface{}, len(detailParams))
			for _, p := range detailParams {
				e.Details[p] = c.Param(p)
			}
		}
		Record(c, e)
	}
}

func build(c *gin.Context, e Entry, now time.Time) *models.AuditLog {
	entry := &models.AuditLog{
		CreatedAt:  now,
		ActorType:  models.AuditActorSystem,
		Action:     truncate(e.Action, 100),
		TargetType: truncate(e.TargetType, 50),
		TargetId:   truncate(e.TargetId, 255),
		TargetName: truncate(e.TargetName, 255),
		Success:    !e.Failed,
	}

	if c != nil {
		entry.ActorType = models.AuditActorAnonymous
		entry.Ip = truncate(c.ClientIP(), 64)
		entry.UserAgent = truncate(c.Request.UserAgent(), 255)

		if u, ok := c.Get("user"); ok {
			if user, ok := u.(*models.User); ok && user != nil && user.ID != 0 {
				setUser(entry, user)
			}
		}
		if cl, ok := c.Get("client"); ok {
			if client, ok := cl.(*models.Client); ok && client != nil && client.ID != 0 {
				entry.ActorType = models.AuditActorClient
				entry.ActorClientId = truncate(client.ClientId, 100)
			}
		}
	}

	if e.Actor != nil && e.Actor.ID != 0 {
		setUser(entry, e.Actor)
	}

	if len(e.Details) > 0 {
		data, err := json.Marshal(e.Details)
		if err != nil || len(data) > maxDetailsSize {
			data, _ = json.Marshal(map[string]interface{}{"truncated": true})
		}
		entry.Details = string(data)
	}
	return entry
}

func setUser(entry *models.AuditLog, user *models.User) {
	id := user.ID
	entry.ActorId = &id
	entry.ActorName = truncate(user.Username, 255)
	if entry.ActorType != models.AuditActorClient {
		entry.ActorType = models.AuditActorUser
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
