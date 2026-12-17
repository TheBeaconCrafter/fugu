package services

import (
	"testing"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestAudit_SearchTextAndActorType(t *testing.T) {
	db := newUsersDb(t)
	require.NoError(t, db.AutoMigrate(&models.Automation{}))
	alice := createTestUser(t, db, "alice")
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(&models.Server{Identifier: "srv1", Name: "Survival"}).Error)
	base := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	entries := []*models.AuditLog{
		{CreatedAt: base, Action: "server.start", ActorType: models.AuditActorUser, ActorId: &alice.ID, ActorName: "alice", TargetType: "server", TargetId: "srv1", Success: true},
		{CreatedAt: base, Action: "server.console.command", ActorType: models.AuditActorUser, ActorId: &alice.ID, ActorName: "alice", TargetType: "server", TargetId: "srv1", Details: `{"command":"op Steve_99"}`, Success: true},
		{CreatedAt: base, Action: "maintenance.prune", ActorType: models.AuditActorSystem, Success: true},
		{CreatedAt: base, Action: "server.start", ActorType: models.AuditActorClient, ActorClientId: "ci-bot", ActorName: "alice", ActorId: &alice.ID, TargetType: "server", TargetId: "gone1", TargetName: "Old world", Success: true},
	}
	require.NoError(t, db.Create(entries).Error)
	as := &Audit{DB: db}

	cases := []struct {
		name string
		f    AuditFilter
		want int
	}{
		{"text in details, any case", AuditFilter{Query: "STEVE"}, 1},
		{"text in the stored target name", AuditFilter{Query: "old wor"}, 1},
		{"text in the action", AuditFilter{Query: "prune"}, 1},
		{"underscore is literal", AuditFilter{Query: "e_9"}, 1},
		{"percent is literal", AuditFilter{Query: "%"}, 0},
		{"system", AuditFilter{ActorType: models.AuditActorSystem}, 1},
		{"one client", AuditFilter{ActorClient: "ci-bot"}, 1},
		{"user and type", AuditFilter{ActorId: &alice.ID, ActorType: models.AuditActorUser}, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.f.PageSize = 50
			list, total, err := as.Search(c.f)
			require.NoError(t, err)
			assert.Len(t, list, c.want)
			assert.EqualValues(t, c.want, total)
		})
	}

	// entries recorded with only an ID get the current name; stored names stay
	list, _, err := as.Search(AuditFilter{Action: "server.start", PageSize: 50})
	require.NoError(t, err)
	names := map[string]string{}
	for _, e := range list {
		names[e.TargetId] = e.TargetName
	}
	assert.Equal(t, map[string]string{"srv1": "Survival", "gone1": "Old world"}, names)
}

func TestAudit_ActorsAndTargets(t *testing.T) {
	db := newUsersDb(t)
	require.NoError(t, db.AutoMigrate(&models.Automation{}))
	alice := createTestUser(t, db, "alice")
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(&models.Server{Identifier: "srv1", Name: "Survival"}).Error)
	gone := uint(999)
	entries := []*models.AuditLog{
		{Action: "auth.login", ActorType: models.AuditActorUser, ActorId: &alice.ID, ActorName: "alice-old", TargetType: "user", TargetId: "1"},
		{Action: "server.start", ActorType: models.AuditActorUser, ActorId: &gone, ActorName: "bob", TargetType: "server", TargetId: "srv1"},
		{Action: "maintenance.prune", ActorType: models.AuditActorSystem},
		{Action: "server.start", ActorType: models.AuditActorClient, ActorId: &alice.ID, ActorClientId: "ci-bot", ActorName: "alice", TargetType: "server", TargetId: "gone1", TargetName: "Old world"},
		{Action: "server.start", ActorType: models.AuditActorUser, ActorId: &alice.ID, ActorName: "alice", TargetType: "server", TargetId: "srv1"},
	}
	require.NoError(t, db.Create(entries).Error)
	as := &Audit{DB: db}

	actors, err := as.Actors()
	require.NoError(t, err)
	got := []string{}
	for _, a := range actors {
		got = append(got, a.Type+":"+a.Name+":"+a.ClientId)
	}
	// most recently active first; a user who still exists shows their current name, a deleted one the recorded name
	assert.Equal(t, []string{"user:" + alice.Username + ":", "client:alice:ci-bot", "system::", "user:bob:"}, got)

	targets, err := as.Targets("", "")
	require.NoError(t, err)
	got = []string{}
	for _, tg := range targets {
		got = append(got, tg.Type+":"+tg.Id+":"+tg.Name)
	}
	assert.Equal(t, []string{"server:srv1:Survival", "server:gone1:Old world", "user:1:" + alice.Username}, got)

	targets, err = as.Targets("server", "old")
	require.NoError(t, err)
	require.Len(t, targets, 1)
	assert.Equal(t, "gone1", targets[0].Id)
}
