package audit

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testContext(t *testing.T) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	req := httptest.NewRequest(http.MethodPost, "/api/test", nil)
	req.RemoteAddr = "192.0.2.5:1234"
	req.Header.Set("User-Agent", "audit-test")
	c.Request = req
	return c
}

func TestBuild(t *testing.T) {
	ts := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	user := &models.User{ID: 4, Username: "alice"}
	client := &models.Client{ID: 9, ClientId: "ci-client"}

	cases := []struct {
		name      string
		ctx       func(t *testing.T) *gin.Context
		entry     Entry
		actorType string
		actorId   uint
		actorName string
		clientId  string
		ip        string
	}{
		{
			name:      "system without context",
			ctx:       func(*testing.T) *gin.Context { return nil },
			entry:     Entry{Action: "maintenance.prune"},
			actorType: models.AuditActorSystem,
		},
		{
			name:      "anonymous request",
			ctx:       testContext,
			entry:     Entry{Action: "auth.login.failed", Failed: true},
			actorType: models.AuditActorAnonymous,
			ip:        "192.0.2.5",
		},
		{
			name: "user request",
			ctx: func(t *testing.T) *gin.Context {
				c := testContext(t)
				c.Set("user", user)
				return c
			},
			entry:     Entry{Action: "user.suspend"},
			actorType: models.AuditActorUser,
			actorId:   4,
			actorName: "alice",
			ip:        "192.0.2.5",
		},
		{
			name: "oauth2 client of a user",
			ctx: func(t *testing.T) *gin.Context {
				c := testContext(t)
				c.Set("user", user)
				c.Set("client", client)
				return c
			},
			entry:     Entry{Action: "server.start"},
			actorType: models.AuditActorClient,
			actorId:   4,
			actorName: "alice",
			clientId:  "ci-client",
			ip:        "192.0.2.5",
		},
		{
			name:      "explicit actor (login)",
			ctx:       testContext,
			entry:     Entry{Action: "auth.login", Actor: user},
			actorType: models.AuditActorUser,
			actorId:   4,
			actorName: "alice",
			ip:        "192.0.2.5",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := build(c.ctx(t), c.entry, ts)
			assert.Equal(t, c.actorType, got.ActorType)
			if c.actorId == 0 {
				assert.Nil(t, got.ActorId)
			} else {
				require.NotNil(t, got.ActorId)
				assert.Equal(t, c.actorId, *got.ActorId)
			}
			assert.Equal(t, c.actorName, got.ActorName)
			assert.Equal(t, c.clientId, got.ActorClientId)
			assert.Equal(t, c.ip, got.Ip)
			assert.Equal(t, !c.entry.Failed, got.Success)
			assert.Equal(t, ts, got.CreatedAt)
		})
	}
}

func TestBuild_DetailsAndTruncation(t *testing.T) {
	ts := time.Now()
	got := build(nil, Entry{Action: strings.Repeat("a", 300), TargetId: strings.Repeat("b", 300), Details: map[string]interface{}{"k": "v"}}, ts)
	assert.Len(t, got.Action, 100)
	assert.Len(t, got.TargetId, 255)
	assert.JSONEq(t, `{"k":"v"}`, got.Details)

	got = build(nil, Entry{Action: "x", Details: map[string]interface{}{"big": strings.Repeat("z", maxDetailsSize)}}, ts)
	assert.JSONEq(t, `{"truncated":true}`, got.Details)

	got = build(nil, Entry{Action: "x"}, ts)
	assert.Empty(t, got.Details)
}
